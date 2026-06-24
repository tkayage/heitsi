package ingest

import (
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/google/uuid"
	events "github.com/heitsi/heitsi/packages/shared-events"
	"github.com/heitsi/heitsi/services/device-gateway/db/sqlc"
)

// Phase 3 transactional outbox: turn a just-persisted normalized event into a
// gateway.outbox_event row carrying the full 11-field CDC-03 envelope. The row is
// inserted INSIDE the same WithTenant tx as the event (repository.go), so it commits
// atomically; Debezium captures the INSERT and publishes the envelope to NATS. The
// gateway never publishes to NATS itself (Debezium is the only publisher).
//
// The schema version the gateway stamps on every envelope it mints. Bump when the
// envelope payload contract changes in a way consumers must branch on.
const outboxSchemaVersion = 1

// The seven locked per-type subjects (CONTEXT lines 41-44). The subject is ALWAYS
// chosen from this server-side allow-list, NEVER from device data — a device frame
// can therefore never inject an arbitrary or wildcard NATS subject (Pitfall 5,
// threat T-03-TAMPER). v1 wires position/alarm/status off the JT808 location path;
// ai_event/video/command subjects are reserved here for later phases.
const (
	subjectPosition        = "telemetry.position.created"
	subjectAlarm           = "telemetry.alarm.created"
	subjectStatus          = "telemetry.status.created"
	subjectAIEvent         = "telemetry.ai_event.created"
	subjectVideo           = "telemetry.video.created"
	subjectCommand         = "device.command.created"
	subjectCommandResponse = "device.command.response.created"
	// subjectSubscriptionAssigned is the Phase-7 admin write-path subject for a
	// subscription-plan assignment (MGMT-05). Like every other value in this block it
	// is a SERVER-SIDE const on the allow-list — BuildSubscriptionOutboxParams takes no
	// subject argument, so request/admin data can never inject or alter the NATS subject
	// (threat T-07-06). It falls under broker/provision.go's "telemetry.>" stream
	// subject, so no EnsureStream change is needed (RESEARCH A2).
	subjectSubscriptionAssigned = "telemetry.subscription.assigned"
)

// sourceTableSubjects maps each gateway event table the outbox emits from to its
// locked subject. The repository looks the subject up by the source table it just
// inserted into (it knows the table per loop), so the mapping is keyed by table.
var sourceTableSubjects = map[string]string{
	"device_position_event": subjectPosition,
	"device_alarm_event":    subjectAlarm,
	"device_status_event":   subjectStatus,
}

// messageIDSubjects maps an inbound JT808 message id to the subject of the PRIMARY
// event it produces. 0x0200 (location) and 0x0704 (batch) both produce position
// events. This exists so callers that key off the message id (rather than the
// source table) resolve the same allow-list; the source-table lookup is the
// canonical path used inside the repository loops.
var messageIDSubjects = map[uint16]string{
	msgIDLocation: subjectPosition,
	msgIDBatch:    subjectPosition,
}

// subjectForMessageID returns the locked subject for a handled JT808 message id, or
// ok=false for any message id without a write-path subject (no subject minted).
func subjectForMessageID(msgID uint16) (string, bool) {
	s, ok := messageIDSubjects[msgID]
	return s, ok
}

// subjectForSourceTable returns the locked subject for a gateway event table, or
// ok=false for any table the gateway does not emit outbox rows for. This is the
// canonical lookup the repository uses per insert loop.
func subjectForSourceTable(table string) (string, bool) {
	s, ok := sourceTableSubjects[table]
	return s, ok
}

// allLockedSubjects returns every subject in the server-side allow-list (the three
// wired source-table subjects plus the four reserved subjects) for the regex guard
// test — every value must be a legal NATS subject.
func allLockedSubjects() []string {
	return []string{
		subjectPosition, subjectAlarm, subjectStatus,
		subjectAIEvent, subjectVideo, subjectCommand, subjectCommandResponse,
		subjectSubscriptionAssigned,
	}
}

// The envelope already carries tenant_id, device_id, and vehicle_id at the TOP level
// (events.Envelope), and raw_message_id is a gateway-internal bigint with no meaning to
// consumers. The outbox Payload therefore marshals a PROJECTION of the sqlc params that
// OMITS those routing/identity columns (WR-02): it avoids duplicating tenant_id/device_id
// inside payload (so a consumer can never trust a divergent inner copy) and never leaks
// raw_message_id onto the bus. Only the device-facing telemetry fields are carried.

// positionBody is the device-facing projection of a position event (no
// tenant_id/device_id/vehicle_id/raw_message_id).
type positionBody struct {
	Latitude       *float64 `json:"latitude"`
	Longitude      *float64 `json:"longitude"`
	Speed          *float64 `json:"speed"`
	Heading        *float64 `json:"heading"`
	Altitude       *float64 `json:"altitude"`
	GpsTime        any      `json:"gps_time"`
	SatelliteCount *int32   `json:"satellite_count"`
	GpsFixStatus   *string  `json:"gps_fix_status"`
	IgnitionStatus *string  `json:"ignition_status"`
	ReceivedAt     any      `json:"received_at"`
}

// alarmBody is the device-facing projection of an alarm event.
type alarmBody struct {
	AlarmType  *string  `json:"alarm_type"`
	AlarmCode  *string  `json:"alarm_code"`
	Severity   *string  `json:"severity"`
	Latitude   *float64 `json:"latitude"`
	Longitude  *float64 `json:"longitude"`
	Speed      *float64 `json:"speed"`
	EventTime  any      `json:"event_time"`
	ReceivedAt any      `json:"received_at"`
}

// statusBody is the device-facing projection of a status/health event.
type statusBody struct {
	NetworkType          *string `json:"network_type"`
	NetworkStatus        *string `json:"network_status"`
	GpsStatus            *string `json:"gps_status"`
	RecordingStatus      *string `json:"recording_status"`
	StorageStatus        *string `json:"storage_status"`
	StorageCapacity      *int64  `json:"storage_capacity"`
	StorageAvailable     *int64  `json:"storage_available"`
	FirmwareVersion      *string `json:"firmware_version"`
	BatteryOrPowerStatus *string `json:"battery_or_power_status"`
	IgnitionStatus       *string `json:"ignition_status"`
	ReceivedAt           any     `json:"received_at"`
}

// outboxBody marshals an event-type projection into the envelope's Payload body. The
// projection deliberately omits the routing/identity columns (tenant_id/device_id/
// vehicle_id/raw_message_id) that already live on the envelope, so consumers get exactly
// the device-facing normalized event (lat/lon/speed, alarm_type, gps_status, …) with no
// duplicated or gateway-internal fields (WR-02). A marshal failure (effectively
// impossible for these flat structs) falls back to an empty JSON object rather than
// failing the ingest tx.
func outboxBody(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage(`{}`)
	}
	return json.RawMessage(b)
}

// positionOutboxBody projects an InsertDevicePositionEventParams to its device-facing
// body (omitting routing/identity columns).
func positionOutboxBody(p sqlc.InsertDevicePositionEventParams) json.RawMessage {
	return outboxBody(positionBody{
		Latitude:       p.Latitude,
		Longitude:      p.Longitude,
		Speed:          p.Speed,
		Heading:        p.Heading,
		Altitude:       p.Altitude,
		GpsTime:        p.GpsTime,
		SatelliteCount: p.SatelliteCount,
		GpsFixStatus:   p.GpsFixStatus,
		IgnitionStatus: p.IgnitionStatus,
		ReceivedAt:     p.ReceivedAt,
	})
}

// alarmOutboxBody projects an InsertDeviceAlarmEventParams to its device-facing body.
func alarmOutboxBody(a sqlc.InsertDeviceAlarmEventParams) json.RawMessage {
	return outboxBody(alarmBody{
		AlarmType:  a.AlarmType,
		AlarmCode:  a.AlarmCode,
		Severity:   a.Severity,
		Latitude:   a.Latitude,
		Longitude:  a.Longitude,
		Speed:      a.Speed,
		EventTime:  a.EventTime,
		ReceivedAt: a.ReceivedAt,
	})
}

// statusOutboxBody projects an InsertDeviceStatusEventParams to its device-facing body.
func statusOutboxBody(s sqlc.InsertDeviceStatusEventParams) json.RawMessage {
	return outboxBody(statusBody{
		NetworkType:          s.NetworkType,
		NetworkStatus:        s.NetworkStatus,
		GpsStatus:            s.GpsStatus,
		RecordingStatus:      s.RecordingStatus,
		StorageStatus:        s.StorageStatus,
		StorageCapacity:      s.StorageCapacity,
		StorageAvailable:     s.StorageAvailable,
		FirmwareVersion:      s.FirmwareVersion,
		BatteryOrPowerStatus: s.BatteryOrPowerStatus,
		IgnitionStatus:       s.IgnitionStatus,
		ReceivedAt:           s.ReceivedAt,
	})
}

// buildOutboxParams assembles the InsertOutboxEventParams for one normalized event.
// It mints a single UUIDv7 used as BOTH the envelope EventID and the outbox row id
// (so the bus event and its outbox row share identity), builds the full 11-field
// events.Envelope, and json.Marshals it into the outbox payload.
//
//   - sourceTable is the gateway table the event was derived from (e.g.
//     "device_position_event"); it selects the subject from the server-side allow-list.
//   - sourcePK is the bigint PK the event insert RETURNed; it becomes the envelope's
//     SourceRecordID (string) and the outbox aggregate_id.
//   - occurredAt is the DEVICE event time (gps_time / event_time), NOT the server
//     received_at (Pitfall 4). PublishedAt is stamped now() at outbox-INSERT time.
//   - payload is the event-type-specific body carried verbatim as the envelope Payload.
//
// An unknown sourceTable is a programming error (the repository only calls this for
// tables it just inserted into) and returns an error rather than minting an
// out-of-allow-list subject.
func buildOutboxParams(
	rd ResolvedDevice,
	sourceTable string,
	sourcePK int64,
	occurredAt time.Time,
	payload json.RawMessage,
) (sqlc.InsertOutboxEventParams, error) {
	subject, ok := subjectForSourceTable(sourceTable)
	if !ok {
		return sqlc.InsertOutboxEventParams{}, fmt.Errorf("ingest: no allow-listed subject for source table %q", sourceTable)
	}

	eventID, err := uuid.NewV7()
	if err != nil {
		return sqlc.InsertOutboxEventParams{}, fmt.Errorf("ingest: mint outbox event id: %w", err)
	}

	recordID := strconv.FormatInt(sourcePK, 10)
	env := events.Envelope{
		EventID:        eventID,
		EventType:      subject,
		TenantID:       rd.TenantID,
		DeviceID:       rd.DeviceID,
		VehicleID:      rd.VehicleID, // omitempty when the device has no vehicle
		SourceTable:    sourceTable,
		SourceRecordID: recordID,
		OccurredAt:     occurredAt,
		PublishedAt:    time.Now().UTC(),
		SchemaVersion:  outboxSchemaVersion,
		Payload:        payload,
	}
	envBytes, err := json.Marshal(env)
	if err != nil {
		return sqlc.InsertOutboxEventParams{}, fmt.Errorf("ingest: marshal envelope: %w", err)
	}

	return sqlc.InsertOutboxEventParams{
		ID:            toPgUUID(eventID),
		AggregateType: sourceTable,
		AggregateID:   recordID,
		EventType:     subject,
		Subject:       subject,
		TenantID:      toPgUUID(rd.TenantID),
		Payload:       envBytes,
	}, nil
}

// BuildCommandOutboxParams assembles the InsertOutboxEventParams for an outbound
// command (CMD-01). It mirrors buildOutboxParams but uses the server-side allow-list
// subjectCommand ("device.command.created") and the command id as BOTH the outbox
// aggregate_id and the envelope SourceRecordID (so the in-gateway dispatcher resolves
// the command row from env.SourceRecordID). The subject is ALWAYS the allow-list value,
// NEVER minted from request/command data (Pitfall: per-event subject injection,
// threat T-05-03). occurredAt is the command's creation time.
//
// The eventID (== the outbox row id) is minted fresh here so the bus event and its
// outbox row share identity, distinct from the command id (which is the aggregate). The
// payload carries the command_type so a consumer can branch without re-reading the row.
func BuildCommandOutboxParams(
	tenantID, deviceID, commandID uuid.UUID,
	vehicleID *uuid.UUID,
	commandType string,
	occurredAt time.Time,
) (sqlc.InsertOutboxEventParams, error) {
	eventID, err := uuid.NewV7()
	if err != nil {
		return sqlc.InsertOutboxEventParams{}, fmt.Errorf("ingest: mint command outbox event id: %w", err)
	}
	recordID := commandID.String()
	payload := outboxBody(map[string]string{"command_type": commandType})
	env := events.Envelope{
		EventID:        eventID,
		EventType:      subjectCommand,
		TenantID:       tenantID,
		DeviceID:       deviceID,
		VehicleID:      vehicleID,
		SourceTable:    "device_command",
		SourceRecordID: recordID,
		OccurredAt:     occurredAt,
		PublishedAt:    time.Now().UTC(),
		SchemaVersion:  outboxSchemaVersion,
		Payload:        payload,
	}
	envBytes, err := json.Marshal(env)
	if err != nil {
		return sqlc.InsertOutboxEventParams{}, fmt.Errorf("ingest: marshal command envelope: %w", err)
	}
	return sqlc.InsertOutboxEventParams{
		ID:            toPgUUID(eventID),
		AggregateType: "device_command",
		AggregateID:   recordID,
		EventType:     subjectCommand,
		Subject:       subjectCommand,
		TenantID:      toPgUUID(tenantID),
		Payload:       envBytes,
	}, nil
}

// BuildSubscriptionOutboxParams assembles the InsertOutboxEventParams for a
// subscription-plan assignment (MGMT-05). It is the Phase-7 analogue of
// BuildCommandOutboxParams: it mirrors buildOutboxParams' envelope construction but
// uses the server-side allow-list subjectSubscriptionAssigned and the subscription id
// as BOTH the outbox aggregate_id and the envelope SourceRecordID. The subject is
// ALWAYS the allow-list const — this builder deliberately takes NO subject argument,
// so admin/request data can never inject an arbitrary or wildcard NATS subject
// (threat T-07-06 outbox injection).
//
// This row is inserted in the SAME WithTenant tx as the gateway.tenant_subscription
// source write (the handler plan), so the source-of-truth write and its CDC emit
// commit atomically; Debezium captures the outbox INSERT and publishes to NATS (the
// gateway never publishes directly). The eventID (== the outbox row id) is minted
// fresh so the bus event and its outbox row share identity, distinct from the
// subscription id (the aggregate). A subscription event is not vehicle- or
// device-scoped, so DeviceID is uuid.Nil and VehicleID is omitted. The payload carries
// plan_code + status so a consumer can branch without re-reading the source row.
func BuildSubscriptionOutboxParams(
	tenantID, subscriptionID uuid.UUID,
	planCode, status string,
	occurredAt time.Time,
) (sqlc.InsertOutboxEventParams, error) {
	eventID, err := uuid.NewV7()
	if err != nil {
		return sqlc.InsertOutboxEventParams{}, fmt.Errorf("ingest: mint subscription outbox event id: %w", err)
	}
	recordID := subscriptionID.String()
	payload := outboxBody(map[string]string{"plan_code": planCode, "status": status})
	env := events.Envelope{
		EventID:        eventID,
		EventType:      subjectSubscriptionAssigned,
		TenantID:       tenantID,
		DeviceID:       uuid.Nil, // subscription events are tenant-scoped, not device-scoped
		VehicleID:      nil,      // omitempty
		SourceTable:    "tenant_subscription",
		SourceRecordID: recordID,
		OccurredAt:     occurredAt,
		PublishedAt:    time.Now().UTC(),
		SchemaVersion:  outboxSchemaVersion,
		Payload:        payload,
	}
	envBytes, err := json.Marshal(env)
	if err != nil {
		return sqlc.InsertOutboxEventParams{}, fmt.Errorf("ingest: marshal subscription envelope: %w", err)
	}
	return sqlc.InsertOutboxEventParams{
		ID:            toPgUUID(eventID),
		AggregateType: "tenant_subscription",
		AggregateID:   recordID,
		EventType:     subjectSubscriptionAssigned,
		Subject:       subjectSubscriptionAssigned,
		TenantID:      toPgUUID(tenantID),
		Payload:       envBytes,
	}, nil
}
