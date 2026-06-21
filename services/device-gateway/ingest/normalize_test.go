package ingest

import (
	"testing"
	"time"

	"github.com/heitsi/heitsi/services/device-gateway/internal/jt808"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// goldenLocationBody is the 0x0200 location BODY from the captured real MC105
// frame (CONTEXT golden vector). The full frame is
// 7e0200002e017026293159015c...7e; the body begins after the header
// (msgID(2) attr(2) phone(6) serial(2) = 12 bytes ⇒ payload[12:]). These bytes
// decode (Plan 01-01 codec) to lat 6753713, lon 39068296, alt 100, dir 184,
// speed 0, BCD time 260507205513 ⇒ 2026-05-07T12:55:13Z UTC.
var goldenLocationBody = mustHex(
	"00000000" + // alarm
		"000c0007" + // status
		"00670db1" + // latitude  = 6753713
		"02542288" + // longitude = 39068296
		"0064" + // altitude  = 100
		"0000" + // speed     = 0 (0.1 km/h units)
		"00b8" + // direction = 184
		"260507205513" + // BCD time GMT+8 ⇒ 2026-05-07T12:55:13Z UTC
		"010400002d48" + // TLV id 0x01 len 4
		"250400000000" + // TLV id 0x25 len 4
		"300117310112", // trailing additional-info bytes (advisory, length-bounded)
)

// TestNormalizePositionBCDtoUTC is the GW-10 end-of-pipeline conversion proof at
// the normalize layer: a decoded 0x0200 with BCD GMT+8 time 260507205513 produces
// a position row whose gps_time == 2026-05-07T12:55:13Z and received_at == the
// server time passed in. It also asserts the on-wire integer fields are scaled
// into the float columns.
func TestNormalizePositionBCDtoUTC(t *testing.T) {
	loc, err := jt808.DecodeLocation(goldenLocationBody)
	require.NoError(t, err)

	// Sanity: the codec decoded the golden values (anchors the normalize inputs).
	require.Equal(t, int32(6753713), loc.Latitude)
	require.Equal(t, int32(39068296), loc.Longitude)
	require.Equal(t, uint16(100), loc.Altitude)
	require.Equal(t, uint16(184), loc.Direction)
	require.Equal(t, uint16(0), loc.Speed)
	require.Equal(t, time.Date(2026, 5, 7, 12, 55, 13, 0, time.UTC), loc.GpsTime.UTC())

	serverTime := time.Date(2026, 6, 20, 15, 0, 0, 0, time.UTC)
	rd := ResolvedDevice{DeviceID: uuid.Must(uuid.NewV7()), TenantID: uuid.Must(uuid.NewV7())}

	pos := normalizePosition(rd, loc, serverTime)

	// gps_time is the BCD GMT+8 device time converted to UTC (GW-10).
	require.True(t, pos.GpsTime.Valid)
	require.Equal(t, time.Date(2026, 5, 7, 12, 55, 13, 0, time.UTC), pos.GpsTime.Time.UTC())
	// received_at is the server time passed in (GW-10).
	require.True(t, pos.ReceivedAt.Valid)
	require.Equal(t, serverTime, pos.ReceivedAt.Time.UTC())

	// Coordinate/speed scaling into the float columns.
	require.NotNil(t, pos.Latitude)
	require.InDelta(t, 6.753713, *pos.Latitude, 1e-9)
	require.NotNil(t, pos.Longitude)
	require.InDelta(t, 39.068296, *pos.Longitude, 1e-9)
	require.NotNil(t, pos.Speed)
	require.InDelta(t, 0.0, *pos.Speed, 1e-9)
	require.NotNil(t, pos.Heading)
	require.InDelta(t, 184.0, *pos.Heading, 1e-9)
	require.NotNil(t, pos.Altitude)
	require.InDelta(t, 100.0, *pos.Altitude, 1e-9)

	// device_id is threaded through; vehicle_id is NULL when unassigned.
	require.True(t, pos.DeviceID.Valid)
	require.Equal(t, rd.DeviceID, uuid.UUID(pos.DeviceID.Bytes))
	require.False(t, pos.VehicleID.Valid)
}

// TestNormalizeZeroDeviceTimeNotValid is the BL-01/WR-06 regression guard: when the
// decoded device time is the Go zero value, the normalizer MUST leave GpsTime/EventTime
// NOT Valid so the repository's received_at fallback fires and 0001-01-01 never reaches
// OccurredAt on the durable bus. Producer and guard must agree on what "no device time"
// looks like.
func TestNormalizeZeroDeviceTimeNotValid(t *testing.T) {
	loc, err := jt808.DecodeLocation(goldenLocationBody)
	require.NoError(t, err)
	loc.GpsTime = time.Time{} // simulate a frame with no/garbage device time
	require.True(t, loc.GpsTime.IsZero())

	rd := ResolvedDevice{DeviceID: uuid.Must(uuid.NewV7()), TenantID: uuid.Must(uuid.NewV7())}
	serverTime := time.Date(2026, 6, 20, 15, 0, 0, 0, time.UTC)

	// Position: a zero device time must NOT be presented as Valid.
	pos := normalizePosition(rd, loc, serverTime)
	require.False(t, pos.GpsTime.Valid, "zero GpsTime must be NOT Valid so received_at fallback fires")
	require.True(t, pos.ReceivedAt.Valid)

	// Alarm: same guard. Set an alarm bit so a row is actually produced.
	loc.Alarm = 1 << 0 // emergency
	alarm, ok := normalizeAlarm(rd, loc, serverTime)
	require.True(t, ok)
	require.False(t, alarm.EventTime.Valid, "zero EventTime must be NOT Valid so received_at fallback fires")
	require.True(t, alarm.ReceivedAt.Valid)
}

// TestNormalizePositionVehicleID asserts an assigned vehicle is threaded into the
// position row.
func TestNormalizePositionVehicleID(t *testing.T) {
	loc, err := jt808.DecodeLocation(goldenLocationBody)
	require.NoError(t, err)
	veh := uuid.Must(uuid.NewV7())
	rd := ResolvedDevice{
		DeviceID:  uuid.Must(uuid.NewV7()),
		TenantID:  uuid.Must(uuid.NewV7()),
		VehicleID: &veh,
	}
	pos := normalizePosition(rd, loc, time.Now().UTC())
	require.True(t, pos.VehicleID.Valid)
	require.Equal(t, veh, uuid.UUID(pos.VehicleID.Bytes))
}

// TestMessageTypeHex proves the JT808 message id renders as a 0x-prefixed 4-digit
// hex string for device_raw_message.message_type.
func TestMessageTypeHex(t *testing.T) {
	require.Equal(t, "0x0200", messageTypeHex(0x0200))
	require.Equal(t, "0x8001", messageTypeHex(0x8001))
	require.Equal(t, "0x0002", messageTypeHex(0x0002))
}
