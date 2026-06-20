package testsupport

import (
	"context"
	"testing"
)

// TestContainerBoots proves the integration-test foundation: the harness boots a
// pg16+pg_partman image with wal_level=logical and pg_partman installed. Skipped
// under -short (no Docker needed for the quick suite).
func TestContainerBoots(t *testing.T) {
	adminDSN, _ := StartPostgres(t) // t.Skip()s under -short

	ctx := context.Background()
	conn := Connect(t, ctx, adminDSN)

	var walLevel string
	if err := conn.QueryRow(ctx, "SHOW wal_level").Scan(&walLevel); err != nil {
		t.Fatalf("query wal_level: %v", err)
	}
	if walLevel != "logical" {
		t.Errorf("wal_level: got %q want %q", walLevel, "logical")
	}

	var extName string
	err := conn.QueryRow(ctx,
		"SELECT extname FROM pg_extension WHERE extname = 'pg_partman'",
	).Scan(&extName)
	if err != nil {
		t.Fatalf("pg_partman extension not found: %v", err)
	}
	if extName != "pg_partman" {
		t.Errorf("extension: got %q want %q", extName, "pg_partman")
	}
}

// TestNonOwnerAppRole proves the harness exposes a non-owner application-role
// connection (distinct from the owner) that is neither superuser nor BYPASSRLS —
// the role the RLS isolation tests (plan 03) must connect as.
func TestNonOwnerAppRole(t *testing.T) {
	adminDSN, appDSN := StartPostgres(t) // t.Skip()s under -short

	if adminDSN == appDSN {
		t.Fatal("app DSN must be distinct from admin DSN")
	}

	ctx := context.Background()
	appConn := Connect(t, ctx, appDSN)

	var current string
	if err := appConn.QueryRow(ctx, "SELECT current_user").Scan(&current); err != nil {
		t.Fatalf("select current_user: %v", err)
	}
	if current != appUser {
		t.Errorf("current_user: got %q want %q", current, appUser)
	}

	var isSuper, bypassRLS bool
	err := appConn.QueryRow(ctx,
		"SELECT rolsuper, rolbypassrls FROM pg_roles WHERE rolname = current_user",
	).Scan(&isSuper, &bypassRLS)
	if err != nil {
		t.Fatalf("query role attributes: %v", err)
	}
	if isSuper {
		t.Error("application role must NOT be superuser")
	}
	if bypassRLS {
		t.Error("application role must NOT have BYPASSRLS")
	}
}
