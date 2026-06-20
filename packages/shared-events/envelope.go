// Package events defines the shared event envelope that wraps every domain event
// flowing through the heitsi platform (gateway → CDC/Debezium → NATS → consumers).
//
// The envelope is defined here exactly once (D-10) so every producer and consumer
// shares one contract. Its fields mirror README §5. Default representation is a Go
// struct serialized as JSON: Debezium/CDC carries JSON, NATS messages are bytes,
// and consumers json.Unmarshal — no protobuf/buf toolchain is required (D-10).
package events

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// Envelope is the canonical wrapper for every event published on the platform.
// It carries exactly the 11 fields enumerated in README §5.
//
// EventID is minted as a UUIDv7 (uuid.NewV7) at publish time for time-ordered,
// non-enumerable, globally-unique identity (D-05/D-06). SourceRecordID is a string
// so it uniformly holds either a bigint telemetry PK (D-01) or a UUID command PK
// (D-04) without the envelope needing to know which (D-10).
type Envelope struct {
	// EventID uniquely identifies this event across all services (UUIDv7).
	EventID uuid.UUID `json:"event_id"`
	// EventType is the logical event name, e.g. "telemetry.position.created".
	EventType string `json:"event_type"`
	// TenantID scopes the event to a single tenant (resolved at ingest, D-10).
	TenantID uuid.UUID `json:"tenant_id"`
	// DeviceID is the originating device (UUID reference-table PK, D-03).
	DeviceID uuid.UUID `json:"device_id"`
	// VehicleID is the associated vehicle, omitted when the event is not
	// vehicle-scoped.
	VehicleID *uuid.UUID `json:"vehicle_id,omitempty"`
	// SourceTable is the gateway table the event was derived from,
	// e.g. "device_position_event".
	SourceTable string `json:"source_table"`
	// SourceRecordID is the PK of the source row as a string (bigint or uuid).
	SourceRecordID string `json:"source_record_id"`
	// OccurredAt is when the underlying domain fact happened.
	OccurredAt time.Time `json:"occurred_at"`
	// PublishedAt is when the envelope was emitted onto the bus.
	PublishedAt time.Time `json:"published_at"`
	// SchemaVersion versions the Payload shape for forward/backward compatibility.
	SchemaVersion int `json:"schema_version"`
	// Payload is the event-type-specific body, carried verbatim as raw JSON.
	Payload json.RawMessage `json:"payload"`
}
