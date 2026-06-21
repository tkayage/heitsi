package alert

import (
	"encoding/json"
	"testing"
	"time"

	events "github.com/heitsi/heitsi/packages/shared-events"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// strptr / fptr are tiny pointer helpers for the table-driven cases.
func strptr(s string) *string { return &s }
func fptr(f float64) *float64 { return &f }

// positionEnv builds a telemetry.position.created envelope with the given speed /
// ignition / received_at for the detector (pure, no DB).
func positionEnv(t *testing.T, vehicleID uuid.UUID, speed *float64, ignition *string, receivedAt time.Time) events.Envelope {
	t.Helper()
	payload, err := json.Marshal(map[string]any{
		"speed":           speed,
		"ignition_status": ignition,
		"received_at":     receivedAt.Format(time.RFC3339Nano),
	})
	require.NoError(t, err)
	return events.Envelope{
		EventID:     uuid.Must(uuid.NewV7()),
		EventType:   "telemetry.position.created",
		TenantID:    uuid.Must(uuid.NewV7()),
		DeviceID:    uuid.Must(uuid.NewV7()),
		VehicleID:   &vehicleID,
		OccurredAt:  receivedAt,
		PublishedAt: time.Now().UTC(),
		Payload:     payload,
	}
}

// TestOverspeedSustained proves a brief over-limit spike under the sustain window
// fires NO alert, while a run sustained for >= the window fires exactly one (ALR-01).
func TestOverspeedSustained(t *testing.T) {
	limit := 100.0
	sustain := 10 * time.Second
	base := time.Date(2026, 6, 21, 12, 0, 0, 0, time.UTC)
	vid := uuid.Must(uuid.NewV7())

	t.Run("brief spike under window fires nothing", func(t *testing.T) {
		d := NewDetector()
		// Over the limit at t0 (opens window) then back under at t0+3s (< 10s).
		require.Empty(t, d.EvaluatePosition(positionEnv(t, vid, fptr(120), nil, base), limit, sustain))
		require.Empty(t, d.EvaluatePosition(positionEnv(t, vid, fptr(60), nil, base.Add(3*time.Second)), limit, sustain))
	})

	t.Run("sustained run fires exactly one", func(t *testing.T) {
		d := NewDetector()
		// Over the limit continuously: t0 opens, t0+11s (>= 10s) fires once.
		require.Empty(t, d.EvaluatePosition(positionEnv(t, vid, fptr(120), nil, base), limit, sustain))
		require.Empty(t, d.EvaluatePosition(positionEnv(t, vid, fptr(118), nil, base.Add(5*time.Second)), limit, sustain))
		fired := d.EvaluatePosition(positionEnv(t, vid, fptr(125), nil, base.Add(11*time.Second)), limit, sustain)
		require.Len(t, fired, 1)
		require.Equal(t, AlertTypeOverspeed, fired[0].AlertType)
		require.Equal(t, SeverityWarning, fired[0].Severity)

		// A continued over-limit point does NOT re-fire (latched until under limit).
		require.Empty(t, d.EvaluatePosition(positionEnv(t, vid, fptr(130), nil, base.Add(20*time.Second)), limit, sustain))
	})

	t.Run("drop under limit resets so a later run re-fires", func(t *testing.T) {
		d := NewDetector()
		require.Empty(t, d.EvaluatePosition(positionEnv(t, vid, fptr(120), nil, base), limit, sustain))
		require.Len(t, d.EvaluatePosition(positionEnv(t, vid, fptr(120), nil, base.Add(11*time.Second)), limit, sustain), 1)
		// Drop under the limit (reset), then a fresh sustained run fires again.
		require.Empty(t, d.EvaluatePosition(positionEnv(t, vid, fptr(50), nil, base.Add(20*time.Second)), limit, sustain))
		require.Empty(t, d.EvaluatePosition(positionEnv(t, vid, fptr(120), nil, base.Add(30*time.Second)), limit, sustain))
		require.Len(t, d.EvaluatePosition(positionEnv(t, vid, fptr(120), nil, base.Add(45*time.Second)), limit, sustain), 1)
	})
}

// TestIgnitionTransition proves a transition (off→on / on→off) fires an ignition
// alert while a repeated same-state reading does not (ALR-02).
func TestIgnitionTransition(t *testing.T) {
	base := time.Date(2026, 6, 21, 12, 0, 0, 0, time.UTC)
	vid := uuid.Must(uuid.NewV7())

	d := NewDetector()
	// First reading establishes baseline — no transition fired.
	require.Empty(t, d.EvaluatePosition(positionEnv(t, vid, nil, strptr("off"), base), 100, time.Second))
	// off→on fires.
	on := d.EvaluatePosition(positionEnv(t, vid, nil, strptr("on"), base.Add(time.Second)), 100, time.Second)
	require.Len(t, on, 1)
	require.Equal(t, AlertTypeIgnition, on[0].AlertType)
	// Repeated "on" does NOT fire.
	require.Empty(t, d.EvaluatePosition(positionEnv(t, vid, nil, strptr("on"), base.Add(2*time.Second)), 100, time.Second))
	// on→off fires.
	off := d.EvaluatePosition(positionEnv(t, vid, nil, strptr("off"), base.Add(3*time.Second)), 100, time.Second)
	require.Len(t, off, 1)
	require.Equal(t, AlertTypeIgnition, off[0].AlertType)

	// Ignition transitions also fire from a status envelope.
	statusPayload, _ := json.Marshal(map[string]any{"ignition_status": "on"})
	statusEnv := events.Envelope{
		EventID: uuid.Must(uuid.NewV7()), EventType: "telemetry.status.created",
		TenantID: uuid.Must(uuid.NewV7()), DeviceID: uuid.Must(uuid.NewV7()), VehicleID: &vid,
		OccurredAt: base.Add(4 * time.Second), Payload: statusPayload,
	}
	st := d.EvaluateStatus(statusEnv)
	require.Len(t, st, 1, "off→on transition observed via a status event fires")
}

// TestIsSOS is the pinned SOS predicate truth table (RESEARCH Open Q1): alarm_type
// CONTAINING "emergency" is SOS regardless of severity; everything else is not.
func TestIsSOS(t *testing.T) {
	cases := []struct {
		name      string
		alarmType string
		severity  *string
		want      bool
	}{
		{"bare emergency", "emergency", strptr("critical"), true},
		{"comma-joined with emergency first", "emergency,overspeed", strptr("critical"), true},
		{"comma-joined with emergency last", "overspeed,fatigue_driving,emergency", strptr("warning"), true},
		{"emergency with nil severity still SOS", "emergency", nil, true},
		{"overspeed only is not SOS", "overspeed", strptr("warning"), false},
		{"empty is not SOS", "", nil, false},
		{"power_low is not SOS", "power_low", strptr("warning"), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, IsSOS(tc.alarmType, tc.severity))
		})
	}
}

// TestEvaluateAlarmSOSIgnoresState proves the SOS detection path does NOT consult the
// per-vehicle dedup/debounce state — even a fresh Detector with no prior readings
// emits an SOS for an emergency alarm (ALR-03, the never-dropped invariant at the
// pure-detector layer; the end-to-end proof is TestSOSNeverDropped in Task 2).
func TestEvaluateAlarmSOSIgnoresState(t *testing.T) {
	d := NewDetector()
	vid := uuid.Must(uuid.NewV7())
	payload, _ := json.Marshal(map[string]any{"alarm_type": "emergency", "severity": "critical"})
	env := events.Envelope{
		EventID: uuid.Must(uuid.NewV7()), EventType: "telemetry.alarm.created",
		TenantID: uuid.Must(uuid.NewV7()), DeviceID: uuid.Must(uuid.NewV7()), VehicleID: &vid,
		OccurredAt: time.Now().UTC(), Payload: payload,
	}
	got := d.EvaluateAlarm(env)
	require.Len(t, got, 1)
	require.Equal(t, AlertTypeSOS, got[0].AlertType)
	require.Equal(t, SeverityCritical, got[0].Severity)
	// The per-vehicle state map is untouched by the SOS path.
	require.Empty(t, d.byVehicle, "SOS detection must not create/consult per-vehicle state")
}
