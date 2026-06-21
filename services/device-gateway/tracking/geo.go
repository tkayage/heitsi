package tracking

import "math"

// earthRadiusM is the mean Earth radius in metres, the standard value for
// great-circle (haversine) distance. Using the mean radius keeps the helper a
// single closed-form formula with no datum/ellipsoid dependency — adequate for
// vehicle telemetry distance accumulation and the GPS-jump implied-speed gate
// (RESEARCH §Don't Hand-Roll: "this you DO write").
const earthRadiusM = 6371000.0

// Haversine returns the great-circle distance in metres between two
// (latitude, longitude) points given in decimal degrees. It is the small,
// hand-written distance helper the tracking state machine accumulates over
// accepted points (TRK-05) and uses to compute implied speed for the GPS-jump
// filter. No geo dependency is pulled in for a single great-circle formula.
func Haversine(lat1, lon1, lat2, lon2 float64) float64 {
	const degToRad = math.Pi / 180.0
	phi1 := lat1 * degToRad
	phi2 := lat2 * degToRad
	dPhi := (lat2 - lat1) * degToRad
	dLambda := (lon2 - lon1) * degToRad

	a := math.Sin(dPhi/2)*math.Sin(dPhi/2) +
		math.Cos(phi1)*math.Cos(phi2)*math.Sin(dLambda/2)*math.Sin(dLambda/2)
	c := 2 * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))
	return earthRadiusM * c
}
