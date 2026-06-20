package ingest

import (
	"testing"
	"time"

	"github.com/heitsi/heitsi/services/device-gateway/internal/jt808"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// locationBody builds a 0x0200 location BODY with the given alarm/status signs and
// optional additional-info TLVs, reusing the codec's EncodeLocationBody so the test
// exercises the real decode path (no hand-rolled body bytes).
func locationBody(t *testing.T, alarm, status uint32, tlvs map[byte][]byte) []byte {
	t.Helper()
	codec, err := jt808.NewCodec()
	require.NoError(t, err)
	l := &jt808.Location{
		Alarm:          alarm,
		Status:         status,
		Latitude:       6753713,
		Longitude:      39068296,
		Altitude:       100,
		Speed:          250, // 25.0 km/h (0.1 units)
		Direction:      184,
		GpsTime:        time.Date(2026, 5, 7, 12, 55, 13, 0, time.UTC),
		AdditionalInfo: tlvs,
	}
	body, err := jt808.EncodeLocationBody(l, codec.Location())
	require.NoError(t, err)
	return body
}

// TestNormalizeAlarmFromAlarmSign: a 0x0200 whose alarm WORD has the overspeed bit
// set produces a device_alarm_event row with the derived alarm_type/severity,
// lat/lon/speed, and event_time == the BCD->UTC device time.
func TestNormalizeAlarmFromAlarmSign(t *testing.T) {
	loc, err := jt808.DecodeLocation(locationBody(t, 1<<1 /*overspeed*/, 0x000c0007, nil))
	require.NoError(t, err)

	rd := ResolvedDevice{DeviceID: uuid.Must(uuid.NewV7()), TenantID: uuid.Must(uuid.NewV7())}
	a, ok := normalizeAlarm(rd, loc, time.Date(2026, 6, 20, 15, 0, 0, 0, time.UTC))
	require.True(t, ok, "an alarm bit must yield an alarm row")

	require.NotNil(t, a.AlarmType)
	require.Equal(t, "overspeed", *a.AlarmType)
	require.NotNil(t, a.Severity)
	require.Equal(t, "warning", *a.Severity)
	require.NotNil(t, a.AlarmCode)
	require.Equal(t, "0x00000002", *a.AlarmCode)

	// lat/lon/speed mirror the position scaling.
	require.NotNil(t, a.Latitude)
	require.InDelta(t, 6.753713, *a.Latitude, 1e-9)
	require.NotNil(t, a.Speed)
	require.InDelta(t, 25.0, *a.Speed, 1e-9)

	// event_time is the BCD GMT+8 device time converted to UTC (GW-10).
	require.True(t, a.EventTime.Valid)
	require.Equal(t, time.Date(2026, 5, 7, 12, 55, 13, 0, time.UTC), a.EventTime.Time.UTC())
	// raw_payload (jsonb) is left NULL — the verbatim wire bytes live in the raw
	// device_raw_message.raw_payload (bytea), linked via raw_message_id.
	require.Nil(t, a.RawPayload)
}

// TestNormalizeAlarmMultipleBitsCriticalSeverity: multiple alarm bits including a
// critical one yield a comma-joined alarm_type and the critical severity.
func TestNormalizeAlarmMultipleBitsCriticalSeverity(t *testing.T) {
	// emergency (bit0, critical) + overspeed (bit1, warning).
	loc, err := jt808.DecodeLocation(locationBody(t, (1<<0)|(1<<1), 0x000c0007, nil))
	require.NoError(t, err)
	rd := ResolvedDevice{DeviceID: uuid.Must(uuid.NewV7()), TenantID: uuid.Must(uuid.NewV7())}

	a, ok := normalizeAlarm(rd, loc, time.Now().UTC())
	require.True(t, ok)
	require.Equal(t, "emergency,overspeed", *a.AlarmType)
	require.Equal(t, "critical", *a.Severity, "critical wins over warning")
}

// TestNormalizeAlarmNoAlarmNoRow: a clean 0x0200 (alarm == 0) yields no alarm row.
func TestNormalizeAlarmNoAlarmNoRow(t *testing.T) {
	loc, err := jt808.DecodeLocation(locationBody(t, 0, 0x000c0007, nil))
	require.NoError(t, err)
	rd := ResolvedDevice{DeviceID: uuid.Must(uuid.NewV7()), TenantID: uuid.Must(uuid.NewV7())}
	_, ok := normalizeAlarm(rd, loc, time.Now().UTC())
	require.False(t, ok, "no mapped alarm bit set -> no alarm row")
}

// TestNormalizeStatusFromStatusSignAndTLVs: the status sign and additional-info
// TLVs (0x30 RSSI, 0x31 satellites) produce a device_status_event row with the
// derived gps_status/ignition/network fields.
func TestNormalizeStatusFromStatusSignAndTLVs(t *testing.T) {
	// status bit0 (ACC on) + bit1 (positioned) set; RSSI=23, sats=18.
	tlvs := map[byte][]byte{0x30: {23}, 0x31: {18}}
	loc, err := jt808.DecodeLocation(locationBody(t, 0, (1<<0)|(1<<1), tlvs))
	require.NoError(t, err)
	rd := ResolvedDevice{DeviceID: uuid.Must(uuid.NewV7()), TenantID: uuid.Must(uuid.NewV7())}

	st, ok := normalizeStatus(rd, loc, time.Now().UTC())
	require.True(t, ok)
	require.NotNil(t, st.IgnitionStatus)
	require.Equal(t, "on", *st.IgnitionStatus)
	require.NotNil(t, st.GpsStatus)
	require.Equal(t, "fixed/sats=18", *st.GpsStatus)
	require.NotNil(t, st.NetworkStatus)
	require.Equal(t, "rssi=23", *st.NetworkStatus)
}

// TestNormalizeStatusNoFixIgnitionOff: cleared positioned/ACC bits yield no_fix/off.
func TestNormalizeStatusNoFixIgnitionOff(t *testing.T) {
	loc, err := jt808.DecodeLocation(locationBody(t, 0, 0x00000000, nil))
	require.NoError(t, err)
	rd := ResolvedDevice{DeviceID: uuid.Must(uuid.NewV7()), TenantID: uuid.Must(uuid.NewV7())}
	st, ok := normalizeStatus(rd, loc, time.Now().UTC())
	require.True(t, ok)
	require.Equal(t, "no_fix", *st.GpsStatus)
	require.Equal(t, "off", *st.IgnitionStatus)
}

// TestBatchNormalizesToNPositions: a decoded 0x0704 batch of 5 items maps to 5
// PositionRows (one per item) via normalizePosition; decode is by count +
// per-item length (DecodeBatch), not the header body length (Pitfall 5).
func TestBatchNormalizesToNPositions(t *testing.T) {
	codec, err := jt808.NewCodec()
	require.NoError(t, err)

	// Build a 5-item batch body from real per-item 0x0200 location bodies.
	const items = 5
	body := batchBody(t, codec.Location(), items)
	batch, err := jt808.DecodeBatch(body)
	require.NoError(t, err)
	require.Equal(t, items, batch.Count)
	require.Len(t, batch.Items, items)

	rd := ResolvedDevice{DeviceID: uuid.Must(uuid.NewV7()), TenantID: uuid.Must(uuid.NewV7())}
	var positions []int
	for i := range batch.Items {
		item := batch.Items[i]
		pos := normalizePosition(rd, &item, time.Now().UTC())
		require.True(t, pos.GpsTime.Valid)
		require.NotNil(t, pos.Latitude)
		positions = append(positions, i)
	}
	require.Len(t, positions, items, "one position row per batch item")
}

// batchBody assembles a 0x0704 batch body: count(2) + type(1) + N*[length(2)+item].
// Each item is a real 0x0200 location body (reused encode path).
func batchBody(t *testing.T, tz *time.Location, n int) []byte {
	t.Helper()
	l := &jt808.Location{
		Alarm: 0, Status: 0x000c0007,
		Latitude: 6753713, Longitude: 39068296, Altitude: 100, Speed: 0, Direction: 184,
		GpsTime: time.Date(2026, 5, 7, 12, 55, 13, 0, time.UTC),
	}
	item, err := jt808.EncodeLocationBody(l, tz)
	require.NoError(t, err)

	out := make([]byte, 0, 3+n*(2+len(item)))
	out = append(out, byte(n>>8), byte(n)) // count (WORD)
	out = append(out, 0)                   // type
	for i := 0; i < n; i++ {
		out = append(out, byte(len(item)>>8), byte(len(item))) // per-item length (WORD)
		out = append(out, item...)
	}
	return out
}
