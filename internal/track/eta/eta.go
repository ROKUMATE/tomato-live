// Package eta estimates when an order arrives: ARCHITECTURE section 8. It is
// arithmetic only. It reads no clock, and knows neither Postgres nor Redis.
package eta

import (
	"time"

	"github.com/ROKUMATE/tomato-live/internal/platform/geo"
)

const (
	// DefaultSpeed is that of a rider who has not moved yet, in metres per second.
	// ping.lua starts with the same number.
	DefaultSpeed = 5.5
	// A red light must not push the ETA to infinity, nor a jump of the GPS to zero.
	minSpeed, maxSpeed = 3.0, 10.0

	// Handoff is how long it takes to pick an order up.
	Handoff = 2 * time.Minute

	detour   = 1.35   // roads are longer than a straight line
	approach = 2000.0 // metres to the restaurant while we don't know where the rider is
)

// Travel returns how long a rider at the default speed needs for a distance in a
// straight line.
func Travel(metres float64) time.Duration { return travel(metres, DefaultSpeed) }

// Approach is Travel to the restaurant while nobody knows where the rider is.
func Approach() time.Duration { return Travel(approach) }

func travel(metres, speed float64) time.Duration {
	return time.Duration(metres * detour / speed * float64(time.Second))
}

// Rider is where a rider is, and how fast they have been lately.
type Rider struct {
	At    geo.Point
	Speed float64 // metres per second
}

// Order is what the ETA needs to know of one.
type Order struct {
	Pickup, Drop geo.Point
	PickedUp     bool
	// SameStop means that the rider picks it up together with the order before it, or
	// is at the restaurant right now to do so.
	SameStop bool
	PrepLeft time.Duration // until the food is ready
}

// Estimate returns how long it takes until own is delivered. rider is nil while
// there is none, or when nobody knows where they are. ahead are the rider's other
// orders that they finish first, in that order.
func Estimate(rider *Rider, ahead []Order, own Order) time.Duration {
	speed := DefaultSpeed
	var at *geo.Point
	if rider != nil {
		speed, at = min(max(rider.Speed, minSpeed), maxSpeed), &rider.At
	}

	var total time.Duration
	finish := func(o Order) {
		switch {
		case !o.PickedUp && !o.SameStop:
			metres := approach
			if at != nil {
				metres = at.DistanceTo(o.Pickup)
			}
			total = max(total+travel(metres, speed), o.PrepLeft) + Handoff
			at = &o.Pickup
		case at == nil:
			at = &o.Pickup // the last place where we know they were
		}
		total += travel(at.DistanceTo(o.Drop), speed)
		at = &o.Drop
	}
	for _, o := range ahead {
		finish(o)
		total += Handoff // at that customer's door
	}
	finish(own)
	return total
}
