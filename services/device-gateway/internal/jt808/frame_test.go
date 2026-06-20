package jt808

import (
	"bytes"
	"encoding/hex"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/heitsi/heitsi/services/device-gateway/internal/jt808/testdata"
	"github.com/stretchr/testify/require"
)

func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(strings.TrimSpace(s))
	require.NoError(t, err)
	return b
}

func TestFrameReadsGoldenFrame(t *testing.T) {
	frame := mustHex(t, testdata.FrameLocation0200Hex)
	fr := NewFrameReader(bytes.NewReader(frame))
	inner, err := fr.ReadFrame()
	require.NoError(t, err)
	// inner is the unescaped bytes between the flags (no leading/trailing 0x7e).
	require.Equal(t, frame[1:len(frame)-1], inner)

	_, err = fr.ReadFrame()
	require.ErrorIs(t, err, io.EOF)
}

func TestFrameResyncAfterGarbage(t *testing.T) {
	garbage := []byte{0x11, 0x22, 0x33, 0x44}
	frame := mustHex(t, testdata.FrameHeartbeat0002Hex)
	stream := append(append([]byte{}, garbage...), frame...)

	fr := NewFrameReader(bytes.NewReader(stream))
	inner, err := fr.ReadFrame()
	require.NoError(t, err)
	require.Equal(t, frame[1:len(frame)-1], inner, "garbage before a valid frame must be discarded")
}

func TestFrameSkipsEmptyFramesBetweenFlags(t *testing.T) {
	// Back-to-back 0x7e flags (idle fill) must not yield empty frames.
	frame := mustHex(t, testdata.FrameHeartbeat0002Hex)
	stream := append([]byte{0x7e, 0x7e, 0x7e}, frame...)
	fr := NewFrameReader(bytes.NewReader(stream))
	inner, err := fr.ReadFrame()
	require.NoError(t, err)
	require.Equal(t, frame[1:len(frame)-1], inner)
}

func TestFrameMaxLenBoundedNoFlag(t *testing.T) {
	// A stream that opens a frame and never closes it must be bounded by
	// MaxFrameLen: ReadFrame returns ErrFrameTooLong (bounded), not OOM/panic.
	big := make([]byte, MaxFrameLen+4096)
	for i := range big {
		big[i] = 0x42 // never 0x7e
	}
	stream := append([]byte{0x7e}, big...)
	fr := NewFrameReader(bytes.NewReader(stream))
	_, err := fr.ReadFrame()
	require.ErrorIs(t, err, ErrFrameTooLong)
}

func TestFrameResyncAfterOversizedFrame(t *testing.T) {
	// Oversized partial (>MaxFrameLen, no closing flag) followed by a valid frame:
	// the reader discards the overflow and resyncs to the next valid 0x7e frame.
	oversized := make([]byte, MaxFrameLen+10)
	for i := range oversized {
		oversized[i] = 0x55
	}
	good := mustHex(t, testdata.FrameHeartbeat0002Hex)
	// 0x7e opens an oversized frame; the next 0x7e begins the good frame.
	stream := append([]byte{0x7e}, oversized...)
	stream = append(stream, good...)

	fr := NewFrameReader(bytes.NewReader(stream))
	_, err := fr.ReadFrame()
	require.ErrorIs(t, err, ErrFrameTooLong, "first read reports the oversized frame")

	inner, err := fr.ReadFrame()
	require.NoError(t, err, "reader must resync to the next valid frame")
	require.Equal(t, good[1:len(good)-1], inner)
}

func TestFrameRejectsBadEscape(t *testing.T) {
	// A frame whose inner bytes contain an invalid escape sequence is rejected
	// without panic; the reader can still be used afterwards.
	bad := []byte{0x7e, 0x01, 0x7d, 0x09, 0x02, 0x7e}
	good := mustHex(t, testdata.FrameHeartbeat0002Hex)
	stream := append(bad, good...)
	fr := NewFrameReader(bytes.NewReader(stream))

	_, err := fr.ReadFrame()
	require.Error(t, err)
	require.False(t, errors.Is(err, io.EOF))

	inner, err := fr.ReadFrame()
	require.NoError(t, err)
	require.Equal(t, good[1:len(good)-1], inner)
}
