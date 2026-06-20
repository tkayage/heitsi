package jt808

import (
	"bufio"
	"errors"
	"io"
)

// MaxFrameLen bounds the number of wire (escaped) bytes accumulated between two
// 0x7e flags. A stream that opens a frame and never closes it — or an oversized
// frame — is capped here so a malicious or broken device cannot drive unbounded
// memory growth (GW-06). ~64 KiB comfortably exceeds any legitimate JT/T 808
// frame (the 10-bit body length saturates at 1023 bytes; even batched 0x0704
// frames stay well under this bound).
const MaxFrameLen = 64 * 1024

// flag is the JT/T 808 frame delimiter byte.
const flag = 0x7e

// ErrFrameTooLong is returned by ReadFrame when accumulated wire bytes between
// flags exceed MaxFrameLen. The oversized partial is discarded and the reader
// resyncs to the next 0x7e on the subsequent ReadFrame call — it does NOT halt.
var ErrFrameTooLong = errors.New("jt808: frame exceeds MaxFrameLen")

// FrameReader extracts JT/T 808 frames from a byte stream. It is built on a
// manual bufio.Reader loop — deliberately NOT the stdlib token scanner, which
// returns ErrTooLong on an oversized token and then halts permanently, unable to
// resync to the next delimiter (failing GW-06). This reader instead discards the
// overflow and keeps scanning for the next valid frame.
type FrameReader struct {
	r *bufio.Reader
}

// NewFrameReader wraps an io.Reader (typically a net.Conn) with frame framing.
func NewFrameReader(r io.Reader) *FrameReader {
	return &FrameReader{r: bufio.NewReaderSize(r, 4096)}
}

// ReadFrame returns the next frame's UNESCAPED inner bytes (header+body+checksum,
// with the 0x7e flags stripped and 0x7d escaping resolved). It:
//
//   - skips leading garbage and idle 0x7e fill bytes, resyncing on the opening flag;
//   - bounds the accumulated wire bytes by MaxFrameLen, returning ErrFrameTooLong
//     (and discarding the overflow) rather than growing without limit;
//   - returns ErrBadEscape if the inner bytes contain a malformed escape, without
//     consuming the rest of the stream — the next ReadFrame can still resync;
//   - returns io.EOF only when the stream ends with no further frame.
//
// The returned slice excludes the 0x7e flags. Checksum verification is the
// caller's responsibility (see verifyChecksum).
func (fr *FrameReader) ReadFrame() ([]byte, error) {
	// Phase 1: scan to an opening flag, discarding any preceding garbage.
	if err := fr.syncToFlag(); err != nil {
		return nil, err
	}

	// Phase 2: accumulate wire bytes until the closing flag, bounded by MaxFrameLen.
	buf := make([]byte, 0, 256)
	for {
		b, err := fr.r.ReadByte()
		if err != nil {
			if errors.Is(err, io.EOF) && len(buf) == 0 {
				return nil, io.EOF
			}
			// Truncated frame at EOF (or read error) with partial data: surface
			// it as an error so the caller does not treat junk as a valid frame.
			if errors.Is(err, io.EOF) {
				return nil, io.ErrUnexpectedEOF
			}
			return nil, err
		}

		if b == flag {
			if len(buf) == 0 {
				// Consecutive flags (idle fill / opening flag of the next frame);
				// keep scanning for real content.
				continue
			}
			// Closing flag: unescape the inner bytes.
			inner, uerr := unescape(buf)
			if uerr != nil {
				return nil, uerr
			}
			return inner, nil
		}

		if len(buf) >= MaxFrameLen {
			// Overflow: discard the partial and resync to the next flag so the
			// connection keeps working (GW-06). Do not panic, do not grow.
			fr.discardToFlag()
			return nil, ErrFrameTooLong
		}
		buf = append(buf, b)
	}
}

// FrameWire reconstructs the full on-wire frame from a frame's UNESCAPED inner
// bytes (as returned by ReadFrame): it re-escapes the inner bytes and wraps them
// in the 0x7e flags. It is the inverse of ReadFrame's unescape step, used by the
// ingest layer to persist the exact wire bytes as the durability anchor when only
// the unescaped inner slice is in hand.
func FrameWire(inner []byte) []byte {
	escaped := escape(inner)
	wire := make([]byte, 0, len(escaped)+2)
	wire = append(wire, flag)
	wire = append(wire, escaped...)
	wire = append(wire, flag)
	return wire
}

// syncToFlag advances the reader to (and consumes) the next opening 0x7e flag,
// discarding any non-flag bytes before it.
func (fr *FrameReader) syncToFlag() error {
	for {
		b, err := fr.r.ReadByte()
		if err != nil {
			return err
		}
		if b == flag {
			return nil
		}
		// non-flag byte before any frame: discard (resync past garbage).
	}
}

// discardToFlag consumes bytes up to BUT NOT INCLUDING the next 0x7e, leaving
// that flag in the buffer so the subsequent ReadFrame's syncToFlag consumes it
// as the opening flag of the next frame. EOF is swallowed; the next ReadFrame
// will report it.
func (fr *FrameReader) discardToFlag() {
	for {
		b, err := fr.r.ReadByte()
		if err != nil {
			return
		}
		if b == flag {
			// Put the flag back so it opens the next frame.
			_ = fr.r.UnreadByte()
			return
		}
	}
}
