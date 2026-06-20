package session

import (
	"net"
	"sync"

	"github.com/google/uuid"
)

// Registry is the per-pod, process-local routing cache mapping a device_id to its
// live net.Conn for the duration of a connection. It generalizes the
// tcp.Server conns/connMu map+mutex idiom, but keyed by device_id and guarded by
// an RWMutex so concurrent Get (the read-heavy routing path a future dispatcher
// uses) does not serialize.
//
// IMPORTANT — this is an EPHEMERAL routing cache, NOT a source of truth:
//   - A net.Conn is an unserializable, process-local handle. It MUST NEVER be
//     persisted or shared across processes/pods. The only durable cross-pod
//     indirection is gateway_instance_id on the device_connection_session row
//     (which pod owns the socket), read back via Repository.GetActiveSession.
//   - The Registry MUST NOT be treated as the source of truth for online/offline.
//     Liveness derives from the durable Postgres last_seen_at state (crit 1) and
//     is rebuilt naturally as devices reconnect after a restart; the Registry is
//     simply empty after a restart and refills on reconnect.
//
// This phase builds the rediscoverable routing SUBSTRATE only — there is no
// command dispatch over the bound conn here (dispatch + its authorization are
// Phase 5).
type Registry struct {
	mu    sync.RWMutex
	conns map[uuid.UUID]net.Conn
}

// NewRegistry returns an empty Registry with its backing map initialized.
func NewRegistry() *Registry {
	return &Registry{conns: make(map[uuid.UUID]net.Conn)}
}

// Bind stores (or replaces) the live conn for a device under a write lock. It is
// process-local and cannot error.
func (r *Registry) Bind(deviceID uuid.UUID, conn net.Conn) {
	r.mu.Lock()
	r.conns[deviceID] = conn
	r.mu.Unlock()
}

// Unbind removes the device's conn under a write lock (on disconnect). It is
// process-local, idempotent (deleting an absent key is a no-op), and cannot error.
func (r *Registry) Unbind(deviceID uuid.UUID) {
	r.mu.Lock()
	delete(r.conns, deviceID)
	r.mu.Unlock()
}

// Get returns the live conn bound for a device and ok=true, or (nil, false) if
// the device is not bound on this pod, under a read lock. A false result does NOT
// mean the device is offline — only that this pod does not hold its socket; the
// durable owning gateway_instance_id names the pod that does.
func (r *Registry) Get(deviceID uuid.UUID) (net.Conn, bool) {
	r.mu.RLock()
	conn, ok := r.conns[deviceID]
	r.mu.RUnlock()
	return conn, ok
}
