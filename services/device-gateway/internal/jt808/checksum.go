package jt808

// verifyChecksum validates the JT/T 808 XOR checksum over the UNESCAPED inner
// bytes of a frame (header+body+checksum, after the 0x7e flags are stripped and
// escaping is resolved). The last inner byte is the checksum: it must equal the
// XOR of every preceding byte. On success it returns the payload (header+body,
// without the checksum byte) and ok=true.
//
// Per GW-04 the XOR is computed over the UNESCAPED header+body — never over the
// escaped wire bytes — and a mismatch yields ok=false so the caller can reject
// the frame as invalid data (persisted raw with a parse-error marker, not ACKed).
func verifyChecksum(inner []byte) (payload []byte, ok bool) {
	if len(inner) < 1 {
		return nil, false
	}
	payload, want := inner[:len(inner)-1], inner[len(inner)-1]
	var x byte
	for _, b := range payload {
		x ^= b
	}
	return payload, x == want
}

// computeChecksum returns the XOR checksum byte over payload (header+body). It is
// the inverse of verifyChecksum's check and is used by the reply encoders.
func computeChecksum(payload []byte) byte {
	var x byte
	for _, b := range payload {
		x ^= b
	}
	return x
}
