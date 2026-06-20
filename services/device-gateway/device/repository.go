package device

import (
	"context"

	"github.com/heitsi/heitsi/services/device-gateway/db/sqlc"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Repository is the device persistence boundary. It wraps the sqlc-generated
// querier (RESEARCH Pattern 3 translation): every method takes a tenantID and
// threads it to a tenant-parameterized sqlc query, so a query that omits the
// tenant context cannot compile (TEN-01). The gateway schema has no RLS (D-09),
// so this mandatory tenant parameter is the sole tenant-isolation mechanism on
// this hot path.
type Repository struct {
	q *sqlc.Queries
}

// NewRepository builds a Repository over a pgxpool.
func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{q: sqlc.New(pool)}
}

// GetBySerial returns the device with the given serial that belongs to tenantID.
// The tenant_id is the first query parameter, so cross-tenant rows are never
// returned (and the signature makes the tenant argument mandatory).
func (r *Repository) GetBySerial(ctx context.Context, tenantID uuid.UUID, serial string) (Device, error) {
	row, err := r.q.GetDeviceBySerial(ctx, sqlc.GetDeviceBySerialParams{
		TenantID: toPgUUID(tenantID),
		Serial:   serial,
	})
	if err != nil {
		return Device{}, err
	}
	return toDomain(row), nil
}

// GetByID returns the device with the given id scoped to tenantID. Querying
// another tenant's device id returns pgx.ErrNoRows.
func (r *Repository) GetByID(ctx context.Context, tenantID, id uuid.UUID) (Device, error) {
	row, err := r.q.GetDeviceByID(ctx, sqlc.GetDeviceByIDParams{
		TenantID: toPgUUID(tenantID),
		ID:       toPgUUID(id),
	})
	if err != nil {
		return Device{}, err
	}
	return toDomain(row), nil
}

// Create inserts a device for tenantID with the given id and serial.
func (r *Repository) Create(ctx context.Context, tenantID, id uuid.UUID, serial string) (Device, error) {
	row, err := r.q.CreateDevice(ctx, sqlc.CreateDeviceParams{
		ID:       toPgUUID(id),
		TenantID: toPgUUID(tenantID),
		Serial:   serial,
		// VehicleID left zero (NULL): devices are registered unassigned.
	})
	if err != nil {
		return Device{}, err
	}
	return toDomain(row), nil
}

// toDomain maps a sqlc row to the domain Device.
func toDomain(row sqlc.GatewayDevice) Device {
	d := Device{
		ID:        row.ID.Bytes,
		TenantID:  row.TenantID.Bytes,
		Serial:    row.Serial,
		CreatedAt: row.CreatedAt.Time,
	}
	if row.VehicleID.Valid {
		v := uuid.UUID(row.VehicleID.Bytes)
		d.VehicleID = &v
	}
	return d
}

// toPgUUID converts a google/uuid.UUID to a valid pgtype.UUID.
func toPgUUID(id uuid.UUID) pgtype.UUID {
	return pgtype.UUID{Bytes: id, Valid: true}
}
