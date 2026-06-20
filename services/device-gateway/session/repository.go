// Package session holds the gateway's durable, tenant-scoped connection-session
// and device-online-state write-path (GW-07). A connected device produces one
// open gateway.device_connection_session row and a fresh device_latest_state
// snapshot whose online_status is DERIVED from last_seen_at and stored in
// Postgres — the database row, never an in-memory map, is the source of truth
// for who is online (crit 1). Every per-device write runs under WithTenant with
// the device-resolved tenant_id, so no session/state read or write crosses a
// tenant boundary. Open/Touch are best-effort at the call site: a write error is
// logged-and-continued by callers and never drops the connection or suppresses
// the device ACK (Pitfall 3).
package session

import (
	"context"
	"errors"
	"net/netip"
	"time"

	"github.com/google/uuid"
	sharedconfig "github.com/heitsi/heitsi/packages/shared-config"
	"github.com/heitsi/heitsi/services/device-gateway/db/sqlc"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Repository is the session persistence boundary. It holds the pool (needed by
// WithTenant to open the tenant-scoped transaction) and the sqlc querier; the
// querier is rebound onto the transaction via q.WithTx(tx) inside WithTenant so
// every write runs under the transaction-local app.tenant_id (mirrors
// ingest/repository.go).
type Repository struct {
	pool *pgxpool.Pool
	q    *sqlc.Queries
}

// NewRepository builds a Repository over a pgxpool.
func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool, q: sqlc.New(pool)}
}

// OpenParams carries the gateway-controlled attributes stamped onto a new
// session row. None of these are device-supplied: instanceID comes from config
// (GATEWAY_INSTANCE_ID / os.Hostname()), sourceIP from the connection's remote
// address, lastSeenAt from the server clock.
type OpenParams struct {
	InstanceID string
	SourceIP   string // remote host (no port); empty leaves source_ip NULL
	LastSeenAt pgtype.Timestamptz
}

// OpenSession supersedes any still-open session for the device, then inserts a
// new open row, all in ONE tenant-scoped transaction so at most one row per
// device has disconnected_at IS NULL. The supplied id is the UUIDv7 minted by
// the service layer (D-04). gateway_instance_id is stamped from params.
func (r *Repository) OpenSession(ctx context.Context, tenantID, deviceID, id uuid.UUID, params OpenParams) error {
	return sharedconfig.WithTenant(ctx, r.pool, tenantID, func(tx pgx.Tx) error {
		qtx := r.q.WithTx(tx)
		if err := qtx.SupersedeOpenSessions(ctx, sqlc.SupersedeOpenSessionsParams{
			TenantID: toPgUUID(tenantID),
			DeviceID: toPgUUID(deviceID),
		}); err != nil {
			return err
		}
		return qtx.OpenSession(ctx, sqlc.OpenSessionParams{
			ID:                toPgUUID(id),
			TenantID:          toPgUUID(tenantID),
			DeviceID:          toPgUUID(deviceID),
			SourceIp:          toPgInet(params.SourceIP),
			GatewayInstanceID: toPgText(params.InstanceID),
			LastSeenAt:        params.LastSeenAt,
		})
	})
}

// Touch bumps the active session's last_seen_at and upserts the device's
// latest-state snapshot to online — both in ONE tenant-scoped transaction so a
// frame can never leave the session and the snapshot disagreeing. online_status
// is derived ('online') and persisted here; the plan-02 sweep flips stale rows
// offline.
func (r *Repository) Touch(ctx context.Context, tenantID, deviceID uuid.UUID, seenAt pgtype.Timestamptz) error {
	return sharedconfig.WithTenant(ctx, r.pool, tenantID, func(tx pgx.Tx) error {
		qtx := r.q.WithTx(tx)
		if err := qtx.TouchLastSeen(ctx, sqlc.TouchLastSeenParams{
			TenantID:   toPgUUID(tenantID),
			DeviceID:   toPgUUID(deviceID),
			LastSeenAt: seenAt,
		}); err != nil {
			return err
		}
		return qtx.UpsertLatestStateSeen(ctx, sqlc.UpsertLatestStateSeenParams{
			TenantID:   toPgUUID(tenantID),
			DeviceID:   toPgUUID(deviceID),
			LastSeenAt: seenAt,
		})
	})
}

// Close marks a session offline on a clean disconnect (one tenant-scoped tx).
func (r *Repository) Close(ctx context.Context, tenantID, sessionID uuid.UUID) error {
	return sharedconfig.WithTenant(ctx, r.pool, tenantID, func(tx pgx.Tx) error {
		qtx := r.q.WithTx(tx)
		return qtx.CloseSession(ctx, sqlc.CloseSessionParams{
			ID:       toPgUUID(sessionID),
			TenantID: toPgUUID(tenantID),
		})
	})
}

// ActiveSession is the durable, rediscoverable view of a device's open session
// (GW-07 crit 3): which replica owns the live socket (GatewayInstanceID), the
// session id, and its liveness columns. The live net.Conn is NEVER part of this
// view — it is process-local (the per-pod Registry) and unserializable; only the
// gateway_instance_id indirection crosses pods. GatewayInstanceID is "" when the
// owning replica was not recorded (the column is nullable).
type ActiveSession struct {
	ID                uuid.UUID
	GatewayInstanceID string
	LastSeenAt        time.Time
	Status            string
}

// GetActiveSession reads a device's active (disconnected_at IS NULL) session
// TENANT-SCOPED via WithTenant — it returns a device's private session row, so it
// is composed inside the tenant transaction exactly like every other tenant-scoped
// read (NOT the unscoped sweep path). It returns (session, found, err): found is
// false (no error) when the device has no open session. The owning
// gateway_instance_id makes the socket-holding replica rediscoverable from
// Postgres alone (crit 3) without ever persisting the live conn.
func (r *Repository) GetActiveSession(ctx context.Context, tenantID, deviceID uuid.UUID) (ActiveSession, bool, error) {
	var (
		out   ActiveSession
		found bool
	)
	err := sharedconfig.WithTenant(ctx, r.pool, tenantID, func(tx pgx.Tx) error {
		row, qerr := r.q.WithTx(tx).GetActiveSession(ctx, sqlc.GetActiveSessionParams{
			TenantID: toPgUUID(tenantID),
			DeviceID: toPgUUID(deviceID),
		})
		if qerr != nil {
			if errors.Is(qerr, pgx.ErrNoRows) {
				return nil // not found is not an error
			}
			return qerr
		}
		found = true
		out = ActiveSession{
			ID:         uuid.UUID(row.ID.Bytes),
			LastSeenAt: row.LastSeenAt.Time,
			Status:     row.Status,
		}
		if row.GatewayInstanceID != nil {
			out.GatewayInstanceID = *row.GatewayInstanceID
		}
		return nil
	})
	if err != nil {
		return ActiveSession{}, false, err
	}
	return out, found, nil
}

// SweepStale flips every still-open session and every still-online latest-state
// snapshot whose last_seen_at predates the cutoff to 'offline'. It is the ONE
// sanctioned tenant-UNSCOPED maintenance write in this package: exactly like
// ingest.ResolveTenant is the one tenant-unscoped read, SweepStale calls the sqlc
// querier DIRECTLY on the pooled connection (r.q.*), NOT wrapped in WithTenant,
// because the heartbeat-timeout sweep deliberately spans all tenants. This is
// safe because the gateway schema is tenant_id-scoping only (no RLS) and the
// sweep reads/writes no tenant-private payload — only liveness columns.
//
// The cutoff is computed by the caller in Go (now()-timeout) and passed as a
// bound parameter so the same SQL is deterministic under the test clock
// (Pitfall 5). The two UPDATEs are idempotent set-updates safe to run
// concurrently from every replica with NO leader election, advisory lock, or
// SKIP LOCKED. The returned count is the total rows affected across both tables
// (used only for the swept log line; the first sweep returns >= 1, a re-run 0).
func (r *Repository) SweepStale(ctx context.Context, cutoff time.Time) (int64, error) {
	at := pgtype.Timestamptz{Time: cutoff.UTC(), Valid: true}
	sessions, err := r.q.SweepStaleSessions(ctx, at)
	if err != nil {
		return 0, err
	}
	states, err := r.q.SweepStaleLatestState(ctx, at)
	if err != nil {
		return sessions, err
	}
	return sessions + states, nil
}

// toPgUUID converts a google/uuid.UUID to a valid pgtype.UUID (copied from
// ingest/repository.go — needed for every uuid param crossing into sqlc).
func toPgUUID(id uuid.UUID) pgtype.UUID {
	return pgtype.UUID{Bytes: id, Valid: true}
}

// toPgText returns a pointer to s for a nullable text column, or nil for the
// empty string so the column is left NULL (sqlc emits *string for nullable text
// under emit_pointers_for_null_types).
func toPgText(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// toPgInet parses a bare host into a netip.Addr for the nullable source_ip inet
// column, mirroring ingest's source_ip handling. An empty or unparseable host
// yields nil so the column is left NULL rather than erroring.
func toPgInet(host string) *netip.Addr {
	if host == "" {
		return nil
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return nil
	}
	return &addr
}
