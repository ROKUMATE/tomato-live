package main

import (
	"fmt"
	"io"
	"slices"
	"strings"
	"time"
)

// maxAnswers is how many unexpected answers the report spells out. One broken rule
// can cause hundreds of them. Every other violation is listed.
const maxAnswers = 10

// columns is the layout of both tables.
const columns = "%-48s %7s %8s %8s %8s"

// report writes the summary, and returns whether the server passed.
func (s *sim) report(w io.Writer) bool {
	h := s.h
	violations := check(h)
	s.api.mu.Lock() // an order that gave up may still have a request under way
	defer s.api.mu.Unlock()
	serverErrors := len(s.api.fails)
	line := func(format string, args ...any) { _, _ = fmt.Fprintf(w, format+"\n", args...) }

	line("\nSIMULATION %s against %s", s.run, s.api.base)
	line("  %d riders with capacity %d, %d restaurants, %d orders over %v, %g m/s, seed %d",
		s.riders, s.capacity, s.kitchens, s.orders, s.duration, s.speed, s.seed)
	clusters := ""
	if s.clusters {
		clusters = fmt.Sprintf(", orders in bursts of %d from %d restaurants", burstSize, min(burstKitchens, s.kitchens))
	}
	line("  took %v%s", s.now().Round(time.Second), clusters)

	c := h.count()
	waiting := 0
	var firstOffer, free, waited, accepted, delivered []time.Duration
	seen, won := map[string]moment{}, map[string]moment{}
	var expired, open, late, wins, batched, surge int
	for _, f := range h.offers {
		if first, ok := seen[f.order]; !ok || f.seen < first {
			seen[f.order] = f.seen
		}
		switch {
		case f.accepted > 0:
			wins++
			won[f.order] = f.accepted
			if f.batchedWith != "" {
				batched++
			}
		case f.gone > 0:
			expired++
		default:
			open++
		}
		if f.late {
			late++
		}
		if f.surge {
			surge++
		}
	}
	for _, o := range h.ours() {
		if o.closed == 0 && o.status == "READY" && o.rider == "" {
			waiting++
		}
		if at, ok := seen[o.id]; ok {
			took := at - o.ready
			firstOffer = append(firstOffer, took)
			if h.hadFreeRider(o) {
				free = append(free, took)
			} else {
				waited = append(waited, took)
			}
		}
		if at, ok := won[o.id]; ok {
			accepted = append(accepted, at-o.ready)
		}
		if o.closed > 0 {
			delivered = append(delivered, o.closed-o.ready)
		}
	}
	line("\nORDERS   %d created, %d delivered, %d not delivered, of which %d still wait for a rider",
		c.created, c.delivered, c.created-c.delivered, waiting)
	line("OFFERS   %d seen by riders: %d accepted, %d expired, %d still open. %d were to be accepted too late", len(h.offers), wins, expired, open, late)
	line("BONUS    %d orders were batched with another one. %d offers were made in a surge", batched, surge)
	line("REPEATS  sent twice at once: %d creates, %d webhooks, %d accepts", s.repeats.creates, s.repeats.webhooks, s.repeats.accepts)

	row := func(name string, took []time.Duration) {
		slices.Sort(took)
		if len(took) == 0 {
			line(columns, "  "+name, "0", "-", "-", "-")
			return
		}
		line(columns, "  "+name, fmt.Sprint(len(took)),
			short(percentile(took, 50)), short(percentile(took, 95)), short(percentile(took, 100)))
	}
	line("\n"+columns, "FROM READY TO", "count", "p50", "p95", "max")
	row("first offer", firstOffer)
	row("  a rider was free", free)
	row("  it had to wait for a rider", waited)
	row("accept", accepted)
	row("delivered", delivered)
	line("  As riders see it. They poll every %v, so up to %v of each time is not the server's.", pollEvery, pollEvery+stepEvery)
	events, gaps := map[string]int{}, 0
	for _, t := range h.trips {
		gaps += len(t.gaps)
		for _, e := range t.events {
			events[e.kind]++
		}
	}
	line("\nTRACKING %d orders followed by their customers, %d statuses, %d locations and %d ETAs seen, %d connections lost",
		len(h.trips), events["snapshot"]+events["status"], events["location"], events["eta"], gaps)
	line(columns, "  FROM PING TO", "count", "p50", "p95", "max")
	row("location event", h.pingToEvent())
	line("\n"+columns, "RESPONSE TIME", "count", "p50", "p95", "max")
	for _, endpoint := range sortedKeys(s.api.took) {
		row(endpoint, s.api.took[endpoint])
	}

	var codes []string
	statuses := make([]int, 0, len(s.api.codes))
	for status := range s.api.codes {
		statuses = append(statuses, status)
	}
	slices.Sort(statuses)
	for _, status := range statuses {
		name := fmt.Sprint(status)
		if status == noAnswer {
			name = "no answer"
		}
		codes = append(codes, fmt.Sprintf("%s: %d", name, s.api.codes[status]))
	}
	line("\nANSWERS     %s", strings.Join(codes, ", "))
	if serverErrors > 0 {
		line("5XX         %d", serverErrors)
		for _, f := range s.api.fails {
			line("  %s", f)
		}
	}
	byRule := map[string]int{}
	for _, v := range violations {
		byRule[v.rule]++
	}
	line("VIOLATIONS  %d", len(violations))
	for _, rule := range sortedKeys(byRule) {
		line("  %5d %s", byRule[rule], rule)
	}
	answers := 0
	for _, v := range violations {
		if v.rule == unexpectedAnswer {
			if answers++; answers > maxAnswers {
				continue
			}
		}
		line("  %s", v)
	}
	if answers > maxAnswers {
		line("  and %d more unexpected answers", answers-maxAnswers)
	}
	passed := len(violations) == 0 && serverErrors == 0
	if passed {
		line("RESULT      PASS")
	} else {
		line("RESULT      FAIL: %d violations, %d answers in the 500s", len(violations), serverErrors)
	}
	return passed
}

// short rounds a duration to what a person wants to read.
func short(d time.Duration) string {
	switch {
	case d < 10*time.Millisecond:
		return fmt.Sprintf("%.1fms", float64(d)/float64(time.Millisecond))
	case d < time.Second:
		return fmt.Sprintf("%dms", d.Milliseconds())
	default:
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
}
