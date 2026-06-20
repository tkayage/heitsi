package jt808

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/stretchr/testify/require"
)

// decodeFramed runs a freshly-encoded wire frame back through the inbound path:
// frame reader -> unescape -> checksum verify -> header parse.
func decodeFramed(t *testing.T, wire []byte) *Message {
	t.Helper()
	fr := NewFrameReader(bytes.NewReader(wire))
	inner, err := fr.ReadFrame()
	require.NoError(t, err)
	payload, ok := verifyChecksum(inner)
	require.True(t, ok, "encoded frame must carry a valid checksum")
	msg, err := ParseMessage(payload)
	require.NoError(t, err)
	return msg
}

func TestEncodeGeneralResponse0001(t *testing.T) {
	// 0x8001 body = ackSerial(WORD) + ackMsgID(WORD) + result(BYTE).
	wire, err := EncodeGeneralResponse("017026293159", 0x0001, 0x015b, 0x0102, 0x00)
	require.NoError(t, err)
	require.Equal(t, byte(0x7e), wire[0])
	require.Equal(t, byte(0x7e), wire[len(wire)-1])

	msg := decodeFramed(t, wire)
	require.Equal(t, uint16(0x8001), msg.Header.MessageID)
	require.Equal(t, "017026293159", msg.Header.Phone)
	require.Equal(t, uint16(0x0001), msg.Header.Serial)
	require.Len(t, msg.Body, 5)
	require.Equal(t, uint16(0x015b), binary.BigEndian.Uint16(msg.Body[0:2]))
	require.Equal(t, uint16(0x0102), binary.BigEndian.Uint16(msg.Body[2:4]))
	require.Equal(t, byte(0x00), msg.Body[4])
}

func TestEncodeRegisterResponse8100(t *testing.T) {
	// 0x8100 body = ackSerial(WORD) + result(BYTE) + authCode(string).
	wire, err := EncodeRegisterResponse("017026293159", 0x0002, 0x015a, 0x00, "1147794261")
	require.NoError(t, err)

	msg := decodeFramed(t, wire)
	require.Equal(t, uint16(0x8100), msg.Header.MessageID)
	require.Equal(t, uint16(0x015a), binary.BigEndian.Uint16(msg.Body[0:2]))
	require.Equal(t, byte(0x00), msg.Body[2])
	require.Equal(t, "1147794261", string(msg.Body[3:]))
}

func TestEncodeGeneralAck8000(t *testing.T) {
	wire, err := EncodeGeneralAck("017026293159", 0x0003)
	require.NoError(t, err)
	msg := decodeFramed(t, wire)
	require.Equal(t, uint16(0x8000), msg.Header.MessageID)
	require.Equal(t, "017026293159", msg.Header.Phone)
}

func TestEncodeEscapesChecksumByte(t *testing.T) {
	// Round-trips even when the payload forces a 0x7e somewhere requiring escape.
	// Exercise a range of serials/results to hit escape-sensitive bytes.
	for s := uint16(0); s < 512; s++ {
		wire, err := EncodeGeneralResponse("017026293159", s, s, 0x0200, byte(s))
		require.NoError(t, err)
		// No raw 0x7e may appear between the flags (all escaped).
		inner := wire[1 : len(wire)-1]
		require.False(t, bytes.Contains(inner, []byte{0x7e}),
			"inner wire bytes must contain no raw 0x7e (serial %d)", s)
		msg := decodeFramed(t, wire)
		require.Equal(t, s, msg.Header.Serial)
	}
}

func TestEncodeRejectsBadPhone(t *testing.T) {
	_, err := EncodeGeneralAck("not-a-phone", 0x0001)
	require.Error(t, err)
}
