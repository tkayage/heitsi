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

// PersistMessage writes the raw packet and its normalized position row in a single
// tenant-scoped transaction (GW-02/GW-03/GW-08). It runs InsertDeviceRawMessage
// first, RETURNING the generated bigint id, threads that id into the position
// row's raw_message_id, then runs InsertDevicePositionEvent — both inside one
// WithTenant transaction, so they commit atomically or roll back together. A
// rollback means the device is NOT ACKed (the caller ACKs only when this returns
// nil). All writes are scoped to tenantID via SET LOCAL app.tenant_id; no
// session-level GUC is ever used.
func (r *Repository) PersistMessage(ctx context.Context, tenantID uuid.UUID, raw sqlc.InsertDeviceRawMessageParams, pos sqlc.InsertDevicePositionEventParams) error {
	raw.TenantID = toPgUUID(tenantID)
	pos.TenantID = toPgUUID(tenantID)
	return sharedconfig.WithTenant(ctx, r.pool, tenantID, func(tx pgx.Tx) error {
		qtx := r.q.WithTx(tx)
		rawID, err := qtx.InsertDeviceRawMessage(ctx, raw)
		if err != nil {
			return err
		}
		pos.RawMessageID = &rawID
		if _, err := qtx.InsertDevicePositionEvent(ctx, pos); err != nil {
			return err // rollback: the raw insert is undone too; device is NOT ACKed
		}
		return nil
	})
}

// toPgUUID converts a google/uuid.UUID to a valid pgtype.UUID (copied from
// device/repository.go — needed for every uuid param crossing into sqlc).
func toPgUUID(id uuid.UUID) pgtype.UUID {
	return pgtype.UUID{Bytes: id, Valid: true}
}
