package main

import (
	"io"
	"net/http"
	"net/http/httptest"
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
