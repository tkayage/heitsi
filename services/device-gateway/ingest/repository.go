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

	sharedconfig "github.com/heitsi/heitsi/packages/shared-config"
	"github.com/heitsi/heitsi/services/device-gateway/db/sqlc"
	"github.com/google/uuid"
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
// GetDeviceBySerialAny. The global UNIQUE(serial) constraint guarantees at most
// one row, so a found row resolves unambiguously to one (device, tenant). Zero
// rows maps to ErrUnregisteredDevice — the caller logs + drops the frame and does
// NOT persist it (device_raw_message.tenant_id is NOT NULL).
func (r *Repository) ResolveTenant(ctx context.Context, serial string) (ResolvedDevice, error) {
	row, err := r.q.GetDeviceBySerialAny(ctx, serial)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ResolvedDevice{}, ErrUnregisteredDevice
		}
		return ResolvedDevice{}, err
	}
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
		for i := range positions {
			positions[i].TenantID = toPgUUID(tenantID)
			positions[i].RawMessageID = &rawID
			if _, err := qtx.InsertDevicePositionEvent(ctx, positions[i]); err != nil {
				return err // rollback: the raw insert is undone too; device NOT ACKed
			}
		}
		for i := range alarms {
			alarms[i].TenantID = toPgUUID(tenantID)
			alarms[i].RawMessageID = &rawID
			if _, err := qtx.InsertDeviceAlarmEvent(ctx, alarms[i]); err != nil {
				return err
			}
		}
		for i := range statuses {
			statuses[i].TenantID = toPgUUID(tenantID)
			if _, err := qtx.InsertDeviceStatusEvent(ctx, statuses[i]); err != nil {
				return err
			}
		}
		return nil
	})
}

// PersistRaw writes ONLY the raw packet (no normalized event) in one tenant-scoped
// transaction. It backs the bad-checksum path (GW-04): a corrupt frame from a
// resolvable device is recorded raw with a parse-error marker, but no event is
// derived and the device is NOT ACKed.
func (r *Repository) PersistRaw(ctx context.Context, tenantID uuid.UUID, raw sqlc.InsertDeviceRawMessageParams) error {
	raw.TenantID = toPgUUID(tenantID)
	return sharedconfig.WithTenant(ctx, r.pool, tenantID, func(tx pgx.Tx) error {
		qtx := r.q.WithTx(tx)
		_, err := qtx.InsertDeviceRawMessage(ctx, raw)
		return err
	})
}

// toPgUUID converts a google/uuid.UUID to a valid pgtype.UUID (copied from
// device/repository.go — needed for every uuid param crossing into sqlc).
func toPgUUID(id uuid.UUID) pgtype.UUID {
	return pgtype.UUID{Bytes: id, Valid: true}
}
