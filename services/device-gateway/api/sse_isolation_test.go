package api

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	events "github.com/heitsi/heitsi/packages/shared-events"
	"github.com/heitsi/heitsi/services/device-gateway/live"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// TestSSETenantIsolation is the gating SSE no-leak proof (threat T-09-04, CONTEXT
// must_have): TWO concurrent SSE clients — tenant A and tenant B, each authenticated
// with a REAL minted OIDC token (Authorization: Bearer …, never a client-supplied
// tenant header) — open GET /events through the FULL customer route stack
// (TenantContext(OIDCAuthenticator) → RequireRole → Events → live.Hub). An envelope
// broadcast for tenant A reaches A's stream and is NEVER observed on B's stream
// within a bounded window. This proves the verified-token tenant is the sole demux
// key on the live connection — the SSE-stream half of the isolation proof whose
// pure-unit half is live.TestHubTenantDemux.
//
// It uses a real httptest.Server (an SSE stream never returns, so httptest.Recorder
// cannot drive it) and the mock IdP from oidc_authenticator_test.go; no Postgres or
// NATS is needed because the assertion is the hub→stream demux, and the envelope is
// injected via Hub.Broadcast (the same path Hub.Run drives per JetStream message).
func TestSSETenantIsolation(t *testing.T) {
	idp := newMockIDP(t)

	tA := uuid.Must(uuid.NewV7())
	tB := uuid.Must(uuid.NewV7())
	const orgA, orgB = "org-A-sse", "org-B-sse"

	// The OIDCAuthenticator resolves org→tenant via gateway.idp_org_map; with no DB
	// here we stub that resolution with a fake authenticator that maps the minted
	// token's resource-owner org to a tenant and surfaces the operator role, exactly
	// what the real OIDCAuthenticator produces post-mapping. This keeps the test
	// focused on the SSE demux (the DB-backed org→tenant mapping is proven by
	// TestBFFTenantIsolation_OIDC).
	auth := &fakeOrgTenantAuthenticator{
		orgToTenant: map[string]uuid.UUID{orgA: tA, orgB: tB},
	}

	hub := live.New(slog.New(slog.NewTextHandler(io.Discard, nil)))
	h := Handler(&HandlerConfig{
		Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		RouteSet:      RouteSetCustomer,
		Authenticator: auth,
		Hub:           hub,
	})
	srv := httptest.NewServer(h)
	defer srv.Close()

	mint := func(org string) string {
		return idp.mintToken(t, mintOptions{
			sub:             "user-" + org,
			resourceOwnerID: org,
			projectRoles:    map[string]any{"operator": map[string]any{org: "Org"}},
		})
	}

	// open establishes an SSE connection and returns a channel of decoded events plus
	// a cancel to tear it down. The reader goroutine parses `event:`/`data:` frames.
	open := func(org string) (<-chan live.Event, context.CancelFunc) {
		ctx, cancel := context.WithCancel(context.Background())
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/events", nil)
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer "+mint(org))
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, resp.StatusCode, "SSE connect for %s must be 200", org)
		require.Equal(t, "text/event-stream", resp.Header.Get("Content-Type"))

		out := make(chan live.Event, 8)
		go func() {
			defer resp.Body.Close()
			defer close(out)
			sc := bufio.NewScanner(resp.Body)
			var eventType, data string
			for sc.Scan() {
				line := sc.Text()
				switch {
				case strings.HasPrefix(line, "event:"):
					eventType = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
				case strings.HasPrefix(line, "data:"):
					data = strings.TrimSpace(strings.TrimPrefix(line, "data:"))
				case line == "" && eventType != "":
					var ev live.Event
					if json.Unmarshal([]byte(data), &ev) == nil {
						ev.EventType = eventType
						select {
						case out <- ev:
						case <-ctx.Done():
							return
						}
					}
					eventType, data = "", ""
				}
			}
		}()
		return out, cancel
	}

	streamA, cancelA := open(orgA)
	defer cancelA()
	streamB, cancelB := open(orgB)
	defer cancelB()

	// Give both reader goroutines + Subscribe a moment to register before broadcast.
	require.Eventually(t, func() bool { return hub.SubscriberCount() == 2 }, 3*time.Second, 20*time.Millisecond,
		"both SSE connections must subscribe before broadcast")

	vehA := uuid.Must(uuid.NewV7())
	hub.Broadcast(events.Envelope{
		EventType: "telemetry.position.created",
		TenantID:  tA,
		VehicleID: &vehA,
		Payload:   json.RawMessage(`{"latitude":1.23,"longitude":4.56}`),
	})

	// A receives the event.
	select {
	case ev := <-streamA:
		require.Equal(t, "telemetry.position.created", ev.EventType)
		require.NotNil(t, ev.VehicleID)
		require.Equal(t, vehA, *ev.VehicleID)
	case <-time.After(5 * time.Second):
		t.Fatal("tenant A's SSE stream did not receive the broadcast event")
	}

	// B receives NOTHING — the core cross-tenant no-leak assertion.
	select {
	case ev := <-streamB:
		t.Fatalf("tenant B's SSE stream received a tenant-A event (cross-tenant leak): %+v", ev)
	case <-time.After(500 * time.Millisecond):
		// expected: B got nothing
	}
}

// fakeOrgTenantAuthenticator is a test-only Authenticator that verifies the Bearer
// token's resource-owner org against a static org→tenant map and surfaces the
// operator role. It stands in for the DB-backed OIDCAuthenticator org→tenant
// mapping (proven separately by TestBFFTenantIsolation_OIDC) so this test stays
// focused on the SSE demux. It performs NO cryptographic verification beyond
// extracting the unverified resource-owner claim — acceptable because the assertion
// is tenant isolation of the fan-out, not token validation.
type fakeOrgTenantAuthenticator struct {
	orgToTenant map[string]uuid.UUID
}

func (a *fakeOrgTenantAuthenticator) Authenticate(r *http.Request) (uuid.UUID, string, bool) {
	authz := r.Header.Get("Authorization")
	raw, ok := strings.CutPrefix(authz, "Bearer ")
	if !ok {
		return uuid.Nil, "", false
	}
	org := orgFromUnverifiedToken(raw)
	tenant, ok := a.orgToTenant[org]
	if !ok {
		return uuid.Nil, "", false
	}
	return tenant, "operator", true
}

// orgFromUnverifiedToken extracts the Zitadel resource-owner-id claim from a JWT
// payload without verifying the signature (test helper only).
func orgFromUnverifiedToken(token string) string {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return ""
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}
	var claims map[string]any
	if json.Unmarshal(payload, &claims) != nil {
		return ""
	}
	if v, ok := claims["urn:zitadel:iam:user:resourceowner:id"].(string); ok {
		return v
	}
	return ""
}
