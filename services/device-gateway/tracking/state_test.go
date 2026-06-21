package tracking

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// These are PURE state-machine unit tests: State.Advance does no I/O, so they run
// under -short with no Postgres / NATS container. They prove TRK-03 (trip debounce
// against jitter), TRK-04 (stop/idle thresholds), and TRK-05 (distance accumulated
// over accepted points + GPS-jump rejection). All ordering/debounce is on
// ReceivedAt, never a device clock (RESEARCH Pitfall 5).

var testThresholds = Thresholds{
	GPSJumpMaxKmh: 200,
	StopDebounce:  180 * time.Second,
}

// fix builds a valid-fix Point at t seconds past a base time. lat/lon in degrees,
// speed in km/h.
func fix(base time.Time, sec int, lat, lon, speed float64) Point {
	return Point{
		Lat:         lat,
		Lon:         lon,
		Speed:       speed,
		ReceivedAt:  base.Add(time.Duration(sec) * time.Second),
		GpsFixValid: true,
	}
}

// TestTripDebounce proves a single jitter point (a transient stationary reading)
// inside the debounce window does NOT fragment a trip: the trip opens on motion
// and stays open across the jitter, only closing once a stop is sustained for the
// full debounce on received_at (TRK-03).
func TestTripDebounce(t *testing.T) {
	base := time.Date(2026, 6, 21, 12, 0, 0, 0, time.UTC)
	var s State

	// First moving point opens a trip.
	d0 := s.Advance(fix(base, 0, 0.0000, 0.0000, 40), testThresholds)
	require.True(t, d0.Accepted)
	require.True(t, d0.TripOpened, "first motion opens a trip")
	require.True(t, s.TripOpen)

	// 30s later: a single jitter point reads ~0 speed. This is INSIDE the 180s
	// debounce window, so it must NOT close the trip.
	d1 := s.Advance(fix(base, 30, 0.0010, 0.0000, 0), testThresholds)
	require.True(t, d1.Accepted)
	require.False(t, d1.TripClosed, "jitter inside debounce must not close the trip")
	require.True(t, s.TripOpen, "trip stays open across transient jitter")

	// 60s: back to motion (well within window). Trip still open, no new trip.
	d2 := s.Advance(fix(base, 60, 0.0020, 0.0000, 45), testThresholds)
	require.True(t, d2.Accepted)
	require.False(t, d2.TripOpened, "motion while already moving does not open a new trip")
	require.True(t, s.TripOpen)

	// Now a sustained stop: a stationary point at 90s starts the streak, and a
	// stationary point at 90+181s exceeds the debounce → trip closes.
	d3 := s.Advance(fix(base, 90, 0.0020, 0.0000, 0), testThresholds)
	require.True(t, d3.Accepted)
	require.False(t, d3.TripClosed, "stop not yet confirmed (debounce not elapsed)")

	d4 := s.Advance(fix(base, 90+181, 0.0020, 0.0000, 0), testThresholds)
	require.True(t, d4.Accepted)
	require.True(t, d4.TripClosed, "sustained stop past debounce closes the trip")
	require.False(t, s.TripOpen)
	require.False(t, s.Moving)
}

// TestStopIdle proves stop confirmation requires the debounce on received_at, and
// that idle is reported when the vehicle is ignition-on while stopped (TRK-04).
func TestStopIdle(t *testing.T) {
	base := time.Date(2026, 6, 21, 12, 0, 0, 0, time.UTC)
	var s State

	// Open a trip with motion.
	s.Advance(Point{Lat: 0, Lon: 0, Speed: 50, ReceivedAt: base, GpsFixValid: true, IgnitionOn: true}, testThresholds)
	require.True(t, s.Moving)

	// Stationary + ignition-on within the window: idle reported, trip not closed.
	dIdle := s.Advance(Point{Lat: 0.001, Lon: 0, Speed: 0, ReceivedAt: base.Add(10 * time.Second), GpsFixValid: true, IgnitionOn: true}, testThresholds)
	require.True(t, dIdle.Accepted)
	require.True(t, dIdle.Idle, "ignition-on while stopped is idle (TRK-04)")
	require.False(t, dIdle.TripClosed)

	// Sustained stop past debounce: trip closes. Still idle (ignition on).
	dStop := s.Advance(Point{Lat: 0.001, Lon: 0, Speed: 0, ReceivedAt: base.Add(200 * time.Second), GpsFixValid: true, IgnitionOn: true}, testThresholds)
	require.True(t, dStop.Accepted)
	require.True(t, dStop.TripClosed, "stop sustained past debounce closes the trip (TRK-04)")
	require.True(t, dStop.Idle)
	require.False(t, s.Moving)

	// Ignition-off while stopped is NOT idle.
	dOff := s.Advance(Point{Lat: 0.001, Lon: 0, Speed: 0, ReceivedAt: base.Add(260 * time.Second), GpsFixValid: true, IgnitionOn: false}, testThresholds)
	require.True(t, dOff.Accepted)
	require.False(t, dOff.Idle, "ignition-off while stopped is not idle")
}

// TestDistanceJumpFilter proves (a) a point implying an implausible speed is
// REJECTED and contributes zero distance / no trip change (TRK-05), and (b) an
// accepted sequence accumulates the expected haversine sum within tolerance.
func TestDistanceJumpFilter(t *testing.T) {
	base := time.Date(2026, 6, 21, 12, 0, 0, 0, time.UTC)

	t.Run("jump rejected contributes zero", func(t *testing.T) {
		var s State
		// Seed the first point.
		s.Advance(fix(base, 0, 0.0, 0.0, 30), testThresholds)
		before := s.DistanceM

		// A point ~1 degree of longitude away (~111 km at the equator) just 1s
		// later implies ~400000 km/h — far above the 200 km/h ceiling: REJECTED.
		dJump := s.Advance(fix(base, 1, 0.0, 1.0, 30), testThresholds)
		require.False(t, dJump.Accepted, "an implausible-speed point is rejected (TRK-05)")
		require.Equal(t, 0.0, dJump.DistanceDeltaM, "rejected point contributes zero distance")
		require.False(t, dJump.AppendPoint, "rejected point appends no route point")
		require.False(t, dJump.TripOpened)
		require.False(t, dJump.TripClosed)
		require.Equal(t, before, s.DistanceM, "state distance unchanged by a rejected point")
		// The rejected point must NOT have updated last-position bookkeeping.
		require.Equal(t, 0.0, s.LastLon, "rejected point must not advance last position")
	})

	t.Run("accepted sequence accumulates haversine", func(t *testing.T) {
		var s State
		// Three points ~0.001 deg apart in latitude, 60s apart. ~111 m per 0.001
		// deg latitude → implied speed ~6.7 km/h, well under the ceiling.
		s.Advance(fix(base, 0, 0.0000, 0.0, 10), testThresholds)
		s.Advance(fix(base, 60, 0.0010, 0.0, 10), testThresholds)
		s.Advance(fix(base, 120, 0.0020, 0.0, 10), testThresholds)

		// Expected: two haversine hops of 0.001 deg latitude each.
		hop := Haversine(0.0000, 0.0, 0.0010, 0.0)
		expected := 2 * hop
		require.InDelta(t, expected, s.DistanceM, expected*0.001, "distance is the haversine sum over accepted points")
		require.Greater(t, s.DistanceM, 0.0)
	})

	t.Run("invalid fix rejected", func(t *testing.T) {
		var s State
		d := s.Advance(Point{Lat: 0, Lon: 0, Speed: 10, ReceivedAt: base, GpsFixValid: false}, testThresholds)
		require.False(t, d.Accepted, "a point failing the fix gate is rejected")
		require.False(t, s.HasLast, "rejected first point seeds no state")
	})
}
