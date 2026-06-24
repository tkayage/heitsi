// Command customer-bff is the heitsi CUSTOMER read-API HTTP binary: a dedicated
// read-ONLY Chi server over the read_model tables — their fleet's tracking,
// alerts, device-health, and entitlement views. It is a separate process from the
// consumers (the sole writers) so the write-path and read-path are cleanly split
// (BFF-01); it never consumes NATS events and never touches the gateway
// write-path. It shares the api package with the admin/mobile BFFs and selects
// its surface via api.RouteSetCustomer — it does NOT expose the command-write
// route. RequireRole gates every route; WithTenant + FORCE RLS scopes every read.
//
// Composition root (D-11/D-12): config → logger → pgxpool → api.HandlerConfig →
// hardened *http.Server, with graceful shutdown via signal.NotifyContext +
// srv.Shutdown (cloning cmd/bff/main.go). The pool connects as the non-owner
// heitsi_app role in deployment so FORCE ROW LEVEL SECURITY polices every read.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	sharedlogger "github.com/heitsi/heitsi/packages/shared-logger"
	"github.com/heitsi/heitsi/services/device-gateway/api"
	"github.com/heitsi/heitsi/services/device-gateway/db"
	"github.com/heitsi/heitsi/services/device-gateway/live"
	"github.com/jackc/pgx/v5/pgxpool"
)

// buildAuthenticator selects the request-path identity seam from AUTH_MODE
// (RESEARCH Code Examples). Under "oidc" it runs OIDC discovery against
// OIDC_ISSUER and builds a JWKS-backed verifier pinned to OIDC_AUDIENCE (so
// `aud` is enforced), then returns the real OIDCAuthenticator — and if discovery
// fails it FAILS CLOSED via os.Exit(1) so the BFF never serves header-trusting
// requests without a verifier (T-06-11). The default "header" branch returns the
// unauthenticated HeaderAuthenticator dev seam, preserving existing tests/dev.
// The issuer is logged on error for diagnosis; no secret is ever logged.
func buildAuthenticator(ctx context.Context, cfg Config, pool *pgxpool.Pool, log *slog.Logger) api.Authenticator {
	switch cfg.AuthMode {
	case "oidc":
		// Conditional-required validation (CR-01): OIDC_ISSUER and OIDC_AUDIENCE are
		// only required in oidc mode, so this belongs in code, not an env struct tag.
		// An empty OIDC_AUDIENCE → empty ClientID silently disables the aud-confusion
		// defense (T-06-08): the binary would start and serve as if `aud` were checked
		// when it is not. A misconfigured security control MUST fail loudly at startup,
		// not silently weaken the gate — fail closed exactly like the discovery branch.
		if cfg.OIDCIssuer == "" || cfg.OIDCAudience == "" {
			log.Error("AUTH_MODE=oidc requires OIDC_ISSUER and OIDC_AUDIENCE; refusing to start")
			os.Exit(1) // fail closed: never serve oidc mode without an enforced audience
		}
		// Bound the discovery HTTP call (WR-04): a hung/unreachable IdP must produce
		// a fast, observable failure rather than wedging the BFF in NewProvider with
		// no deadline. The timeout reaches the os.Exit(1) fail-closed branch promptly.
		discCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		provider, err := oidc.NewProvider(discCtx, cfg.OIDCIssuer)
		if err != nil {
			log.Error("oidc discovery failed; refusing to start", "issuer", cfg.OIDCIssuer, "error", err)
			os.Exit(1) // fail closed: never serve without a verifier
		}
		verifier := provider.Verifier(&oidc.Config{ClientID: cfg.OIDCAudience})
		return api.NewOIDCAuthenticator(verifier, pool, log)
	default: // "header" — tests/dev only (T-00-09 dev seam)
		// Loud startup WARN (WR-06): the HeaderAuthenticator trusts ANY X-Tenant-ID /
		// X-Role header — a tenant-spoofable, UNAUTHENTICATED seam. The same binary
		// ships to prod, so a deploy that forgets AUTH_MODE=oidc must be screamingly
		// visible in the logs rather than silently serving spoofable auth.
		log.Warn("AUTH_MODE is not 'oidc' — running with the UNAUTHENTICATED header seam; DO NOT use in production", "auth_mode", cfg.AuthMode)
		return api.HeaderAuthenticator{}
	}
}

func main() {
	ctx := context.Background()

	// 1. Config — typed, env-sourced; panics on a missing DATABASE_URL. No NATS.
	cfg := MustLoadConfig()

	// 2. Logger — slog JSON handler made the slog default (never logs the DSN).
	logger := sharedlogger.New(cfg.LogLevel)
	slog.SetDefault(logger)

	// 3. pgxpool — the read pool (heitsi_app role in deployment), Ping-verified.
	pool := db.MustPool(ctx, cfg.DatabaseURL)
	defer pool.Close()

	// 3b. Authenticator — built from AUTH_MODE (default "header"); oidc mode
	//     fails closed (os.Exit) if IdP discovery fails, never serving without a
	//     verifier.
	auth := buildAuthenticator(ctx, cfg, pool, logger)

	// Shutdown ctx — defined BEFORE the hub so the hub's long-lived Run is gated to
	// the same signal lifecycle as the HTTP server (both drain on SIGINT/SIGTERM).
	shutdownCtx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	// 3c. Live SSE hub (SSE-01) — the FIRST NATS consumer in a BFF process, the
	//     deliberate inversion of the prior "BFFs never consume events" invariant
	//     (BFF-01). When NATS_URL is set, build the hub and run its ephemeral tail
	//     under shutdownCtx; when empty, run with SSE DISABLED (nil hub → /events
	//     503) so header-mode dev and the no-NATS tests start unchanged. The NATS_URL
	//     is never logged (it may carry credentials — threat T-00-10).
	var hub *live.Hub
	hubErr := make(chan error, 1)
	if cfg.NATSURL != "" {
		hub = live.NewWithConfig(live.Config{NATSURL: cfg.NATSURL, Logger: logger})
		go func() {
			hubErr <- hub.Run(shutdownCtx)
		}()
		logger.Info("customer-bff live SSE hub enabled (NATS consumer)")
	} else {
		logger.Warn("NATS_URL unset — live SSE updates DISABLED (/events returns 503)")
	}

	// 4. HandlerConfig — the single wiring seam (D-12); RouteSetCustomer mounts the
	//    read-only customer subset (fleet tracking/alerts/health + entitlements) plus
	//    the live /events stream backed by the hub (nil when SSE is disabled).
	router := api.Handler(&api.HandlerConfig{
		Logger:        logger,
		Pool:          pool,
		RouteSet:      api.RouteSetCustomer,
		Authenticator: auth,
		Hub:           hub,
	})

	// 5. Serve — explicit *http.Server with hardening timeouts (WR-02): a bare
	//    ListenAndServe sets none, leaving a slow-loris vector.
	addr := ":" + cfg.Port
	srv := &http.Server{
		Addr:              addr,
		Handler:           router,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	// Graceful shutdown: cancel on SIGINT/SIGTERM (shutdownCtx, defined above with the
	// hub), drain in-flight requests via srv.Shutdown so a deploy/restart does not
	// drop connections mid-request, and drain the hub alongside it.
	serveErr := make(chan error, 1)
	go func() {
		logger.Info("customer-bff read-api listening", "addr", addr, "log_level", cfg.LogLevel)
		serveErr <- srv.ListenAndServe()
	}()

	select {
	case err := <-serveErr:
		if err != nil && !errors.Is(err, http.ErrServerClosed) && shutdownCtx.Err() == nil {
			logger.Error("customer-bff server exited", "error", err)
			os.Exit(1)
		}
	case err := <-hubErr:
		// The hub's Run returned on its own before any shutdown signal — a
		// bootstrap/connect error against NATS. SSE cannot serve; fail fast.
		if err != nil && shutdownCtx.Err() == nil {
			logger.Error("customer-bff live hub exited", "error", err)
			os.Exit(1)
		}
	case <-shutdownCtx.Done():
		logger.Info("shutdown signal received, draining")
		stop() // restore default signal handling so a second signal force-quits
		drainCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := srv.Shutdown(drainCtx); err != nil {
			logger.Error("graceful shutdown failed", "error", err)
			os.Exit(1)
		}
		// Drain the hub too: shutdownCtx cancellation already signalled Run to stop
		// its Consume ctx; wait (bounded) for it to release the NATS connection so a
		// restart does not leak the ephemeral consumer's goroutines.
		if hub != nil {
			select {
			case <-hubErr:
				logger.Info("customer-bff live hub stopped")
			case <-time.After(15 * time.Second):
				logger.Warn("live hub stop deadline exceeded; proceeding to shutdown")
			}
		}
		logger.Info("customer-bff stopped cleanly")
	}
}
