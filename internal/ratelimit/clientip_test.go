package ratelimit

import (
	"net/http/httptest"
	"testing"
)

func TestClientIP(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, remote string
		forwarded    []string // header lines
		proxy        bool
		want         string
	}{
		{"direct", "203.0.113.7:4711", nil, false, "203.0.113.7"},
		{"direct, and the header is made up", "203.0.113.7:4711", []string{"1.2.3.4"}, false, "203.0.113.7"},
		{"behind Caddy", "172.18.0.2:4711", []string{"203.0.113.7"}, true, "203.0.113.7"},
		{"only the last entry is Caddy's", "172.18.0.2:4711", []string{"1.2.3.4, 5.6.7.8,203.0.113.7"}, true, "203.0.113.7"},
		{"also over several lines", "172.18.0.2:4711", []string{"1.2.3.4", "5.6.7.8, 203.0.113.7 "}, true, "203.0.113.7"},
		{"never an entry further left", "172.18.0.2:4711", []string{"1.2.3.4, unknown"}, true, "172.18.0.2"},
		{"no header", "172.18.0.2:4711", nil, true, "172.18.0.2"},
		{"IPv6 counts by its network", "[2001:db8:1:2:3:4:5:6]:4711", nil, false, "2001:db8:1:2::/64"},
		{"the same network", "172.18.0.2:4711", []string{"2001:db8:1:2:ffff::1"}, true, "2001:db8:1:2::/64"},
		{"IPv4 written as IPv6", "[::ffff:203.0.113.7]:4711", nil, false, "203.0.113.7"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := httptest.NewRequestWithContext(t.Context(), "GET", "/", nil)
			r.RemoteAddr = tt.remote
			for _, line := range tt.forwarded {
				r.Header.Add("X-Forwarded-For", line)
			}
			if got := clientIP(r, tt.proxy); got != tt.want {
				t.Errorf("got %s, want %s", got, tt.want)
			}
		})
	}
}
