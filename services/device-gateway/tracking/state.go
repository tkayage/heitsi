package tracking

import "time"

// speedEpsilonKmh is the speed below which a vehicle is considered stationary for
// stop/idle detection. GPS speed is noisy near zero, so a small non-zero epsilon
// avoids treating jitter as motion (TRK-04).
const speedEpsilonKmh = 1.0

// Thresholds are the tunable parameters of the tracking state machine. They come
// from the consumer's env config (cmd/tracking/config.go) so GPS_JUMP_MAX_KMH and
// STOP_DEBOUNCE_SECONDS are operator-configurable. A zero value is replaced with a
// sensible default in normalize so a default-constructed Thresholds is usable.
type Thresholds struct {
	// GPSJumpMaxKmh is the implausible-speed ceiling for the GPS-jump filter. A
	// point implying a speed (haversine(prev,cur)/Δreceived_at) above this is
	// REJECTED before it affects route/distance/trip state (TRK-05). Default 200.
	GPSJumpMaxKmh float64
	// StopDebounce is how long speed must stay ~0 (on received_at) before a stop is
	// confirmed and the open trip is closed (TRK-04). Default 180s.
	StopDebounce time.Duration
	// SatelliteFloor is the minimum satellite_count for a fix to be accepted when
	// the device reports a count. A point below the floor fails the fix gate and is
	// rejected (TRK-05). Default 0 (no floor) — a device that never reports a count
	// is never rejected on this basis.
	SatelliteFloor int32
}

// normalize fills zero fields with defaults so a default-constructed Thresholds
// (or one missing a field) behaves sensibly. SatelliteFloor 0 is a legitimate
// "no floor" value, so it is left as-is.
func (t Thresholds) normalize() Thresholds {
	if t.GPSJumpMaxKmh <= 0 {
		t.GPSJumpMaxKmh = 200
	}
	if t.StopDebounce <= 0 {
		t.StopDebounce = 180 * time.Second
	}
	return t
}

// Point is one position observation fed to the state machine. All ordering and
// debounce is on ReceivedAt (the server observation time), NEVER on a device
// clock (RESEARCH Pitfall 5). GpsFixValid/SatelliteCount drive the fix gate.
type Point struct {
	Lat, Lon       float64
	Speed          float64 // km/h, device-reported
	ReceivedAt     time.Time
	SatelliteCount int32
	GpsFixValid    bool
	IgnitionOn     bool
}

// State is the per-vehicle running tracking state. It mirrors the
// read_model.vehicle_track_state columns so the consumer can persist it verbatim
// after Advance. A zero State is the valid "no points seen yet" starting state
// (HasLast false), so the consumer can load a zero-value State when no row exists.
//
// State is a PURE in-memory machine: Advance performs no I/O, so the trip/stop/
// idle/distance logic is unit-testable without a database or containers.
type State struct {
	HasLast      bool      // false until the first accepted point
	LastReceived time.Time // received_at of the last ACCEPTED point
	LastLat      float64
	LastLon      float64
	DistanceM    float64   // accumulated over accepted points (TRK-05)
	Moving       bool      // currently in a trip (motion segment)
	StoppedSince time.Time // when speed dropped to ~0; zero when moving/unknown
	IgnitionOn   bool      // last accepted ignition state
	TripOpen     bool      // an open trip exists
}

// Decision reports what the consumer must persist for one Advance call.
//
//   - Accepted: false ⇒ the point was rejected by the GPS-jump filter or fix gate;
//     the caller persists NOTHING for it (no route point, no distance, no trip
//     change) and the State is unchanged (TRK-05 reject-before-effect).
//   - AppendPoint: append a route_point for this (accepted) point.
//   - DistanceDeltaM: metres to add to the accumulated trip/state distance.
//   - TripOpened/TripClosed: a trip boundary crossed on this point.
//   - Idle: the vehicle is ignition-on while stopped (TRK-04).
type Decision struct {
	Accepted       bool
	AppendPoint    bool
	DistanceDeltaM float64
	TripOpened     bool
	TripClosed     bool
	Idle           bool
}

// Advance runs the state machine for one point against the given thresholds and
// mutates the receiver in place when the point is accepted. It implements
// reject-before-effect ordering (TRK-05):
//
//  1. Fix gate: a point whose fix is invalid or whose satellite count is below the
//     floor is rejected — nothing changes.
//  2. GPS-jump gate: the implied speed haversine(last,cur)/Δreceived_at must not
//     exceed GPSJumpMaxKmh. A point implying an implausible jump is rejected —
//     nothing changes (no distance, no route point, no trip boundary).
//  3. Only an accepted point accumulates distance and drives stop/trip/idle logic,
//     all measured on received_at deltas (RESEARCH Pitfall 5).
//
// The first point seen (no prior state) cannot have an implied speed, so it skips
// the jump gate (but not the fix gate); it seeds the last-position state.
func (s *State) Advance(p Point, th Thresholds) Decision {
	th = th.normalize()

	// 1. Fix gate — applies to every point including the first.
	if !p.GpsFixValid {
		return Decision{Accepted: false}
	}
	if th.SatelliteFloor > 0 && p.SatelliteCount < th.SatelliteFloor {
		return Decision{Accepted: false}
	}

	// 2. GPS-jump gate — only meaningful once we have a prior accepted point with a
	//    strictly-earlier received_at (so Δt > 0). Out-of-order or same-instant
	//    redelivery (Δt <= 0) cannot accumulate distance; we accept it as a
	//    state-update point but contribute zero distance.
	var distDelta float64
	var dtSeconds float64
	if s.HasLast {
		dtSeconds = p.ReceivedAt.Sub(s.LastReceived).Seconds()
		if dtSeconds > 0 {
			meters := Haversine(s.LastLat, s.LastLon, p.Lat, p.Lon)
			impliedKmh := (meters / dtSeconds) * 3.6
			if impliedKmh > th.GPSJumpMaxKmh {
				// Reject: contributes nothing, state unchanged (TRK-05).
				return Decision{Accepted: false}
			}
			distDelta = meters
		}
	}

	// 3. Accepted — run motion/stop/trip/idle logic on received_at.
	dec := Decision{Accepted: true, AppendPoint: true, DistanceDeltaM: distDelta}

	stationary := p.Speed < speedEpsilonKmh

	if stationary {
		// Mark when the stationary streak began (debounce is measured from here).
		if s.StoppedSince.IsZero() {
			s.StoppedSince = p.ReceivedAt
		}
		// Confirm a stop only once the stationary streak has lasted >= debounce
		// (measured on received_at). A confirmed stop closes any open trip; a
		// single jitter point inside the window does NOT close the trip (TRK-03).
		if s.Moving && !s.StoppedSince.IsZero() &&
			p.ReceivedAt.Sub(s.StoppedSince) >= th.StopDebounce {
			s.Moving = false
			if s.TripOpen {
				s.TripOpen = false
				dec.TripClosed = true
			}
		}
		// Idle: ignition-on while stopped (TRK-04).
		if p.IgnitionOn {
			dec.Idle = true
		}
	} else {
		// Motion: clear any stationary streak. Motion after a (non-moving) state
		// opens a trip — the next confirmed stop closes it. Transient jitter while
		// already moving does not re-open (TripOpen already true).
		s.StoppedSince = time.Time{}
		if !s.Moving {
			s.Moving = true
			if !s.TripOpen {
				s.TripOpen = true
				dec.TripOpened = true
			}
		}
	}

	// Accumulate distance over accepted points only (TRK-05).
	s.DistanceM += distDelta

	// Update last-position bookkeeping for the next implied-speed computation.
	s.HasLast = true
	s.LastReceived = p.ReceivedAt
	s.LastLat = p.Lat
	s.LastLon = p.Lon
	s.IgnitionOn = p.IgnitionOn

	return dec
}
