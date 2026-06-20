package jt808

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestBCDTimeToUTC(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Shanghai")
	require.NoError(t, err)

	got, err := bcdTimeToUTC([]byte{0x26, 0x05, 0x07, 0x20, 0x55, 0x13}, loc)
	require.NoError(t, err)
	want := time.Date(2026, 5, 7, 12, 55, 13, 0, time.UTC)
	require.True(t, got.Equal(want), "got %s want %s", got, want)
	require.Equal(t, time.UTC, got.Location())
}

func TestBCDTimeRejectsBadDigits(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Shanghai")
	require.NoError(t, err)
	// 0xAB is not a valid BCD pair.
	_, err = bcdTimeToUTC([]byte{0xAB, 0x05, 0x07, 0x20, 0x55, 0x13}, loc)
	require.Error(t, err)
	// Wrong length.
	_, err = bcdTimeToUTC([]byte{0x26, 0x05, 0x07}, loc)
	require.Error(t, err)
}

func TestBCDPhone(t *testing.T) {
	got, err := bcdToDigits([]byte{0x01, 0x70, 0x26, 0x29, 0x31, 0x59})
	require.NoError(t, err)
	require.Equal(t, "017026293159", got)
}

func TestBCDRejectsNonBCD(t *testing.T) {
	_, err := bcdToDigits([]byte{0x0A, 0x70})
	require.Error(t, err)
}
