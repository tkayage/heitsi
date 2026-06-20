// Package testdata holds committed JT/T 808 golden frames captured from the real
// MC105 device (terminal phone 017026293159). They are copied verbatim from the
// PoC capture log so the jt808 codec tests have NO external file dependency at
// run time. Each constant is the full on-the-wire frame INCLUDING the leading and
// trailing 0x7e flags and the (escaped) XOR checksum byte.
//
// Every value asserted against these frames was re-decoded and checksum-verified
// by hand during phase research (see 01-RESEARCH.md "Code Examples"):
//   - 0x0200 location: lat 6753713, lon 39068296, alt 100, dir 184, speed 0,
//     status 0x000c0007, alarm 0x00000000, BCD time 260507205513
//     (device GMT+8) => 2026-05-07T12:55:13Z UTC, XOR checksum 0x90, version 2013.
//   - 0x0100 register: bodyLen 38, terminalID "1702629".
//   - 0x0102 auth: authCode ASCII "1147794261" (the actual captured value).
//   - 0x0002 heartbeat: empty body.
//   - 0x0704 batch: count 5, type 1, consumes exactly 255/255 body bytes via
//     per-item length prefixes.
package testdata

// FrameLocation0200Hex is the golden 0x0200 location frame (serial 0x015c).
// Between the flags it contains no 0x7d/0x7e escapes, so the unescaped inner
// bytes equal the inner wire bytes. XOR over the unescaped header+body is 0x90.
const FrameLocation0200Hex = "7e0200002e017026293159015c00000000000c000700670db1025422880064000000b8260507205513010400002d48250400000000300117310112907e"

// FrameRegister0100Hex is the golden 0x0100 register frame (bodyLen 38).
// Body layout: province(2) city(2) manufacturer[5] model[20] terminalID[7]
// plateColor(1) plate(str). terminalID decodes to ASCII "1702629".
const FrameRegister0100Hex = "7e01000026017026293159000300000000000000000000000017cef1b67c49e3b632000000d329aa099c313730323632390030327e"

// FrameAuth0102Hex is the golden 0x0102 auth frame (bodyLen 10).
// Body is the ASCII authentication code "1147794261" (the actual captured
// value; the same code is echoed in the 0x8100 register response).
const FrameAuth0102Hex = "7e0102000a017026293159000331313437373934323631107e"

// FrameHeartbeat0002Hex is the golden 0x0002 heartbeat frame (empty body).
const FrameHeartbeat0002Hex = "7e0002000001702629315900081c7e"

// FrameBatch0704Hex is the golden 0x0704 batch-location frame. The body is
// count(2)=5 + type(1)=1 + 5 sub-location items each prefixed by a 2-byte
// length. The header's 10-bit body length reads 0x0ff (255) and the body is
// exactly 255 bytes, but the batch MUST be walked by count + per-item length
// (Pitfall 5), not by the saturating header length. Item lengths are
// 46/46/46/52/52 and consume exactly 255/255 bytes.
const FrameBatch0704Hex = "7e070400ff017026293159003f000501002e00000000000c000700676dab02570fae0004000000d8260508135023010400002e7125040000000030011f310113002e00000000000c000700676dab02570fae0004000000d8260508135033010400002e7125040000000030011f310113002e00000000000c000700676dab02570fae0004000000d8260508135043010400002e7125040000000030011f310113003400000000000c000600676dab02570fae0004000000d8260508135048010400002e7125040000000030011f310114fa04000000800034000000000000000500676d9c0257102d000000000000260508215410010400002e71250400000000300100310100fa0400000040ed7e"
