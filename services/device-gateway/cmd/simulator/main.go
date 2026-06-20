// Command simulator is the JT/T 808 device simulator (SIM-01): it opens a real TCP
// connection to the gateway and sends device frames, reusing the internal/jt808
// encode path (never hand-rolling wire bytes). This MVP slice emits a single 0x0200
// location frame for a configured terminal phone and reads back the gateway's
// 0x8001 ACK; the full register→auth→location/batch/alarm/status sequence is
// widened in Plan 01-04.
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

	ack, err := SendLocation(*addr, *phone, codec.Location(), goldenLocation(), 0x015c, 5*time.Second)
	if err != nil {
		logger.Error("simulator send failed", "error", err)
		os.Exit(1)
	}
	logger.Info("received gateway ACK", "phone", *phone, "ack_hex", fmt.Sprintf("%x", ack))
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

	// Read the 0x8001 ACK via the same frame reader the gateway uses.
	fr := jt808.NewFrameReader(conn)
	inner, err := fr.ReadFrame()
	if err != nil {
		return nil, fmt.Errorf("read ack: %w", err)
	}
	return inner, nil
}

// goldenLocation builds the captured-MC105 0x0200 location values (CONTEXT golden
// vector) so a default simulator run reproduces the proven frame.
func goldenLocation() *jt808.Location {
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

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
