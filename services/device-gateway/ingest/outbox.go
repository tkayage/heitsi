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
	}
}

// outboxBody marshals a normalized event's sqlc params into the envelope's Payload
// body. sqlc emits json tags on the params struct (emit_json_tags: true), so the
// device-facing event fields (lat/lon/speed, alarm_type, gps_status, …) serialize
// directly — consumers get the normalized event without the gateway re-shaping it.
// A marshal failure (effectively impossible for these flat structs) falls back to an
// empty JSON object rather than failing the ingest tx.
func outboxBody(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage(`{}`)
	}
	return json.RawMessage(b)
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
