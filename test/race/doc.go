// Package race runs dispatch against its races (G1), on a real Postgres and a
// real Redis: `make race`.
//
// Every test has a world of its own: two complete copies of the app, each with
// its router, its dispatcher and its connections, on one database and one set of
// Redis keys. Timeouts are short, to force more races into less time.
package race
