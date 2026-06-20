package jt808

import (
	"encoding/binary"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

// buildFragHeader hand-builds a minimal 2013-framing header with the subpacket
// (bit-13) flag set and the given FragTotal/FragIndex, so ParseMessage's fragment
// validation can be exercised directly (no encoder, which would refuse to emit
// degenerate metadata).
func buildFragHeader(total, index uint16) []byte {
	// attr: bit-13 (subpacket) set, body length 0.
	attr := uint16(1 << 13)
	p := make([]byte, 0, 4+6+2+4)
	p = binary.BigEndian.AppendUint16(p, 0x0704)      // msgID
	p = binary.BigEndian.AppendUint16(p, attr)        // attribute
	p = append(p, 0x01, 0x70, 0x26, 0x29, 0x31, 0x59) // 6-byte BCD phone
	p = binary.BigEndian.AppendUint16(p, 0x0042)      // serial
	p = binary.BigEndian.AppendUint16(p, total)       // FragTotal
	p = binary.BigEndian.AppendUint16(p, index)       // FragIndex
	return p
}

// TestParseMessageRejectsForgedFragTotal proves CR-01 at the codec door: a
// fragmented header declaring FragTotal = 0xFFFF (or any value past MaxFragTotal,
// or an out-of-range index) is rejected with ErrFragMetadata before any downstream
// allocation can be sized from the raw 16-bit field.
func TestParseMessageRejectsForgedFragTotal(t *testing.T) {
	cases := []struct {
		name         string
		total, index uint16
		wantErr      bool
	}{
		{"forged-max-total", 0xFFFF, 1, true},
		{"over-cap", MaxFragTotal + 1, 1, true},
		{"zero-total", 0, 1, true},
		{"index-zero", 3, 0, true},
		{"index-past-total", 3, 4, true},
		{"at-cap-valid", MaxFragTotal, 1, false},
		{"normal-valid", 3, 2, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			msg, err := ParseMessage(buildFragHeader(tc.total, tc.index))
			if tc.wantErr {
				require.Error(t, err)
				require.True(t, errors.Is(err, ErrFragMetadata),
					"forged fragment metadata must yield ErrFragMetadata, got %v", err)
				require.Nil(t, msg, "no Message (and no downstream allocation) for a rejected header")
				return
			}
			require.NoError(t, err)
			require.NotNil(t, msg)
			require.True(t, msg.Header.Fragmented)
			require.Equal(t, tc.total, msg.Header.FragTotal)
			require.Equal(t, tc.index, msg.Header.FragIndex)
		})
	}
}
