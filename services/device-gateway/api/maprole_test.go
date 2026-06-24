package api

import "testing"

// TestMapRole_ExactMatchOnly pins the WR-04 tightening: mapRole resolves ONLY the
// canonical heitsi role vocabulary (operator|tenant-admin|viewer) and NEVER folds an
// IdP synonym such as "admin" or "owner" into tenant-admin. A synonym-only claim must
// resolve to "" (denied), not silently elevate to the command-write-gated role.
func TestMapRole_ExactMatchOnly(t *testing.T) {
	role := func(names ...string) map[string]map[string]string {
		m := make(map[string]map[string]string, len(names))
		for _, n := range names {
			m[n] = map[string]string{"org-A": "Org A"}
		}
		return m
	}

	cases := []struct {
		name  string
		roles map[string]map[string]string
		want  string
	}{
		{"canonical tenant-admin resolves", role("tenant-admin"), "tenant-admin"},
		{"canonical operator resolves", role("operator"), "operator"},
		{"canonical viewer resolves", role("viewer"), "viewer"},
		{"most-privileged wins (admin gate)", role("operator", "tenant-admin"), "tenant-admin"},
		{"IdP synonym 'admin' does NOT elevate", role("admin"), ""},
		{"IdP synonym 'owner' does NOT elevate", role("owner"), ""},
		{"unknown elevated synonyms are denied", role("admin", "owner", "superuser"), ""},
		{"synonym alongside operator stays operator", role("admin", "operator"), "operator"},
		{"empty claim → denied", role(), ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := mapRole(tc.roles); got != tc.want {
				t.Fatalf("mapRole(%v) = %q, want %q", tc.roles, got, tc.want)
			}
		})
	}
}
