package main

import (
	"fmt"
	"net/http"
	"sync"
	"time"
)

const floodAtOnce = 50

func rateLimit(d *demo) {
	d.actors(2, 2)
	flooder, other := d.riders[0], d.riders[1]
	path := func(r account) string { return "/api/riders/" + r.ID + "/location" }

	d.step("Every answer says how much is left.")
	a, err := d.try("POST", path(flooder), flooder.Token, d.near)
	if err != nil {
		d.stop("%v", err)
	}
	limit := a.number("RateLimit-Limit")
	if limit < 1 {
		d.stop("there is no RateLimit-Limit header. Is RATE_LIMIT off on this server?")
	}
	d.check(a.number("RateLimit-Remaining") >= 0, "one ping: %d, RateLimit-Limit: %d, RateLimit-Remaining: %d, RateLimit-Reset: %d",
		a.status, limit, a.number("RateLimit-Remaining"), a.number("RateLimit-Reset"))

	d.step("One rider sends pings as fast as this machine can, instead of one every 5 seconds.")
	began := time.Now()
	served, refused, wrong := d.flood(path(flooder), flooder.Token)
	d.check(refused.status == http.StatusTooManyRequests, "%d pings were served, and then: %d after %.1fs", served, refused.status, time.Since(began).Seconds())
	if refused.status != http.StatusTooManyRequests {
		return
	}
	d.check(wrong == 0, "%d answers were something else than 200 or 429", wrong)
	wait := refused.number("Retry-After")
	d.check(wait > 0, "Retry-After: %d\n%s", wait, refused.body)

	d.step("Another rider, at the same address, does not notice.")
	a, err = d.try("POST", path(other), other.Token, d.near)
	d.check(err == nil && a.status == http.StatusOK, "their ping: %d", a.status)

	d.step("After Retry-After it works again.")
	time.Sleep(time.Duration(wait) * time.Second)
	a, err = d.try("POST", path(flooder), flooder.Token, d.near)
	d.check(err == nil && a.status == http.StatusOK, "%ds later: %d", wait, a.status)

	d.step("Without a token the address counts, and nobody can make one up.")
	const logins = 6
	least, loginLimit := d.fakeAddresses(logins)
	d.check(loginLimit > 0 && least <= loginLimit-logins+1,
		"%d logins, each with another X-Forwarded-For, share one limit of %d: %d are left", logins, loginLimit, least)
}

// flood pings until the first 429, which it returns with the number of pings before.
func (d *demo) flood(path, token string) (served int, refused answer, wrong int) {
	const atMost = 5000 // a server without a limit would take them for ever
	var mu sync.Mutex
	var wg sync.WaitGroup
	sent := 0
	for range floodAtOnce {
		wg.Go(func() {
			for {
				mu.Lock()
				done := refused.status != 0 || sent == atMost
				sent++
				mu.Unlock()
				if done {
					return
				}
				a, err := d.try("POST", path, token, d.near)
				mu.Lock()
				switch {
				case err == nil && a.status == http.StatusOK:
					served++
				case err == nil && a.status == http.StatusTooManyRequests:
					if refused.status == 0 {
						refused = a
					}
				default:
					wrong++
				}
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	return served, refused, wrong
}

// fakeAddresses tries to log in n times at once, from n addresses that are made up. It
// returns the lowest number of requests that were left, and the limit.
func (d *demo) fakeAddresses(n int) (least, limit int) {
	answers := make([]answer, n)
	var wg sync.WaitGroup
	for i := range answers {
		wg.Go(func() {
			// An error leaves an answer without headers, which counts as -1 below.
			answers[i], _ = d.try("POST", "/api/auth/login", "",
				map[string]string{"email": "nobody-" + d.run + "@demo.example.com", "password": "not-a-password"},
				"X-Forwarded-For", fmt.Sprintf("203.0.113.%d", i+1))
		})
	}
	wg.Wait()
	least = -1
	for _, a := range answers {
		left := a.number("RateLimit-Remaining")
		if left < 0 {
			continue
		}
		if limit = a.number("RateLimit-Limit"); least < 0 || left < least {
			least = left
		}
	}
	return least, limit
}
