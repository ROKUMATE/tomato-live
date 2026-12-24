package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// The server makes the change, but its first answer never arrives. The second try
// then gets a 409, which is not the server's mistake if the change was made.
func TestMoveWhoseAnswerIsLost(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		status, now string // what we ask for, and where the order is when we look
		want        bool
	}{
		{"READY", "READY", true},
		{"READY", "PICKED_UP", true}, // a rider was quicker than our second try
		{"READY", "DELIVERED", true},
		{"DELIVERED", "DELIVERED", true},
		{"READY", "ACCEPTED", false},
		{"READY", "CANCELLED", false},
		{"DELIVERED", "PICKED_UP", false},
	} {
		t.Run(tt.status+" and it is "+tt.now, func(t *testing.T) {
			t.Parallel()
			var tries atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet {
					_, _ = io.WriteString(w, `{"status":"`+tt.now+`"}`)
					return
				}
				if tries.Add(1) == 1 {
					panic(http.ErrAbortHandler) // cuts the connection
				}
				w.WriteHeader(http.StatusConflict)
			}))
			defer server.Close()
			s := &sim{start: time.Now(), api: newAPI(server.URL, 1), h: newHistory()}
			if got := s.move("o1", tt.status, "token", ""); got != tt.want {
				t.Errorf("got %t", got)
			}
			if got := len(s.h.mistakes) == 0; got != tt.want {
				t.Errorf("recorded %v", s.h.mistakes)
			}
		})
	}
}

// A 5xx has to say enough to find it in the server's log, also on the stream, and
// also when a proxy without our envelope answered.
func TestServerErrorsAreNamed(t *testing.T) {
	t.Parallel()
	var tries atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch tries.Add(1) {
		case 1:
			w.Header().Set("X-Request-ID", "req-1")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, `{"error":{"code":"LOCATION_STORE_UNAVAILABLE"}}`)
		case 2:
			w.WriteHeader(http.StatusBadGateway)
		}
	}))
	defer server.Close()
	s := &sim{start: time.Now(), api: newAPI(server.URL, 1), h: newHistory()}
	r := request{endpoint: epLocation, ids: []string{"r1"}}
	if _, _, err := s.api.once(r); err != nil {
		t.Fatal(err)
	}
	if _, fatal := s.watch(t.Context(), &trip{order: "o1"}, "token", func() {}); fatal {
		t.Error("a 502 on the stream may pass, so it must be tried again")
	}
	var report strings.Builder
	if s.report(&report) {
		t.Error("the run passed in spite of two answers in the 500s")
	}
	for _, want := range []string{
		"503 LOCATION_STORE_UNAVAILABLE  POST /api/riders/r1/location  request id req-1",
		"502 -  GET /api/orders/o1/track  request id -",
		time.Now().UTC().Format("2006-01-02T"),
	} {
		if !strings.Contains(report.String(), want) {
			t.Errorf("the report does not say %q:\n%s", want, &report)
		}
	}
}
