package ingest

import (
	"encoding/json"
	"regexp"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"
	events "github.com/heitsi/heitsi/packages/shared-events"
	"github.com/stretchr/testify/require"
)

// subjectRegex is the NATS-subject safety guard (Pitfall 5, threat T-03-TAMPER):
// every produced subject MUST be lowercase dotted tokens with no spaces, no
// wildcards (* >), and no leading/trailing dot — so a device can never inject an
// illegal or wildcard subject.
var subjectRegex = regexp.MustCompile(`^[a-z_]+(\.[a-z_]+)+$`)

// Test 1: the server-side allow-list maps each handled source to its exact locked
// subject, and an unknown source mints NO subject (ok == false).
func TestOutboxSubjectAllowList(t *testing.T) {
	cases := []struct {
		msgID uint16
		want  string
	}{
		{msgIDLocation, "telemetry.position.created"},
		{msgIDBatch, "telemetry.position.created"},
	}
	for _, c := range cases {
		got, ok := subjectForMessageID(c.msgID)
		require.True(t, ok, "message id %#x should resolve a subject", c.msgID)
		require.Equal(t, c.want, got)
	}

	// Source-table based lookups for alarm/status (derived alongside a position).
	for table, want := range map[string]string{
		"device_position_event": "telemetry.position.created",
		"device_alarm_event":    "telemetry.alarm.created",
		"device_status_event":   "telemetry.status.created",
	} {
		got, ok := subjectForSourceTable(table)
		require.True(t, ok, "source table %q should resolve a subject", table)
		require.Equal(t, want, got)
	}

	// Unknown message id / unknown source table mint nothing.
	_, ok := subjectForMessageID(0xFFFF)
	require.False(t, ok, "unknown message id must not mint a subject")
	_, ok = subjectForSourceTable("device_evil_event")
	require.False(t, ok, "unknown source table must not mint a subject")
}

// Test 2: every value in the allow-list is a legal NATS subject (regex guard).
func TestOutboxSubjectRegexGuard(t *testing.T) {
	for _, subj := range allLockedSubjects() {
		require.Regexp(t, subjectRegex, subj,
			"locked subject %q must match the NATS subject guard", subj)
	}
}

// Test 3: buildOutboxParams round-trips a full 11-field envelope.
func TestOutboxEnvelopeRoundTrip(t *testing.T) {
	vehID := uuid.New()
	rd := ResolvedDevice{
		DeviceID:  uuid.New(),
		TenantID:  uuid.New(),
		VehicleID: &vehID,
	}
	const sourceTable = "device_position_event"
	const sourcePK int64 = 4242
	occurredAt := time.Date(2026, 5, 7, 12, 55, 13, 0, time.UTC)
	receivedAt := time.Date(2026, 5, 7, 12, 55, 20, 0, time.UTC) // distinct from occurredAt
	body := json.RawMessage(`{"lat":1.5,"lon":2.5}`)

	params, err := buildOutboxParams(rd, sourceTable, sourcePK, occurredAt, body)
	require.NoError(t, err)

	// The outbox row id and tenant_id are valid pg uuids.
	require.True(t, params.ID.Valid)
	require.True(t, params.TenantID.Valid)
	require.Equal(t, rd.TenantID, uuid.UUID(params.TenantID.Bytes))

	// aggregate_type == source table; aggregate_id == string PK; subject + event_type
	// are the allow-listed value for this source table.
	wantSubject, ok := subjectForSourceTable(sourceTable)
	require.True(t, ok)
	require.Equal(t, sourceTable, params.AggregateType)
	require.Equal(t, strconv.FormatInt(sourcePK, 10), params.AggregateID)
	require.Equal(t, wantSubject, params.Subject)
	require.Equal(t, wantSubject, params.EventType)

	// The payload bytes unmarshal back into a complete 11-field envelope.
	var env events.Envelope
	require.NoError(t, json.Unmarshal(params.Payload, &env))

	require.NotEqual(t, uuid.Nil, env.EventID, "EventID must be a non-zero UUIDv7")
	require.Equal(t, uuid.Version(7), env.EventID.Version(), "EventID must be UUIDv7")
	// The outbox row id equals the envelope EventID (one uuid reused for both).
	require.Equal(t, env.EventID, uuid.UUID(params.ID.Bytes))

	require.Equal(t, wantSubject, env.EventType)
	require.Equal(t, rd.TenantID, env.TenantID)
	require.Equal(t, rd.DeviceID, env.DeviceID)
	require.NotNil(t, env.VehicleID)
	require.Equal(t, vehID, *env.VehicleID)
	require.Equal(t, sourceTable, env.SourceTable)
	require.Equal(t, strconv.FormatInt(sourcePK, 10), env.SourceRecordID)

	// OccurredAt is the DEVICE event time, NOT the server received_at (Pitfall 4).
	require.True(t, env.OccurredAt.Equal(occurredAt), "OccurredAt must be the device event time")
	require.False(t, env.OccurredAt.Equal(receivedAt), "OccurredAt must not be received_at")
	require.False(t, env.PublishedAt.IsZero(), "PublishedAt must be stamped")
	require.Equal(t, 1, env.SchemaVersion)
	require.JSONEq(t, string(body), string(env.Payload))
}

// A device with no assigned vehicle produces an envelope with VehicleID omitted.
func TestOutboxEnvelopeNoVehicle(t *testing.T) {
	rd := ResolvedDevice{DeviceID: uuid.New(), TenantID: uuid.New()}
	params, err := buildOutboxParams(rd, "device_status_event", 7, time.Now().UTC(), json.RawMessage(`{}`))
	require.NoError(t, err)

	var env events.Envelope
	require.NoError(t, json.Unmarshal(params.Payload, &env))
	require.Nil(t, env.VehicleID)
	// omitempty: the marshalled JSON must not carry a vehicle_id key.
	require.NotContains(t, string(params.Payload), "vehicle_id")
}
