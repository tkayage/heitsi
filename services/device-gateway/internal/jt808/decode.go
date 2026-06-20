package jt808

import (
	"encoding/binary"
	"errors"
	"strings"
	"sync"
	"time"
)

// ErrShortBody reports a body too short for the message it claims to be.
var ErrShortBody = errors.New("jt808: body shorter than expected")

// ErrBatchOverrun reports a 0x0704 batch whose declared count/item lengths run
// past the actual body extent (forged/truncated batch — Pitfall 5 / T-01-03).
var ErrBatchOverrun = errors.New("jt808: batch item runs past body")

// shanghai is the device-local timezone (GMT+8, no DST), loaded once. It backs
// the package-level decoders; the Codec type (codec.go) loads its own copy at
// construction for callers that prefer an explicit dependency.
var (
	shanghaiOnce sync.Once
	shanghaiLoc  *time.Location
	shanghaiErr  error
)

func shanghai() (*time.Location, error) {
	shanghaiOnce.Do(func() {
		shanghaiLoc, shanghaiErr = time.LoadLocation("Asia/Shanghai")
	})
	return shanghaiLoc, shanghaiErr
}

// Location is a decoded 0x0200 location report (also the shape of each 0x0704
// batch sub-item). Latitude/Longitude are in 1e-6 degree units as on the wire.
type Location struct {
	Alarm     uint32
	Status    uint32
	Latitude  int32
	Longitude int32
	Altitude  uint16
	Speed     uint16 // 0.1 km/h units
	Direction uint16 // degrees, north=0
	GpsTime   time.Time
	// AdditionalInfo holds the raw additional-information TLVs keyed by their
	// 1-byte id. The ingest layer derives alarm/status/AI rows from Status,
	// Alarm and these TLVs (AI derivation is DEFERRED this phase — the hooks are
	// present, nothing is emitted).
	AdditionalInfo map[byte][]byte
}

const locationFixedLen = 4 + 4 + 4 + 4 + 2 + 2 + 2 + 6 // 28 bytes before TLVs

// DecodeLocation decodes a 0x0200 location body. Every field is length-checked.
func DecodeLocation(body []byte) (*Location, error) {
	if len(body) < locationFixedLen {
		return nil, ErrShortBody
	}
	loc, err := shanghai()
	if err != nil {
		return nil, err
	}
	var l Location
	l.Alarm = binary.BigEndian.Uint32(body[0:4])
	l.Status = binary.BigEndian.Uint32(body[4:8])
	l.Latitude = int32(binary.BigEndian.Uint32(body[8:12]))
	l.Longitude = int32(binary.BigEndian.Uint32(body[12:16]))
	l.Altitude = binary.BigEndian.Uint16(body[16:18])
	l.Speed = binary.BigEndian.Uint16(body[18:20])
	l.Direction = binary.BigEndian.Uint16(body[20:22])

	t, err := bcdTimeToUTC(body[22:28], loc)
	if err != nil {
		return nil, err
	}
	l.GpsTime = t

	l.AdditionalInfo = parseTLVs(body[locationFixedLen:])
	return &l, nil
}

// parseTLVs walks the additional-information items (id(1) len(1) value[len]).
// Malformed/truncated trailing items are ignored rather than panicking — the
// fixed location fields are already decoded and the TLVs are advisory. This
// keeps the decode-hook path ready (Status/Alarm/TLVs) without emitting AI rows.
func parseTLVs(b []byte) map[byte][]byte {
	out := make(map[byte][]byte)
	for i := 0; i+2 <= len(b); {
		id := b[i]
		n := int(b[i+1])
		start := i + 2
		if start+n > len(b) {
			break // truncated value: stop, do not over-read
		}
		val := make([]byte, n)
		copy(val, b[start:start+n])
		out[id] = val
		i = start + n
	}
	return out
}

// Register is a decoded 0x0100 terminal-registration body.
type Register struct {
	Province     uint16
	City         uint16
	Manufacturer string
	Model        string
	TerminalID   string
	PlateColor   byte
	Plate        string
}

// DecodeRegister decodes a 0x0100 register body (2013 layout):
// province(2) city(2) manufacturer[5] model[20] terminalID[7] plateColor(1) plate(str).
func DecodeRegister(body []byte) (*Register, error) {
	const fixed = 2 + 2 + 5 + 20 + 7 + 1
	if len(body) < fixed {
		return nil, ErrShortBody
	}
	r := &Register{
		Province:     binary.BigEndian.Uint16(body[0:2]),
		City:         binary.BigEndian.Uint16(body[2:4]),
		Manufacturer: trimASCII(body[4:9]),
		Model:        trimASCII(body[9:29]),
		TerminalID:   trimASCII(body[29:36]),
		PlateColor:   body[36],
		Plate:        trimASCII(body[37:]),
	}
	return r, nil
}

// Auth is a decoded 0x0102 authentication body.
type Auth struct {
	AuthCode string
}

// DecodeAuth decodes a 0x0102 auth body: the entire body is the ASCII auth code.
func DecodeAuth(body []byte) (*Auth, error) {
	return &Auth{AuthCode: trimASCII(body)}, nil
}

// DecodeHeartbeat validates a 0x0002 heartbeat: the body must be empty.
func DecodeHeartbeat(body []byte) error {
	if len(body) != 0 {
		return ErrShortBody
	}
	return nil
}

// Batch is a decoded 0x0704 batch-location body.
type Batch struct {
	Count int
	Type  byte // 0 = normal, 1 = blind-spot supplement
	Items []Location
	// TrailingBytes is the number of unparsed bytes left after the declared count
	// of items was consumed (off != len(body)). It is normally 0; a non-zero value
	// means the device declared FEWER items than the body actually carried, so the
	// trailing data was silently dropped (a possible device/codec drift). It is
	// surfaced (not an error) so callers can log it and make the silent data loss
	// observable (WR-03).
	TrailingBytes int
}

// DecodeBatch decodes a 0x0704 batch: count(2) + type(1) + count*[length(2) +
// 0x0200-style item]. It is walked by the body's own count and per-item length
// prefixes — NOT the header's 10-bit body length, which saturates at 1023
// (Pitfall 5). Item lengths are bounded against the real body extent so a forged
// count/length cannot over-read (T-01-03). Trailing bytes beyond the declared
// count are not an error (a device under-reporting count) but are recorded in
// Batch.TrailingBytes so the caller can observe the dropped data (WR-03).
func DecodeBatch(body []byte) (*Batch, error) {
	if len(body) < 3 {
		return nil, ErrShortBody
	}
	count := int(binary.BigEndian.Uint16(body[0:2]))
	b := &Batch{Count: count, Type: body[2]}
	off := 3
	for i := 0; i < count; i++ {
		if off+2 > len(body) {
			return nil, ErrBatchOverrun
		}
		n := int(binary.BigEndian.Uint16(body[off : off+2]))
		off += 2
		if off+n > len(body) {
			return nil, ErrBatchOverrun
		}
		item, err := DecodeLocation(body[off : off+n])
		if err != nil {
			return nil, err
		}
		b.Items = append(b.Items, *item)
		off += n
	}
	// Trailing bytes beyond the declared count: the device reported fewer items
	// than the body carried. Record (don't reject) so the caller can log the drift.
	if off != len(body) {
		b.TrailingBytes = len(body) - off
	}
	return b, nil
}

// trimASCII renders a fixed-width protocol field as a string, trimming trailing
// NULs and spaces (device padding) and any leading NULs.
func trimASCII(b []byte) string {
	return strings.Trim(string(b), "\x00 ")
}
