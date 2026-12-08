package proxypanel

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func testClient(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return &Client{BaseURL: srv.URL + "/api/v1", Key: "pt_live_test"}
}

func TestRotate(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/proxies/pp123/rotate" {
			t.Errorf("got %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer pt_live_test" {
			t.Errorf("Authorization = %q", got)
		}
		_, _ = w.Write([]byte(`{"status":"rotated","completed":true,"rotation_id":null,"new_ip":"203.0.113.9"}`))
	})
	ip, err := c.Rotate(context.Background(), "pp123")
	if err != nil || ip != "203.0.113.9" {
		t.Fatalf("Rotate = %q, %v", ip, err)
	}
}

func TestRotateNullIP(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"status":"rotated","completed":true,"new_ip":null}`))
	})
	ip, err := c.Rotate(context.Background(), "pp123")
	if err != nil || ip != "" {
		t.Fatalf("Rotate = %q, %v; want \"\", nil", ip, err)
	}
}

// A cooldown is not final: the macOS app still waits for a new IP.
func TestRotateCooldown(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "35")
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"error":"Rotated less than a minute ago.","code":"cooldown","retryable":true,"retry_after":35,"state":"active"}`))
	})
	_, err := c.Rotate(context.Background(), "pp123")
	e, ok := err.(*APIError)
	if !ok || e.Code != "cooldown" || Final(err) || Refused(err) {
		t.Fatalf("err = %#v (final %v)", err, Final(err))
	}
}

func TestErrorCodeInErrorField(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write([]byte(`{"error":"capability_unavailable","message":"Rotation isn't offered for this proxy."}`))
	})
	_, err := c.Rotate(context.Background(), "pp123")
	e, ok := err.(*APIError)
	if !ok || e.Code != "capability_unavailable" || e.Message != "Rotation isn't offered for this proxy." {
		t.Fatalf("err = %#v", err)
	}
	if Final(err) {
		t.Fatal("a 422 counted as final")
	}
}

func TestList(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"proxies":[{"object":"proxy","id":"pp1","label":"Máy A","state":"active","last_ip":"198.51.100.1",
			"location":{"country_code":"US","state_code":"AZ","city":"Phoenix","carrier":"T-Mobile"},
			"connection":{"host":"gw.example","port":1080,"socks5_port":5000,"http_port":5001,"username":"pp1"},"started":true}]}`))
	})
	list, err := c.List(context.Background())
	if err != nil || len(list) != 1 {
		t.Fatalf("List = %v, %v", list, err)
	}
	p := list[0]
	if p.ID != "pp1" || p.Port() != 1080 || p.IP() != "198.51.100.1" || p.Place() != "Phoenix, AZ · T-Mobile" {
		t.Fatalf("proxy = %+v (port %d, ip %q, place %q)", p, p.Port(), p.IP(), p.Place())
	}
}

func TestParseCredentials(t *testing.T) {
	cases := []struct {
		name, body string
		want       Credentials
	}{
		{"fields", `{"host":"gw.example","port":1080,"username":"pp1","password":"secret1"}`,
			Credentials{"gw.example", 1080, "pp1", "secret1"}},
		{"port before socks5_port", `{"credentials":{"host":"gw.example","port":"1080","socks5_port":5000,"username":"pp1","password":"s"}}`,
			Credentials{"gw.example", 1080, "pp1", "s"}},
		{"socks5_port when no port", `{"host":"gw.example","socks5_port":5000,"username":"pp1","password":"s"}`,
			Credentials{"gw.example", 5000, "pp1", "s"}},
		{"1080 when no port at all", `{"host":"gw.example","username":"pp1","password":"s"}`,
			Credentials{"gw.example", 1080, "pp1", "s"}},
		{"fields beat the URL", `{"host":"gw.example","port":1080,"username":"pp1","password":"s","socks5_url":"socks5://other:x@gw2.example:9000"}`,
			Credentials{"gw.example", 1080, "pp1", "s"}},
		{"url only", `{"urls":{"socks5":"socks5://pp1:p%40ss@gw.example:1080","http":"http://pp1:p%40ss@gw.example:1081"}}`,
			Credentials{"gw.example", 1080, "pp1", "p@ss"}},
		{"no password set", `{"host":"gw.example","port":1080,"username":"pp1","password":null,"socks5_url":"socks5://pp1@gw.example:1080"}`,
			Credentials{"gw.example", 1080, "pp1", ""}},
		{"connection block", `{"connection":{"host":"gw.example","port":1080,"username":"pp1"},"password":"x"}`,
			Credentials{"gw.example", 1080, "pp1", "x"}},
	}
	for _, c := range cases {
		got, err := parseCredentials([]byte(c.body))
		if err != nil || got != c.want {
			t.Errorf("%s: got %+v, %v; want %+v", c.name, got, err, c.want)
		}
	}
	if _, err := parseCredentials([]byte(`{"username":"pp1"}`)); err == nil {
		t.Error("credentials without a host accepted")
	}
}

func TestNoKey(t *testing.T) {
	if _, err := (&Client{}).Rotate(context.Background(), "pp1"); err == nil {
		t.Fatal("call without a key accepted")
	}
}

func TestGetProbeAndSetPassword(t *testing.T) {
	var gotQuery, gotBody, gotType string
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/proxies/pp1":
			gotQuery = r.URL.RawQuery
			_, _ = w.Write([]byte(`{"id":"pp1","current_ip":null,"last_ip":"198.51.100.1","rotation_available":false,"rotation_blocked_reason":"cooldown"}`))
		case "/api/v1/proxies/pp1/password":
			if r.Method != http.MethodPut {
				t.Errorf("password: %s", r.Method)
			}
			gotType = r.Header.Get("Content-Type")
			b := make([]byte, 100)
			n, _ := r.Body.Read(b)
			gotBody = string(b[:n])
			w.WriteHeader(http.StatusNoContent)
		}
	})
	p, err := c.Get(context.Background(), "pp1", true)
	if err != nil || gotQuery != "probe=true" || p.CurrentIP != "" || p.IP() != "198.51.100.1" || p.RotationBlockedReason != "cooldown" {
		t.Fatalf("Get = %+v, %v (query %q)", p, err, gotQuery)
	}
	if err := c.SetPassword(context.Background(), "pp1", "abcdef123"); err != nil || gotBody != `{"password":"abcdef123"}` || gotType != "application/json" {
		t.Fatalf("SetPassword: %v, body %q, type %q", err, gotBody, gotType)
	}
}

func TestRotateAccepted202(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusAccepted) })
	if ip, err := c.Rotate(context.Background(), "pp1"); err != nil || ip != "" {
		t.Fatalf("Rotate = %q, %v", ip, err)
	}
}

func TestFriendlyErrors(t *testing.T) {
	for status, want := range map[int]string{401: "API key ProxyPanel không hợp lệ", 403: "API key ProxyPanel không hợp lệ", 404: "không còn trong tài khoản", 429: "giới hạn số lần gọi", 502: "HTTP 502"} {
		c := testClient(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(status) })
		_, err := c.List(context.Background())
		final := status == 401 || status == 403 || status == 404
		if err == nil || !strings.Contains(err.Error(), want) || Final(err) != final || Refused(err) != final {
			t.Errorf("HTTP %d: %v (final %v)", status, err, Final(err))
		}
	}
	// No answer at all is final too.
	c := &Client{BaseURL: "http://127.0.0.1:1/api/v1", Key: "pt_live_test"}
	if _, err := c.Rotate(context.Background(), "pp1"); !Final(err) || Refused(err) {
		t.Errorf("network error: %v (final %v)", err, Final(err))
	}
}
