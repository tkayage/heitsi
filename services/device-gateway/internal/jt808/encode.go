package jt808

import (
	"encoding/binary"
)

// encodeBCDPhone packs a decimal phone string into BCD bytes (two digits per
// byte). The string must be even-length decimal digits; otherwise ErrBadBCD.
func encodeBCDPhone(phone string) ([]byte, error) {
	if len(phone)%2 != 0 {
		return nil, ErrBadBCD
	}
	out := make([]byte, len(phone)/2)
	for i := 0; i < len(phone); i += 2 {
		hi, lo := phone[i], phone[i+1]
		if hi < '0' || hi > '9' || lo < '0' || lo > '9' {
			return nil, ErrBadBCD
		}
		out[i/2] = (hi-'0')<<4 | (lo - '0')
	}
	return out, nil
}

// frameReply builds a complete 2013-style wire frame (platform->device) from a
// reply message id, terminal phone, the platform message serial, and the body.
// It assembles header+body, appends the XOR checksum over the UNESCAPED bytes,
// escapes the result, and wraps it in 0x7e flags — the exact inverse of the
// inbound path so the encoder and decoder stay symmetric (reused by the
// simulator in later plans).
func frameReply(msgID uint16, phone string, serial uint16, body []byte) ([]byte, error) {
	bcd, err := encodeBCDPhone(phone)
	if err != nil {
		return nil, err
	}
	// Header: msgID(2) attr(2) phone(6) serial(2). Reply framing is 2013-style:
	// attribute is just the body length (bit13/bit14 clear).
	hdr := make([]byte, 4+len(bcd)+2)
	binary.BigEndian.PutUint16(hdr[0:2], msgID)
	binary.BigEndian.PutUint16(hdr[2:4], uint16(len(body))&0x03ff)
	copy(hdr[4:4+len(bcd)], bcd)
	binary.BigEndian.PutUint16(hdr[4+len(bcd):], serial)

	payload := make([]byte, 0, len(hdr)+len(body)+1)
	payload = append(payload, hdr...)
	payload = append(payload, body...)
	payload = append(payload, computeChecksum(payload))

	escaped := escape(payload)
	wire := make([]byte, 0, len(escaped)+2)
	wire = append(wire, flag)
	wire = append(wire, escaped...)
	wire = append(wire, flag)
	return wire, nil
}

// EncodeGeneralResponse builds a 0x8001 general response frame. Body layout:
// ackSerial(WORD) + ackMsgID(WORD) + result(BYTE). result: 0=success,
// 1=failure, 2=message error, 3=unsupported, 4=alarm-ack-confirm.
func EncodeGeneralResponse(phone string, serial, ackSerial, ackMsgID uint16, result byte) ([]byte, error) {
	body := make([]byte, 5)
	binary.BigEndian.PutUint16(body[0:2], ackSerial)
	binary.BigEndian.PutUint16(body[2:4], ackMsgID)
	body[4] = result
	return frameReply(0x8001, phone, serial, body)
}

// EncodeRegisterResponse builds a 0x8100 register response frame. Body layout:
// ackSerial(WORD) + result(BYTE) + authCode(string). The authCode is only
// meaningful when result==0 (success).
func EncodeRegisterResponse(phone string, serial, ackSerial uint16, result byte, authCode string) ([]byte, error) {
	body := make([]byte, 3+len(authCode))
	binary.BigEndian.PutUint16(body[0:2], ackSerial)
	body[2] = result
	copy(body[3:], authCode)
	return frameReply(0x8100, phone, serial, body)
}

// EncodeGeneralAck builds a 0x8000 platform general-ack frame with an empty body
// (used to acknowledge messages that need no structured reply).
func EncodeGeneralAck(phone string, serial uint16) ([]byte, error) {
	return frameReply(0x8000, phone, serial, nil)
}
