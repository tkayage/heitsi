package jt808

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestEscapeRoundtrip(t *testing.T) {
	cases := [][]byte{
		{},
		{0x00},
		{0x7e},
		{0x7d},
		{0x7d, 0x7e},
		{0x7e, 0x7d, 0x7e, 0x7d},
		{0x01, 0x02, 0x7e, 0x03, 0x7d, 0x04},
		bytes.Repeat([]byte{0x7e}, 64),
		bytes.Repeat([]byte{0x7d}, 64),
	}
	for _, in := range cases {
		got, err := unescape(escape(in))
		require.NoError(t, err)
		require.Equal(t, in, got, "unescape(escape(x)) must equal x")
	}
}

func TestEscapeMapping(t *testing.T) {
	// 0x7e -> 0x7d 0x02, 0x7d -> 0x7d 0x01.
	require.Equal(t, []byte{0x7d, 0x02}, escape([]byte{0x7e}))
	require.Equal(t, []byte{0x7d, 0x01}, escape([]byte{0x7d}))
	// A checksum byte of 0x7e round-trips through the wire as 0x7d02.
	wire := escape([]byte{0x12, 0x34, 0x7e})
	require.Equal(t, []byte{0x12, 0x34, 0x7d, 0x02}, wire)
	got, err := unescape(wire)
	require.NoError(t, err)
	require.Equal(t, []byte{0x12, 0x34, 0x7e}, got)
	require.Equal(t, byte(0x7e), got[len(got)-1])
}

func TestUnescapeRejectsBadSequences(t *testing.T) {
	// A trailing 0x7d with no following byte is malformed.
	_, err := unescape([]byte{0x01, 0x7d})
	require.Error(t, err)
	// 0x7d followed by an unexpected byte is malformed.
	_, err = unescape([]byte{0x7d, 0x09})
	require.Error(t, err)
}
