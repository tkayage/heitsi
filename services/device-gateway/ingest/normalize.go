package ingest

import (
	"fmt"
	"net"
	"net/netip"
	"strings"
	"time"

	"github.com/heitsi/heitsi/services/device-gateway/db/sqlc"
	"github.com/heitsi/heitsi/services/device-gateway/internal/jt808"
	"github.com/jackc/pgx/v5/pgtype"
)

// On-wire scaling constants for a JT/T 808 0x0200 location report.
const (
	// coordScale: latitude/longitude are transmitted as integer 1e-6 degree
	// units; divide by 1e6 to get decimal degrees (double precision column).
	coordScale = 1e6
	// speedScale: speed is transmitted in 0.1 km/h units; divide by 10 to get
	// km/h.
	speedScale = 10.0
)

// normalizePosition maps a decoded 0x0200 Location into the InsertDevicePositionEvent
// params for the resolved device. gps_time is the BCD GMT+8 device time already
// converted to UTC by the codec (GW-10); received_at is the server receive time
// the caller passes in (received_at is the partition key, NOT NULL). tenant_id and
// raw_message_id are filled by PersistMessage; they are left zero here.
//
// Numeric coordinate/speed/altitude fields are scaled from their on-wire integer
// units into the float columns. heading is the wire Direction in whole degrees.
func normalizePosition(rd ResolvedDevice, loc *jt808.Location, receivedAt time.Time) sqlc.InsertDevicePositionEventParams {
	lat := float64(loc.Latitude) / coordScale
	lon := float64(loc.Longitude) / coordScale
	speed := float64(loc.Speed) / speedScale
	heading := float64(loc.Direction)
	altitude := float64(loc.Altitude)

	params := sqlc.InsertDevicePositionEventParams{
		DeviceID:   toPgUUID(rd.DeviceID),
		Latitude:   &lat,
		Longitude:  &lon,
		Speed:      &speed,
		Heading:    &heading,
		Altitude:   &altitude,
		// GpsTime is Valid only when the device actually reported a non-zero time.
		// A zero/unparseable device time MUST NOT be presented as Valid, or the
		// repository's received_at fallback (BL-01) is dead — the Go zero time
		// (0001-01-01) would leak onto the durable bus via OccurredAt.
		GpsTime:    pgtype.Timestamptz{Time: loc.GpsTime, Valid: !loc.GpsTime.IsZero()},
		ReceivedAt: pgtype.Timestamptz{Time: receivedAt, Valid: true},
	}
	if rd.VehicleID != nil {
		params.VehicleID = toPgUUID(*rd.VehicleID)
	}
	return params
}

// JT/T 808 0x0200 status-sign bit meanings (the bits the normalizer reads). Only
// the bits the platform derives fields from are named; the rest are advisory.
const (
	statusBitACCOn      = 1 << 0 // bit 0: ACC / ignition on
	statusBitPositioned = 1 << 1 // bit 1: positioned (valid GPS fix)
)

// JT/T 808 0x0200 alarm-sign bits the normalizer maps to an alarm_type. This is a
// deliberately small, documented subset (GW-03); richer alarm decoding is additive.
// AI/ADAS derivation is explicitly NOT done here (deferred seam — see below).
var alarmBitTypes = []struct {
	bit  uint32
	name string
	sev  string
}{
	{1 << 0, "emergency", "critical"},      // bit 0: emergency alarm (SOS)
	{1 << 1, "overspeed", "warning"},       // bit 1: overspeed
	{1 << 2, "fatigue_driving", "warning"}, // bit 2: fatigue driving
	{1 << 5, "gnss_fault", "warning"},      // bit 5: GNSS antenna/module fault
	{1 << 7, "power_low", "warning"},       // bit 7: terminal main power undervoltage
}

// Additional-information TLV ids the status normalizer reads (RESEARCH golden frame).
const (
	tlvRSSI       = 0x30 // 1-byte wireless signal strength (RSSI)
	tlvSatellites = 0x31 // 1-byte GNSS satellite count
)

// normalizeAlarm derives a device_alarm_event row from a decoded 0x0200's alarm
// sign (GW-03). It returns (params, true) only when at least one mapped alarm bit
// is set; a clean frame (alarm == 0, no mapped bits) yields (_, false) and no row.
// alarm_type concatenates every set mapped bit; severity is the highest set bit's
// severity (critical > warning). lat/lon/speed and event_time mirror the position.
// The raw_message_id (filled by PersistMessage) links the alarm row back to the
// raw packet; the alarm row's raw_payload (jsonb) is left NULL — the verbatim wire
// bytes live in device_raw_message.raw_payload (bytea), not duplicated as jsonb.
//
// NOTE: AI/ADAS events are DEFERRED this phase. No device_ai_event row is derived
// from any alarm bit or TLV here — the AI seam stays write-ready but emits nothing
// (CONTEXT Deferred Ideas; the AI-event source is RESEARCH open question Q2).
func normalizeAlarm(rd ResolvedDevice, loc *jt808.Location, receivedAt time.Time) (sqlc.InsertDeviceAlarmEventParams, bool) {
	var types []string
	severity := ""
	for _, m := range alarmBitTypes {
		if loc.Alarm&m.bit != 0 {
			types = append(types, m.name)
			if severity == "" || (m.sev == "critical" && severity != "critical") {
				severity = m.sev
			}
		}
	}
	if len(types) == 0 {
		return sqlc.InsertDeviceAlarmEventParams{}, false
	}

	lat := float64(loc.Latitude) / coordScale
	lon := float64(loc.Longitude) / coordScale
	speed := float64(loc.Speed) / speedScale
	alarmType := strings.Join(types, ",")
	alarmCode := fmt.Sprintf("0x%08x", loc.Alarm)

	params := sqlc.InsertDeviceAlarmEventParams{
		DeviceID:  toPgUUID(rd.DeviceID),
		AlarmType: &alarmType,
		AlarmCode: &alarmCode,
		Severity:  &severity,
		Latitude:  &lat,
		Longitude: &lon,
		Speed:     &speed,
		// EventTime is Valid only when the device reported a non-zero time (same
		// zero-time guard as the position path, BL-01): a zero device time must
		// fall back to received_at, never stamp 0001-01-01 onto the bus.
		EventTime: pgtype.Timestamptz{Time: loc.GpsTime, Valid: !loc.GpsTime.IsZero()},
		// raw_payload (jsonb) left NULL: the verbatim frame is the raw bytea row.
		ReceivedAt: pgtype.Timestamptz{Time: receivedAt, Valid: true},
	}
	if rd.VehicleID != nil {
		params.VehicleID = toPgUUID(*rd.VehicleID)
	}
	return params, true
}

// normalizeStatus derives a device_status_event row from a decoded 0x0200's status
// sign and additional-info TLVs (GW-03). gps_status is "fixed"/"no_fix" from the
// positioned bit; ignition_status is "on"/"off" from the ACC bit; the RSSI (0x30)
// and satellite-count (0x31) TLVs, when present, are surfaced as network_status /
// gps_status detail strings. It always returns a row (every position report
// carries a derivable health snapshot) so callers can persist device health.
func normalizeStatus(rd ResolvedDevice, loc *jt808.Location, receivedAt time.Time) (sqlc.InsertDeviceStatusEventParams, bool) {
	gpsStatus := "no_fix"
	if loc.Status&statusBitPositioned != 0 {
		gpsStatus = "fixed"
	}
	ignition := "off"
	if loc.Status&statusBitACCOn != 0 {
		ignition = "on"
	}

	params := sqlc.InsertDeviceStatusEventParams{
		DeviceID:       toPgUUID(rd.DeviceID),
		GpsStatus:      &gpsStatus,
		IgnitionStatus: &ignition,
		ReceivedAt:     pgtype.Timestamptz{Time: receivedAt, Valid: true},
	}
	if rd.VehicleID != nil {
		params.VehicleID = toPgUUID(*rd.VehicleID)
	}
	// Surface the RSSI TLV as a network_status detail when present.
	if v, ok := loc.AdditionalInfo[tlvRSSI]; ok && len(v) >= 1 {
		ns := fmt.Sprintf("rssi=%d", v[0])
		params.NetworkStatus = &ns
	}
	// Append the satellite count to gps_status when present (e.g. "fixed/sats=18").
	if v, ok := loc.AdditionalInfo[tlvSatellites]; ok && len(v) >= 1 {
		gs := fmt.Sprintf("%s/sats=%d", gpsStatus, v[0])
		params.GpsStatus = &gs
	}
	return params, true
}

// rawParams builds the InsertDeviceRawMessage params for a decoded frame. The full
// escaped wire frame is persisted as raw_payload (the durability anchor — the
// exact bytes received). tenant_id is filled by PersistMessage. messageType is the
// hex JT808 message id; protocol marks the wire protocol family. remoteAddr is the
// connection's remote address ("host:port"); its host part is parsed into source_ip
// for per-device source tracking (IN-01) — an unparseable address leaves source_ip
// NULL rather than failing the insert.
func rawParams(rd ResolvedDevice, msg *jt808.Message, rawFrame []byte, receivedAt time.Time, remoteAddr string) sqlc.InsertDeviceRawMessageParams {
	protocol := "jt808"
	msgType := messageTypeHex(msg.Header.MessageID)
	seq := int64(msg.Header.Serial)
	params := sqlc.InsertDeviceRawMessageParams{
		DeviceID:        toPgUUID(rd.DeviceID),
		Protocol:        &protocol,
		MessageType:     &msgType,
		MessageSequence: &seq,
		RawPayload:      rawFrame,
		ReceivedAt:      pgtype.Timestamptz{Time: receivedAt, Valid: true},
	}
	if ip, ok := parseSourceIP(remoteAddr); ok {
		params.SourceIp = &ip
	}
	return params
}

// parseSourceIP extracts the host portion of a "host:port" remote address and
// parses it into a netip.Addr for the device_raw_message.source_ip column. It
// tolerates a bare host (no port) and returns ok=false for an empty or
// unparseable address so the caller leaves source_ip NULL rather than erroring.
func parseSourceIP(remoteAddr string) (netip.Addr, bool) {
	if remoteAddr == "" {
		return netip.Addr{}, false
	}
	host := remoteAddr
	if h, _, err := net.SplitHostPort(remoteAddr); err == nil {
		host = h
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}, false
	}
	return addr, true
}

// messageTypeHex renders a JT808 message id as a 0x-prefixed 4-hex-digit string
// (e.g. 0x0200) for the device_raw_message.message_type column.
func messageTypeHex(id uint16) string {
	const digits = "0123456789abcdef"
	return "0x" + string([]byte{
		digits[(id>>12)&0xf],
		digits[(id>>8)&0xf],
		digits[(id>>4)&0xf],
		digits[id&0xf],
	})
}
