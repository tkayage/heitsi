package jt808

import (
	"bytes"
	"encoding/hex"
	"strings"
	"testing"
	"time"

	"github.com/heitsi/heitsi/services/device-gateway/internal/jt808/testdata"
	"github.com/stretchr/testify/require"
)

func TestCodecDecodeGoldenLocation(t *testing.T) {
	c, err := NewCodec()
	require.NoError(t, err)

	raw, err := hex.DecodeString(strings.TrimSpace(testdata.FrameLocation0200Hex))
	require.NoError(t, err)
	fr := NewFrameReader(bytes.NewReader(raw))
	inner, err := fr.ReadFrame()
	require.NoError(t, err)

	msg, err := c.Decode(inner)
	require.NoError(t, err)
	require.Equal(t, uint16(0x0200), msg.Header.MessageID)

	loc, err := DecodeLocation(msg.Body)
	require.NoError(t, err)
	require.Equal(t, int32(6753713), loc.Latitude)
	want := time.Date(2026, 5, 7, 12, 55, 13, 0, time.UTC)
	require.True(t, loc.GpsTime.Equal(want))
}

func TestCodecDecodeRejectsBadChecksum(t *testing.T) {
	c, err := NewCodec()
	require.NoError(t, err)
	raw, err := hex.DecodeString(strings.TrimSpace(testdata.FrameLocation0200Hex))
	require.NoError(t, err)
	fr := NewFrameReader(bytes.NewReader(raw))
	inner, err := fr.ReadFrame()
	require.NoError(t, err)
	inner[15] ^= 0x01 // corrupt a body byte
	_, err = c.Decode(inner)
	require.ErrorIs(t, err, ErrChecksum)
}

func TestCodecEncodeRoundTrip(t *testing.T) {
	c, err := NewCodec()
	require.NoError(t, err)
	wire, err := c.EncodeRegisterResponse("017026293159", 0x0002, 0x015a, 0x00, "1147794261")
	require.NoError(t, err)

	fr := NewFrameReader(bytes.NewReader(wire))
	inner, err := fr.ReadFrame()
	require.NoError(t, err)
	msg, err := c.Decode(inner)
	require.NoError(t, err)
	require.Equal(t, uint16(0x8100), msg.Header.MessageID)
}
