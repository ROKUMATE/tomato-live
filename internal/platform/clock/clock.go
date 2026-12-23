// Package clock is the app's source of wall time, so tests can move it.
// Offer expiry never uses it: that is decided by clock_timestamp() in Postgres.
package clock

import "time"

// Clock returns the current time.
type Clock func() time.Time

// System is the real clock, in UTC.
func System() time.Time { return time.Now().UTC() }
