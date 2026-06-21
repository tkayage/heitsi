// Package consumer is the shared idempotent-consumer spine every per-concern
// consumer (tracking, alert, device-health) is cloned from. It owns two pieces:
//
//   - Dedup: the CDC-05 transaction — insert a read_model.processed_event row and
//     run the effect in ONE WithTenant transaction, so a redelivered event_id
//     (JetStream is at-least-once) produces exactly one effect. The caller acks
//     the JetStream message ONLY after this returns nil (never before commit —
//     RESEARCH Pitfall 1).
//   - Consumer: the durable pull-consumer bootstrap + cons.Consume run loop that
//     drains one (or more) subject from HEITSI_EVENTS and drives Dedup per message.
//
// All read-model writes cross the FORCE-RLS tenant boundary via
// WithTenant(env.TenantID); the consumer connects as the non-owner heitsi_app role
// so RLS is genuinely policed (RESEARCH Pitfall 4 / threat T-04-01).
package consumer

import (
	"context"

	events "github.com/heitsi/heitsi/packages/shared-events"
	sharedconfig "github.com/heitsi/heitsi/packages/shared-config"
	"github.com/heitsi/heitsi/services/device-gateway/db/sqlc"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ApplyFunc is the per-consumer effect: it runs on the tenant-scoped qtx Dedup
// opened (NOT a fresh tx — the effect must commit atomically with the
// processed_event row), with the decoded envelope. tracking.Handler.Apply,
// alert/device-health handlers all implement this signature.
type ApplyFunc func(ctx context.Context, qtx *sqlc.Queries, env events.Envelope) error

// Dedup runs InsertProcessedEvent + the effect in ONE WithTenant(env.TenantID)
// transaction (the CDC-05 spine, cloning ingest/repository.go's PersistMessage
// shape). InsertProcessedEvent is ON CONFLICT DO NOTHING / :execrows:
//
//   - n == 1: first delivery of this (tenant_id, consumer, event_id) → run apply
//     in the same tx; commit applies both the ledger row and the effect atomically.
//   - n == 0: a duplicate (already processed) → SKIP apply and return nil so the
//     tx commits a no-op; the caller still acks (the effect already happened on the
//     first delivery, so acking is correct — RESEARCH Pitfall 2).
//
// On any error the WithTenant tx rolls back (both the ledger row and the effect
// are undone) and the error propagates so the caller Naks for redelivery — the
// ack-before-commit bug is structurally impossible because the caller only acks
// when this returns nil (RESEARCH Pitfall 1).
func Dedup(
	ctx context.Context,
	pool *pgxpool.Pool,
	q *sqlc.Queries,
	env events.Envelope,
	consumerName string,
	apply ApplyFunc,
) error {
	return sharedconfig.WithTenant(ctx, pool, env.TenantID, func(tx pgx.Tx) error {
		qtx := q.WithTx(tx)
		n, err := qtx.InsertProcessedEvent(ctx, sqlc.InsertProcessedEventParams{
			TenantID: pgtype.UUID{Bytes: env.TenantID, Valid: true},
			EventID:  pgtype.UUID{Bytes: env.EventID, Valid: true},
			Consumer: consumerName,
		})
		if err != nil {
			return err
		}
		return applyOnFirstDelivery(ctx, qtx, env, n, apply)
	})
}

// applyOnFirstDelivery is the pure dedup-decision seam (unit-testable without a
// database, RESEARCH Pitfall 2): it runs apply ONLY when InsertProcessedEvent
// reported a first delivery (n == 1). For a duplicate (n == 0) it returns nil so
// the surrounding tx commits a no-op and the caller acks — the effect already
// committed on the first delivery, so re-running it would double-apply.
func applyOnFirstDelivery(ctx context.Context, qtx *sqlc.Queries, env events.Envelope, n int64, apply ApplyFunc) error {
	if n == 0 {
		return nil
	}
	return apply(ctx, qtx, env)
}
