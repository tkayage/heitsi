package ingest

import (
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
		GpsTime:    pgtype.Timestamptz{Time: loc.GpsTime, Valid: true},
		ReceivedAt: pgtype.Timestamptz{Time: receivedAt, Valid: true},
	}
	if rd.VehicleID != nil {
		params.VehicleID = toPgUUID(*rd.VehicleID)
	}
	return params
}

// rawParams builds the InsertDeviceRawMessage params for a decoded frame. The full
// escaped wire frame is persisted as raw_payload (the durability anchor — the
// exact bytes received). tenant_id is filled by PersistMessage. messageType is the
// hex JT808 message id; protocol marks the wire protocol family.
func rawParams(rd ResolvedDevice, msg *jt808.Message, rawFrame []byte, receivedAt time.Time) sqlc.InsertDeviceRawMessageParams {
	protocol := "jt808"
	msgType := messageTypeHex(msg.Header.MessageID)
	seq := int64(msg.Header.Serial)
	return sqlc.InsertDeviceRawMessageParams{
		DeviceID:        toPgUUID(rd.DeviceID),
		Protocol:        &protocol,
		MessageType:     &msgType,
		MessageSequence: &seq,
		RawPayload:      rawFrame,
		ReceivedAt:      pgtype.Timestamptz{Time: receivedAt, Valid: true},
	}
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
