package events

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
)

// TestEnvelopeRoundTrip verifies an Envelope survives a json.Marshal/json.Unmarshal
// round-trip preserving all 11 README §5 fields, that event_id stays a uuid.UUID,
// that vehicle_id is omitted when nil, and that payload survives as raw JSON.
func TestEnvelopeRoundTrip(t *testing.T) {
	eventID := uuid.New()
	tenantID := uuid.New()
	deviceID := uuid.New()
	vehicleID := uuid.New()
	occurred := time.Date(2026, 6, 20, 10, 0, 0, 0, time.UTC)
	published := time.Date(2026, 6, 20, 10, 0, 1, 0, time.UTC)

	in := Envelope{
		EventID:        eventID,
		EventType:      "telemetry.position.created",
		TenantID:       tenantID,
		DeviceID:       deviceID,
		VehicleID:      &vehicleID,
		SourceTable:    "device_position_event",
		SourceRecordID: "123456789",
		OccurredAt:     occurred,
		PublishedAt:    published,
		SchemaVersion:  1,
		Payload:        json.RawMessage(`{"lat":1.23,"lon":4.56}`),
	}

	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	var out Envelope
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	if out.EventID != eventID {
		t.Errorf("event_id: got %v want %v", out.EventID, eventID)
	}
	if out.EventType != in.EventType {
		t.Errorf("event_type: got %q want %q", out.EventType, in.EventType)
	}
	if out.TenantID != tenantID {
		t.Errorf("tenant_id: got %v want %v", out.TenantID, tenantID)
	}
	if out.DeviceID != deviceID {
		t.Errorf("device_id: got %v want %v", out.DeviceID, deviceID)
	}
	if out.VehicleID == nil || *out.VehicleID != vehicleID {
		t.Errorf("vehicle_id: got %v want %v", out.VehicleID, vehicleID)
	}
	if out.SourceTable != in.SourceTable {
		t.Errorf("source_table: got %q want %q", out.SourceTable, in.SourceTable)
	}
	if out.SourceRecordID != in.SourceRecordID {
		t.Errorf("source_record_id: got %q want %q", out.SourceRecordID, in.SourceRecordID)
	}
	if !out.OccurredAt.Equal(occurred) {
		t.Errorf("occurred_at: got %v want %v", out.OccurredAt, occurred)
	}
	if !out.PublishedAt.Equal(published) {
		t.Errorf("published_at: got %v want %v", out.PublishedAt, published)
	}
	if out.SchemaVersion != 1 {
		t.Errorf("schema_version: got %d want 1", out.SchemaVersion)
	}
	if string(out.Payload) != string(in.Payload) {
		t.Errorf("payload: got %s want %s", out.Payload, in.Payload)
	}
}

// TestEnvelopeVehicleIDOmitEmpty verifies vehicle_id is omitted from the JSON
// when nil (omitempty), since not every event is vehicle-scoped.
func TestEnvelopeVehicleIDOmitEmpty(t *testing.T) {
	in := Envelope{
		EventID:        uuid.New(),
		EventType:      "device.status.created",
		TenantID:       uuid.New(),
		DeviceID:       uuid.New(),
		VehicleID:      nil,
		SourceTable:    "device_status_event",
		SourceRecordID: "42",
		OccurredAt:     time.Now().UTC(),
		PublishedAt:    time.Now().UTC(),
		SchemaVersion:  1,
		Payload:        json.RawMessage(`{}`),
	}

	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("unmarshal to map: %v", err)
	}
	if _, present := m["vehicle_id"]; present {
		t.Errorf("vehicle_id should be omitted when nil, got: %s", raw)
	}
}

// TestEnvelopeSourceRecordIDIsString documents D-10: source_record_id is a string
// so it uniformly holds either a bigint telemetry PK or a uuid command PK.
func TestEnvelopeSourceRecordIDIsString(t *testing.T) {
	// bigint-style PK
	bigintPK := Envelope{SourceRecordID: "9223372036854775807"}
	// uuid-style PK
	uuidPK := Envelope{SourceRecordID: uuid.New().String()}

	if bigintPK.SourceRecordID == "" || uuidPK.SourceRecordID == "" {
		t.Fatal("source_record_id must accept both bigint and uuid string forms")
	}
}
