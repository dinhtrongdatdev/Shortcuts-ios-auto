package netutil

import (
	"net/http/httptest"
	"testing"
)

func TestClientIP(t *testing.T) {
	cases := []struct {
		name    string
		headers map[string]string
		remote  string
		want    string
	}{
		{"cloudflare wins", map[string]string{"CF-Connecting-IP": "113.1.2.3", "X-Forwarded-For": "172.70.1.1"}, "10.0.0.5:443", "113.1.2.3"},
		{"x-real-ip", map[string]string{"X-Real-IP": " 113.1.2.4 "}, "10.0.0.5:443", "113.1.2.4"},
		{"first forwarded", map[string]string{"X-Forwarded-For": "113.1.2.5, 172.70.1.1"}, "10.0.0.5:443", "113.1.2.5"},
		{"direct", nil, "192.168.1.23:5000", "192.168.1.23"},
		{"direct ipv6", nil, "[2001:db8::1]:5000", "2001:db8::1"},
		{"no port", nil, "192.168.1.23", "192.168.1.23"},
	}
	for _, c := range cases {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = c.remote
		for k, v := range c.headers {
			r.Header.Set(k, v)
		}
		if got := ClientIP(r); got != c.want {
			t.Errorf("%s: ClientIP = %q, want %q", c.name, got, c.want)
		}
	}
}
