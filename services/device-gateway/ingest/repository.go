// Package ingest is the device-gateway write-path: it resolves the owning tenant
// from a decoded JT/T 808 frame's terminal phone, persists the raw packet and its
// normalized event row in ONE tenant-scoped transaction (raw FIRST, then the
// normalized row), and only after that commit does the caller ACK the device
// (database-first, GW-02/GW-03/GW-08). Tenant resolution is the single sanctioned
// tenant-unscoped read (GetDeviceBySerialAny, backed by a global UNIQUE serial);
// an unregistered phone is rejected and never persisted (tenant_id is NOT NULL).
package ingest

import (
	"context"
	"errors"

	"github.com/google/uuid"
	sharedconfig "github.com/heitsi/heitsi/packages/shared-config"
	"github.com/heitsi/heitsi/services/device-gateway/db/sqlc"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Repository is the ingest persistence boundary. It holds the pool (needed by
// WithTenant to open the tenant-scoped transaction) and the sqlc querier; the
// querier is rebound onto the transaction via q.WithTx(tx) inside WithTenant so
// every insert runs under the transaction-local app.tenant_id (mirrors
// device/repository.go, composed with WithTenant per the one-tx pattern).
type Repository struct {
	pool *pgxpool.Pool
	q    *sqlc.Queries
}

// NewRepository builds a Repository over a pgxpool.
func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool, q: sqlc.New(pool)}
}

// ResolvedDevice is the (device, tenant, vehicle) identity resolved from a JT808
// terminal phone/serial before any tenant-scoped write. tenantID is the OUTPUT of
// the lookup and is then threaded into WithTenant.
type ResolvedDevice struct {
	DeviceID  uuid.UUID
	TenantID  uuid.UUID
	VehicleID *uuid.UUID // nil when the device is not yet assigned to a vehicle
}

// ResolveTenant looks up the device by its gateway-facing serial (the JT808
// terminal phone) via the single sanctioned tenant-unscoped read,
// GetDeviceBySerialAny (a :many query). The global UNIQUE(serial) constraint
// makes >1 rows physically impossible, but the multiplicity is checked EXPLICITLY
// here (WR-05): zero rows -> ErrUnregisteredDevice, more than one -> a real
// ErrAmbiguousDevice rejection rather than silently resolving the first arbitrary
// row (which would be a cross-tenant leak if the constraint were ever dropped).
// In both reject cases the caller logs + drops the frame and does NOT persist it
// (device_raw_message.tenant_id is NOT NULL).
func (r *Repository) ResolveTenant(ctx context.Context, serial string) (ResolvedDevice, error) {
	rows, err := r.q.GetDeviceBySerialAny(ctx, serial)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ResolvedDevice{}, ErrUnregisteredDevice
		}
		return ResolvedDevice{}, err
	}
	switch len(rows) {
	case 0:
		return ResolvedDevice{}, ErrUnregisteredDevice
	case 1:
		// fall through to the single-row mapping below
	default:
		return ResolvedDevice{}, ErrAmbiguousDevice
	}
	row := rows[0]
	rd := ResolvedDevice{
		DeviceID: row.ID.Bytes,
		TenantID: row.TenantID.Bytes,
	}
	if row.VehicleID.Valid {
		v := uuid.UUID(row.VehicleID.Bytes)
		rd.VehicleID = &v
	}
	return rd, nil
}

// PersistMessage writes the raw packet and its normalized event rows in a single
// tenant-scoped transaction (GW-02/GW-03/GW-08). It runs InsertDeviceRawMessage
// first, RETURNING the generated bigint id, threads that id into every normalized
// row's raw_message_id, then runs each position/alarm/status insert — all inside
// ONE WithTenant transaction, so they commit atomically or roll back together. A
// 0x0704 batch produces ONE raw row and N position rows here (one tx). A rollback
// means the device is NOT ACKed (the caller ACKs only when this returns nil). All
// writes are scoped to tenantID via SET LOCAL app.tenant_id; no session-level GUC
// is ever used.
func (r *Repository) PersistMessage(
	ctx context.Context,
	tenantID uuid.UUID,
	raw sqlc.InsertDeviceRawMessageParams,
	positions []sqlc.InsertDevicePositionEventParams,
	alarms []sqlc.InsertDeviceAlarmEventParams,
	statuses []sqlc.InsertDeviceStatusEventParams,
) error {
	raw.TenantID = toPgUUID(tenantID)
	return sharedconfig.WithTenant(ctx, r.pool, tenantID, func(tx pgx.Tx) error {
		qtx := r.q.WithTx(tx)
		rawID, err := qtx.InsertDeviceRawMessage(ctx, raw)
		if err != nil {
			return err
		}
		return r.persistEventsTx(ctx, qtx, tenantID, &rawID, positions, alarms, statuses)
	})
}

// persistEventsTx inserts the position/alarm/status rows and, for each, the matching
// transactional-outbox row — all on the supplied tx querier (already bound under the
// tenant-scoped SET LOCAL). It is the shared body of PersistMessage and PersistEvents
// so both the single-frame and multi-packet-completion paths emit identical outbox
// rows. rawID, when non-nil, is threaded into every event row's raw_message_id (status
// events carry no raw_message_id and are unaffected).
//
// For each inserted event the source PK the insert RETURNs is captured (previously
// discarded as `_`) and passed to buildOutboxParams, which mints the 11-field envelope
// and the outbox row id. The outbox INSERT runs in THIS tx, so a rollback undoes the
// outbox row together with the event (atomicity is the whole point of the outbox); the
// device is ACKed only after COMMIT (GW-08). No Go code publishes to NATS — Debezium is
// the only publisher.
func (r *Repository) persistEventsTx(
	ctx context.Context,
	qtx *sqlc.Queries,
	tenantID uuid.UUID,
	rawID *int64,
	positions []sqlc.InsertDevicePositionEventParams,
	alarms []sqlc.InsertDeviceAlarmEventParams,
	statuses []sqlc.InsertDeviceStatusEventParams,
) error {
	for i := range positions {
		positions[i].TenantID = toPgUUID(tenantID)
		positions[i].RawMessageID = rawID
		id, err := qtx.InsertDevicePositionEvent(ctx, positions[i])
		if err != nil {
			return err // rollback: the raw insert is undone too; device NOT ACKed
		}
		rd := ResolvedDevice{DeviceID: positions[i].DeviceID.Bytes, TenantID: tenantID}
		if positions[i].VehicleID.Valid {
			v := uuid.UUID(positions[i].VehicleID.Bytes)
			rd.VehicleID = &v
		}
		// occurred_at is the DEVICE event time (gps_time), but when the frame carries
		// no/invalid GPS time the producer (normalize.go) leaves GpsTime NOT Valid and
		// .Time is the Go zero value (0001-01-01). Stamping year-0001 onto the durable
		// bus breaks downstream ordering/retention/alerting (BL-01), so fall back to the
		// server received_at (the same observation time the status path uses) when the
		// device time is absent. The guard checks BOTH .Valid and !IsZero so that no
		// code path — even one that sets Valid:true on a zero Time — can leak 0001-01-01.
		occurred := positions[i].ReceivedAt.Time
		if positions[i].GpsTime.Valid && !positions[i].GpsTime.Time.IsZero() {
			occurred = positions[i].GpsTime.Time
		}
		ob, err := buildOutboxParams(rd, "device_position_event", id, occurred, positionOutboxBody(positions[i]))
		if err != nil {
			return err
		}
		if err := qtx.InsertOutboxEvent(ctx, ob); err != nil {
			return err
		}
	}
	for i := range alarms {
		alarms[i].TenantID = toPgUUID(tenantID)
		alarms[i].RawMessageID = rawID
		id, err := qtx.InsertDeviceAlarmEvent(ctx, alarms[i])
		if err != nil {
			return err
		}
		rd := ResolvedDevice{DeviceID: alarms[i].DeviceID.Bytes, TenantID: tenantID}
		if alarms[i].VehicleID.Valid {
			v := uuid.UUID(alarms[i].VehicleID.Bytes)
			rd.VehicleID = &v
		}
		// Same NULL-device-time guard as positions (BL-01): fall back to received_at
		// when the device-reported event_time is not Valid, rather than stamping the
		// Go zero time onto the bus.
		occurred := alarms[i].ReceivedAt.Time
		if alarms[i].EventTime.Valid && !alarms[i].EventTime.Time.IsZero() {
			occurred = alarms[i].EventTime.Time
		}
		ob, err := buildOutboxParams(rd, "device_alarm_event", id, occurred, alarmOutboxBody(alarms[i]))
		if err != nil {
			return err
		}
		if err := qtx.InsertOutboxEvent(ctx, ob); err != nil {
			return err
		}
	}
	for i := range statuses {
		statuses[i].TenantID = toPgUUID(tenantID)
		id, err := qtx.InsertDeviceStatusEvent(ctx, statuses[i])
		if err != nil {
			return err
		}
		rd := ResolvedDevice{DeviceID: statuses[i].DeviceID.Bytes, TenantID: tenantID}
		if statuses[i].VehicleID.Valid {
			v := uuid.UUID(statuses[i].VehicleID.Bytes)
			rd.VehicleID = &v
		}
		// device_status_event has no device-event timestamp column; occurred_at is the
		// server received_at (the moment the health snapshot was observed).
		ob, err := buildOutboxParams(rd, "device_status_event", id, statuses[i].ReceivedAt.Time, statusOutboxBody(statuses[i]))
		if err != nil {
			return err
		}
		if err := qtx.InsertOutboxEvent(ctx, ob); err != nil {
			return err
		}
	}
	return nil
}

// PersistRaw writes ONLY the raw packet (no normalized event) in one tenant-scoped
// transaction and returns the generated raw_message id. It backs:
//   - the bad-checksum path (GW-04): a corrupt frame from a resolvable device is
//     recorded raw with a parse-error marker, no event derived, NOT ACKed;
//   - the handshake path (WR-01): register/auth/heartbeat raw frames recorded
//     before the ACK;
//   - the multi-packet path (WR-02): EVERY inbound fragment's own wire bytes are
//     persisted raw before it is buffered, so the raw anchor for a reassembled
//     message is complete (one raw row per fragment) rather than just the final
//     fragment. The returned id lets the completing fragment anchor the assembled
//     message's normalized events via PersistEvents.
func (r *Repository) PersistRaw(ctx context.Context, tenantID uuid.UUID, raw sqlc.InsertDeviceRawMessageParams) (int64, error) {
	raw.TenantID = toPgUUID(tenantID)
	var rawID int64
	err := sharedconfig.WithTenant(ctx, r.pool, tenantID, func(tx pgx.Tx) error {
		qtx := r.q.WithTx(tx)
		id, err := qtx.InsertDeviceRawMessage(ctx, raw)
		if err != nil {
			return err
		}
		rawID = id
		return nil
	})
	return rawID, err
}

// PersistRawWithCorrelation persists the raw frame AND runs the supplied correlation
// callback in ONE tenant-scoped transaction (CMD-03). It backs the inbound device
// 0x0001 general-response branch: the raw frame is recorded (database-first invariant)
// and the command response correlation (resolve ackSerial→correlation_id, insert the
// response row, flip the command to 'acknowledged') commits atomically with it. A
// callback error rolls back BOTH the raw row and the correlation, and the device is NOT
// ACKed (the 0x0001 branch returns the error). The callback receives the same
// tenant-scoped qtx as the raw insert.
func (r *Repository) PersistRawWithCorrelation(
	ctx context.Context,
	tenantID uuid.UUID,
	raw sqlc.InsertDeviceRawMessageParams,
	correlate func(ctx context.Context, qtx *sqlc.Queries) error,
) error {
	raw.TenantID = toPgUUID(tenantID)
	return sharedconfig.WithTenant(ctx, r.pool, tenantID, func(tx pgx.Tx) error {
		qtx := r.q.WithTx(tx)
		if _, err := qtx.InsertDeviceRawMessage(ctx, raw); err != nil {
			return err
		}
		return correlate(ctx, qtx)
	})
}

// PersistEvents writes the normalized event rows for an ALREADY-persisted raw
// message in one tenant-scoped transaction, linking every row to the supplied
// rawID. It backs the multi-packet completion path (WR-02): each fragment's raw
// bytes were persisted as they arrived (one raw row per fragment), and the
// completing fragment's raw row is the anchor the assembled message's events link
// back to — so no synthetic extra raw row is created and the events still reference
// a real raw packet. A rollback means the device is NOT ACKed.
func (r *Repository) PersistEvents(
	ctx context.Context,
	tenantID uuid.UUID,
	rawID int64,
	positions []sqlc.InsertDevicePositionEventParams,
	alarms []sqlc.InsertDeviceAlarmEventParams,
	statuses []sqlc.InsertDeviceStatusEventParams,
) error {
	return sharedconfig.WithTenant(ctx, r.pool, tenantID, func(tx pgx.Tx) error {
		qtx := r.q.WithTx(tx)
		return r.persistEventsTx(ctx, qtx, tenantID, &rawID, positions, alarms, statuses)
	})
}

// toPgUUID converts a google/uuid.UUID to a valid pgtype.UUID (copied from
// device/repository.go — needed for every uuid param crossing into sqlc).
func toPgUUID(id uuid.UUID) pgtype.UUID {
	return pgtype.UUID{Bytes: id, Valid: true}
}
