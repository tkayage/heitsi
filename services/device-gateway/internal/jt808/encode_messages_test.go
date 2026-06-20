package jt808

import (
	"bytes"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const encPhone = "017026293159"

// decodeWire runs an encoded wire frame back through the frame reader + codec the
// gateway uses, returning the parsed Message.
func decodeWire(t *testing.T, wire []byte) *Message {
	t.Helper()
	c, err := NewCodec()
	require.NoError(t, err)
	fr := NewFrameReader(bytes.NewReader(wire))
	inner, err := fr.ReadFrame()
	require.NoError(t, err)
	msg, err := c.Decode(inner)
	require.NoError(t, err)
	return msg
}

// TestEncodeRegisterRoundTrip: a device-side 0x0100 register frame decodes back to
// the same register fields.
func TestEncodeRegisterRoundTrip(t *testing.T) {
	r := &Register{Province: 0, City: 0, Manufacturer: "HT", Model: "MC105", TerminalID: "1702629", PlateColor: 0, Plate: "0"}
	wire, err := EncodeRegisterFrame(encPhone, 0x015a, r)
	require.NoError(t, err)

	msg := decodeWire(t, wire)
	require.Equal(t, uint16(0x0100), msg.Header.MessageID)
	require.Equal(t, encPhone, msg.Header.Phone)
	got, err := DecodeRegister(msg.Body)
	require.NoError(t, err)
	require.Equal(t, "MC105", got.Model)
	require.Equal(t, "1702629", got.TerminalID)
}

// TestEncodeAuthRoundTrip: a device-side 0x0102 auth frame decodes back to its code.
func TestEncodeAuthRoundTrip(t *testing.T) {
	wire, err := EncodeAuthFrame(encPhone, 0x015b, "1147794261")
	require.NoError(t, err)
	msg := decodeWire(t, wire)
	require.Equal(t, uint16(0x0102), msg.Header.MessageID)
	a, err := DecodeAuth(msg.Body)
	require.NoError(t, err)
	require.Equal(t, "1147794261", a.AuthCode)
}

// TestEncodeHeartbeatRoundTrip: a device-side 0x0002 heartbeat has an empty body.
func TestEncodeHeartbeatRoundTrip(t *testing.T) {
	wire, err := EncodeHeartbeatFrame(encPhone, 0x015c)
	require.NoError(t, err)
	msg := decodeWire(t, wire)
	require.Equal(t, uint16(0x0002), msg.Header.MessageID)
	require.NoError(t, DecodeHeartbeat(msg.Body))
}

// TestEncodeBatchRoundTrip: a device-side 0x0704 batch decodes back to N items by
// count + per-item length (NOT the header body length — Pitfall 5).
func TestEncodeBatchRoundTrip(t *testing.T) {
	c, err := NewCodec()
	require.NoError(t, err)
	item := Location{
		Status: 0x000c0007, Latitude: 6753713, Longitude: 39068296,
		Altitude: 100, Direction: 184, GpsTime: time.Date(2026, 5, 7, 12, 55, 13, 0, time.UTC),
	}
	b := &Batch{Count: 5, Type: 0, Items: []Location{item, item, item, item, item}}
	wire, err := EncodeBatchFrame(encPhone, 0x015d, b, c.Location())
	require.NoError(t, err)

	msg := decodeWire(t, wire)
	require.Equal(t, uint16(0x0704), msg.Header.MessageID)
	got, err := DecodeBatch(msg.Body)
	require.NoError(t, err)
	require.Equal(t, 5, got.Count)
	require.Len(t, got.Items, 5)
	require.Equal(t, int32(6753713), got.Items[0].Latitude)
}

// TestEncodeFragmentFrameRoundTrip: a fragmented (bit-13) frame decodes back with
// the fragment metadata set, and concatenating the fragments reproduces the body.
func TestEncodeFragmentFrameRoundTrip(t *testing.T) {
	full := []byte("the-quick-brown-fox-jumps")
	const total = 3
	chunks := [][]byte{full[:9], full[9:18], full[18:]}

	var reassembled []byte
	for i := 0; i < total; i++ {
		wire, err := EncodeFragmentFrame(0x0704, encPhone, 0x0042, total, uint16(i+1), chunks[i])
		require.NoError(t, err)
		msg := decodeWire(t, wire)
		require.True(t, msg.Header.Fragmented, "bit-13 must be set")
		require.Equal(t, uint16(total), msg.Header.FragTotal)
		require.Equal(t, uint16(i+1), msg.Header.FragIndex)
		require.Equal(t, uint16(0x0042), msg.Header.Serial)
		reassembled = append(reassembled, msg.Body...)
	}
	require.Equal(t, full, reassembled)
}
