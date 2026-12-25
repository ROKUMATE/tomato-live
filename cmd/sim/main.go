// Command sim is the simulator (G2): moving riders and a stream of orders against
// a running server, over the public HTTP API only. It keeps its own record of what
// the server said, checks the rules of the brief against that, and exits with 1
// when one is broken, when a response is a 5xx, or when an order is lost.
//
// It must not import anything from internal/, so that it can't share a mistake
// with the server.
package main

import (
	"cmp"
	"errors"
	"flag"
	"fmt"
	"log"
	"math/rand/v2"
	"os"
	"strconv"
	"strings"
	"time"
)

type options struct {
	baseURL, secret                    string
	orders, riders, capacity, kitchens int
	duration, wait                     time.Duration
	ignoreRate, lateRate, speed        float64
	followRate                         float64
	seed                               uint64
	near                               point
	clusters                           bool
}

func main() {
	log.SetFlags(0)
	log.SetPrefix("sim: ")
	o, err := parse(os.Args[1:])
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err != nil {
		log.Print(err)
		os.Exit(2)
	}
	s := &sim{
		options: o, run: strconv.FormatUint(rand.Uint64(), 36), //nolint:gosec // not a secret
		start: time.Now(), api: newAPI(o.baseURL, 2*o.riders+100+int(o.followRate*float64(o.orders))), h: newHistory(),
	}
	if err := s.simulate(); err != nil {
		log.Fatal(err)
	}
	if !s.report(os.Stdout) {
		os.Exit(1)
	}
}

func parse(args []string) (options, error) {
	o := options{near: point{12.9716, 77.5946}}
	f := flag.NewFlagSet("sim", flag.ContinueOnError)
	f.StringVar(&o.baseURL, "base-url", cmp.Or(os.Getenv("BASE_URL"), "http://localhost:8080"), "the server; BASE_URL sets the default")
	f.IntVar(&o.orders, "orders", 200, "how many orders arrive")
	f.IntVar(&o.riders, "riders", 100, "how many riders work")
	f.IntVar(&o.capacity, "capacity", 2, "how many orders a rider can carry")
	f.IntVar(&o.kitchens, "restaurants", 10, "how many restaurants there are")
	f.DurationVar(&o.duration, "duration", 2*time.Minute, "the orders arrive spread over this time")
	f.DurationVar(&o.wait, "wait", 10*time.Minute, "how long to wait for the last deliveries after the last order")
	f.Float64Var(&o.ignoreRate, "ignore-rate", 0.1, "share of offers that riders don't answer")
	f.Float64Var(&o.lateRate, "late-rate", 0.05, "share of offers that riders accept after their 30 seconds")
	f.Float64Var(&o.followRate, "follow", 0.1, "share of orders whose customers follow them live")
	f.Float64Var(&o.speed, "speed", 25, "how fast riders move, in metres per second")
	f.Uint64Var(&o.seed, "seed", 0, "repeats the choices of an earlier run, though not its timing; 0 picks one")
	f.BoolVar(&o.clusters, "clusters", false, "orders come in bursts from a few restaurants, for customers who live close together")
	f.Func("near", "centre of the city as lat,lng (default 12.9716,77.5946)", func(v string) error {
		lat, lng, _ := strings.Cut(v, ",")
		var errs [2]error
		o.near.Lat, errs[0] = strconv.ParseFloat(strings.TrimSpace(lat), 64)
		o.near.Lng, errs[1] = strconv.ParseFloat(strings.TrimSpace(lng), 64)
		return errors.Join(errs[:]...)
	})
	if err := f.Parse(args); err != nil {
		return o, err
	}
	o.secret = cmp.Or(os.Getenv("WEBHOOK_SECRET"), "whsec_aiopen_r2_test") // the brief's
	if o.seed == 0 {
		o.seed = rand.Uint64N(1_000_000) + 1 //nolint:gosec // as above
	}
	const maxActors = 1000 // in one call
	switch {
	case f.NArg() > 0:
		return o, fmt.Errorf("unexpected argument %q", f.Arg(0))
	case o.orders < 1 || o.riders < 1 || o.riders > maxActors || o.kitchens < 1 || o.kitchens > maxActors || o.capacity < 1:
		return o, fmt.Errorf("orders, riders, restaurants and capacity must be at least 1, and riders and restaurants at most %d", maxActors)
	case o.duration < 0 || o.wait <= 0 || o.speed <= 0:
		return o, errors.New("duration, wait and speed must be positive")
	case o.ignoreRate < 0 || o.lateRate < 0 || o.ignoreRate+o.lateRate >= 1:
		return o, errors.New("ignore-rate and late-rate must be shares that add up to less than 1")
	case o.followRate < 0 || o.followRate > 1:
		return o, errors.New("follow must be a share")
	}
	return o, nil
}
