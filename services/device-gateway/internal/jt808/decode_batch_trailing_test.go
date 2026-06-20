package jt808

import (
	"encoding/binary"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestDecodeBatchTrailingBytes proves WR-03: a 0x0704 batch whose declared count
// is smaller than the items actually present decodes the declared items and
// records the dropped trailing bytes in Batch.TrailingBytes (observable, not an
// error), while a well-formed batch reports zero trailing bytes.
func TestDecodeBatchTrailingBytes(t *testing.T) {
	loc := &Location{
		Status: 0x000c0007, Latitude: 6753713, Longitude: 39068296,
		Altitude: 100, Speed: 0, Direction: 184,
		GpsTime: time.Date(2026, 5, 7, 12, 55, 13, 0, time.UTC),
	}
	item, err := EncodeLocationBody(loc, time.UTC)
	require.NoError(t, err)

	// Build a batch body carrying TWO length-prefixed items but declaring count=1.
	itemBlock := func() []byte {
		b := make([]byte, 0, 2+len(item))
		b = binary.BigEndian.AppendUint16(b, uint16(len(item)))
		return append(b, item...)
	}
	body := make([]byte, 0)
	body = binary.BigEndian.AppendUint16(body, 1) // count = 1 (under-reports)
	body = append(body, 0)                        // type
	body = append(body, itemBlock()...)           // item 1 (parsed)
	body = append(body, itemBlock()...)           // item 2 (trailing, dropped)

	batch, err := DecodeBatch(body)
	require.NoError(t, err)
	require.Len(t, batch.Items, 1, "only the declared count of items is parsed")
	require.Equal(t, len(itemBlock()), batch.TrailingBytes,
		"the unparsed second item is reported as trailing bytes (WR-03)")

	// A correctly-counted batch reports zero trailing bytes.
	good := make([]byte, 0)
	good = binary.BigEndian.AppendUint16(good, 1)
	good = append(good, 0)
	good = append(good, itemBlock()...)
	batch2, err := DecodeBatch(good)
	require.NoError(t, err)
	require.Equal(t, 0, batch2.TrailingBytes)
}
