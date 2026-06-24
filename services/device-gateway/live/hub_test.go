package live

import (
	"encoding/json"
	"testing"
	"time"

	events "github.com/heitsi/heitsi/packages/shared-events"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// TestHubTenantDemux is the gating demux proof (threat T-09-04): an envelope
// broadcast for tenant A reaches ONLY A's subscriber channel and NEVER tenant B's.
// The subscriber tenant is the demux key; the hub must never cross tenants. This is
// the pure-unit half of the two-test isolation proof (the SSE-stream half lives in
// api/sse_isolation_test.go).
func TestHubTenantDemux(t *testing.T) {
	h := New(nil) // no logger needed for the pure fan-out path

	tA := uuid.Must(uuid.NewV7())
	tB := uuid.Must(uuid.NewV7())

	chA := h.Subscribe(tA)
	defer h.Unsubscribe(tA, chA)
	chB := h.Subscribe(tB)
	defer h.Unsubscribe(tB, chB)

	vehA := uuid.Must(uuid.NewV7())
	h.Broadcast(events.Envelope{
		EventType: "telemetry.position.created",
		TenantID:  tA,
		VehicleID: &vehA,
		Payload:   json.RawMessage(`{"latitude":1.23,"longitude":4.56}`),
	})

	// A receives the event.
	select {
	case ev := <-chA:
		require.Equal(t, "telemetry.position.created", ev.EventType)
	case <-time.After(time.Second):
		t.Fatal("tenant A's channel did not receive the broadcast within the deadline")
	}

	// B receives NOTHING — the core no-leak assertion.
	select {
	case ev := <-chB:
		t.Fatalf("tenant B's channel received a tenant-A event (cross-tenant leak): %+v", ev)
	case <-time.After(200 * time.Millisecond):
		// expected: B got nothing
	}
}

// TestHubNonBlockingBroadcast proves a full (slow) subscriber channel does NOT
// stall Broadcast — the hub drops the frame for that subscriber rather than block
// the whole fan-out (threat T-09-06, the documented slow-subscriber pitfall). A
// blocking Broadcast here would hang the test past the deadline.
func TestHubNonBlockingBroadcast(t *testing.T) {
	h := New(nil)
	tenant := uuid.Must(uuid.NewV7())

	ch := h.Subscribe(tenant)
	defer h.Unsubscribe(tenant, ch)

	// Fill the buffered channel to capacity so every further send would block a
	// naive (blocking) Broadcast.
	for i := 0; i < cap(ch)+5; i++ {
		done := make(chan struct{})
		go func() {
			h.Broadcast(events.Envelope{
				EventType: "telemetry.position.created",
				TenantID:  tenant,
				Payload:   json.RawMessage(`{}`),
			})
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("Broadcast blocked on a full subscriber channel — fan-out must be non-blocking")
		}
	}
}

// TestHubUnsubscribeClosesChannel proves Unsubscribe removes the subscriber and
// closes its channel (so a per-connection reader observes the close and exits),
// and that a subsequent Broadcast never panics on a send to the closed channel.
func TestHubUnsubscribeClosesChannel(t *testing.T) {
	h := New(nil)
	tenant := uuid.Must(uuid.NewV7())

	ch := h.Subscribe(tenant)
	h.Unsubscribe(tenant, ch)

	_, open := <-ch
	require.False(t, open, "Unsubscribe must close the subscriber channel")

	// Broadcasting after the last subscriber left must not panic (the tenant entry
	// is gone) — this would panic on a send to a closed channel if Unsubscribe
	// failed to remove it.
	require.NotPanics(t, func() {
		h.Broadcast(events.Envelope{EventType: "telemetry.position.created", TenantID: tenant})
	})
}
