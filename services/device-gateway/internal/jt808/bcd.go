package jt808

import (
	"errors"
	"strconv"
	"time"
)

// ErrBadBCD reports a byte slice that is not valid packed BCD.
var ErrBadBCD = errors.New("jt808: invalid BCD")

// bcdToDigits decodes packed BCD (two decimal digits per byte) into its decimal
// string. Each nibble must be 0-9; anything else is rejected (V5 input
// validation) rather than producing garbage. Used for the terminal phone number.
func bcdToDigits(b []byte) (string, error) {
	out := make([]byte, 0, len(b)*2)
	for _, by := range b {
		hi, lo := by>>4, by&0x0f
		if hi > 9 || lo > 9 {
			return "", ErrBadBCD
		}
		out = append(out, '0'+hi, '0'+lo)
	}
	return string(out), nil
}

// bcdTimeToUTC converts a 6-byte BCD timestamp (YYMMDDhhmmss, device-local
// GMT+8) to UTC. The conversion uses the named Asia/Shanghai location (China has
// no DST) via ParseInLocation — never manual +8h arithmetic (GW-10). The 2-digit
// year is interpreted by Go's "06" layout as 20xx.
func bcdTimeToUTC(b []byte, loc *time.Location) (time.Time, error) {
	if len(b) != 6 {
		return time.Time{}, ErrBadBCD
	}
	s, err := bcdToDigits(b)
	if err != nil {
		return time.Time{}, err
	}
	// Defensive: ParseInLocation also validates ranges, but a quick numeric
	// check keeps the error path explicit.
	if _, err := strconv.Atoi(s); err != nil {
		return time.Time{}, ErrBadBCD
	}
	t, err := time.ParseInLocation("060102150405", s, loc)
	if err != nil {
		return time.Time{}, err
	}
	return t.UTC(), nil
}

// utcToBCDTime is the inverse of bcdTimeToUTC: it renders a UTC instant as the
// 6-byte BCD YYMMDDhhmmss timestamp in the device-local timezone loc (GMT+8). Used
// by the encode path (simulator/tests) so an encoded frame round-trips back through
// bcdTimeToUTC to the same UTC instant.
func utcToBCDTime(t time.Time, loc *time.Location) ([]byte, error) {
	s := t.In(loc).Format("060102150405")
	return digitsToBCD(s)
}

// digitsToBCD packs an even-length decimal string into BCD bytes (two digits per
// byte). Non-decimal or odd-length input is rejected.
func digitsToBCD(s string) ([]byte, error) {
	if len(s)%2 != 0 {
		return nil, ErrBadBCD
	}
	out := make([]byte, len(s)/2)
	for i := 0; i < len(s); i += 2 {
		hi, lo := s[i], s[i+1]
		if hi < '0' || hi > '9' || lo < '0' || lo > '9' {
			return nil, ErrBadBCD
		}
		out[i/2] = (hi-'0')<<4 | (lo - '0')
	}
	return out, nil
}
