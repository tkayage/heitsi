package session

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
)

// Service is the thin conn-lifecycle orchestrator over Repository. It mints the
// session UUIDv7 (D-04) and stamps the gateway_instance_id (from config) onto
// every Open. Open and Touch are best-effort from the caller's perspective: the
// TCP/ingest layers log-and-continue on error and never drop the connection or
// suppress the device ACK (Pitfall 3) — the Service itself surfaces the error so
// callers can log it. There is intentionally NO in-memory online map here; the
// durable Postgres row is the source of truth for liveness (crit 1).
type Service struct {
	repo       *Repository
	instanceID string
}

// NewService builds a session Service holding the gateway_instance_id every Open
// stamps onto its session row.
func NewService(repo *Repository, instanceID string) *Service {
	return &Service{repo: repo, instanceID: instanceID}
}

// Open mints a new session id (UUIDv7), supersedes any prior open row for the
// device, and inserts the new open row stamped with this gateway's instance id
// and the connection's source IP. It returns the new session id so the caller
// (handleConn) can Close it on disconnect. last_seen_at is stamped to the
// connect time so the device is online from the moment it connects.
func (s *Service) Open(ctx context.Context, tenantID, deviceID uuid.UUID, sourceIP string) (uuid.UUID, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return uuid.Nil, err
	}
	now := pgtype.Timestamptz{Time: time.Now().UTC(), Valid: true}
	if err := s.repo.OpenSession(ctx, tenantID, deviceID, id, OpenParams{
		InstanceID: s.instanceID,
		SourceIP:   sourceIP,
		LastSeenAt: now,
	}); err != nil {
		return uuid.Nil, err
	}
	return id, nil
}

// Touch bumps the active session's last_seen_at and refreshes the device's
// online snapshot. Called on every inbound frame (incl. heartbeat); best-effort
// at the call site.
func (s *Service) Touch(ctx context.Context, tenantID, deviceID uuid.UUID, seenAt time.Time) error {
	return s.repo.Touch(ctx, tenantID, deviceID,
		pgtype.Timestamptz{Time: seenAt.UTC(), Valid: true})
}

// Close marks the session offline on a clean disconnect; best-effort.
func (s *Service) Close(ctx context.Context, tenantID, sessionID uuid.UUID) error {
	return s.repo.Close(ctx, tenantID, sessionID)
}
