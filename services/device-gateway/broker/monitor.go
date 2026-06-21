package broker

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/heitsi/heitsi/services/device-gateway/db/sqlc"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Severity classifies a slot-health alert. SeverityNone means "no alert".
type Severity string

const (
	// SeverityNone — the slot is healthy (active + reserved). No alert is logged.
	SeverityNone Severity = ""
	// SeverityWarn — recoverable: the connector is down (active=false) or the WAL
	// has gone unreserved (approaching the max_slot_wal_keep_size cap). Logged at
	// Warn; the operator should restart the connector / check downtime budget.
	SeverityWarn Severity = "warn"
	// SeverityHigh — the slot is LOST (invalidated): the cap was breached and WAL
	// was reclaimed, so events between restart_lsn and now are gone. This is the
	// data-loss boundary (CDC-04); logged at Error and requires slot recreation
	// (see the dropped-slot recovery in the service README).
	SeverityHigh Severity = "high"
)

// Alert is the verdict alertFor produces from a probe result. Alert is false only
// when the slot is healthy; otherwise Severity carries how bad it is and
// SlotInvalidated flags the wal_status=lost data-loss boundary.
type Alert struct {
	Alert           bool
	Severity        Severity
	SlotInvalidated bool
	Reason          string
}

// alertFor is the pure alert-classification decision for the slot monitor: it maps
// a probe result (active + wal_status) to an Alert with NO I/O, so the four CDC-04
// boundaries are unit-testable without a live Postgres (monitor_test.go). The
// ticker (Monitor.Run) calls it with the row from GetReplicationSlotStatus.
//
// wal_status semantics (Postgres pg_replication_slots, RESEARCH Pitfall 3):
//   - reserved   — WAL within max_wal_size, healthy.
//   - extended   — beyond max_wal_size but under max_slot_wal_keep_size (still safe).
//   - unreserved  — past max_slot_wal_keep_size; WAL may be removed soon (approaching
//     the cap) — warn.
//   - lost        — required WAL has been removed; the slot is INVALIDATED — high.
//
// "lost" outranks everything (data already lost); an inactive slot is a warn
// (connector down, slot not advancing) unless it is also lost.
func alertFor(active bool, walStatus string) Alert {
	switch walStatus {
	case "lost":
		return Alert{Alert: true, Severity: SeverityHigh, SlotInvalidated: true,
			Reason: "slot invalidated (wal_status=lost): required WAL reclaimed at the cap; events lost"}
	case "unreserved":
		return Alert{Alert: true, Severity: SeverityWarn,
			Reason: "slot WAL unreserved: approaching max_slot_wal_keep_size; restart the connector"}
	}
	if !active {
		return Alert{Alert: true, Severity: SeverityWarn,
			Reason: "slot inactive: no consumer attached (connector down); WAL will accumulate"}
	}
	return Alert{Severity: SeverityNone}
}

// querier is the subset of the sqlc API the monitor needs — only the read-only,
// tenant-UNSCOPED slot probe. pg_replication_slots is cluster-global, so the
// monitor runs directly on the pool with NO tenant-context transaction and no
// SET LOCAL app.tenant_id, mirroring the unscoped session.SweepStale maintenance
// path.
type querier interface {
	GetReplicationSlotStatus(ctx context.Context, slotName *string) (sqlc.GetReplicationSlotStatusRow, error)
}

// Default slot monitor settings. The slot name mirrors the Debezium
// debezium.source.slot.name in infrastructure/docker/debezium/application.properties.
const (
	// DefaultSlotName is the heitsi outbox replication slot Debezium owns.
	DefaultSlotName = "heitsi_outbox_slot"
	// DefaultMonitorInterval is how often the slot is probed (CONTEXT: lag is a
	// first-class log alert; full Prometheus deferred). 30s mirrors the sweeper.
	DefaultMonitorInterval = 30 * time.Second
)

// Monitor is the CDC-04 WAL-safety probe: a fixed-interval ticker that reads the
// replication slot's health from pg_replication_slots and emits a first-class
// structured-log alert when the slot is inactive or its WAL is unreserved/lost. It
// is a system-internal maintenance probe (like session.Sweeper) — it runs directly
// on the pool, does NO tenant-context wrapping, and does no work before the first
// tick. It holds no socket and mutates nothing; the probe query is a read-only,
// parameterized SELECT.
type Monitor struct {
	q        querier
	log      *slog.Logger
	slotName string
	interval time.Duration
}

// NewMonitor builds a slot Monitor over a pgxpool. An empty slotName defaults to
// DefaultSlotName and a non-positive interval defaults to DefaultMonitorInterval,
// so the composition root can pass cfg fields through verbatim. It performs no I/O;
// the first probe happens no earlier than the first tick after Run is called.
func NewMonitor(pool *pgxpool.Pool, log *slog.Logger, slotName string, interval time.Duration) *Monitor {
	if slotName == "" {
		slotName = DefaultSlotName
	}
	if interval <= 0 {
		interval = DefaultMonitorInterval
	}
	// probe() unconditionally logs on every tick; a nil logger would panic on the hot
	// maintenance path (WR-01). Default it like the sibling Provisioner does so a
	// caller (or a test mirroring the provisioner's New(js, nil)) can pass nil safely.
	if log == nil {
		log = slog.Default()
	}
	return &Monitor{q: sqlc.New(pool), log: log, slotName: slotName, interval: interval}
}

// Run loops on a time.Ticker until ctx is cancelled, probing the slot on each tick.
// It returns when ctx is done, so it stops cleanly under the shared shutdown
// context (mirrors session.Sweeper.Run). No probe happens before the first tick.
func (m *Monitor) Run(ctx context.Context) {
	t := time.NewTicker(m.interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			m.probe(ctx)
		}
	}
}

// probe runs the slot status query once and emits a structured-log alert when
// alertFor says so. A missing slot (ErrNoRows) on a CDC-disabled local run is NOT
// an error — it is logged at Debug ("slot not present yet") and the ticker
// continues; the gateway's write-path does not depend on the slot existing. Every
// alert carries a fresh correlation id (OBS-02) plus slot metadata only — never DB
// creds or tenant payload (threat T-03-LOG).
func (m *Monitor) probe(ctx context.Context) {
	slot := m.slotName
	row, err := m.q.GetReplicationSlotStatus(ctx, &slot)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			m.log.Debug("replication slot not present yet (CDC disabled or not provisioned)",
				"slot_name", m.slotName)
			return
		}
		m.log.Warn("replication slot probe failed", "slot_name", m.slotName, "error", err)
		return
	}

	active := row.Active != nil && *row.Active
	walStatus := ""
	if row.WalStatus != nil {
		walStatus = *row.WalStatus
	}

	verdict := alertFor(active, walStatus)
	if !verdict.Alert {
		return
	}

	correlationID := uuid.NewString()
	attrs := []any{
		"correlation_id", correlationID,
		"slot_name", m.slotName,
		"active", active,
		"wal_status", walStatus,
		"retained_wal", row.RetainedWal,
		"reason", verdict.Reason,
	}
	switch verdict.Severity {
	case SeverityHigh:
		m.log.Error("replication slot alert: slot invalidated (CDC-04 data-loss boundary)", attrs...)
	default:
		m.log.Warn("replication slot alert", attrs...)
	}
}
