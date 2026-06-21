// Command device-gateway is the heitsi vehicle-telemetry gateway service and the
// canonical service template every later service is cloned from. This file is the
// composition root (D-11/D-12): it wires config → logger → pgxpool → HandlerConfig
// → HTTP server explicitly, top-to-bottom, with no DI framework and no global
// config side-effects. Phase 0 stands up only the observable service shell
// (health/ready, correlation-ID logging, role gating); the JT808 ingest path,
// NATS publishing, and domain routes are added by later phases at the seams left
// here.
package main

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	sharedlogger "github.com/heitsi/heitsi/packages/shared-logger"
	"github.com/heitsi/heitsi/services/device-gateway/api"
	"github.com/heitsi/heitsi/services/device-gateway/broker"
	"github.com/heitsi/heitsi/services/device-gateway/command"
	"github.com/heitsi/heitsi/services/device-gateway/consumer"
	"github.com/heitsi/heitsi/services/device-gateway/db"
	"github.com/heitsi/heitsi/services/device-gateway/ingest"
	"github.com/heitsi/heitsi/services/device-gateway/internal/jt808"
	"github.com/heitsi/heitsi/services/device-gateway/session"
	"github.com/heitsi/heitsi/services/device-gateway/tcp"
	_ "github.com/jackc/pgx/v5/stdlib" // registers the "pgx" database/sql driver
)

// subjectCommandCreated is the locked outbox subject the in-gateway command dispatcher
// consumes (the server-side allow-list value; matches command.subjectCommandCreated and
// ingest's subjectCommand). Declared here so the composition root binds the same value.
const subjectCommandCreated = "device.command.created"

func main() {
	// -migrate runs the embedded goose up-migrations and exits. Migrations are
	// applied explicitly via this flag (a deploy/CLI step), never silently at
	// boot in a multi-instance deploy (RESEARCH anti-pattern).
	migrate := flag.Bool("migrate", false, "apply embedded goose migrations then exit")
	flag.Parse()

	ctx := context.Background()

	// 1. Config — typed, env-sourced, panics on a missing DATABASE_URL.
	cfg := MustLoadConfig()

	// 2. Logger — slog JSON handler; the base logger the correlation-ID
	//    middleware derives request-scoped children from. The DSN is never logged
	//    (threat T-00-10).
	logger := sharedlogger.New(cfg.LogLevel)
	// Make the base logger the slog default so LoggerFromContext falls back to it
	// (and any stray slog.Info call is structured JSON at the configured level).
	slog.SetDefault(logger)

	// 3. pgxpool — single DATABASE_URL DSN, Ping-verified; the /ready probe and
	//    domain repositories share it.
	pool := db.MustPool(ctx, cfg.DatabaseURL)
	defer pool.Close()

	// Optional explicit migration step (behind -migrate; acceptable for a
	// single-instance dev/deploy run). Uses a stdlib *sql.DB derived from the
	// pool's config so goose can drive it.
	if *migrate {
		if err := runMigrations(ctx, logger, cfg.DatabaseURL); err != nil {
			logger.Error("migrations failed", "error", err)
			os.Exit(1)
		}
		logger.Info("migrations applied")
		return
	}

	// 3b. NATS JetStream stream provisioning (Phase 3 CDC infra). The HEITSI_EVENTS
	//     stream MUST exist before Debezium publishes, else JetStream drops messages
	//     for subjects bound to no stream (RESEARCH Open Q#3). CreateOrUpdateStream is
	//     idempotent, so running it at every startup converges the topology. When
	//     NATS_URL is empty (local non-CDC runs) we log and skip rather than fail —
	//     the gateway's ingest write-path does not depend on NATS being up.
	if cfg.NATSURL == "" {
		logger.Info("NATS_URL unset; skipping JetStream stream provisioning (non-CDC run)")
	} else if err := broker.Provision(ctx, cfg.NATSURL, logger); err != nil {
		logger.Error("jetstream stream provisioning failed", "error", err)
		os.Exit(1)
	}

	// 4. HandlerConfig — the single wiring seam (D-12) carrying the base logger
	//    and the pool. Later phases extend it with domain services.
	router := api.Handler(&api.HandlerConfig{
		Logger: logger,
		Pool:   pool,
	})

	// 4b. JT/T 808 ingest write-path + TCP listener (the seam this file documents
	//     at the top). Construct ingest.Repository → ingest.Service → tcp.Server.
	//     The codec loads Asia/Shanghai once (GW-10); a missing tzdata is fatal.
	codec, err := jt808.NewCodec()
	if err != nil {
		logger.Error("codec init failed (Asia/Shanghai tzdata unavailable)", "error", err)
		os.Exit(1)
	}
	// Durable session/state substrate (GW-07): the session service mints UUIDv7
	// session ids and stamps this gateway's instance id; it is wired into both the
	// ingest path (per-frame Touch) and the TCP lifecycle (Open on first resolvable
	// frame, Close on disconnect). The plan-02 sweeper and plan-03 registry attach
	// at the seams left here.
	sessionRepo := session.NewRepository(pool)
	sessionSvc := session.NewService(sessionRepo, cfg.GatewayInstanceID)
	// Heartbeat-timeout sweeper (GW-07 crit 2): an idempotent, tenant-unscoped
	// ticker that flips sessions stale past HeartbeatTimeout to offline. It does
	// nothing at construction/boot — offline is produced only by ticks — so a fast
	// restart inside the window fires no false offline. Started below under the
	// shared shutdownCtx.
	sweeper := session.NewSweeper(sessionRepo, logger, cfg.SweepInterval, cfg.HeartbeatTimeout)
	// CDC-04 WAL-safety slot monitor (plan 03-02): a tenant-UNSCOPED ticker that
	// probes pg_replication_slots for the Debezium outbox slot and emits a
	// first-class structured-log alert when the slot is inactive (connector down)
	// or its WAL goes unreserved/lost (approaching/over max_slot_wal_keep_size — the
	// slot drops rather than filling the disk). Like the sweeper it does nothing at
	// construction/boot and runs directly on the pool (the slot is cluster-global,
	// not tenant data). A CDC-disabled local run with no slot logs at debug and
	// continues — it never crashes. Started below under the shared shutdownCtx.
	slotMonitor := broker.NewMonitor(pool, logger, cfg.SlotName, cfg.MonitorInterval)
	ingestSvc := ingest.NewService(ingest.NewRepository(pool), codec).
		WithSession(sessionSvc).
		WithCommandCorrelator(command.CorrelateResponse)
	// Per-pod ephemeral routing cache (GW-07 crit 3): device_id → live net.Conn,
	// bound on the first resolvable frame and unbound on disconnect. It holds the
	// unserializable, process-local socket only; the durable cross-pod indirection
	// is gateway_instance_id on the session row (rediscoverable via
	// GetActiveSession). It starts empty after a restart and refills on reconnect —
	// it is NOT a source of truth for online/offline (that is the Postgres state).
	registry := session.NewRegistry()
	tcpSrv := tcp.NewServer(&tcp.ServerConfig{
		Logger:     logger,
		Ingest:     ingestSvc,
		Addr:       ":" + cfg.TCPPort,
		Session:    sessionSvc,
		InstanceID: cfg.GatewayInstanceID,
		Registry:   registry,
	})

	// In-gateway command dispatcher (CMD-02): a durable JetStream pull consumer on
	// device.command.created that claims each persisted command (guarded UPDATE, no
	// double-dispatch), reaches the device's live net.Conn via the SAME process-local
	// registry the TCP server binds, encodes a JT808 frame, writes it, and records the
	// dispatch_serial so the inbound 0x0001 correlates back (CMD-03). It MUST run
	// IN-PROCESS — only this process owns the socket (Pitfall 1); it is NOT a detached
	// cmd/ binary. It binds the SAME consumer spine + processed_event ledger as every
	// other consumer (Durable "command-dispatcher"). Started below under shutdownCtx
	// only when NATS is configured (a non-CDC local run skips it, like provisioning).
	dispatcher := command.NewDispatcher(registry, logger)
	commandConsumer := consumer.New(consumer.Config{
		NATSURL:       cfg.NATSURL,
		Durable:       "command-dispatcher",
		FilterSubject: subjectCommandCreated,
		Apply:         dispatcher.Apply,
		Logger:        logger,
	}, pool)

	// 5. Serve — explicit *http.Server with hardening timeouts (WR-02). A bare
	//    http.ListenAndServe sets no timeouts, leaving a slow-loris / resource
	//    exhaustion vector. ReadHeaderTimeout in particular bounds how long a
	//    client may dribble request headers.
	addr := ":" + cfg.Port
	srv := &http.Server{
		Addr:              addr,
		Handler:           router,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	// Graceful shutdown: cancel on SIGINT/SIGTERM, drain in-flight requests via
	// srv.Shutdown so a deploy/restart does not drop connections mid-request.
	shutdownCtx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	serveErr := make(chan error, 2)
	go func() {
		logger.Info("device-gateway listening", "addr", addr, "log_level", cfg.LogLevel)
		serveErr <- srv.ListenAndServe()
	}()

	// JT/T 808 TCP listener runs alongside the HTTP server, cancelled by the same
	// shutdown context. ListenAndServe returns nil on a clean ctx-cancellation —
	// but only AFTER it has closed every in-flight device connection and waited for
	// their handler goroutines (and any in-flight ingest transaction) to finish
	// (WR-06). tcpDone signals that drain has completed so we never run pool.Close
	// (deferred above) while a device transaction is still live.
	tcpDone := make(chan struct{})
	go func() {
		defer close(tcpDone)
		serveErr <- tcpSrv.ListenAndServe(shutdownCtx)
	}()

	// Offline sweeper runs under the SAME shutdownCtx; Run returns on ctx
	// cancellation. sweepDone signals it has stopped so the deferred pool.Close
	// never aborts a sweep UPDATE that is mid-flight at shutdown (mirrors how
	// tcpDone gates the drain). No boot-time offline work happens here.
	sweepDone := make(chan struct{})
	go func() {
		defer close(sweepDone)
		sweeper.Run(shutdownCtx)
	}()

	// Slot monitor runs under the SAME shutdownCtx; Run returns on cancellation.
	// monitorDone gates the deferred pool.Close so a probe SELECT mid-flight at
	// shutdown is not aborted under it (mirrors sweepDone). The probe is read-only,
	// so this is belt-and-braces; the ticker does no boot-time work.
	monitorDone := make(chan struct{})
	go func() {
		defer close(monitorDone)
		slotMonitor.Run(shutdownCtx)
	}()

	// In-gateway command dispatcher runs under the SAME shutdownCtx. It is started only
	// when NATS is configured (a non-CDC local run has no stream to pull from, mirroring
	// the provisioning skip above). dispatchDone gates the deferred pool.Close so an
	// in-flight claim/dispatch tx is not aborted at shutdown.
	dispatchDone := make(chan struct{})
	go func() {
		defer close(dispatchDone)
		if cfg.NATSURL == "" {
			logger.Info("NATS_URL unset; command dispatcher not started (non-CDC run)")
			return
		}
		if derr := commandConsumer.Run(shutdownCtx); derr != nil && shutdownCtx.Err() == nil {
			logger.Error("command dispatcher exited", "error", derr)
		}
	}()

	select {
	case err := <-serveErr:
		// A listener exited on its own (not via shutdown): if it is a real error,
		// it is fatal. A nil/ErrServerClosed here only happens once shutdown has
		// already begun (handled by the other case), so ignore those.
		if err != nil && !errors.Is(err, http.ErrServerClosed) && shutdownCtx.Err() == nil {
			logger.Error("server exited", "error", err)
			os.Exit(1)
		}
	case <-shutdownCtx.Done():
		logger.Info("shutdown signal received, draining")
		stop() // restore default signal handling so a second signal force-quits
		drainCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		// shutdownCtx is already cancelled, so the TCP listener is unblocking and
		// returning nil; drain the HTTP server's in-flight requests via Shutdown.
		if err := srv.Shutdown(drainCtx); err != nil {
			logger.Error("graceful shutdown failed", "error", err)
			os.Exit(1)
		}
		// Wait for the TCP listener to finish draining its in-flight device
		// connections (closed + handler goroutines joined) before returning, so the
		// deferred pool.Close does not abort a live ingest transaction (WR-06). Bound
		// the wait by the same 15s drain budget as the HTTP side.
		select {
		case <-tcpDone:
			logger.Info("tcp listener drained")
		case <-drainCtx.Done():
			logger.Warn("tcp drain deadline exceeded; proceeding to shutdown")
		}
		// Also wait for the sweeper to stop before the deferred pool.Close, so a
		// sweep UPDATE mid-flight at shutdown is not aborted under it.
		select {
		case <-sweepDone:
			logger.Info("sweeper stopped")
		case <-drainCtx.Done():
			logger.Warn("sweeper stop deadline exceeded; proceeding to shutdown")
		}
		// Wait for the slot monitor to stop before the deferred pool.Close, so a
		// probe SELECT mid-flight at shutdown is not aborted under it.
		select {
		case <-monitorDone:
			logger.Info("slot monitor stopped")
		case <-drainCtx.Done():
			logger.Warn("slot monitor stop deadline exceeded; proceeding to shutdown")
		}
		// Wait for the command dispatcher to stop before the deferred pool.Close, so an
		// in-flight claim/dispatch tx is not aborted under it.
		select {
		case <-dispatchDone:
			logger.Info("command dispatcher stopped")
		case <-drainCtx.Done():
			logger.Warn("command dispatcher stop deadline exceeded; proceeding to shutdown")
		}
		logger.Info("device-gateway stopped cleanly")
	}
}

// runMigrations opens a stdlib *sql.DB from the DSN and applies the embedded
// goose up-migrations. goose needs a database/sql handle (not a pgxpool), so we
// open one via pgx's stdlib driver for the duration of the migration run.
func runMigrations(ctx context.Context, logger *slog.Logger, dsn string) error {
	logger.Info("applying migrations")
	sqlDB, err := openSQLDB(dsn)
	if err != nil {
		return err
	}
	defer sqlDB.Close()
	return db.Migrate(ctx, sqlDB)
}

// openSQLDB opens a database/sql handle backed by the pgx stdlib driver
// (registered as "pgx" via the blank import above) for the given DSN. Kept
// separate so runMigrations stays readable.
func openSQLDB(dsn string) (*sql.DB, error) {
	return sql.Open("pgx", dsn)
}
