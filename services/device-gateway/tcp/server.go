// Package tcp is the device-facing JT/T 808 TCP listener for the gateway. It
// accepts raw device connections, reads 0x7e-delimited frames via the codec frame
// reader (MaxFrameLen-bounded), and hands each frame to the ingest service. Each
// connection gets a per-conn child logger (correlation_id + remote_addr) and a
// read deadline (~180s, ≈2× heartbeat) that reaps half-open connections (T-01-10).
// The listener runs alongside the existing HTTP health/ready server (wired in
// main.go); it does not replace it.
package tcp

import (
	"context"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"net"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/heitsi/heitsi/services/device-gateway/ingest"
	"github.com/heitsi/heitsi/services/device-gateway/internal/jt808"
	"github.com/heitsi/heitsi/services/device-gateway/session"
)

// readDeadline bounds how long a connection may be idle before the read is
// abandoned and the connection reaped (~2× the device heartbeat interval). A
// half-open or slow-loris device socket cannot tie up a goroutine indefinitely
// (T-01-10 DoS mitigation).
const readDeadline = 180 * time.Second

// ServerConfig carries the TCP server's dependencies (the single wiring seam,
// mirroring api.HandlerConfig): the base logger, the ingest service every frame
// is handed to, and the listen address.
type ServerConfig struct {
	Logger *slog.Logger
	Ingest *ingest.Service
	Addr   string // e.g. ":6808"; ":0" picks an ephemeral port (tests)
	// ReadDeadline overrides the per-connection idle read deadline. Zero uses the
	// production default (readDeadline). Tests set a short deadline to prove
	// half-open connections are reaped (GW-06, criterion 5).
	ReadDeadline time.Duration
	// Session opens a durable session on the first resolvable frame and closes it
	// on disconnect (GW-07). Optional: a nil Session disables session lifecycle
	// management (the ingest write-path is unchanged). InstanceID is carried for
	// forward-compat wiring; the gateway_instance_id is stamped by the session
	// service it was constructed with.
	Session    *session.Service
	InstanceID string
	// Registry is the per-pod ephemeral device_id → live net.Conn routing cache
	// (GW-07 crit 3 substrate). handleConn binds the device on the first resolvable
	// frame and unbinds it on disconnect. Optional: a nil Registry disables binding
	// (the durable session path is unchanged). The conn is NEVER persisted — only
	// the durable gateway_instance_id makes the owning replica rediscoverable.
	Registry *session.Registry
}

// Server is the JT/T 808 TCP listener.
type Server struct {
	logger       *slog.Logger
	ingest       *ingest.Service
	session      *session.Service
	registry     *session.Registry
	instanceID   string
	addr         string
	readDeadline time.Duration
	listener     net.Listener

	// conns tracks every in-flight accepted connection so a graceful shutdown can
	// (a) wait for in-flight handleConn goroutines to finish via wg, and (b) close
	// their sockets so a goroutine blocked in ReadFrame unblocks immediately
	// instead of lingering up to the read deadline (WR-06). connMu guards conns.
	wg     sync.WaitGroup
	connMu sync.Mutex
	conns  map[net.Conn]struct{}
}

// NewServer constructs a Server from its config.
func NewServer(cfg *ServerConfig) *Server {
	rd := cfg.ReadDeadline
	if rd <= 0 {
		rd = readDeadline
	}
	return &Server{
		logger:       cfg.Logger,
		ingest:       cfg.Ingest,
		session:      cfg.Session,
		registry:     cfg.Registry,
		instanceID:   cfg.InstanceID,
		addr:         cfg.Addr,
		readDeadline: rd,
		conns:        make(map[net.Conn]struct{}),
	}
}

// Listen binds the configured address without starting the accept loop. It is
// split from Serve so callers (tests) can read the bound address — useful with an
// ephemeral ":0" port — before driving the server. It is idempotent-safe to call
// once; ListenAndServe calls it internally.
func (s *Server) Listen() error {
	ln, err := net.Listen("tcp", s.addr)
	if err != nil {
		return err
	}
	s.listener = ln
	return nil
}

// Addr returns the actual bound listen address (valid only after Listen). With a
// ":0" config this is the OS-assigned ephemeral address.
func (s *Server) Addr() net.Addr {
	if s.listener == nil {
		return nil
	}
	return s.listener.Addr()
}

// ListenAndServe binds (if not already) then runs the accept loop until ctx is
// cancelled. On cancellation it closes the listener so Accept unblocks and returns
// nil for a clean shutdown.
func (s *Server) ListenAndServe(ctx context.Context) error {
	if s.listener == nil {
		if err := s.Listen(); err != nil {
			return err
		}
	}
	return s.Serve(ctx)
}

// Serve runs the accept loop on an already-bound listener (see Listen). It spawns
// a tracked goroutine per connection and, on ctx cancellation, closes the listener
// AND every in-flight connection, then WAITS for all handleConn goroutines to
// finish before returning (WR-06). This lets the caller (main) drain the TCP side
// — including any in-flight ingest transaction — before tearing down the pool, and
// guarantees no goroutine/conn leak on shutdown.
func (s *Server) Serve(ctx context.Context) error {
	if s.listener == nil {
		return errors.New("tcp: Serve called before Listen")
	}
	s.logger.Info("jt808 tcp listener started", "addr", s.listener.Addr().String())

	// On ctx cancellation: close the listener so the blocking Accept unblocks, and
	// close every accepted connection so a goroutine blocked in ReadFrame returns
	// immediately rather than lingering until its read deadline fires.
	go func() {
		<-ctx.Done()
		_ = s.listener.Close()
		s.closeAllConns()
	}()

	for {
		conn, err := s.listener.Accept()
		if err != nil {
			if ctx.Err() != nil {
				// Cancellation closed the listener: clean shutdown. Wait for every
				// in-flight connection goroutine to finish before returning so the
				// caller can safely tear down shared resources (e.g. the DB pool).
				s.wg.Wait()
				s.logger.Info("jt808 tcp listener stopped")
				return nil
			}
			return err
		}
		s.trackConn(conn)
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.handleConn(ctx, conn)
		}()
	}
}

// hostOnly extracts the host portion of a "host:port" remote address for the
// session row's source_ip. It tolerates a bare host (no port) and returns the
// input unchanged when it has no port separator — the session layer's toPgInet
// leaves source_ip NULL for an unparseable value.
func hostOnly(remoteAddr string) string {
	if h, _, err := net.SplitHostPort(remoteAddr); err == nil {
		return h
	}
	return remoteAddr
}

// trackConn registers an accepted connection so shutdown can close it.
func (s *Server) trackConn(conn net.Conn) {
	s.connMu.Lock()
	s.conns[conn] = struct{}{}
	s.connMu.Unlock()
}

// untrackConn removes a connection from the registry once its handler exits.
func (s *Server) untrackConn(conn net.Conn) {
	s.connMu.Lock()
	delete(s.conns, conn)
	s.connMu.Unlock()
}

// closeAllConns closes every currently-tracked connection so any goroutine blocked
// in ReadFrame unblocks promptly on shutdown (WR-06). Handlers still run their own
// deferred conn.Close (idempotent on an already-closed conn).
func (s *Server) closeAllConns() {
	s.connMu.Lock()
	defer s.connMu.Unlock()
	for c := range s.conns {
		_ = c.Close()
	}
}

// handleConn serves one device connection: derive a per-conn child logger, read
// frames bounded by MaxFrameLen with a per-connection read deadline, hand each to
// the ingest service, and write back any ACK. Unregistered/unparseable/bad frames
// are structured-logged with the hex and the connection is closed — NOT persisted.
func (s *Server) handleConn(ctx context.Context, conn net.Conn) {
	defer conn.Close()
	defer s.untrackConn(conn)

	cid := uuid.NewString()
	remoteAddr := conn.RemoteAddr().String()
	connLog := s.logger.With("correlation_id", cid, "remote_addr", remoteAddr)
	connLog.Debug("device connection opened")

	// Durable session lifecycle (GW-07): a session is opened on the first
	// resolvable frame (tenant/device known) and closed on disconnect. sessionOpen
	// guards the open-exactly-once semantics; the captured tenant/session ids drive
	// the deferred Close. A session write error logs-and-continues — it never drops
	// the connection or suppresses the ACK (Pitfall 3).
	var (
		sessionOpen bool
		sessTenant  uuid.UUID
		sessID      uuid.UUID
		sessDevice  uuid.UUID
	)
	if s.session != nil {
		defer func() {
			if sessionOpen {
				if err := s.session.Close(context.WithoutCancel(ctx), sessTenant, sessID); err != nil {
					connLog.Warn("session close failed", "error", err)
				}
			}
		}()
	}
	// Per-pod ephemeral routing cache (GW-07 crit 3): unbind the device→conn entry
	// on disconnect. Bind happens once, on the first resolvable frame (below). The
	// Unbind is process-local and cannot error; it is keyed by the captured device
	// id so a never-bound connection is a no-op delete. The live conn is never
	// persisted — only the durable gateway_instance_id makes the owner discoverable.
	if s.registry != nil {
		defer func() {
			if sessionOpen {
				s.registry.Unbind(sessDevice)
			}
		}()
	}

	fr := jt808.NewFrameReader(conn)
	for {
		if ctx.Err() != nil {
			return
		}
		// Per-connection read deadline reaps half-open connections (T-01-10).
		if err := conn.SetReadDeadline(time.Now().Add(s.readDeadline)); err != nil {
			connLog.Warn("set read deadline failed", "error", err)
			return
		}

		inner, err := fr.ReadFrame()
		if err != nil {
			if errors.Is(err, io.EOF) {
				connLog.Debug("device connection closed")
				return
			}
			// Bad escape / oversized / truncated / deadline: log + drop (close).
			connLog.Warn("frame read error, dropping connection", "error", err)
			return
		}

		// ReadFrame returns the unescaped inner bytes; rebuild the framed wire bytes
		// for verbatim raw persistence (the durability anchor is the exact frame).
		rawFrame := jt808.FrameWire(inner)

		reply, res, err := s.ingest.Handle(ctx, inner, rawFrame, time.Now().UTC(), remoteAddr)

		// Open the durable session exactly once, on the first frame whose tenant
		// resolved — even if that frame's write-path later errored (the device is a
		// known, online device the moment it sends a resolvable frame). A session
		// open error logs-and-continues; it never drops the conn or blocks the ACK.
		if s.session != nil && res.Resolved && !sessionOpen {
			id, oerr := s.session.Open(ctx, res.TenantID, res.DeviceID, hostOnly(remoteAddr))
			if oerr != nil {
				connLog.Warn("session open failed", "error", oerr)
			} else {
				sessionOpen, sessTenant, sessID, sessDevice = true, res.TenantID, id, res.DeviceID
				// Bind the live conn into the per-pod routing cache the moment the
				// device is known online (GW-07 crit 3 substrate). The durable session
				// row already records this gateway's instance id; the Registry only
				// holds the unserializable, process-local socket so a future dispatcher
				// can route to it. No command dispatch happens here (Phase 5).
				if s.registry != nil {
					s.registry.Bind(res.DeviceID, conn)
				}
			}
		}
		// A best-effort per-frame Touch error (last_seen bump) is logged but never
		// changes the ACK decision.
		if res.TouchErr != nil {
			connLog.Warn("session touch failed", "error", res.TouchErr)
		}

		if err != nil {
			switch {
			case errors.Is(err, ingest.ErrUnregisteredDevice):
				connLog.Warn("dropping frame from unregistered device",
					"hex", hex.EncodeToString(inner))
				return // unregistered: drop + close, NOT persisted, NOT ACKed
			case errors.Is(err, ingest.ErrUnsupportedForWrite):
				// Decoded fine but no write-path for this message type; keep the
				// connection open for the next frame.
				connLog.Debug("no write-path for message type")
				continue
			case errors.Is(err, ingest.ErrFragmentBuffered):
				// Multi-packet fragment buffered, group not yet complete (GW-05);
				// keep the connection open and wait for the remaining fragments.
				connLog.Debug("multi-packet fragment buffered, awaiting group completion")
				continue
			default:
				connLog.Warn("ingest error, dropping frame",
					"error", err, "hex", hex.EncodeToString(inner))
				return
			}
		}

		if len(reply) > 0 {
			if _, werr := conn.Write(reply); werr != nil {
				connLog.Warn("ack write failed", "error", werr)
				return
			}
		}
	}
}
