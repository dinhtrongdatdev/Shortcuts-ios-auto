// Package netutil holds small helpers about the network side of a request.
package netutil

import (
	"net"
	"net/http"
	"strings"
)

// ClientIP is the address the request came from, without the port.
//
// The server runs behind Cloudflare and Caddy. Caddy replaces any incoming
// X-Forwarded-For with the address of its own peer, a Cloudflare edge, so
// Cloudflare's CF-Connecting-IP is the one that names the client. A front
// proxy that sets only X-Real-IP or X-Forwarded-For still works, and a
// direct connection falls back to its own address. These headers can be
// forged by whoever reaches the server directly: use the result for display
// and rate limiting, not to grant access.
func ClientIP(r *http.Request) string {
	for _, h := range []string{"CF-Connecting-IP", "X-Real-IP"} {
		if ip := strings.TrimSpace(r.Header.Get(h)); ip != "" {
			return ip
		}
	}
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		if ip := strings.TrimSpace(strings.Split(xff, ",")[0]); ip != "" {
			return ip
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
