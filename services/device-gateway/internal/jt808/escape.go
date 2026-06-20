// Package jt808 is a fresh, byte-level codec for the JT/T 808 vehicle-telemetry
// protocol spoken by MC105 in-vehicle devices. It handles 0x7e frame delimiting,
// 0x7d/0x7e escaping, XOR checksum verification over the unescaped payload,
// version detection (2013 primary, 2019 structural), BCD helpers, and the
// per-message decoders/reply encoders the heitsi gateway needs.
//
// The package is pure bytes: no database, no tenant context, no network. Every
// decoder is proven against committed golden vectors captured from a real MC105
// device so protocol bugs are caught before they reach the ingest write-path.
package jt808

import "errors"

// ErrBadEscape reports a malformed 0x7d escape sequence on the wire.
var ErrBadEscape = errors.New("jt808: malformed escape sequence")

// escape encodes the inner payload for the wire: 0x7e -> 0x7d 0x02 and
// 0x7d -> 0x7d 0x01. It operates only on the bytes BETWEEN the 0x7e frame
// flags; the flags themselves are never escaped.
func escape(in []byte) []byte {
	// Worst case every byte expands to two bytes.
	out := make([]byte, 0, len(in)+len(in)/8+1)
	for _, b := range in {
		switch b {
		case 0x7e:
			out = append(out, 0x7d, 0x02)
		case 0x7d:
			out = append(out, 0x7d, 0x01)
		default:
			out = append(out, b)
		}
	}
	return out
}

// unescape reverses escape on the inner bytes of a frame (already split on the
// raw 0x7e flags): 0x7d 0x02 -> 0x7e and 0x7d 0x01 -> 0x7d. A 0x7d that is not
// followed by 0x01 or 0x02 — including a trailing 0x7d — is rejected with
// ErrBadEscape rather than silently mangling the frame.
func unescape(in []byte) ([]byte, error) {
	out := make([]byte, 0, len(in))
	for i := 0; i < len(in); i++ {
		b := in[i]
		if b != 0x7d {
			out = append(out, b)
			continue
		}
		if i+1 >= len(in) {
			return nil, ErrBadEscape
		}
		switch in[i+1] {
		case 0x01:
			out = append(out, 0x7d)
		case 0x02:
			out = append(out, 0x7e)
		default:
			return nil, ErrBadEscape
		}
		i++
	}
	return out, nil
}
