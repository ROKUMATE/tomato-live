package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	attempts   = 5 // when the server does not answer, or answers with a 5xx
	retryPause = time.Second
	timeout    = 10 * time.Second
	noAnswer   = 0 // instead of a status
)

// The endpoints we call. :id and :offerId are filled in by request.ids.
const (
	epActors   = "POST /api/eval/actors"
	epCreate   = "POST /api/orders"
	epGet      = "GET /api/orders/:id"
	epStatus   = "POST /api/orders/:id/status"
	epWebhook  = "POST /api/payments/webhook" //nolint:gosec // a path, not a credential
	epLocation = "POST /api/riders/:id/location"
	epOffers   = "GET /api/riders/:id/offers"
	epAccept   = "POST /api/riders/:id/offers/:offerId/accept"
)

// api calls the server, and remembers how long every call took.
type api struct {
	base    string
	http    *http.Client
	streams *http.Client // without a time limit

	mu    sync.Mutex
	took  map[string][]time.Duration // by endpoint, answered calls only
	codes map[int]int                // calls by status, or noAnswer
}

func newAPI(base string, parallel int) *api {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConns, transport.MaxIdleConnsPerHost = parallel, parallel
	return &api{
		base: strings.TrimRight(base, "/"),
		http: &http.Client{Timeout: timeout, Transport: transport}, streams: &http.Client{Transport: transport},
		took: map[string][]time.Duration{}, codes: map[int]int{},
	}
}

type request struct {
	endpoint string
	ids      []string
	token    string
	body     any // sent as JSON, or as it is when it is a string
	header   map[string]string
}

func (r request) String() string {
	method, path, _ := strings.Cut(r.endpoint, " ")
	parts, next := strings.Split(path, "/"), 0
	for i, p := range parts {
		if strings.HasPrefix(p, ":") {
			parts[i] = r.ids[next]
			next++
		}
	}
	return method + " " + strings.Join(parts, "/")
}

type answer struct {
	status int
	body   []byte
	tries  int
	err    error // why there was no answer
}

// problem describes an answer for a person.
func (a answer) problem() string {
	if a.status == noAnswer {
		return fmt.Sprintf("no answer after %d tries: %v", a.tries, a.err)
	}
	return fmt.Sprintf("%d after %d tries: %.300s", a.status, a.tries, bytes.TrimSpace(a.body))
}

// send repeats a request that got no answer or a 5xx. Everything we send may be
// repeated: creates have a key, payment events an id, and accepts are idempotent.
func (a *api) send(r request) answer {
	for try := 1; ; try++ {
		status, body, err := a.once(r)
		if try == attempts || (status != noAnswer && status < 500) {
			return answer{status, body, try, err}
		}
		time.Sleep(retryPause)
	}
}

// both sends a request twice in parallel when twice is true.
func (a *api) both(r request, twice bool) []answer {
	answers := make([]answer, 1, 2)
	var wg sync.WaitGroup
	if twice {
		answers = answers[:2]
		wg.Go(func() { answers[1] = a.send(r) })
	}
	answers[0] = a.send(r)
	wg.Wait()
	return answers
}

func (a *api) once(r request) (status int, body []byte, err error) {
	var reader io.Reader
	switch b := r.body.(type) {
	case nil:
	case string:
		reader = strings.NewReader(b)
	default:
		raw, err := json.Marshal(b)
		if err != nil {
			return noAnswer, nil, err
		}
		reader = bytes.NewReader(raw)
	}
	method, path, _ := strings.Cut(r.String(), " ")
	// The client's timeout ends the request.
	req, err := http.NewRequestWithContext(context.Background(), method, a.base+path, reader)
	if err != nil {
		return noAnswer, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if r.token != "" {
		req.Header.Set("Authorization", "Bearer "+r.token)
	}
	for name, value := range r.header {
		req.Header.Set(name, value)
	}

	start := time.Now()
	res, err := a.http.Do(req)
	if err == nil {
		status = res.StatusCode
		body, err = io.ReadAll(res.Body)
		_ = res.Body.Close()
	}
	if err != nil {
		status, body = noAnswer, nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.codes[status]++
	if status != noAnswer {
		a.took[r.endpoint] = append(a.took[r.endpoint], time.Since(start))
	}
	return status, body, err
}

// serverErrors returns how many answers were in the 500s.
func (a *api) serverErrors() (n int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for status, count := range a.codes {
		if status >= 500 {
			n += count
		}
	}
	return n
}
