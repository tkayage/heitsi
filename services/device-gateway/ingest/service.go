package ingest

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/heitsi/heitsi/services/device-gateway/db/sqlc"
	"github.com/heitsi/heitsi/services/device-gateway/internal/jt808"
)

// sessionToucher is the subset of *session.Service the ingest path needs: a
// best-effort per-frame last_seen_at bump. It is an interface so ingest does not
// import the session package directly (avoiding an import cycle risk) and so the
// dependency stays optional — a nil toucher disables the call.
type sessionToucher interface {
	Touch(ctx context.Context, tenantID, deviceID uuid.UUID, seenAt time.Time) error
}

// CommandCorrelator resolves an inbound device 0x0001 general-response back to the
// originating command and records the response (CMD-03). It runs on the tenant-scoped
// qtx the inbound-frame persist tx supplies (so the response correlation commits
// atomically with the raw-frame persist). command.CorrelateResponse matches this
// signature exactly; ingest references it through this func type so the ingest package
// does not import command (avoiding an import cycle) and the dependency stays optional —
// a nil correlator leaves the 0x0001 branch a persist-only no-op.
type CommandCorrelator func(ctx context.Context, qtx *sqlc.Queries, tenantID, deviceID uuid.UUID, ackSerial uint16, status *string, payload []byte) error

// HandleResult reports the tenant/device identity resolved while handling a
// frame, so the TCP layer can open a durable session exactly once (on the first
// resolvable frame) and close it on disconnect. Resolved is false when the frame
// never reached tenant resolution (decode/checksum failure before resolve).
type HandleResult struct {
	Resolved bool
	TenantID uuid.UUID
	DeviceID uuid.UUID
	// TouchErr is the (best-effort) per-frame session Touch error, if any. It is
	// surfaced for the caller to log; it never suppresses the ACK.
	TouchErr error
}

// Sentinel errors returned by the ingest service. The TCP layer compares with
// errors.Is to decide the drop-vs-persist path.
var (
	// ErrUnregisteredDevice reports a terminal phone/serial that resolves to zero
	// rows in gateway.devices. The frame is structured-logged and dropped — NOT
	// persisted (tenant_id is NOT NULL) and NOT ACKed (CONTEXT GW-02 reconciliation).
	ErrUnregisteredDevice = errors.New("ingest: device serial not registered")
	// ErrAmbiguousDevice reports a serial resolving to MORE THAN ONE device/tenant.
	// The global UNIQUE(serial) migration (00007) makes this physically impossible
	// today, but ResolveTenant checks multiplicity explicitly (the lookup is a
	// :many query) and returns this sentinel on len(rows) > 1 rather than silently
	// resolving the first arbitrary row — a real defense that would catch a
	// cross-tenant collision if the constraint were ever dropped (WR-05). The TCP
	// layer treats it like any other resolve failure: log + drop, never persist,
	// never ACK.
	ErrAmbiguousDevice = errors.New("ingest: device serial resolves to multiple tenants")
	// ErrUnsupportedForWrite reports a successfully-decoded frame whose message type
	// has no normalized write-path (telemetry handled: 0x0200 location, 0x0704
	// batch; handshake replied to without an event row).
	ErrUnsupportedForWrite = errors.New("ingest: message type has no write-path")
	// ErrFragmentBuffered reports a multi-packet (bit-13) fragment that was buffered
	// in the reassembler but did not complete its group. It is NOT an error
	// condition: the connection stays open and no ACK is sent until the group
	// completes (GW-05). The TCP layer treats it like ErrUnsupportedForWrite
	// (continue, keep the conn open).
	ErrFragmentBuffered = errors.New("ingest: multi-packet fragment buffered, group incomplete")
)

// Service orchestrates the per-message ingest write-path: decode -> resolve tenant
// (reject-if-unregistered) -> normalize -> persist (one tx) -> encode ACK. It
// depends only on the Repository, the codec (for decode + reply encode, GW-08),
// and a bounded multi-packet Reassembler (GW-05) that buffers bit-13 fragments
// until the full message body is assembled.
type Service struct {
	repo       *Repository
	codec      *jt808.Codec
	reasm      *Reassembler
	session    sessionToucher    // optional; nil disables the per-frame session Touch
	correlator CommandCorrelator // optional; nil leaves the inbound 0x0001 branch a persist-only no-op
}

// NewService builds an ingest Service over a Repository and a codec, with a
// default-bounded reassembler (real clock). Use NewServiceWithReassembler to
// inject a custom bound/TTL/clock (tests). The session toucher is wired
// separately via WithSession so existing call sites stay unchanged.
func NewService(repo *Repository, codec *jt808.Codec) *Service {
	return NewServiceWithReassembler(repo, codec,
		NewReassembler(DefaultReassemblyMaxEntries, DefaultReassemblyTTL, nil))
}

// NewServiceWithReassembler builds an ingest Service with an explicit
// Reassembler (so the bound/TTL/clock are testable).
func NewServiceWithReassembler(repo *Repository, codec *jt808.Codec, reasm *Reassembler) *Service {
	return &Service{repo: repo, codec: codec, reasm: reasm}
}

// WithSession wires the durable-session toucher so every successfully-resolved
// frame (incl. 0x0002 heartbeat) bumps last_seen_at + device_latest_state. It
// returns the receiver for fluent composition. A nil toucher leaves the call
// disabled (the ingest write-path is unchanged). The Touch is best-effort: its
// error is reported to the caller via Handle but never suppresses the ACK.
func (s *Service) WithSession(t sessionToucher) *Service {
	s.session = t
	return s
}

// WithCommandCorrelator wires the command response correlator so an inbound device
// 0x0001 general-response resolves back to its originating command and records the
// response (CMD-03). It returns the receiver for fluent composition. A nil correlator
// leaves the inbound 0x0001 branch a persist-only no-op (existing ingest tests stay
// unchanged), mirroring WithSession.
func (s *Service) WithCommandCorrelator(c CommandCorrelator) *Service {
	s.correlator = c
	return s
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
//
// The second return value (HandleResult) reports the resolved tenant/device once
// ResolveTenant succeeds, regardless of the subsequent write-path outcome, so the
// TCP layer can open a durable session on the first resolvable frame and close it
// on disconnect. It is the zero value (Resolved=false) only when the frame failed
// before tenant resolution.
func (s *Service) Handle(ctx context.Context, inner, rawFrame []byte, serverTime time.Time, remoteAddr string) (reply []byte, res HandleResult, err error) {
	msg, err := s.codec.Decode(inner)
	if err != nil {
		// Bad-checksum / undecodable frame. When the frame is at least
		// header-parseable and resolves to a known device, persist it raw with a
		// parse-error marker (GW-04 at the write-path: corrupt data is recorded but
		// NEVER ACKed and never normalized). Truly unidentifiable frames are
		// dropped by surfacing the error so the TCP layer logs + closes.
		if errors.Is(err, jt808.ErrChecksum) {
			return nil, res, s.persistParseError(ctx, inner, rawFrame, serverTime, remoteAddr, err)
		}
		return nil, res, err
	}

	rd, err := s.repo.ResolveTenant(ctx, msg.Header.Phone)
	if err != nil {
		// ErrUnregisteredDevice (or a DB error): the TCP layer logs + drops; never
		// persist a frame with no resolved tenant.
		return nil, res, err
	}
	// Tenant resolved: expose the identity to the caller for session open/close.
	res = HandleResult{Resolved: true, TenantID: rd.TenantID, DeviceID: rd.DeviceID}

	// Best-effort durable-session Touch on EVERY resolvable frame (incl. 0x0002
	// heartbeat): bump last_seen_at + refresh device_latest_state online (crit 1).
	// A Touch error is reported via res/err semantics only at the TCP layer's
	// discretion — it MUST NOT suppress the ACK or drop the connection, so we do
	// not return on it here; the persist-then-ACK invariant below is unchanged.
	if s.session != nil {
		if terr := s.session.Touch(ctx, rd.TenantID, rd.DeviceID, serverTime); terr != nil {
			res.TouchErr = terr
		}
	}

	// Handshake messages get a protocol reply but no normalized event row
	// (durable auth/session state is Phase 2): register -> 0x8100 with an auth
	// code, auth/heartbeat -> 0x8001 general response. The raw frame is STILL
	// persisted before the ACK — the database-first / persist-raw-before-ACK
	// invariant (GW-02/GW-08) applies to the whole handshake class, so a crash
	// after the ACK never loses a frame the device believes was accepted. If the
	// raw persist fails we return the error and do NOT ACK.
	switch msg.Header.MessageID {
	case msgIDRegister:
		raw := rawParams(rd, msg, rawFrame, serverTime, remoteAddr)
		if _, err := s.repo.PersistRaw(ctx, rd.TenantID, raw); err != nil {
			return nil, res, err // not persisted -> do not ACK
		}
		reply, err = s.codec.EncodeRegisterResponse(msg.Header.Phone, msg.Header.Serial, msg.Header.Serial, ackSuccess, msg.Header.Phone)
		return reply, res, err
	case msgIDAuth, msgIDHeartbeat:
		raw := rawParams(rd, msg, rawFrame, serverTime, remoteAddr)
		if _, err := s.repo.PersistRaw(ctx, rd.TenantID, raw); err != nil {
			return nil, res, err // not persisted -> do not ACK
		}
		reply, err = s.codec.EncodeGeneralResponse(msg.Header.Phone, msg.Header.Serial, msg.Header.Serial, msg.Header.MessageID, ackSuccess)
		return reply, res, err
	case msgIDGeneralResponse:
		// Inbound device 0x0001 terminal general-response (CMD-03 wiring). The body
		// layout matches EncodeGeneralResponse: ackSerial(WORD) + ackMsgID(WORD) +
		// result(BYTE). ackSerial is the platform-message serial the device is
		// answering — i.e. the dispatch_serial the dispatcher recorded.
		//
		// Database-first invariant (GW-02): persist the raw frame FIRST, and run the
		// response correlation in the SAME WithTenant tx (so the response row +
		// status flip commit atomically with the raw persist). A device 0x0001 is a
		// RESPONSE to the platform, so it gets NO 0x8001 ACK echoed back (reply=nil).
		// A nil correlator (not wired) leaves this a persist-only no-op so existing
		// ingest tests are unchanged.
		raw := rawParams(rd, msg, rawFrame, serverTime, remoteAddr)
		ackSerial, result, ok := parseGeneralResponseBody(msg.Body)
		if s.correlator == nil || !ok {
			// No correlator wired, or an unparseable/short body: persist raw only.
			if _, err := s.repo.PersistRaw(ctx, rd.TenantID, raw); err != nil {
				return nil, res, err
			}
			return nil, res, nil // a device RESPONSE is never ACKed back
		}
		status := generalResponseStatus(result)
		// response_payload is a jsonb column, so carry a small structured JSON document
		// (ack_serial + result), NOT the raw binary frame body (which is not valid UTF8/
		// JSON and would be rejected by the jsonb codec).
		respPayload := generalResponseJSON(ackSerial, result)
		if err := s.repo.PersistRawWithCorrelation(ctx, rd.TenantID, raw,
			func(ctx context.Context, qtx *sqlc.Queries) error {
				// A serial resolving to NO dispatched command is a logged no-op inside
				// the correlator (pgx.ErrNoRows -> nil), never an error that fails the frame.
				return s.correlator(ctx, qtx, rd.TenantID, rd.DeviceID, ackSerial, &status, respPayload)
			}); err != nil {
			return nil, res, err // not committed -> do not ACK
		}
		return nil, res, nil // a device RESPONSE is never ACKed back
	}

	// Multi-packet (bit-13) frames: persist THIS fragment's own wire bytes raw
	// FIRST (WR-02 — every inbound raw packet is persisted before processing, so
	// the raw anchor for a reassembled message is the complete set of fragment
	// frames, not just the final one), THEN buffer it. An incomplete group returns
	// no reply (continue, no ACK yet). When the group completes, the assembled body
	// is normalized and its events are anchored to THIS (final) fragment's raw row
	// via PersistEvents — no synthetic extra raw row is created.
	body := msg.Body
	fragmented := msg.Header.Fragmented
	var fragRawID int64
	if fragmented {
		raw := rawParams(rd, msg, rawFrame, serverTime, remoteAddr)
		id, perr := s.repo.PersistRaw(ctx, rd.TenantID, raw)
		if perr != nil {
			return nil, res, perr // fragment not persisted -> do not buffer, do not ACK
		}
		fragRawID = id
		assembled, done := s.reasm.Add(msg.Header.Phone, msg.Header.Serial, msg.Header.FragTotal, msg.Header.FragIndex, msg.Body)
		if !done {
			return nil, res, ErrFragmentBuffered
		}
		body = assembled
	}

	// Telemetry messages with a normalized write-path: 0x0200 location and 0x0704
	// batch. Build the raw row + N event rows, persist them in one tx, then ACK.
	// For a non-fragmented frame, PersistMessage writes the raw row + events
	// atomically; for a completed fragment group the raw rows already exist (one
	// per fragment) and PersistEvents links the events to the final fragment's raw.
	//
	// received_at semantics (WR-04): serverTime is the single receive timestamp
	// captured once in the TCP layer for THIS inbound frame. It is the partition key
	// (NOT NULL) and is reused for every position/alarm/status row a single message
	// produces (e.g. all N rows of a batch share one received_at). For a reassembled
	// multi-packet message it is the receive time of the COMPLETING fragment — by
	// design (the data isn't durable until the group completes), not the earlier
	// fragments' arrival times. gps_time (the device's own BCD GMT+8 time, decoded
	// to UTC) is a separate, always-valid field and is what time-routed tables key on.
	var (
		raw       = rawParams(rd, msg, rawFrame, serverTime, remoteAddr)
		positions []sqlc.InsertDevicePositionEventParams
		alarms    []sqlc.InsertDeviceAlarmEventParams
		statuses  []sqlc.InsertDeviceStatusEventParams
	)

	switch msg.Header.MessageID {
	case msgIDLocation:
		loc, derr := jt808.DecodeLocation(body)
		if derr != nil {
			return nil, res, derr
		}
		positions = append(positions, normalizePosition(rd, loc, serverTime))
		// Derive an alarm and/or status row from the 0x0200 alarm/status signs and
		// additional-info TLVs (GW-03). AI/ADAS derivation is DEFERRED (no
		// device_ai_event row) — see normalize.go's deferred seam.
		if a, ok := normalizeAlarm(rd, loc, serverTime); ok {
			alarms = append(alarms, a)
		}
		if st, ok := normalizeStatus(rd, loc, serverTime); ok {
			statuses = append(statuses, st)
		}
	case msgIDBatch:
		batch, derr := jt808.DecodeBatch(body)
		if derr != nil {
			return nil, res, derr
		}
		// One raw row -> N position rows (one per batch item), all in one tx.
		for i := range batch.Items {
			item := batch.Items[i]
			positions = append(positions, normalizePosition(rd, &item, serverTime))
		}
	default:
		return nil, res, ErrUnsupportedForWrite
	}

	if fragmented {
		// Fragment raw rows are already persisted (one per fragment); link the
		// assembled message's events to the completing fragment's raw row.
		if err := s.repo.PersistEvents(ctx, rd.TenantID, fragRawID, positions, alarms, statuses); err != nil {
			return nil, res, err // not committed -> no ACK (GW-08)
		}
	} else if err := s.repo.PersistMessage(ctx, rd.TenantID, raw, positions, alarms, statuses); err != nil {
		return nil, res, err // not committed -> no ACK (GW-08)
	}

	// Committed: ACK the device with a 0x8001 general response (result 0 = success).
	reply, err = s.codec.EncodeGeneralResponse(msg.Header.Phone, msg.Header.Serial, msg.Header.Serial, msg.Header.MessageID, ackSuccess)
	if err != nil {
		return nil, res, err
	}
	return reply, res, nil
}

// persistParseError records a bad-checksum frame raw with a parse-error marker
// when its terminal phone resolves to a known device (GW-04). It returns the
// supplied cause error so the caller does NOT ACK (a bad frame is never
// acknowledged as valid). If the frame cannot be header-parsed at all, or the
// device is unregistered, nothing is persisted and the cause is surfaced for the
// log+drop path — a frame with no resolvable tenant cannot be stored
// (device_raw_message.tenant_id is NOT NULL).
func (s *Service) persistParseError(ctx context.Context, inner, rawFrame []byte, serverTime time.Time, remoteAddr string, cause error) error {
	// Parse the header WITHOUT the checksum guarantee so we can resolve the tenant.
	// The trailing checksum byte is part of the payload here, but ParseMessage only
	// reads the header fields, so a corrupt checksum does not block header parsing.
	msg, perr := jt808.ParseMessage(inner)
	if perr != nil {
		return cause // unidentifiable: log + drop (return the original cause)
	}
	rd, rerr := s.repo.ResolveTenant(ctx, msg.Header.Phone)
	if rerr != nil {
		return cause // unregistered/unknown device: log + drop, never persist
	}
	raw := rawParams(rd, msg, rawFrame, serverTime, remoteAddr)
	pe := parseErrorMarker
	raw.MessageType = &pe // mark the raw row as a parse error (no normalized event)
	if _, err := s.repo.PersistRaw(ctx, rd.TenantID, raw); err != nil {
		return err
	}
	return cause // persisted raw, but still do NOT ACK (GW-04)
}

// parseGeneralResponseBody reads a device 0x0001 terminal general-response body:
// ackSerial(WORD) + ackMsgID(WORD) + result(BYTE). It returns the ackSerial (the
// platform-message serial the device is answering), the result byte, and ok=false for
// a body too short to carry the 5-byte fixed layout (a forged/truncated frame is a
// no-op, never a panic — V5).
func parseGeneralResponseBody(body []byte) (ackSerial uint16, result byte, ok bool) {
	if len(body) < 5 {
		return 0, 0, false
	}
	ackSerial = uint16(body[0])<<8 | uint16(body[1])
	result = body[4]
	return ackSerial, result, true
}

// generalResponseJSON builds the device_command_response.response_payload jsonb body
// for an inbound 0x0001: a small structured document carrying the answered platform
// serial and the device's result code. The raw binary frame body is NOT stored here
// (it lives in the persisted raw_message row); response_payload is a jsonb column and
// must hold valid JSON.
func generalResponseJSON(ackSerial uint16, result byte) []byte {
	return []byte(fmt.Sprintf(`{"ack_serial":%d,"result":%d}`, ackSerial, result))
}

// generalResponseStatus maps the 0x0001 result byte to a stable response_status string
// stored on device_command_response (0=success, 1=failure, 2=message error,
// 3=unsupported; anything else is "unknown").
func generalResponseStatus(result byte) string {
	switch result {
	case 0:
		return "success"
	case 1:
		return "failure"
	case 2:
		return "message_error"
	case 3:
		return "unsupported"
	default:
		return "unknown"
	}
}

const (
	// JT/T 808 inbound message ids handled by the gateway write-path.
	msgIDHeartbeat       uint16 = 0x0002
	msgIDRegister        uint16 = 0x0100
	msgIDAuth            uint16 = 0x0102
	msgIDLocation        uint16 = 0x0200
	msgIDBatch           uint16 = 0x0704
	msgIDGeneralResponse uint16 = 0x0001 // terminal general-response (command-response correlation, CMD-03)

	// ackSuccess is the 0x8001/0x8100 result code for success.
	ackSuccess byte = 0

	// parseErrorMarker is written to device_raw_message.message_type for a
	// bad-checksum frame persisted raw with no normalized event (GW-04).
	parseErrorMarker = "parse_error"
)
