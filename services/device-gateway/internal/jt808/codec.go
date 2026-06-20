package jt808

import (
	"errors"
	"time"
)

// ErrChecksum reports a frame whose XOR checksum does not match its payload
// (GW-04). The caller persists such a frame raw with a parse-error marker and
// does NOT ACK it as valid data.
var ErrChecksum = errors.New("jt808: checksum mismatch")

// Codec is the entry point the ingest service and the simulator use to decode
// inbound JT/T 808 frames and encode outbound replies. It loads the device-local
// Asia/Shanghai location once at construction (GW-10) so BCD timestamps convert
// to UTC without per-call lookups.
//
// The package-level Decode*/Encode* functions remain available for callers that
// do not need a constructed Codec; Codec simply binds the location and provides
// a small, stable surface for downstream plans (01-03 ingest, 01-04 simulator).
type Codec struct {
	loc *time.Location
}

// NewCodec constructs a Codec, loading the Asia/Shanghai timezone once. It errors
// only if the tzdata for Asia/Shanghai is unavailable (a distroless runtime may
// need a blank import of time/tzdata; see RESEARCH Environment Availability).
func NewCodec() (*Codec, error) {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		return nil, err
	}
	return &Codec{loc: loc}, nil
}

// Location returns the device-local timezone the codec uses for BCD->UTC.
func (c *Codec) Location() *time.Location { return c.loc }

// Decode verifies the checksum over the unescaped inner bytes of a frame (as
// returned by FrameReader.ReadFrame) and parses the message header, returning the
// header and body. A checksum mismatch returns ErrChecksum.
func (c *Codec) Decode(inner []byte) (*Message, error) {
	payload, ok := verifyChecksum(inner)
	if !ok {
		return nil, ErrChecksum
	}
	return ParseMessage(payload)
}

// EncodeGeneralResponse builds a framed 0x8001 reply (see package function).
func (c *Codec) EncodeGeneralResponse(phone string, serial, ackSerial, ackMsgID uint16, result byte) ([]byte, error) {
	return EncodeGeneralResponse(phone, serial, ackSerial, ackMsgID, result)
}

// EncodeRegisterResponse builds a framed 0x8100 reply (see package function).
func (c *Codec) EncodeRegisterResponse(phone string, serial, ackSerial uint16, result byte, authCode string) ([]byte, error) {
	return EncodeRegisterResponse(phone, serial, ackSerial, result, authCode)
}

// EncodeGeneralAck builds a framed 0x8000 reply (see package function).
func (c *Codec) EncodeGeneralAck(phone string, serial uint16) ([]byte, error) {
	return EncodeGeneralAck(phone, serial)
}
