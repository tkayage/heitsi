package jt808

import (
	"encoding/binary"
	"time"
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

// EncodeLocationBody serializes a Location into the 28-byte fixed 0x0200 body
// (alarm, status, lat, lon, altitude, speed, direction, BCD time). Additional-info
// TLVs are appended verbatim. It is the inverse of DecodeLocation's fixed-field
// parse and is used by the simulator/tests to build device-side 0x0200 frames
// (no hand-rolled bytes). The GpsTime is encoded as BCD in the codec's device-local
// timezone via loc.
func EncodeLocationBody(l *Location, loc *time.Location) ([]byte, error) {
	body := make([]byte, locationFixedLen)
	binary.BigEndian.PutUint32(body[0:4], l.Alarm)
	binary.BigEndian.PutUint32(body[4:8], l.Status)
	binary.BigEndian.PutUint32(body[8:12], uint32(l.Latitude))
	binary.BigEndian.PutUint32(body[12:16], uint32(l.Longitude))
	binary.BigEndian.PutUint16(body[16:18], l.Altitude)
	binary.BigEndian.PutUint16(body[18:20], l.Speed)
	binary.BigEndian.PutUint16(body[20:22], l.Direction)
	bcd, err := utcToBCDTime(l.GpsTime, loc)
	if err != nil {
		return nil, err
	}
	copy(body[22:28], bcd)
	// Append additional-info TLVs (id, len, value) in id order is not required by
	// the protocol; emit in map-iteration order — decoders are order-agnostic.
	for id, val := range l.AdditionalInfo {
		body = append(body, id, byte(len(val)))
		body = append(body, val...)
	}
	return body, nil
}

// EncodeLocationFrame builds a complete device->platform 0x0200 location frame
// (2013 framing) for the given terminal phone and message serial, reusing the
// shared frame-assembly path (header+body+checksum, escape, 0x7e flags). This is
// the simulator's frame-send primitive (SIM-01) and doubles as an encode↔decode
// round-trip vector.
func EncodeLocationFrame(phone string, serial uint16, l *Location, loc *time.Location) ([]byte, error) {
	body, err := EncodeLocationBody(l, loc)
	if err != nil {
		return nil, err
	}
	return frameReply(0x0200, phone, serial, body)
}

// EncodeRegisterFrame builds a device->platform 0x0100 register frame (2013
// layout) for the simulator. The body mirrors DecodeRegister's fixed layout:
// province(2) city(2) manufacturer[5] model[20] terminalID[7] plateColor(1)
// plate(str). Fixed-width string fields are right-padded with NUL.
func EncodeRegisterFrame(phone string, serial uint16, r *Register) ([]byte, error) {
	const fixed = 2 + 2 + 5 + 20 + 7 + 1
	body := make([]byte, fixed, fixed+len(r.Plate))
	binary.BigEndian.PutUint16(body[0:2], r.Province)
	binary.BigEndian.PutUint16(body[2:4], r.City)
	copyPadded(body[4:9], r.Manufacturer)
	copyPadded(body[9:29], r.Model)
	copyPadded(body[29:36], r.TerminalID)
	body[36] = r.PlateColor
	body = append(body, []byte(r.Plate)...)
	return frameReply(0x0100, phone, serial, body)
}

// EncodeAuthFrame builds a device->platform 0x0102 auth frame whose body is the
// ASCII auth code (the inverse of DecodeAuth).
func EncodeAuthFrame(phone string, serial uint16, authCode string) ([]byte, error) {
	return frameReply(0x0102, phone, serial, []byte(authCode))
}

// EncodeHeartbeatFrame builds a device->platform 0x0002 heartbeat frame with an
// empty body (the inverse of DecodeHeartbeat).
func EncodeHeartbeatFrame(phone string, serial uint16) ([]byte, error) {
	return frameReply(0x0002, phone, serial, nil)
}

// EncodeBatchBody serializes a Batch into a 0x0704 batch body: count(2) + type(1)
// + count*[length(2) + 0x0200-style item]. Items reuse EncodeLocationBody, so the
// body round-trips through DecodeBatch by count + per-item length (NOT the header
// body length — Pitfall 5).
func EncodeBatchBody(b *Batch, loc *time.Location) ([]byte, error) {
	out := make([]byte, 3)
	binary.BigEndian.PutUint16(out[0:2], uint16(b.Count))
	out[2] = b.Type
	for i := range b.Items {
		item, err := EncodeLocationBody(&b.Items[i], loc)
		if err != nil {
			return nil, err
		}
		lp := make([]byte, 2)
		binary.BigEndian.PutUint16(lp, uint16(len(item)))
		out = append(out, lp...)
		out = append(out, item...)
	}
	return out, nil
}

// EncodeBatchFrame builds a device->platform 0x0704 batch-location frame.
func EncodeBatchFrame(phone string, serial uint16, b *Batch, loc *time.Location) ([]byte, error) {
	body, err := EncodeBatchBody(b, loc)
	if err != nil {
		return nil, err
	}
	return frameReply(0x0704, phone, serial, body)
}

// EncodeFragmentFrame builds a multi-packet (bit-13) frame for one fragment of a
// larger message: it sets the subpacket attribute flag and inserts the
// total(WORD)+index(WORD) fragment header after the serial, the inverse of
// ParseMessage's fragmented branch. fragBody is this fragment's slice of the full
// message body. group ties a device's fragments together (the message serial). It
// lets the simulator/tests synthesize the bit-13 path the real MC105 capture lacks
// (RESEARCH A4 / GW-05).
func EncodeFragmentFrame(msgID uint16, phone string, group, total, index uint16, fragBody []byte) ([]byte, error) {
	bcd, err := encodeBCDPhone(phone)
	if err != nil {
		return nil, err
	}
	// Attribute: body length (bits 0-9) | subpacket flag (bit 13).
	attr := uint16(len(fragBody))&0x03ff | (1 << 13)
	hdr := make([]byte, 4+len(bcd)+2+4) // msgID(2) attr(2) phone serial(2) frag(4)
	binary.BigEndian.PutUint16(hdr[0:2], msgID)
	binary.BigEndian.PutUint16(hdr[2:4], attr)
	copy(hdr[4:4+len(bcd)], bcd)
	off := 4 + len(bcd)
	binary.BigEndian.PutUint16(hdr[off:off+2], group)
	binary.BigEndian.PutUint16(hdr[off+2:off+4], total)
	binary.BigEndian.PutUint16(hdr[off+4:off+6], index)

	payload := make([]byte, 0, len(hdr)+len(fragBody)+1)
	payload = append(payload, hdr...)
	payload = append(payload, fragBody...)
	payload = append(payload, computeChecksum(payload))

	escaped := escape(payload)
	wire := make([]byte, 0, len(escaped)+2)
	wire = append(wire, flag)
	wire = append(wire, escaped...)
	wire = append(wire, flag)
	return wire, nil
}

// copyPadded copies s into dst, truncating if too long and leaving the remainder
// as the dst's existing (zero) bytes — fixed-width protocol string fields.
func copyPadded(dst []byte, s string) {
	copy(dst, s)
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

// EncodeDeviceGeneralResponse builds a DEVICE→platform 0x0001 terminal general-
// response frame (the inverse direction of the platform's 0x8001). The body layout is
// identical — ackSerial(WORD) + ackMsgID(WORD) + result(BYTE) — where ackSerial is the
// platform-message serial the device is answering. It is the simulator/test primitive
// for the command-response correlation path (CMD-03): the gateway records the
// dispatch_serial it wrote, and the device echoes it back as ackSerial here.
func EncodeDeviceGeneralResponse(phone string, serial, ackSerial, ackMsgID uint16, result byte) ([]byte, error) {
	body := make([]byte, 5)
	binary.BigEndian.PutUint16(body[0:2], ackSerial)
	binary.BigEndian.PutUint16(body[2:4], ackMsgID)
	body[4] = result
	return frameReply(0x0001, phone, serial, body)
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
