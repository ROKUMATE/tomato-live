package main

import (
	"bytes"
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

// demo talks to the server. What it can't go on without, it panics about with a
// stopped, which play catches.
type demo struct {
	base   string
	secret string // of the payment provider
	http   *http.Client
	out    io.Writer
	failed bool

	near        point // where all of this happens
	run         string
	riders      []account
	restaurant  account
	customer    account
	unfinished  map[string]bool // orders to cancel at the end
	ordersSoFar int
}

type stopped string

type point struct {
	Lat float64 `json:"lat"`
	Lng float64 `json:"lng"`
}

func (p point) north(metres float64) point { return point{p.Lat + metres/111_320, p.Lng} }

type account struct {
	ID    string `json:"id"`
	Token string `json:"token"`
}

type order struct {
	ID          string
	Total       json.Number
	Pickup      point
	BatchedWith string `json:"batched_with"`
	ETASeconds  *int   `json:"eta_seconds"`
}

type offer struct {
	OfferID     string  `json:"offer_id"`
	OrderID     string  `json:"order_id"`
	DistanceM   int     `json:"distance_m"`
	BatchedWith string  `json:"batched_with"`
	Surge       bool    `json:"surge"`
	SurgeRatio  float64 `json:"surge_ratio"`
}

func newDemo(base string, out io.Writer) *demo {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConnsPerHost = floodAtOnce
	return &demo{
		base:   strings.TrimRight(base, "/"),
		secret: cmp.Or(os.Getenv("WEBHOOK_SECRET"), "whsec_aiopen_r2_test"), // the brief's
		http:   &http.Client{Timeout: 15 * time.Second, Transport: transport},
		out:    out,
		// Nobody else's riders or orders are here.
		near:       point{rand.Float64()*100 - 50, rand.Float64()*340 - 170}, //nolint:gosec // any place will do
		run:        strconv.FormatUint(rand.Uint64(), 36),                    //nolint:gosec // not a secret
		unfinished: map[string]bool{},
	}
}

// play runs a demo and cleans up after it.
func (d *demo) play(run func(*demo)) {
	defer func() {
		d.cleanUp()
		if why := recover(); why != nil {
			message, ours := why.(stopped)
			if !ours {
				panic(why)
			}
			d.check(false, "%s", string(message))
		}
	}()
	run(d)
}

func (d *demo) stop(format string, args ...any) { panic(stopped(fmt.Sprintf(format, args...))) }

type answer struct {
	status int
	body   []byte
	header http.Header
}

func (a answer) number(header string) int {
	n, err := strconv.Atoi(a.header.Get(header))
	if err != nil {
		return -1
	}
	return n
}

// try sends body as JSON, or as it is when it is a string. headers alternate names
// and values.
func (d *demo) try(method, path, token string, body any, headers ...string) (answer, error) {
	raw, isText := body.(string)
	if !isText && body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return answer{}, err
		}
		raw = string(b)
	}
	req, err := http.NewRequestWithContext(context.Background(), method, d.base+path, strings.NewReader(raw)) //nolint:gosec // the server that the caller names
	if err != nil {
		return answer{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	res, err := d.http.Do(req) //nolint:gosec // as above
	if err != nil {
		return answer{}, err
	}
	defer func() { _ = res.Body.Close() }()
	b, err := io.ReadAll(res.Body)
	return answer{res.StatusCode, bytes.TrimSpace(b), res.Header}, err
}

// call is try for what has to work. It reads the answer into out, unless that is nil.
func (d *demo) call(out any, method, path, token string, body any, headers ...string) {
	a, err := d.try(method, path, token, body, headers...)
	if err != nil {
		d.stop("%s %s: %v", method, path, err)
	}
	if a.status >= 300 {
		d.stop("%s %s: %d %.300s", method, path, a.status, a.body)
	}
	if out != nil {
		if err := json.Unmarshal(a.body, out); err != nil {
			d.stop("%s %s: %v: %.300s", method, path, err, a.body)
		}
	}
}

// actors creates a restaurant, a customer and riders. No rider takes part until they
// ping: they wait far away.
func (d *demo) actors(riders, capacity int) {
	var made struct{ Riders, Restaurants, Customers []account }
	d.call(&made, "POST", "/api/eval/actors", "", map[string]any{
		"riders": riders, "restaurants": 1, "customers": 1, "near": d.near, "rider_capacity": capacity,
	})
	if len(made.Riders) != riders || len(made.Restaurants) != 1 || len(made.Customers) != 1 {
		d.stop("POST /api/eval/actors did not make the accounts")
	}
	d.riders, d.restaurant, d.customer = made.Riders, made.Restaurants[0], made.Customers[0]
	for _, r := range d.riders {
		d.ping(r, d.near.north(200_000))
	}
}

func (d *demo) ping(r account, at point) {
	d.call(nil, "POST", "/api/riders/"+r.ID+"/location", r.Token, at)
}

// ready places an order, pays for it, and has it cooked.
func (d *demo) ready(dropoff point) order {
	d.ordersSoFar++
	var o order
	d.call(&o, "POST", "/api/orders", d.customer.Token, map[string]any{
		"restaurant_id": d.restaurant.ID, "dropoff": dropoff,
		"items": []map[string]any{{"name": "Masala Dosa", "quantity": 2, "price": 120.5}},
	}, "Idempotency-Key", fmt.Sprintf("demo-%s-%d", d.run, d.ordersSoFar))
	d.unfinished[o.ID] = true

	event := fmt.Sprintf(`{"id":"evt-demo-%s-%d","type":"payment.succeeded","data":{"order_id":%q,"amount":%s}}`, d.run, d.ordersSoFar, o.ID, o.Total)
	at := time.Now().Unix()
	mac := hmac.New(sha256.New, []byte(d.secret))
	_, _ = fmt.Fprintf(mac, "%d.%s", at, event)
	d.call(nil, "POST", "/api/payments/webhook", "", event, "X-Signature", fmt.Sprintf("t=%d,v1=%s", at, hex.EncodeToString(mac.Sum(nil))))
	d.status(o, "ACCEPTED", d.restaurant)
	d.status(o, "READY", d.restaurant)
	return o
}

func (d *demo) status(o order, status string, by account) {
	d.call(nil, "POST", "/api/orders/"+o.ID+"/status", by.Token, map[string]string{"status": status})
}

func (d *demo) look(o order) order {
	d.call(&o, "GET", "/api/orders/"+o.ID, d.customer.Token, nil)
	return o
}

func (d *demo) offers(r account) []offer {
	var body struct{ Offers []offer }
	d.call(&body, "GET", "/api/riders/"+r.ID+"/offers", r.Token, nil)
	return body.Offers
}

// waitForOffer returns the first offer that one of riders gets for o, or for any order
// when o is nil, and who got it. who is -1 when nobody did.
func (d *demo) waitForOffer(o *order, atMost time.Duration, riders ...account) (who int, f offer) {
	for deadline := time.Now().Add(atMost); ; time.Sleep(200 * time.Millisecond) {
		for i, r := range riders {
			for _, f := range d.offers(r) {
				if o == nil || f.OrderID == o.ID {
					return i, f
				}
			}
		}
		if time.Now().After(deadline) {
			return -1, offer{}
		}
	}
}

func (d *demo) accept(r account, f offer) {
	d.call(nil, "POST", "/api/riders/"+r.ID+"/offers/"+f.OfferID+"/accept", r.Token, nil)
}

func (d *demo) deliver(o order, by account) {
	d.status(o, "DELIVERED", by)
	delete(d.unfinished, o.ID)
}

// cleanUp cancels what is left, so that no later rider is offered it.
func (d *demo) cleanUp() {
	for id := range d.unfinished {
		a, err := d.try("POST", "/api/orders/"+id+"/status", d.restaurant.Token, map[string]string{"status": "CANCELLED"})
		if err != nil || a.status != http.StatusOK {
			d.say("  note  order %s could not be cancelled: %d %v", id, a.status, err)
		}
	}
}
