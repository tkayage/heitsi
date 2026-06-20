package ingest

import (
	"context"
	"errors"
	"time"

	"github.com/heitsi/heitsi/services/device-gateway/internal/jt808"
)

// Sentinel errors returned by the ingest service. The TCP layer compares with
// errors.Is to decide the drop-vs-persist path.
var (
	// ErrUnregisteredDevice reports a terminal phone/serial that resolves to zero
	// rows in gateway.devices. The frame is structured-logged and dropped — NOT
	// persisted (tenant_id is NOT NULL) and NOT ACKed (CONTEXT GW-02 reconciliation).
	ErrUnregisteredDevice = errors.New("ingest: device serial not registered")
	// ErrAmbiguousDevice reports a serial resolving to multiple tenants. The global
	// UNIQUE(serial) migration (00007) makes this physically impossible; it exists
	// as a defensive sentinel for the resolution contract.
	ErrAmbiguousDevice = errors.New("ingest: device serial resolves to multiple tenants")
	// ErrUnsupportedForWrite reports a successfully-decoded frame whose message type
	// has no normalized write-path in this MVP slice (only 0x0200 location is wired;
	// register/auth/heartbeat/batch are widened in Plan 01-04).
	ErrUnsupportedForWrite = errors.New("ingest: message type has no write-path in this slice")
)

// Service orchestrates the per-message ingest write-path: decode -> resolve tenant
// (reject-if-unregistered) -> normalize -> persist (one tx) -> encode ACK. It
// depends only on the Repository and the codec (for decode + reply encode, GW-08).
type Service struct {
	repo  *Repository
	codec *jt808.Codec
}

// NewService builds an ingest Service over a Repository and a codec.
func NewService(repo *Repository, codec *jt808.Codec) *Service {
	return &Service{repo: repo, codec: codec}
}

// Handle ingests a single inbound frame's UNESCAPED inner bytes (as returned by
// jt808.FrameReader.ReadFrame). It:
//
//  1. decodes + checksum-verifies the frame (ErrChecksum on mismatch);
//  2. resolves the owning tenant by the header phone via GetDeviceBySerialAny —
//     an unregistered phone returns ErrUnregisteredDevice and nothing is persisted;
//  3. for a 0x0200 location, normalizes (BCD GMT+8 -> UTC gps_time, server
//     received_at) and persists the raw row + position row in ONE WithTenant
//     transaction (raw FIRST, RETURNING id threaded into raw_message_id);
//  4. only after that commit, encodes and returns the 0x8001 general-response ACK
//     frame (full 0x7e-framed wire bytes) for the caller to write back (GW-08).
//
// A nil reply with a non-nil error means: do not ACK. rawFrame is the exact
// escaped wire bytes received (persisted verbatim as raw_payload). serverTime is
// the receive time; remoteAddr is carried for the caller's structured logging.
func (s *Service) Handle(ctx context.Context, inner, rawFrame []byte, serverTime time.Time, remoteAddr string) (reply []byte, err error) {
	msg, err := s.codec.Decode(inner)
	if err != nil {
		// Decode/checksum failure: full bad-frame handling (persist-raw-with-
		// parse-error) is widened in 01-04; this slice does not ACK and surfaces
		// the error so the TCP layer logs + drops.
		return nil, err
	}

	rd, err := s.repo.ResolveTenant(ctx, msg.Header.Phone)
	if err != nil {
		// ErrUnregisteredDevice (or a DB error): the TCP layer logs + drops; never
		// persist a frame with no resolved tenant.
		return nil, err
	}

	// MVP slice: only 0x0200 location has a normalized write-path.
	if msg.Header.MessageID != msgIDLocation {
		return nil, ErrUnsupportedForWrite
	}

	loc, err := jt808.DecodeLocation(msg.Body)
	if err != nil {
		return nil, err
	}

	raw := rawParams(rd, msg, rawFrame, serverTime)
	pos := normalizePosition(rd, loc, serverTime)
	if err := s.repo.PersistMessage(ctx, rd.TenantID, raw, pos); err != nil {
		return nil, err // not committed -> no ACK (GW-08)
	}

	// Committed: ACK the device with a 0x8001 general response (result 0 = success).
	reply, err = s.codec.EncodeGeneralResponse(msg.Header.Phone, msg.Header.Serial, msg.Header.Serial, msg.Header.MessageID, ackSuccess)
	if err != nil {
		return nil, err
	}
	return reply, nil
}

const (
	// msgIDLocation is the JT/T 808 0x0200 location-report message id.
	msgIDLocation uint16 = 0x0200
	// ackSuccess is the 0x8001 general-response result code for success.
	ackSuccess byte = 0
)
