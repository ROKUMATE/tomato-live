// Command demo shows one bonus feature against a running server, in under a minute
// and in words. The scripts/demo-*.sh run it.
//
//	demo ratelimit|batching|surge BASE_URL
//
// It uses the public HTTP API only, creates accounts of its own somewhere on earth,
// and cancels or delivers its orders at the end. It exits with 1 when the feature
// does not do what it says.
package main

import (
	"fmt"
	"os"
	"strings"
	"time"
)

var demos = map[string]struct {
	title string
	run   func(*demo)
}{
	"ratelimit": {"RATE LIMITING: a flood is stopped, everybody else is served", rateLimit},
	"batching":  {"BATCHING: one rider fetches two orders on one trip", batching},
	"surge":     {"SURGE: where riders are scarce, the search goes further", surge},
}

func main() {
	if len(os.Args) != 3 || demos[os.Args[1]].run == nil {
		fmt.Fprintln(os.Stderr, "usage: demo ratelimit|batching|surge BASE_URL, like: demo surge https://api.example.com")
		os.Exit(2)
	}
	d, chosen := newDemo(os.Args[2], os.Stdout), demos[os.Args[1]]
	d.say("%s\nServer: %s", chosen.title, d.base)
	began := time.Now()
	d.play(chosen.run)
	if d.failed {
		d.say("\nRESULT  FAIL after %.0fs", time.Since(began).Seconds())
		os.Exit(1)
	}
	d.say("\nRESULT  PASS in %.0fs", time.Since(began).Seconds())
}

// say prints a line.
func (d *demo) say(format string, args ...any) { _, _ = fmt.Fprintf(d.out, format+"\n", args...) }

// step prints what happens next.
func (d *demo) step(format string, args ...any) { d.say("\n"+format, args...) }

// check prints a finding, and whether it is what the feature promises.
func (d *demo) check(ok bool, format string, args ...any) {
	mark := "  ok    "
	if !ok {
		mark, d.failed = "  FAIL  ", true
	}
	d.say("%s%s", mark, strings.ReplaceAll(fmt.Sprintf(format, args...), "\n", "\n        "))
}
