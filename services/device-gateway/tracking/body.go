// Package tracking is the Tracking consumer's read-model effect: it turns a
// telemetry.position.created envelope into a vehicle_latest_location upsert + a
// route_point append (TRK-01/TRK-02), running on the tenant-scoped qtx the
// shared consumer spine supplies (consumer.ApplyFunc). The trip/stop/idle/distance
// state machine over these points is plan 04-02; this plan only persists the
// position and the history row.
package tracking

import (
	"encoding/json"
	"fmt"
	"time"

	events "github.com/heitsi/heitsi/packages/shared-events"
)

// PositionBody mirrors the gateway's ingest positionBody (ingest/outbox.go) — the
// device-facing projection carried verbatim in the envelope Payload. Pointer
// fields are nil when the device omitted them. GpsTime / ReceivedAt are RFC3339
// strings as marshalled by the gateway (pgtype.Timestamptz JSON-encodes as a
// quoted RFC3339 string), decoded via parseTime.
type PositionBody struct {
	Latitude       *float64 `json:"latitude"`
	Longitude      *float64 `json:"longitude"`
	Speed          *float64 `json:"speed"`
	Heading        *float64 `json:"heading"`
	Altitude       *float64 `json:"altitude"`
	GpsTime        any      `json:"gps_time"`
	SatelliteCount *int32   `json:"satellite_count"`
	GpsFixStatus   *string  `json:"gps_fix_status"`
	IgnitionStatus *string  `json:"ignition_status"`
	ReceivedAt     any      `json:"received_at"`
}

// decodePositionBody unmarshals env.Payload into a PositionBody.
func decodePositionBody(env events.Envelope) (PositionBody, error) {
	var body PositionBody
	if err := json.Unmarshal(env.Payload, &body); err != nil {
		return PositionBody{}, fmt.Errorf("tracking: decode position payload: %w", err)
	}
	return body, nil
}

// parseTime best-effort parses a value that may be an RFC3339 string, a
// time.Time, or nil into a (time.Time, ok). It tolerates the several JSON shapes
// pgtype.Timestamptz / time.Time marshal into. ok is false when the value is
// absent or unparseable, so the caller leaves the column NULL.
func parseTime(v any) (time.Time, bool) {
	switch t := v.(type) {
	case nil:
		return time.Time{}, false
	case time.Time:
		if t.IsZero() {
			return time.Time{}, false
		}
		return t, true
	case string:
		if t == "" {
			return time.Time{}, false
		}
		parsed, err := time.Parse(time.RFC3339Nano, t)
		if err != nil {
			if parsed, err = time.Parse(time.RFC3339, t); err != nil {
				return time.Time{}, false
			}
		}
		if parsed.IsZero() {
			return time.Time{}, false
		}
		return parsed, true
	default:
		return time.Time{}, false
	}
}
