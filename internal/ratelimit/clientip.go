package ratelimit

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// clientIP returns the address that a request counts for. Behind our own proxy that
// is the last entry of X-Forwarded-For, the one the proxy added. Everything before
// it comes from the client, who can write there what they like.
//
// An IPv6 address counts by its /64. A single connection at home has that many, and
// could use a new address for every request.
func clientIP(r *http.Request, trustedProxy bool) string {
	if trustedProxy {
		if lines := r.Header.Values("X-Forwarded-For"); len(lines) > 0 {
			last := lines[len(lines)-1]
			if ip, err := netip.ParseAddr(strings.TrimSpace(last[strings.LastIndex(last, ",")+1:])); err == nil {
				return network(ip)
			}
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return host
	}
	return network(ip)
}

func network(ip netip.Addr) string {
	ip = ip.Unmap().WithZone("")
	if ip.Is6() {
		return netip.PrefixFrom(ip, 64).Masked().String()
	}
	return ip.String()
}
