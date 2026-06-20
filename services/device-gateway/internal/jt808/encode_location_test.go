package jt808

import (
	"bytes"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestEncodeLocationFrameRoundTrip proves the device-side 0x0200 encoder is the
// inverse of the decode path: an encoded location frame, read back through the
// FrameReader + codec, yields the same header phone/serial and location values
// (including the BCD GMT+8 → UTC time). This is the encode↔decode symmetry the
// simulator and the e2e test rely on.
func TestEncodeLocationFrameRoundTrip(t *testing.T) {
	codec, err := NewCodec()
	require.NoError(t, err)

	const phone = "017026293159"
	const serial = uint16(0x015c)
	in := &Location{
		Alarm:     0x00000000,
		Status:    0x000c0007,
		Latitude:  6753713,
		Longitude: 39068296,
		Altitude:  100,
		Speed:     0,
		Direction: 184,
		GpsTime:   time.Date(2026, 5, 7, 12, 55, 13, 0, time.UTC),
	}

	wire, err := EncodeLocationFrame(phone, serial, in, codec.Location())
	require.NoError(t, err)
	require.Equal(t, byte(0x7e), wire[0])
	require.Equal(t, byte(0x7e), wire[len(wire)-1])

	// Read the frame back through the wire reader to validate flags + escaping.
	fr := NewFrameReader(bytes.NewReader(wire))
	inner, err := fr.ReadFrame()
	require.NoError(t, err)

	msg, err := codec.Decode(inner)
	require.NoError(t, err)
	require.Equal(t, uint16(0x0200), msg.Header.MessageID)
	require.Equal(t, phone, msg.Header.Phone)
	require.Equal(t, serial, msg.Header.Serial)

	got, err := DecodeLocation(msg.Body)
	require.NoError(t, err)
	require.Equal(t, int32(6753713), got.Latitude)
	require.Equal(t, int32(39068296), got.Longitude)
	require.Equal(t, uint16(100), got.Altitude)
	require.Equal(t, uint16(184), got.Direction)
	require.Equal(t, uint16(0), got.Speed)
	require.Equal(t, time.Date(2026, 5, 7, 12, 55, 13, 0, time.UTC), got.GpsTime.UTC())
}
