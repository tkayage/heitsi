package jt808

import (
	"encoding/binary"
	"errors"
)

// Version identifies the JT/T 808 framing edition, detected from body-attribute
// bit 14 ("version identity"). The MC105 always uses 2013 framing.
type Version uint8

const (
	// Version2013 framing: 6-byte BCD phone, no protocol-version byte after the
	// body attribute. 2011 is structurally identical for our purposes.
	Version2013 Version = iota
	// Version2019 framing: a protocol-version byte follows the attribute and the
	// phone is 10 BCD bytes.
	Version2019
)

// ErrShortHeader reports a payload too short to contain a full message header.
var ErrShortHeader = errors.New("jt808: payload shorter than header")

// ErrFragMetadata reports a fragmented (bit-13) header whose fragment metadata is
// implausible: FragTotal is zero or exceeds MaxFragTotal, or FragIndex is outside
// [1, FragTotal]. A legitimate JT/T 808 multi-packet message never approaches
// MaxFragTotal fragments (the 10-bit per-fragment body length saturates at 1023
// bytes; even a multi-MB transfer is a few hundred fragments). Rejecting at the
// codec door means the reassembler never allocates a slice sized from an
// attacker-controlled 16-bit field (CR-01 / GW-05 / T-01-13 DoS).
var ErrFragMetadata = errors.New("jt808: implausible fragment metadata")

// MaxFragTotal bounds the declared total-fragment count a multi-packet message may
// claim. 256 * ~1KB fragments is far larger than any real JT808 message yet caps
// the reassembler's per-group index allocation at a trivial size.
const MaxFragTotal = 256

// Header is a decoded JT/T 808 message header.
type Header struct {
	MessageID  uint16
	Attribute  uint16
	Version    Version
	Fragmented bool   // body-attr bit 13: subpacket flag
	BodyLength uint16 // body-attr bits 0-9 (10-bit; saturates at 1023 — see Pitfall 5)
	Phone      string // BCD terminal phone number
	Serial     uint16 // message serial number
	FragTotal  uint16 // total packets (only when Fragmented)
	FragIndex  uint16 // 1-based packet index (only when Fragmented)
}

// Message is a parsed header plus its (still-encoded) body bytes.
type Message struct {
	Header Header
	Body   []byte
}

// ParseMessage parses the header from the checksum-verified payload (header+body,
// without the trailing checksum byte) and returns it alongside the body slice.
// Every field read is length-checked so a truncated or forged header cannot index
// past the slice (V5 / T-01-03).
func ParseMessage(payload []byte) (*Message, error) {
	// msgID(2) + attr(2) minimum.
	if len(payload) < 4 {
		return nil, ErrShortHeader
	}
	var h Header
	h.MessageID = binary.BigEndian.Uint16(payload[0:2])
	h.Attribute = binary.BigEndian.Uint16(payload[2:4])
	h.BodyLength = h.Attribute & 0x03ff
	h.Fragmented = h.Attribute&(1<<13) != 0

	off := 4
	phoneLen := 6
	if h.Attribute&(1<<14) != 0 {
		h.Version = Version2019
		phoneLen = 10
		// Protocol-version byte follows the attribute in 2019 framing.
		if len(payload) < off+1 {
			return nil, ErrShortHeader
		}
		off++
	} else {
		h.Version = Version2013
	}

	// phone(phoneLen) + serial(2).
	if len(payload) < off+phoneLen+2 {
		return nil, ErrShortHeader
	}
	phone, err := bcdToDigits(payload[off : off+phoneLen])
	if err != nil {
		return nil, err
	}
	h.Phone = phone
	off += phoneLen
	h.Serial = binary.BigEndian.Uint16(payload[off : off+2])
	off += 2

	if h.Fragmented {
		if len(payload) < off+4 {
			return nil, ErrShortHeader
		}
		h.FragTotal = binary.BigEndian.Uint16(payload[off : off+2])
		h.FragIndex = binary.BigEndian.Uint16(payload[off+2 : off+4])
		off += 4
		// Reject implausible fragment metadata at the door so no downstream code
		// (the reassembler in particular) ever sizes an allocation from the raw,
		// attacker-controlled 16-bit FragTotal field (CR-01).
		if h.FragTotal == 0 || h.FragTotal > MaxFragTotal ||
			h.FragIndex < 1 || h.FragIndex > h.FragTotal {
			return nil, ErrFragMetadata
		}
	}

	if off > len(payload) {
		return nil, ErrShortHeader
	}
	return &Message{Header: h, Body: payload[off:]}, nil
}
