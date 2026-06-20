package jt808

import (
	"encoding/hex"
	"strings"
	"testing"

	"github.com/heitsi/heitsi/services/device-gateway/internal/jt808/testdata"
	"github.com/stretchr/testify/require"
)

// goldenInner returns the unescaped inner bytes (between the 0x7e flags) of a
// golden frame hex string, i.e. header+body+checksum with escapes resolved.
func goldenInner(t *testing.T, frameHex string) []byte {
	t.Helper()
	raw, err := hex.DecodeString(strings.TrimSpace(frameHex))
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(raw), 2)
	require.Equal(t, byte(0x7e), raw[0])
	require.Equal(t, byte(0x7e), raw[len(raw)-1])
	inner, err := unescape(raw[1 : len(raw)-1])
	require.NoError(t, err)
	return inner
}

func TestChecksumGolden0200(t *testing.T) {
	inner := goldenInner(t, testdata.FrameLocation0200Hex)
	payload, ok := verifyChecksum(inner)
	require.True(t, ok, "golden 0x0200 checksum must verify")
	require.Equal(t, inner[:len(inner)-1], payload)

	// The computed XOR over the unescaped header+body must be exactly 0x90.
	var x byte
	for _, b := range payload {
		x ^= b
	}
	require.Equal(t, byte(0x90), x, "golden 0x0200 XOR must be 0x90")
	require.Equal(t, byte(0x90), inner[len(inner)-1], "checksum byte on the wire is 0x90")
}

func TestChecksumRejectsFlippedByte(t *testing.T) {
	inner := goldenInner(t, testdata.FrameLocation0200Hex)
	corrupt := make([]byte, len(inner))
	copy(corrupt, inner)
	corrupt[20] ^= 0x01 // flip a body byte (not the checksum byte)
	_, ok := verifyChecksum(corrupt)
	require.False(t, ok, "a flipped body byte must fail the checksum")
}

func TestChecksumByteIs0x7e(t *testing.T) {
	// Synthesize a payload whose XOR checksum byte is exactly 0x7e, then send it
	// through escape (wire) and back through unescape, and verify it still checks.
	payload := []byte{0x12, 0x34}
	var x byte
	for _, b := range payload {
		x ^= b
	}
	payload = append(payload, 0x7e^x) // make the final XOR equal 0x7e
	inner := append([]byte{}, payload...)
	inner = append(inner, 0x7e)       // checksum byte == 0x7e

	wire := escape(inner) // 0x7e in the checksum position escapes to 0x7d02
	require.Equal(t, byte(0x02), wire[len(wire)-1])
	require.Equal(t, byte(0x7d), wire[len(wire)-2])

	back, err := unescape(wire)
	require.NoError(t, err)
	require.Equal(t, byte(0x7e), back[len(back)-1], "checksum byte unescapes back to 0x7e")
	got, ok := verifyChecksum(back)
	require.True(t, ok, "checksum-byte==0x7e frame must verify after unescape")
	require.Equal(t, payload, got)
}

func TestChecksumEmptyInput(t *testing.T) {
	_, ok := verifyChecksum(nil)
	require.False(t, ok)
}
