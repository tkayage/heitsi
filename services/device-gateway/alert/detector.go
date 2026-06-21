// Package alert is the Alert consumer's event-driven detection + lifecycle. It binds
// a durable pull consumer to telemetry.alarm/position/status.created on HEITSI_EVENTS
// and, per event, runs the pure detectors here (overspeed-sustained / ignition-
// transition / SOS), opens or keeps an alert through a new→acknowledged→resolved
// lifecycle (lifecycle.go), and writes a notification_request per matched
// severity→channel rule (notification.go). SOS is the HIGHEST priority and is NEVER
// dropped by any dedup/debounce/poison path (ALR-03, threat T-04-09).
//
// The detectors in this file are a PURE state machine (no DB, no I/O) so they
// unit-test under -short; the lifecycle/notification effects (handler.go) run on the
// tenant-scoped qtx the shared consumer spine supplies.
//
// ALR-06 (AI/ADAS-DMS alarm ingestion) is DEFERRED: only the alert_source schema
// seam exists (migration 00013, default 'telemetry'). NO AI detector is built here —
// a future 'ai' source plugs in by adding a subject binding + a detector method.
package alert

import (
	"encoding/json"
	"strings"
	"time"

	events "github.com/heitsi/heitsi/packages/shared-events"
)

// Alert types this phase emits (all NON-AI). The string is stored verbatim in
// read_model.alert.alert_type and feeds the non-SOS open-alert dedupe index.
const (
	AlertTypeOverspeed = "overspeed"
	AlertTypeIgnition  = "ignition"
	AlertTypeSOS       = "sos"
	// Absence-of-event / status-backstop alert types produced by the OfflineSweeper
	// (plan 04-04, ALR-04 / ALR-05) rather than the event-driven detectors above.
	// They are deterministic (non-SOS) types, so they go through UpsertOpenAlert and
	// keep a single open row per (tenant, vehicle, alert_type) — a device that stays
	// offline / gps-lost / net-lost across many sweep ticks does not pile up rows.
	AlertTypeDeviceOffline = "device_offline"
	AlertTypeGPSLost       = "gps_lost"
	AlertTypeNetworkLost   = "network_lost"
)

// Severities (highest→lowest). SOS is always "critical".
const (
	SeverityCritical = "critical"
	SeverityHigh     = "high"
	SeverityWarning  = "warning"
	SeverityInfo     = "info"
)

// alertSourceTelemetry is the only source wired this phase (the ALR-06 AI seam is a
// schema column default, not a code path).
const alertSourceTelemetry = "telemetry"

// Default detector thresholds (operator-tunable via cmd/alert config).
const (
	defaultOverspeedLimitKmh    = 100.0
	defaultOverspeedSustain     = 10 * time.Second
)

// IsSOS is the pinned SOS predicate (RESEARCH Open Q1, resolved at
// ingest/normalize.go:75): JT808 alarm bit 0 normalizes to an alarm_type CONTAINING
// "emergency" with severity "critical". alarm_type is a comma-joined string
// (normalize.go:118), so SOS is a substring test — NEVER an exact match. severity is
// accepted for signature symmetry but the substring is authoritative; a nil/absent
// severity does not suppress an emergency. This is a pure predicate with no state.
func IsSOS(alarmType string, severity *string) bool {
	return strings.Contains(alarmType, "emergency")
}

// Detected is one detector output: what the lifecycle persists. Detail is an optional
// JSON blob (e.g. the measured speed) carried into read_model.alert.detail.
type Detected struct {
	AlertSource string
	AlertType   string
	Severity    string
	Detail      json.RawMessage
}

// alarmBody mirrors the gateway ingest alarmBody projection (ingest/outbox.go) — the
// device-facing alarm fields carried verbatim in the envelope Payload.
type alarmBody struct {
	AlarmType *string  `json:"alarm_type"`
	AlarmCode *string  `json:"alarm_code"`
	Severity  *string  `json:"severity"`
	Speed     *float64 `json:"speed"`
}

// positionBody mirrors the gateway ingest positionBody projection: the alert detector
// reads Speed (overspeed) and IgnitionStatus (ignition transition) + ReceivedAt (the
// sustain window is measured on received_at, the ordering key).
type positionBody struct {
	Speed          *float64 `json:"speed"`
	IgnitionStatus *string  `json:"ignition_status"`
	ReceivedAt     any      `json:"received_at"`
}

// statusBody mirrors the gateway ingest statusBody projection: the alert detector
// reads IgnitionStatus for the ignition transition (a status event also carries it).
type statusBody struct {
	IgnitionStatus *string `json:"ignition_status"`
	ReceivedAt     any     `json:"received_at"`
}

// vehicleState is the per-vehicle running detector state: the overspeed-sustain
// window and the last-seen ignition reading. It is held in-memory per consumer
// process (the detector is a state machine, not a DB read) and keyed by vehicle in
// the Detector map. A process restart resets it — that under-fires (a fresh sustain
// window) rather than over-fires, which is the safe direction.
type vehicleState struct {
	// overspeedSince is when speed first crossed the limit in the current run of
	// over-limit points; zero when the last point was under the limit.
	overspeedSince time.Time
	// overspeedFired is true once an overspeed alert has been emitted for the
	// current sustained run, so a continued over-limit run does not re-fire every
	// point (the lifecycle's open-alert dedupe is the second line of defence).
	overspeedFired bool
	// hasIgnition / ignitionOn track the last observed ignition reading so only a
	// transition (off→on / on→off) fires, not a repeated same-state reading.
	hasIgnition bool
	ignitionOn  bool
}

// Detector is the pure detection state machine. It holds per-vehicle running state
// for the overspeed-sustain window and the ignition transition. It performs NO DB
// access and NO ack/dedup — the SOS path in particular never consults any of this
// state (EvaluateAlarm short-circuits on IsSOS before touching the map).
type Detector struct {
	byVehicle map[string]*vehicleState
}

// NewDetector builds an empty Detector.
func NewDetector() *Detector {
	return &Detector{byVehicle: make(map[string]*vehicleState)}
}

// vehicleKey keys the per-vehicle state map. An envelope with no vehicle still gets a
// stable key (the device) so ignition/overspeed state is not cross-contaminated.
func vehicleKey(env events.Envelope) string {
	if env.VehicleID != nil {
		return "v:" + env.VehicleID.String()
	}
	return "d:" + env.DeviceID.String()
}

func (d *Detector) state(env events.Envelope) *vehicleState {
	k := vehicleKey(env)
	st := d.byVehicle[k]
	if st == nil {
		st = &vehicleState{}
		d.byVehicle[k] = st
	}
	return st
}

// EvaluateAlarm detects SOS from an alarm envelope. The SOS branch is checked FIRST
// and NEVER consults the per-vehicle dedup/debounce state — an emergency alarm always
// produces a Detected{sos, critical} (ALR-03, RESEARCH Pitfall 3). Non-emergency
// alarm bits produce no alert here this phase (overspeed/ignition come from the
// position/status paths; richer alarm-bit alerts are additive later).
func (d *Detector) EvaluateAlarm(env events.Envelope) []Detected {
	var body alarmBody
	if err := json.Unmarshal(env.Payload, &body); err != nil {
		// A malformed alarm body MUST NOT silently drop a possible SOS. The handler
		// Naks (never Term) so the message redelivers; returning nil here only means
		// "no detection from this (unparseable) body", not "drop it".
		return nil
	}
	alarmType := ""
	if body.AlarmType != nil {
		alarmType = *body.AlarmType
	}
	// SOS FIRST — before any other branch, with NO state lookup.
	if IsSOS(alarmType, body.Severity) {
		return []Detected{{
			AlertSource: alertSourceTelemetry,
			AlertType:   AlertTypeSOS,
			Severity:    SeverityCritical,
			Detail:      sosDetail(alarmType, body.AlarmCode),
		}}
	}
	return nil
}

// EvaluatePosition detects overspeed-sustained and ignition transitions from a
// position envelope. The overspeed sustain window is measured on received_at: speed
// must stay over limitKmh for at least sustain before exactly one overspeed alert
// fires; a brief spike under the window fires nothing. An under-limit point resets the
// window. Ignition transitions fire on a change of IgnitionStatus.
func (d *Detector) EvaluatePosition(env events.Envelope, limitKmh float64, sustain time.Duration) []Detected {
	var body positionBody
	if err := json.Unmarshal(env.Payload, &body); err != nil {
		return nil
	}
	receivedAt := receivedAtOf(body.ReceivedAt, env.OccurredAt)
	st := d.state(env)

	var out []Detected
	if det, ok := d.evalOverspeed(st, body.Speed, receivedAt, limitKmh, sustain); ok {
		out = append(out, det)
	}
	if det, ok := d.evalIgnition(st, body.IgnitionStatus); ok {
		out = append(out, det)
	}
	return out
}

// EvaluateStatus detects ignition transitions from a status envelope (a status event
// also carries ignition_status). Overspeed is position-only.
func (d *Detector) EvaluateStatus(env events.Envelope) []Detected {
	var body statusBody
	if err := json.Unmarshal(env.Payload, &body); err != nil {
		return nil
	}
	st := d.state(env)
	if det, ok := d.evalIgnition(st, body.IgnitionStatus); ok {
		return []Detected{det}
	}
	return nil
}

// evalOverspeed runs the sustain-window state machine for one speed reading. It fires
// exactly once per sustained run (overspeedFired latches until speed drops back under
// the limit). limitKmh<=0 / sustain<=0 fall back to the defaults.
func (d *Detector) evalOverspeed(st *vehicleState, speed *float64, receivedAt time.Time, limitKmh float64, sustain time.Duration) (Detected, bool) {
	if limitKmh <= 0 {
		limitKmh = defaultOverspeedLimitKmh
	}
	if sustain <= 0 {
		sustain = defaultOverspeedSustain
	}
	if speed == nil {
		return Detected{}, false
	}
	if *speed <= limitKmh {
		// Under the limit: reset the window so a later spike must sustain afresh.
		st.overspeedSince = time.Time{}
		st.overspeedFired = false
		return Detected{}, false
	}
	// Over the limit. Open the window on the first over-limit point.
	if st.overspeedSince.IsZero() {
		st.overspeedSince = receivedAt
		return Detected{}, false
	}
	// Fire once the run has been sustained for >= sustain and we have not fired yet.
	if !st.overspeedFired && !receivedAt.Before(st.overspeedSince.Add(sustain)) {
		st.overspeedFired = true
		return Detected{
			AlertSource: alertSourceTelemetry,
			AlertType:   AlertTypeOverspeed,
			Severity:    SeverityWarning,
			Detail:      overspeedDetail(*speed, limitKmh),
		}, true
	}
	return Detected{}, false
}

// evalIgnition fires on an ignition-status TRANSITION only. A repeated same-state
// reading (or an absent/unparseable status) fires nothing.
func (d *Detector) evalIgnition(st *vehicleState, status *string) (Detected, bool) {
	on, ok := ignitionOn(status)
	if !ok {
		return Detected{}, false
	}
	if !st.hasIgnition {
		// First reading establishes the baseline without firing (we do not know the
		// prior state, so we do not invent a transition).
		st.hasIgnition = true
		st.ignitionOn = on
		return Detected{}, false
	}
	if st.ignitionOn == on {
		return Detected{}, false // same state, no transition
	}
	st.ignitionOn = on
	return Detected{
		AlertSource: alertSourceTelemetry,
		AlertType:   AlertTypeIgnition,
		Severity:    SeverityInfo,
		Detail:      ignitionDetail(on),
	}, true
}

// ignitionOn maps the device-facing ignition_status string to a bool, ok=false when
// absent/empty/unrecognized (treated as "no reading", not a transition).
func ignitionOn(status *string) (bool, bool) {
	if status == nil || *status == "" {
		return false, false
	}
	switch strings.ToLower(*status) {
	case "on", "true", "1":
		return true, true
	case "off", "false", "0":
		return false, true
	default:
		return false, false
	}
}

// receivedAtOf best-effort parses the body's received_at (RFC3339 string / time.Time /
// nil), falling back to the envelope OccurredAt when absent — mirroring
// tracking.parseTime so the sustain window keys on the same ordering clock.
func receivedAtOf(v any, fallback time.Time) time.Time {
	switch t := v.(type) {
	case time.Time:
		if !t.IsZero() {
			return t
		}
	case string:
		if t != "" {
			if parsed, err := time.Parse(time.RFC3339Nano, t); err == nil && !parsed.IsZero() {
				return parsed
			}
			if parsed, err := time.Parse(time.RFC3339, t); err == nil && !parsed.IsZero() {
				return parsed
			}
		}
	}
	return fallback
}

// --- detail builders (best-effort JSON; never fail the detection) ---

func sosDetail(alarmType string, alarmCode *string) json.RawMessage {
	m := map[string]any{"alarm_type": alarmType}
	if alarmCode != nil {
		m["alarm_code"] = *alarmCode
	}
	return mustJSON(m)
}

func overspeedDetail(speed, limit float64) json.RawMessage {
	return mustJSON(map[string]any{"speed_kmh": speed, "limit_kmh": limit})
}

func ignitionDetail(on bool) json.RawMessage {
	state := "off"
	if on {
		state = "on"
	}
	return mustJSON(map[string]any{"ignition": state})
}

func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage(`{}`)
	}
	return json.RawMessage(b)
}
