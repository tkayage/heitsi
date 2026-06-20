package session_test

import (
	"net"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/heitsi/heitsi/services/device-gateway/session"
	"github.com/stretchr/testify/require"
)

// TestRegistryConcurrent exercises the per-pod Registry's Bind/Unbind/Get under
// many concurrent goroutines so it is race-clean under `go test -race`. The
// Registry is a process-local routing cache (device_id → live net.Conn) that
// generalizes the tcp.Server conns/connMu map+mutex idiom; it is NOT a source of
// truth for online/offline (that is the durable Postgres state). It must:
//   - return the bound conn from Get after Bind, and
//   - return ok=false from Get after Unbind,
// all with no data race when hammered concurrently.
func TestRegistryConcurrent(t *testing.T) {
	reg := session.NewRegistry()

	// A single-device Bind/Get/Unbind cycle has deterministic semantics.
	deviceID := uuid.Must(uuid.NewV7())
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()

	reg.Bind(deviceID, a)
	got, ok := reg.Get(deviceID)
	require.True(t, ok, "Get after Bind returns ok=true")
	require.Equal(t, a, got, "Get after Bind returns the bound conn")

	reg.Unbind(deviceID)
	_, ok = reg.Get(deviceID)
	require.False(t, ok, "Get after Unbind returns ok=false")

	// Hammer the Registry from many goroutines across many devices to surface any
	// data race (run under -race). Each device gets its own net.Pipe conn so the
	// concurrent Bind/Unbind/Get touch the same map+mutex.
	const workers = 64
	devices := make([]uuid.UUID, workers)
	conns := make([]net.Conn, workers)
	for i := range devices {
		devices[i] = uuid.Must(uuid.NewV7())
		c, d := net.Pipe()
		conns[i] = c
		t.Cleanup(func() { c.Close(); d.Close() })
	}

	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			id := devices[i]
			for j := 0; j < 100; j++ {
				reg.Bind(id, conns[i])
				reg.Get(id)
				reg.Get(devices[(i+1)%workers]) // cross-device read
				reg.Unbind(id)
			}
		}(i)
	}
	wg.Wait()
}
