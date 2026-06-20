// Command simulator is the JT/T 808 device simulator (SIM-01/SIM-02): it opens a
// real TCP connection to the gateway and drives the full device message sequence —
// register(0x0100) → auth(0x0102) → heartbeat(0x0002) → location(0x0200) → batch
// (0x0704) → alarm/status 0x0200 variants — reusing the internal/jt808 encode path
// (never hand-rolling wire bytes) and reading back each gateway reply.
//
// AI/ADAS emission is the explicit DEFERRED seam (CONTEXT Deferred Ideas): the
// simulator does NOT synthesize device_ai_event frames this phase. The AI-event
// source (ADAS/DMS TLVs vs an alarm-bit subset) is RESEARCH open question Q2, to be
// settled before the phase closes; emitAIEvents is the labelled, intentionally
// inert stub.
package main

import (
	"flag"
	"fmt"
	"log/slog"
	"net"
	"os"
	"time"

	"github.com/heitsi/heitsi/services/device-gateway/internal/jt808"
)

func main() {
	addr := flag.String("addr", envOr("GATEWAY_ADDR", "127.0.0.1:6808"), "gateway JT808 TCP host:port")
	phone := flag.String("phone", envOr("DEVICE_PHONE", "017026293159"), "terminal phone/serial (must be a registered device)")
	flag.Parse()

	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	codec, err := jt808.NewCodec()
	if err != nil {
		logger.Error("codec init failed", "error", err)
		os.Exit(1)
	}

	if err := RunSequence(*addr, *phone, codec.Location(), 10*time.Second, logger); err != nil {
		logger.Error("simulator sequence failed", "error", err)
		os.Exit(1)
	}
	logger.Info("simulator sequence complete", "phone", *phone)
}

// RunSequence drives the full SIM-02 device sequence over ONE real TCP connection:
// register → auth → heartbeat → location → batch → alarm 0x0200 → status 0x0200.
// Each send reads back the gateway's reply via the same frame reader the gateway
// uses. AI emission is deferred (emitAIEvents is an inert stub).
func RunSequence(addr, phone string, tz *time.Location, timeout time.Duration, logger *slog.Logger) error {
	conn, err := net.DialTimeout("tcp", addr, timeout)
	if err != nil {
		return fmt.Errorf("dial %s: %w", addr, err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(timeout)); err != nil {
		return fmt.Errorf("set deadline: %w", err)
	}
	fr := jt808.NewFrameReader(conn)

	steps := []struct {
		name  string
		frame func() ([]byte, error)
	}{
		{"register", func() ([]byte, error) {
			return jt808.EncodeRegisterFrame(phone, 0x015a, &jt808.Register{
				Manufacturer: "HT", Model: "MC105", TerminalID: "1702629", Plate: "0",
			})
		}},
		{"auth", func() ([]byte, error) { return jt808.EncodeAuthFrame(phone, 0x015b, "1147794261") }},
		{"heartbeat", func() ([]byte, error) { return jt808.EncodeHeartbeatFrame(phone, 0x015c) }},
		{"location", func() ([]byte, error) {
			return jt808.EncodeLocationFrame(phone, 0x015d, baseLocation(), tz)
		}},
		{"batch", func() ([]byte, error) {
			return jt808.EncodeBatchFrame(phone, 0x015e, batchOf(5), tz)
		}},
		{"alarm", func() ([]byte, error) {
			l := baseLocation()
			l.Alarm = 1 << 1 // overspeed
			return jt808.EncodeLocationFrame(phone, 0x015f, l, tz)
		}},
		{"status", func() ([]byte, error) {
			l := baseLocation()
			l.Status = (1 << 0) | (1 << 1) // ACC on + positioned
			l.AdditionalInfo = map[byte][]byte{0x30: {23}, 0x31: {18}}
			return jt808.EncodeLocationFrame(phone, 0x0160, l, tz)
		}},
	}

	for _, step := range steps {
		frame, err := step.frame()
		if err != nil {
			return fmt.Errorf("encode %s: %w", step.name, err)
		}
		if _, err := conn.Write(frame); err != nil {
			return fmt.Errorf("write %s: %w", step.name, err)
		}
		reply, err := fr.ReadFrame()
		if err != nil {
			return fmt.Errorf("read %s reply: %w", step.name, err)
		}
		if logger != nil {
			logger.Info("step ack", "step", step.name, "reply_hex", fmt.Sprintf("%x", reply))
		}
	}

	// emitAIEvents is the DEFERRED AI/ADAS seam — intentionally inert this phase.
	emitAIEvents()
	return nil
}

// SendLocation dials addr, sends a single 0x0200 location frame for phone built
// from loc (BCD timezone) and the given Location at message serial, and returns the
// raw bytes of the gateway's reply (the 0x8001 ACK). It is the reusable SIM-01
// frame-send primitive (also driven by the e2e integration test).
func SendLocation(addr, phone string, tz *time.Location, l *jt808.Location, serial uint16, timeout time.Duration) ([]byte, error) {
	frame, err := jt808.EncodeLocationFrame(phone, serial, l, tz)
	if err != nil {
		return nil, fmt.Errorf("encode 0x0200: %w", err)
	}

	conn, err := net.DialTimeout("tcp", addr, timeout)
	if err != nil {
		return nil, fmt.Errorf("dial %s: %w", addr, err)
	}
	defer conn.Close()

	_ = conn.SetDeadline(time.Now().Add(timeout))
	if _, err := conn.Write(frame); err != nil {
		return nil, fmt.Errorf("write frame: %w", err)
	}

	fr := jt808.NewFrameReader(conn)
	inner, err := fr.ReadFrame()
	if err != nil {
		return nil, fmt.Errorf("read ack: %w", err)
	}
	return inner, nil
}

// baseLocation builds the captured-MC105 0x0200 location values (CONTEXT golden
// vector) so a default simulator run reproduces the proven frame.
func baseLocation() *jt808.Location {
	return &jt808.Location{
		Alarm:     0x00000000,
		Status:    0x000c0007,
		Latitude:  6753713,
		Longitude: 39068296,
		Altitude:  100,
		Speed:     0,
		Direction: 184,
		GpsTime:   time.Date(2026, 5, 7, 12, 55, 13, 0, time.UTC),
	}
}

// batchOf builds an n-item 0x0704 batch from the base location (one raw frame ->
// N normalized position rows on the gateway).
func batchOf(n int) *jt808.Batch {
	items := make([]jt808.Location, n)
	for i := range items {
		items[i] = *baseLocation()
	}
	return &jt808.Batch{Count: n, Type: 0, Items: items}
}

// emitAIEvents is the DEFERRED AI/ADAS emission seam (SIM-02 names AI-event
// messages). It is intentionally a no-op this phase: the AI-event source mapping
// (ADAS/DMS TLVs vs an alarm-bit subset) is an open decision (RESEARCH Q2) to
// settle before the phase closes. When wired, it will emit 0x0200 variants (or a
// dedicated message id) carrying AI/ADAS signals — nothing is synthesized today.
func emitAIEvents() {
	// DEFERRED: no AI/ADAS frames synthesized this phase (PARKED). See package doc.
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
