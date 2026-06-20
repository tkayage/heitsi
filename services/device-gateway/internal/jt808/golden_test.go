package jt808

import (
	"encoding/hex"
	"strings"
	"testing"
	"time"

	"github.com/heitsi/heitsi/services/device-gateway/internal/jt808/testdata"
	"github.com/stretchr/testify/require"
)

// parseGolden runs the full inbound path on a golden frame hex string:
// strip flags -> unescape -> verify checksum -> parse header -> return Message.
func parseGolden(t *testing.T, frameHex string) *Message {
	t.Helper()
	raw, err := hex.DecodeString(strings.TrimSpace(frameHex))
	require.NoError(t, err)
	inner, err := unescape(raw[1 : len(raw)-1])
	require.NoError(t, err)
	payload, ok := verifyChecksum(inner)
	require.True(t, ok, "golden frame checksum must verify")
	msg, err := ParseMessage(payload)
	require.NoError(t, err)
	return msg
}

func TestDecodeLocation0200Golden(t *testing.T) {
	msg := parseGolden(t, testdata.FrameLocation0200Hex)

	require.Equal(t, uint16(0x0200), msg.Header.MessageID)
	require.Equal(t, Version2013, msg.Header.Version, "MC105 uses 2013 framing (attr bit14=0)")
	require.False(t, msg.Header.Fragmented)
	require.Equal(t, uint16(46), msg.Header.BodyLength)
	require.Equal(t, "017026293159", msg.Header.Phone)
	require.Equal(t, uint16(0x015c), msg.Header.Serial)

	loc, err := DecodeLocation(msg.Body)
	require.NoError(t, err)
	require.Equal(t, int32(6753713), loc.Latitude)
	require.Equal(t, int32(39068296), loc.Longitude)
	require.Equal(t, uint16(100), loc.Altitude)
	require.Equal(t, uint16(0), loc.Speed)
	require.Equal(t, uint16(184), loc.Direction)
	require.Equal(t, uint32(0x00000000), loc.Alarm)
	require.Equal(t, uint32(0x000c0007), loc.Status)

	want := time.Date(2026, 5, 7, 12, 55, 13, 0, time.UTC)
	require.True(t, loc.GpsTime.Equal(want), "got %s want %s", loc.GpsTime, want)

	// Additional-info TLVs present in the golden frame: 0x01 mileage, 0x25, 0x30, 0x31.
	require.Contains(t, loc.AdditionalInfo, byte(0x01))
	require.Contains(t, loc.AdditionalInfo, byte(0x30))
	require.Contains(t, loc.AdditionalInfo, byte(0x31))
}

func TestVersionDetection2019Synthetic(t *testing.T) {
	// attr with bit14 set => 2019 framing (protocol-version byte + 10-byte phone).
	// Build a minimal 0x0200-id header: msgID(2) attr(2) protoVer(1) phone[10] serial(2).
	body := []byte{0x00, 0x01} // 1-byte body content (bodyLen=1) just to exercise the header
	attr := uint16(1) | (uint16(1) << 14)
	hdr := []byte{0x02, 0x00, byte(attr >> 8), byte(attr)}
	hdr = append(hdr, 0x01) // protocol version byte
	hdr = append(hdr, []byte{0x00, 0x01, 0x70, 0x26, 0x29, 0x31, 0x59, 0x00, 0x00, 0x00}...)
	hdr = append(hdr, 0x00, 0x05) // serial
	payload := append(hdr, body...)

	msg, err := ParseMessage(payload)
	require.NoError(t, err)
	require.Equal(t, Version2019, msg.Header.Version)
	require.Equal(t, uint16(0x0200), msg.Header.MessageID)
	require.Equal(t, uint16(0x0005), msg.Header.Serial)
}

func TestDecodeRegister0100Golden(t *testing.T) {
	msg := parseGolden(t, testdata.FrameRegister0100Hex)
	require.Equal(t, uint16(0x0100), msg.Header.MessageID)
	require.Equal(t, uint16(38), msg.Header.BodyLength)

	reg, err := DecodeRegister(msg.Body)
	require.NoError(t, err)
	require.Equal(t, "1702629", reg.TerminalID)
}

func TestDecodeAuth0102Golden(t *testing.T) {
	msg := parseGolden(t, testdata.FrameAuth0102Hex)
	require.Equal(t, uint16(0x0102), msg.Header.MessageID)

	auth, err := DecodeAuth(msg.Body)
	require.NoError(t, err)
	// Decoded from the ACTUAL captured frame (bodyLen 10).
	require.Equal(t, "1147794261", auth.AuthCode)
}

func TestDecodeHeartbeat0002Golden(t *testing.T) {
	msg := parseGolden(t, testdata.FrameHeartbeat0002Hex)
	require.Equal(t, uint16(0x0002), msg.Header.MessageID)
	require.Empty(t, msg.Body, "heartbeat body is empty")
	require.NoError(t, DecodeHeartbeat(msg.Body))
}

func TestDecodeBatch0704Golden(t *testing.T) {
	msg := parseGolden(t, testdata.FrameBatch0704Hex)
	require.Equal(t, uint16(0x0704), msg.Header.MessageID)

	batch, err := DecodeBatch(msg.Body)
	require.NoError(t, err)
	require.Equal(t, 5, batch.Count, "batch count must be 5")
	require.Len(t, batch.Items, 5, "must decode all 5 sub-location items via per-item length")
	// Every item is a valid location decode.
	for _, it := range batch.Items {
		require.NotZero(t, it.Latitude)
	}
}

func TestDecodeBatchRejectsTruncated(t *testing.T) {
	// A batch whose count claims more items than the body holds must error,
	// not panic (length-checked reads, Pitfall 5 / V5).
	body := []byte{0x00, 0x05, 0x01, 0x00, 0x02, 0xaa} // count 5, type 1, one tiny item
	_, err := DecodeBatch(body)
	require.Error(t, err)
}

func TestDecodeLocationRejectsShortBody(t *testing.T) {
	_, err := DecodeLocation([]byte{0x00, 0x01, 0x02})
	require.Error(t, err)
}
