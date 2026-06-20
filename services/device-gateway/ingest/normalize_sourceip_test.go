package ingest

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestParseSourceIP proves IN-01: the host part of a "host:port" remote address is
// parsed into source_ip, a bare host is tolerated, and an empty/unparseable value
// yields ok=false (so the caller leaves source_ip NULL rather than failing).
func TestParseSourceIP(t *testing.T) {
	cases := []struct {
		name    string
		addr    string
		wantOK  bool
		wantStr string
	}{
		{"ipv4-host-port", "203.0.113.7:54321", true, "203.0.113.7"},
		{"ipv6-host-port", "[2001:db8::1]:6808", true, "2001:db8::1"},
		{"bare-ipv4", "198.51.100.9", true, "198.51.100.9"},
		{"empty", "", false, ""},
		{"hostname-not-ip", "device.example.com:6808", false, ""},
		{"garbage", "not-an-address", false, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			addr, ok := parseSourceIP(tc.addr)
			require.Equal(t, tc.wantOK, ok)
			if tc.wantOK {
				require.Equal(t, tc.wantStr, addr.String())
			}
		})
	}
}
