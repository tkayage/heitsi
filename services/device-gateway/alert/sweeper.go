package alert

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	events "github.com/heitsi/heitsi/packages/shared-events"
	sharedconfig "github.com/heitsi/heitsi/packages/shared-config"
	"github.com/heitsi/heitsi/services/device-gateway/db/sqlc"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

// OfflineSweeper drives the absence-of-event alert detections on a fixed ticker
// (ALR-04 / ALR-05), cloning session.Sweeper EXACTLY: on each tick it computes a
// cutoff in Go (now()-offlineCutoff) and runs two tenant-UNSCOPED scans on the
// pooled connection — ScanOfflineDevices (last_seen_at past the cutoff, from the
// Phase-2 device_latest_state liveness substrate) and ScanGpsNetworkLost (the
// most-recent device_status_event per device reporting gps/network not-OK). For
// each scanned device it opens the matching alert under WithTenant(tenant_id) so
// the per-device WRITE is tenant-scoped (RLS-policed) even though the SCAN is not
// — the same sanctioned split SweepStale uses.
//
// Like session.Sweeper it does NOTHING at construction or boot (no startup scan,
// no device iteration): offline is produced ONLY by ticks, so a restart inside the
// window fires no false offline (LOCKED decision / threat T-04-14). Because the
// alert open is an idempotent open-or-keep keyed on the partial unique index
// (UpsertOpenAlert for these non-SOS types), every replica can run its own
// OfflineSweeper concurrently with NO leader election, advisory lock, or
// SKIP LOCKED — the runs simply converge on one open alert per device+type.
type OfflineSweeper struct {
	pool          *pgxpool.Pool
	q             *sqlc.Queries
	lc            *Lifecycle
	log           *slog.Logger
	interval      time.Duration // how often to sweep (SWEEP_INTERVAL)
	offlineCutoff time.Duration // last_seen_at age past which a device is offline (OFFLINE_CUTOFF)
}

// NewOfflineSweeper builds an OfflineSweeper over the effect pool. It performs no
// I/O and no boot-time work; the first scan happens no earlier than the first tick
// after Run is called. A nil logger falls back to slog.Default().
func NewOfflineSweeper(pool *pgxpool.Pool, log *slog.Logger, interval, offlineCutoff time.Duration) *OfflineSweeper {
	if log == nil {
		log = slog.Default()
	}
	return &OfflineSweeper{
		pool:          pool,
		q:             sqlc.New(pool),
		lc:            NewLifecycle(),
		log:           log,
		interval:      interval,
		offlineCutoff: offlineCutoff,
	}
}

// Run loops on a time.Ticker until ctx is cancelled, cloning session.Sweeper.Run:
// it computes the cutoff in Go (deterministic under a test clock), sweeps once per
// tick, logs a Warn and continues on error, and returns cleanly when ctx is done.
// No work is done before the first tick — there is no boot-time mass-offline.
func (s *OfflineSweeper) Run(ctx context.Context) {
	t := time.NewTicker(s.interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			cutoff := time.Now().UTC().Add(-s.offlineCutoff)
			if err := s.sweepOnce(ctx, cutoff); err != nil {
				s.log.Warn("alert offline sweep failed", "error", err)
				continue
			}
		}
	}
}

// sweepOnce runs one full sweep: the offline scan then the gps/net-lost scan, each
// opening the matching alert per scanned device under WithTenant. It is exported in
// effect via Run but kept separate so the test can drive a single deterministic tick
// with an explicit cutoff (clock determinism, like session.Repository.SweepStale).
func (s *OfflineSweeper) sweepOnce(ctx context.Context, cutoff time.Time) error {
	if err := s.sweepOffline(ctx, cutoff); err != nil {
		return err
	}
	return s.sweepGpsNetworkLost(ctx)
}

// sweepOffline scans (tenant-unscoped) every device stale past the cutoff and opens a
// device_offline alert per device under WithTenant(tenant_id). The open is idempotent
// (UpsertOpenAlert keyed on the partial unique index), so a device that stays offline
// across many ticks keeps exactly one open alert.
func (s *OfflineSweeper) sweepOffline(ctx context.Context, cutoff time.Time) error {
	rows, err := s.q.ScanOfflineDevices(ctx, pgtype.Timestamptz{Time: cutoff.UTC(), Valid: true})
	if err != nil {
		return err
	}
	for _, row := range rows {
		det := Detected{
			AlertSource: alertSourceTelemetry,
			AlertType:   AlertTypeDeviceOffline,
			Severity:    SeverityHigh,
			Detail:      offlineDetail(row.LastSeenAt.Time, cutoff),
		}
		if err := s.openAlert(ctx, row.TenantID, row.DeviceID, row.VehicleID, det); err != nil {
			// Warn-and-continue per device: one tenant's write error must not abort the
			// rest of the sweep (mirrors session.Sweeper's per-tick resilience).
			s.log.Warn("open device_offline alert failed",
				"error", err, "device_id", uuid.UUID(row.DeviceID.Bytes))
			continue
		}
	}
	return nil
}

// sweepGpsNetworkLost scans (tenant-unscoped) the latest status snapshot per device
// and opens a gps_lost and/or network_lost alert per device under WithTenant. A
// device with both lost gets both alerts (distinct alert_types, distinct open rows).
func (s *OfflineSweeper) sweepGpsNetworkLost(ctx context.Context) error {
	rows, err := s.q.ScanGpsNetworkLost(ctx)
	if err != nil {
		return err
	}
	for _, row := range rows {
		if gpsLost(row.GpsStatus) {
			det := Detected{
				AlertSource: alertSourceTelemetry,
				AlertType:   AlertTypeGPSLost,
				Severity:    SeverityWarning,
				Detail:      statusDetail("gps_status", row.GpsStatus),
			}
			if err := s.openAlert(ctx, row.TenantID, row.DeviceID, row.VehicleID, det); err != nil {
				s.log.Warn("open gps_lost alert failed",
					"error", err, "device_id", uuid.UUID(row.DeviceID.Bytes))
			}
		}
		if networkLost(row.NetworkStatus) {
			det := Detected{
				AlertSource: alertSourceTelemetry,
				AlertType:   AlertTypeNetworkLost,
				Severity:    SeverityWarning,
				Detail:      statusDetail("network_status", row.NetworkStatus),
			}
			if err := s.openAlert(ctx, row.TenantID, row.DeviceID, row.VehicleID, det); err != nil {
				s.log.Warn("open network_lost alert failed",
					"error", err, "device_id", uuid.UUID(row.DeviceID.Bytes))
			}
		}
	}
	return nil
}

// openAlert opens (or keeps) the alert for one scanned device under WithTenant — the
// per-device WRITE is tenant-scoped (RLS-policed) even though the scan was not. It
// builds a synthetic envelope carrying the device-resolved tenant/device/vehicle so
// the existing Lifecycle.OpenOrKeep + RequestNotifications run unchanged; opened_at is
// the sweep time. RequestNotifications fires only on a newly-created alert.
func (s *OfflineSweeper) openAlert(ctx context.Context, tenantID, deviceID, vehicleID pgtype.UUID, det Detected) error {
	tid := uuid.UUID(tenantID.Bytes)
	env := events.Envelope{
		TenantID:   tid,
		DeviceID:   uuid.UUID(deviceID.Bytes),
		OccurredAt: time.Now().UTC(),
	}
	if vehicleID.Valid {
		v := uuid.UUID(vehicleID.Bytes)
		env.VehicleID = &v
	}
	return sharedconfig.WithTenant(ctx, s.pool, tid, func(tx pgx.Tx) error {
		qtx := s.q.WithTx(tx)
		alertID, created, err := s.lc.OpenOrKeep(ctx, qtx, env, det)
		if err != nil {
			return err
		}
		if created {
			if _, err := s.lc.RequestNotifications(ctx, qtx, env, alertID, det.Severity); err != nil {
				return err
			}
		}
		return nil
	})
}

// gpsLost / networkLost mirror the SQL OK-vocabulary predicate so the Go side agrees
// with the scan: a present status not in the OK set is "lost"; NULL/empty is "no
// reading", not lost. (The scan already filters, but a device can match on one column
// and not the other, so we re-check per column to fire only the genuinely-lost alert.)
func gpsLost(status *string) bool {
	return statusNotOK(status, gpsOK)
}

func networkLost(status *string) bool {
	return statusNotOK(status, networkOK)
}

var (
	gpsOK     = map[string]struct{}{"ok": {}, "fixed": {}, "fix": {}, "valid": {}, "normal": {}, "good": {}}
	networkOK = map[string]struct{}{"ok": {}, "connected": {}, "online": {}, "normal": {}, "good": {}}
)

func statusNotOK(status *string, okSet map[string]struct{}) bool {
	if status == nil || *status == "" {
		return false
	}
	_, ok := okSet[lowerASCII(*status)]
	return !ok
}

// lowerASCII lowercases an ASCII status token without pulling in strings just for the
// status compare (the status vocabulary is ASCII).
func lowerASCII(s string) string {
	b := []byte(s)
	for i := range b {
		if b[i] >= 'A' && b[i] <= 'Z' {
			b[i] += 'a' - 'A'
		}
	}
	return string(b)
}

func offlineDetail(lastSeen, cutoff time.Time) json.RawMessage {
	m := map[string]any{"cutoff": cutoff.UTC().Format(time.RFC3339)}
	if !lastSeen.IsZero() {
		m["last_seen_at"] = lastSeen.UTC().Format(time.RFC3339)
	}
	return mustJSON(m)
}

func statusDetail(field string, status *string) json.RawMessage {
	m := map[string]any{}
	if status != nil {
		m[field] = *status
	}
	return mustJSON(m)
}
