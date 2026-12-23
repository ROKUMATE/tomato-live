// Package geo holds positions: reading them from requests, and picking random ones.
package geo

import (
	"math"
	"math/rand/v2"
)

const metresPerDegree = 111_320

// Point is a position in degrees.
type Point struct {
	Lat float64 `json:"lat"`
	Lng float64 `json:"lng"`
}

// Input is a position as a client sends it, where either half may be missing.
type Input struct {
	Lat *float64 `json:"lat"`
	Lng *float64 `json:"lng"`
}

// Point returns the position. It adds to problems, under field, what is wrong
// with it.
func (in Input) Point(field string, problems map[string]string) Point {
	var p Point
	if in.Lat == nil || *in.Lat < -90 || *in.Lat > 90 {
		problems[field+".lat"] = "must be between -90 and 90"
	} else {
		p.Lat = *in.Lat
	}
	if in.Lng == nil || *in.Lng < -180 || *in.Lng > 180 {
		problems[field+".lng"] = "must be between -180 and 180"
	} else {
		p.Lng = *in.Lng
	}
	return p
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
