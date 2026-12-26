// Package geo holds positions: reading them from requests, and picking random ones.
package geo

import (
	"fmt"
	"math"
	"math/rand/v2"

	"github.com/ROKUMATE/tomato-live/internal/platform/lenient"
)

const (
	metresPerDegree = 111_320
	earthRadius     = 6_371_000.0 // metres
)

// Point is a position in degrees.
type Point struct {
	Lat float64 `json:"lat"`
	Lng float64 `json:"lng"`
}

// Input is a position as a client sends it, where either half may be missing.
// The other names are aliases of lat and lng, which win.
type Input struct {
	Lat       *lenient.Float `json:"lat"`
	Lng       *lenient.Float `json:"lng"`
	Lon       *lenient.Float `json:"lon"`
	Latitude  *lenient.Float `json:"latitude"`
	Longitude *lenient.Float `json:"longitude"`
}

// Empty reports whether in has no coordinate at all.
func (in Input) Empty() bool {
	return in.Lat == nil && in.Lng == nil && in.Lon == nil && in.Latitude == nil && in.Longitude == nil
}

// Point returns the position. It adds what is wrong with it to problems, as
// field.lat and field.lng, or as lat and lng when field is empty.
func (in Input) Point(field string, problems map[string]string) Point {
	if field != "" {
		field += "."
	}
	return Point{
		Lat: degrees(field+"lat", 90, problems, in.Lat, in.Latitude),
		Lng: degrees(field+"lng", 180, problems, in.Lng, in.Lon, in.Longitude),
	}
}

func degrees(field string, limit float64, problems map[string]string, names ...*lenient.Float) float64 {
	problem := "is missing, and "
	for _, v := range names {
		if v == nil {
			continue
		}
		if at := float64(*v); -limit <= at && at <= limit { // NaN is outside
			return at
		}
		problem = ""
		break
	}
	problems[field] = fmt.Sprintf("%smust be a number between -%g and %g", problem, limit, limit)
	return 0
}

// DistanceTo returns the metres between p and q in a straight line (haversine).
func (p Point) DistanceTo(q Point) float64 {
	const rad = math.Pi / 180
	dLat, dLng := math.Sin((q.Lat-p.Lat)*rad/2), math.Sin((q.Lng-p.Lng)*rad/2)
	h := dLat*dLat + math.Cos(p.Lat*rad)*math.Cos(q.Lat*rad)*dLng*dLng
	return 2 * earthRadius * math.Asin(math.Sqrt(min(h, 1)))
}

// RandomWithin returns a random point at most radius metres from p, spread
// evenly over the circle. It is meant for cities, not for the poles.
func (p Point) RandomWithin(radius float64) Point {
	distance := radius * math.Sqrt(rand.Float64()) //nolint:gosec // test positions, not secrets
	angle := 2 * math.Pi * rand.Float64()          //nolint:gosec // as above
	lat := p.Lat + distance*math.Cos(angle)/metresPerDegree
	lng := p.Lng + distance*math.Sin(angle)/(metresPerDegree*math.Cos(p.Lat*math.Pi/180))
	return Point{Lat: lat, Lng: math.Remainder(lng, 360)}
}
