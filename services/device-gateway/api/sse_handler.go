package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// sseHeartbeatInterval is how often the SSE handler writes a comment keep-alive
// frame on an idle stream. It is well under typical idle-proxy/load-balancer drop
// windows (~60s) so an idle live connection is never reaped (threat T-09-07).
const sseHeartbeatInterval = 25 * time.Second

// Events serves GET /events: a long-lived text/event-stream of the caller tenant's
// live position/alarm deltas (SSE-01). The tenant is resolved EXCLUSIVELY from the
// verified-token context (TenantFromContext) — never a client-supplied header or
// query — and the hub fans out only that tenant's envelopes to this connection
// (threats T-09-04/05). Each frame is flushed immediately (never batched), the
// route is exempted from the server WriteTimeout (a 15s deadline would otherwise
// kill the stream — threat T-09-07), and a periodic heartbeat comment defeats
// idle-proxy drops. The handler returns on client disconnect (ctx.Done) or any
// write error, unsubscribing its channel so the hub releases it.
func (h *HandlerConfig) Events(w http.ResponseWriter, r *http.Request) {
	tenantID, ok := TenantFromContext(r.Context())
	if !ok {
		forbidden(w)
		return
	}
	// SSE requires the hub. A nil hub (NATS not wired) means SSE is disabled for
	// this binary; report it explicitly rather than nil-panicking.
	if h.Hub == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "live updates unavailable"})
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	rc := http.NewResponseController(w)
	// Exempt THIS route from the customer-bff http.Server WriteTimeout (15s): an SSE
	// stream is long-lived by design. The zero deadline disables it for this
	// connection ONLY, keeping slow-loris protection on every other route.
	if err := rc.SetWriteDeadline(time.Time{}); err != nil {
		// A handler whose ResponseWriter does not support deadlines cannot stream
		// safely (the WriteTimeout would kill it); fail rather than serve a stream
		// that will be reaped mid-flight.
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "streaming unsupported"})
		return
	}

	ch := h.Hub.Subscribe(tenantID)
	defer h.Hub.Unsubscribe(tenantID, ch)

	// Initial flush so the client sees the stream open immediately (some EventSource
	// clients wait for the first byte). A comment frame is ignored by the parser.
	if _, err := fmt.Fprint(w, ": connected\n\n"); err != nil {
		return
	}
	if err := rc.Flush(); err != nil {
		return
	}

	heartbeat := time.NewTicker(sseHeartbeatInterval)
	defer heartbeat.Stop()

	ctx := r.Context()
	for {
		select {
		case <-ctx.Done():
			// Client disconnected (or the request was cancelled): release the channel.
			return
		case ev, open := <-ch:
			if !open {
				// Hub unsubscribed us (e.g. shutdown): end the stream.
				return
			}
			data, merr := json.Marshal(ev)
			if merr != nil {
				// A frame that cannot be serialized is skipped, not fatal.
				continue
			}
			// One SSE event per frame, flushed immediately — never batched (a buffered
			// frame is an invisible frame to the browser).
			if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.EventType, data); err != nil {
				return
			}
			if err := rc.Flush(); err != nil {
				return
			}
		case <-heartbeat.C:
			// Comment keep-alive: defeats idle-proxy connection drops without
			// emitting a parseable event.
			if _, err := fmt.Fprint(w, ": hb\n\n"); err != nil {
				return
			}
			if err := rc.Flush(); err != nil {
				return
			}
		}
	}
}
