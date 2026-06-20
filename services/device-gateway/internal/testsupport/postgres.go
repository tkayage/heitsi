// Package testsupport provides the shared integration-test harness that every
// later schema/isolation test depends on: an ephemeral Postgres 16 + pg_partman
// container booted with wal_level=logical, exposing both an owner/admin
// connection (for migrations) and a non-owner application-role connection (for
// RLS tests).
//
// All helpers here are gated by callers behind testing.Short() so the quick
// suite (`go test -short`) never requires Docker.
package testsupport

import (
	"context"
	"fmt"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"
)

// buildMu serializes the FromDockerfile image build across concurrently-running
// tests in the same package. Without it, several tests building the same image
// at once race in the Docker build cache and one fails with
// "content digest sha256:... not found". The mutex lets the first build finish
// (populating the layer cache) so the rest reuse it instead of rebuilding.
var buildMu sync.Mutex

const (
	// adminUser is the image's superuser/owner role (used for migrations).
	adminUser = "heitsi"
	adminPass = "heitsi_dev"
	adminDB   = "heitsi"

	// appUser is the non-owner, non-superuser, non-BYPASSRLS role provisioned by
	// infrastructure/postgres/init/00-extensions.sql. RLS tests connect as this
	// role so FORCE ROW LEVEL SECURITY is genuinely exercised (RESEARCH Pitfall 4).
	appUser = "heitsi_app"
	appPass = "heitsi_app_dev"
)

// StartPostgres builds and boots the heitsi pg16+pg_partman image with
// wal_level=logical, waits for readiness, registers cleanup, and returns DSNs
// for the owner role (adminDSN) and the non-owner application role (appDSN).
//
// It calls t.Skip when the short flag is set, so the quick suite needs no Docker.
func StartPostgres(t *testing.T) (adminDSN, appDSN string) {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping container-backed Postgres harness in -short mode")
	}

	ctx := context.Background()

	// Serialize the image build so concurrent tests don't race the Docker build
	// cache (transient "content digest ... not found"). Held only for the build
	// + container creation; released as soon as Run returns.
	buildMu.Lock()
	defer buildMu.Unlock()

	container, err := postgres.Run(ctx,
		"", // image left empty: built from the Dockerfile below
		testcontainers.CustomizeRequest(testcontainers.GenericContainerRequest{
			ContainerRequest: testcontainers.ContainerRequest{
				FromDockerfile: testcontainers.FromDockerfile{
					Context: dockerfileContextDir(t),
				},
				// Enable logical replication for Phase-3 forward-compat. The
				// postgres image entrypoint already invokes `postgres`, so we
				// pass only the -c flags (a leading "postgres" would be parsed
				// as a bogus positional arg → "invalid argument").
				Cmd: []string{
					"-c", "wal_level=logical",
					"-c", "max_wal_senders=10",
					"-c", "max_replication_slots=10",
				},
			},
		}),
		postgres.WithDatabase(adminDB),
		postgres.WithUsername(adminUser),
		postgres.WithPassword(adminPass),
		postgres.BasicWaitStrategies(),
		testcontainers.WithWaitStrategy(
			wait.ForLog("database system is ready to accept connections").
				WithOccurrence(2).
				WithStartupTimeout(120*time.Second),
		),
	)
	if err != nil {
		t.Fatalf("start postgres container: %v", err)
	}
	t.Cleanup(func() {
		if err := container.Terminate(context.Background()); err != nil {
			t.Logf("terminate postgres container: %v", err)
		}
	})

	host, err := container.Host(ctx)
	if err != nil {
		t.Fatalf("container host: %v", err)
	}
	port, err := container.MappedPort(ctx, "5432/tcp")
	if err != nil {
		t.Fatalf("mapped port: %v", err)
	}

	adminDSN = dsn(adminUser, adminPass, host, port.Port(), adminDB)
	appDSN = dsn(appUser, appPass, host, port.Port(), adminDB)
	return adminDSN, appDSN
}

// dsn assembles a pgx-compatible connection string.
func dsn(user, pass, host, port, db string) string {
	return fmt.Sprintf("postgres://%s:%s@%s:%s/%s?sslmode=disable", user, pass, host, port, db)
}

// dockerfileContextDir resolves the absolute path to infrastructure/postgres
// (which holds the Dockerfile + init/) relative to this source file, so the test
// works regardless of the caller's working directory.
func dockerfileContextDir(t *testing.T) string {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot resolve caller for Dockerfile context")
	}
	// thisFile = services/device-gateway/internal/testsupport/postgres.go
	// repo root is four levels up; the build context is infrastructure/postgres.
	root := filepath.Join(filepath.Dir(thisFile), "..", "..", "..", "..")
	return filepath.Join(root, "infrastructure", "postgres")
}

// Connect opens a pgx connection to dsn and registers it for cleanup. It is a
// small convenience used by harness tests to run probe queries.
func Connect(t *testing.T, ctx context.Context, dsn string) *pgx.Conn {
	t.Helper()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect %s: %v", dsn, err)
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	return conn
}

// RunMigrations is a seam later plans (02/03) fill: it will goose-apply a
// migrations FS against the admin connection. Kept intentionally minimal in
// Phase 0 so the harness compiles and downstream plans only add a body.
func RunMigrations(ctx context.Context, adminDSN string, apply func(ctx context.Context, dsn string) error) error {
	if apply == nil {
		return nil
	}
	return apply(ctx, adminDSN)
}
