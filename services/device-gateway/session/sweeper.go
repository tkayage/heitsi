package session

import (
	"context"
	"log/slog"
	"time"
)

// Sweeper drives the heartbeat-timeout offline sweep on a fixed ticker. On each
// tick it computes a cutoff in Go (now()-timeout) and calls the tenant-UNSCOPED
// repo.SweepStale, flipping every session/latest-state row stale beyond the
// window to offline. The sweep is the ONLY thing that produces offline by
// timeout: the Sweeper does NOTHING at construction or on boot (no startup
// UPDATE, no device iteration), so a gateway restart inside the window produces
// zero state change and zero false offline (crit 2 / Pitfall 1). Because
// SweepStale is an idempotent set-update with no per-row side effect, every
// replica can run its own Sweeper concurrently with no leader election, advisory
// lock, or SKIP LOCKED — the runs simply converge.
type Sweeper struct {
	repo     *Repository
	log      *slog.Logger
	interval time.Duration // how often to sweep (cfg.SweepInterval, ~30s)
	timeout  time.Duration // last_seen_at age past which a session is stale (cfg.HeartbeatTimeout)
}

// NewSweeper builds a Sweeper. It performs no I/O and no boot-time offline action;
// the first sweep happens no earlier than the first tick after Run is called.
func NewSweeper(repo *Repository, log *slog.Logger, interval, timeout time.Duration) *Sweeper {
	return &Sweeper{repo: repo, log: log, interval: interval, timeout: timeout}
}

// Run loops on a time.Ticker until ctx is cancelled. On each tick it computes the
// cutoff in Go (so the sweep is deterministic under a test clock, Pitfall 5),
// calls repo.SweepStale, logs the swept count when > 0, and on error logs a Warn
// and continues to the next tick. It returns when ctx is done, so it stops
// cleanly under the shared shutdown context. No work is done before the first
// tick — there is no boot-time mass-offline.
func (s *Sweeper) Run(ctx context.Context) {
	t := time.NewTicker(s.interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			cutoff := time.Now().UTC().Add(-s.timeout)
			n, err := s.repo.SweepStale(ctx, cutoff)
			if err != nil {
				s.log.Warn("sweep failed", "error", err)
				continue
			}
			if n > 0 {
				s.log.Info("swept stale sessions offline", "count", n)
			}
		}
	}
}
