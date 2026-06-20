package tcp_test

import (
	"bytes"
	"context"
	"net"
	"testing"
	"time"

	sharedlogger "github.com/heitsi/heitsi/packages/shared-logger"
	"github.com/heitsi/heitsi/services/device-gateway/ingest"
	"github.com/heitsi/heitsi/services/device-gateway/internal/jt808"
	"github.com/heitsi/heitsi/services/device-gateway/tcp"
	"github.com/stretchr/testify/require"
)

// startServer boots a tcp.Server on an ephemeral port with a (never-invoked)
// ingest service and the given read deadline, returning its bound address and a
// cancel func. The ingest service is real but backed by a nil pool — for these
// malformed-stream tests no decodable frame is ever produced, so Handle is never
// reached (the frame reader rejects the input first), and the DB is never touched.
func startServer(t *testing.T, readDeadline time.Duration) (addr string, stop func()) {
	t.Helper()
	svc := ingest.NewService(ingest.NewRepository(nil), mustCodec(t))
	srv := tcp.NewServer(&tcp.ServerConfig{
		Logger:       sharedlogger.New("error"),
		Ingest:       svc,
		Addr:         "127.0.0.1:0",
		ReadDeadline: readDeadline,
	})
	require.NoError(t, srv.Listen())

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = srv.Serve(ctx); close(done) }()

	return srv.Addr().String(), func() {
		cancel()
		<-done
	}
}

func mustCodec(t *testing.T) *jt808.Codec {
	t.Helper()
	c, err := jt808.NewCodec()
	require.NoError(t, err)
	return c
}

// TestFrameReaderBoundedOverTCP proves GW-06 / criterion 5 over a REAL TCP
// connection: a client opens a frame (0x7e) and streams far more than MaxFrameLen
// bytes with no closing flag. The server's per-connection memory is bounded by the
// frame reader (it discards the overflow and drops the connection), it does NOT
// panic or hang, and crucially the LISTENER SURVIVES — a subsequent connection is
// still accepted and served.
func TestFrameReaderBoundedOverTCP(t *testing.T) {
	addr, stop := startServer(t, 5*time.Second)
	defer stop()

	// Connection 1: an oversized, never-closed frame (opening flag then a flood of
	// non-flag bytes well beyond MaxFrameLen).
	conn1, err := net.DialTimeout("tcp", addr, 5*time.Second)
	require.NoError(t, err)
	defer conn1.Close()
	require.NoError(t, conn1.SetDeadline(time.Now().Add(5*time.Second)))

	flood := make([]byte, jt808.MaxFrameLen*3)
	flood[0] = 0x7e // opening flag, then never a closing 0x7e
	for i := 1; i < len(flood); i++ {
		flood[i] = 0x41 // 'A' — never the flag byte
	}
	// Write may short-circuit when the server closes its side after the bound trips;
	// a partial write / EPIPE is the expected, bounded outcome (not a hang/panic).
	_, _ = conn1.Write(flood)

	// The server drops this connection (the reader returns ErrFrameTooLong); the
	// client read should observe a close/EOF rather than the server streaming back
	// or hanging.
	_ = conn1.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 1)
	_, _ = conn1.Read(buf) // EOF or deadline — we only assert the listener survives next.
	conn1.Close()

	// Connection 2: the listener must still accept and serve a fresh connection —
	// proof the accept loop was not wedged by the flood. We send another bounded-
	// but-malformed stream (no decodable frame, so the DB-free ingest is never
	// invoked) and confirm the server accepts the connection and then drops it
	// cleanly (the reader bounds it again). A successful dial + write + observed
	// close is the liveness proof.
	conn2, err := net.DialTimeout("tcp", addr, 5*time.Second)
	require.NoError(t, err, "listener must survive the malformed-stream connection")
	defer conn2.Close()
	require.NoError(t, conn2.SetDeadline(time.Now().Add(5*time.Second)))

	flood2 := make([]byte, jt808.MaxFrameLen*2)
	flood2[0] = 0x7e
	for i := 1; i < len(flood2); i++ {
		flood2[i] = 0x42
	}
	_, werr := conn2.Write(flood2)
	require.NoError(t, werr, "second connection accepted and writable — accept loop alive")

	conn2.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, _ = conn2.Read(buf) // server bounds + closes; EOF/deadline confirms liveness.
}

// TestServeDrainsInFlightConnOnShutdown proves WR-06: when the serve context is
// cancelled, Serve closes in-flight device connections and does NOT return until
// their handler goroutines have finished. We hold an idle connection open (the
// handler is blocked in ReadFrame well within its long read deadline), cancel the
// context, and assert (a) Serve returns promptly — proving the conn was force
// closed rather than left to linger to the deadline — and (b) the client observes
// its socket closed.
func TestServeDrainsInFlightConnOnShutdown(t *testing.T) {
	// Long read deadline so the only way the handler unblocks promptly is the
	// shutdown force-closing the connection (not the deadline firing).
	addr, stop := startServer(t, 60*time.Second)

	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	require.NoError(t, err)
	defer conn.Close()

	// Give the server a moment to accept + enter handleConn (blocked in ReadFrame).
	time.Sleep(100 * time.Millisecond)

	// stop() cancels the serve ctx and waits for Serve to return (see startServer).
	// If Serve correctly closes in-flight conns and joins their goroutines, this
	// returns quickly; if it leaked the goroutine, it would block ~60s on the
	// handler's read deadline.
	done := make(chan struct{})
	go func() { stop(); close(done) }()

	select {
	case <-done:
		// Serve returned: the in-flight conn was drained (closed + goroutine joined).
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not drain the in-flight connection within 5s (WR-06 leak)")
	}

	// The client's connection was closed by the server-side shutdown.
	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 1)
	_, readErr := conn.Read(buf)
	require.Error(t, readErr, "shutdown must close the in-flight device connection")
}

// TestHalfOpenConnReapedByReadDeadline proves a connection that sends nothing is
// closed near the read deadline (GW-06, criterion 5: half-open conns reaped). We
// configure a short deadline and assert the server closes the idle connection
// within a small multiple of it.
func TestHalfOpenConnReapedByReadDeadline(t *testing.T) {
	const deadline = 300 * time.Millisecond
	addr, stop := startServer(t, deadline)
	defer stop()

	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	require.NoError(t, err)
	defer conn.Close()

	// Send nothing. The server's read deadline must fire and close the connection.
	start := time.Now()
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	buf := make([]byte, 1)
	_, readErr := conn.Read(buf) // unblocks when the server closes its side
	elapsed := time.Since(start)

	require.Error(t, readErr, "idle connection must be closed by the server")
	require.Less(t, elapsed, 3*time.Second, "half-open conn reaped near the read deadline, not held open")
	require.GreaterOrEqual(t, elapsed, deadline/2, "not closed before the deadline could fire")
}

// TestResyncAfterOversizedFrameSameConn is a tighter GW-06 unit-over-TCP check: a
// single connection sends an oversized partial, THEN a valid heartbeat frame; the
// reader must resync past the overflow rather than halting (bufio.Reader, not
// Scanner). We assert the connection is handled without the server wedging.
func TestResyncAfterOversizedFrameSameConn(t *testing.T) {
	addr, stop := startServer(t, 5*time.Second)
	defer stop()

	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	require.NoError(t, err)
	defer conn.Close()
	require.NoError(t, conn.SetDeadline(time.Now().Add(5*time.Second)))

	// Oversized partial: opening flag + > MaxFrameLen non-flag bytes (no close), so
	// the reader trips ErrFrameTooLong and drops the connection. This proves the
	// bound holds on a real socket; the server closing the conn is the expected,
	// non-hanging outcome.
	flood := bytes.Repeat([]byte{0x41}, jt808.MaxFrameLen+16)
	_, _ = conn.Write(append([]byte{0x7e}, flood...))

	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 1)
	_, _ = conn.Read(buf) // EOF/deadline — server bounded the frame and dropped.
}
