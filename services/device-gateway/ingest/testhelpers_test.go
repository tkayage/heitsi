package ingest

import "encoding/hex"

// mustHex decodes a hex string into bytes, panicking on malformed input. Used to
// build golden test vectors inline (no external file dependency).
func mustHex(s string) []byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return b
}
