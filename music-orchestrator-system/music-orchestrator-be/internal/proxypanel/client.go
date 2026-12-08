// Package proxypanel talks to the ProxyPanel API (https://proxypanel.io,
// mobile SOCKS5 proxies): list the account's proxies, read their
// credentials, and give a proxy a new IP.
//
// The API's own catalogue is GET https://proxypanel.io/api/v1 (no key).
// Facts relied on here, from that catalogue, the documentation page and
// the team's macOS app that drives the same API (demo proxypanel.io.md):
//   - auth is "Authorization: Bearer <key>" (keys look like pt_live_…);
//   - POST /proxies/{id}/rotate starts a rotation (async, ~30–90 s): it may
//     answer 200 with {"status":"rotated","new_ip":…} once done, or 202
//     at once; new_ip may be null. Wait for the new IP with
//     GET /proxies/{id}?probe=true until current_ip changes;
//   - one rotation per proxy per minute: sooner answers 409 with
//     {"code":"cooldown","retry_after":<seconds>} and a Retry-After header;
//   - GET /proxies/{id}/credentials gives host, port, username and
//     password (only once one is set: PUT /proxies/{id}/password,
//     6–128 characters), plus ready-made socks5:// and http:// URLs.
//     They can change (after a rotation or relocation, say): read them
//     again rather than keeping them forever;
//   - current_ip is set only while a modem is attached; last_ip is the
//     last one seen.
package proxypanel

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const DefaultBaseURL = "https://proxypanel.io/api/v1"

type Client struct {
	// BaseURL defaults to DefaultBaseURL.
	BaseURL string
	Key     string
	// HTTP defaults to a client that waits up to 2 minutes: a rotation
	// answers only once the new IP is live.
	HTTP *http.Client
}

func New(key string) *Client {
	return &Client{Key: key}
}

// Proxy is one proxy of the account, as GET /proxies lists it.
type Proxy struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	State     string `json:"state"` // active, paused or expired
	Started   bool   `json:"started"`
	CurrentIP string `json:"current_ip"`
	LastIP    string `json:"last_ip"`
	// Only in GET /proxies/{id}: whether a rotation can start now, and why
	// not (not_bound, not_active, cooldown, capability_unavailable).
	RotationAvailable     *bool  `json:"rotation_available"`
	RotationBlockedReason string `json:"rotation_blocked_reason"`
	Location              struct {
		CountryCode string `json:"country_code"`
		StateCode   string `json:"state_code"`
		City        string `json:"city"`
		Carrier     string `json:"carrier"`
	} `json:"location"`
	Connection struct {
		Host       string `json:"host"`
		Port       int    `json:"port"`
		SOCKS5Port int    `json:"socks5_port"`
		Username   string `json:"username"`
	} `json:"connection"`
}

// IP is the proxy's exit IP as ProxyPanel last saw it, or "".
func (p Proxy) IP() string {
	if p.CurrentIP != "" {
		return p.CurrentIP
	}
	return p.LastIP
}

// Port is the SOCKS5 port: socks5_port where HTTP has a port of its own,
// otherwise the one port both share.
func (p Proxy) Port() int {
	if p.Connection.SOCKS5Port > 0 {
		return p.Connection.SOCKS5Port
	}
	return p.Connection.Port
}

// Place is "City, ST · Carrier" for showing where the proxy is.
func (p Proxy) Place() string {
	parts := []string{}
	if p.Location.City != "" {
		city := p.Location.City
		if p.Location.StateCode != "" {
			city += ", " + p.Location.StateCode
		}
		parts = append(parts, city)
	}
	if p.Location.Carrier != "" {
		parts = append(parts, p.Location.Carrier)
	}
	return strings.Join(parts, " · ")
}

// Credentials is what a SOCKS5 client needs to connect.
type Credentials struct {
	Host     string
	Port     int
	Username string
	Password string
}

// APIError is an answer other than 2xx.
type APIError struct {
	Status  int
	Code    string // e.g. cooldown, not_active, capability_unavailable
	Message string
	// RetryAfter is how long to wait before trying again, when the API
	// says (a cooldown).
	RetryAfter time.Duration
}

func (e *APIError) Error() string {
	switch e.Status {
	case http.StatusUnauthorized, http.StatusForbidden:
		return fmt.Sprintf("API key ProxyPanel không hợp lệ (HTTP %d)", e.Status)
	case http.StatusNotFound:
		return "proxy không còn trong tài khoản ProxyPanel (HTTP 404)"
	case http.StatusTooManyRequests:
		return "ProxyPanel đang giới hạn số lần gọi (HTTP 429), thử lại sau"
	}
	msg := e.Message
	if msg == "" {
		msg = http.StatusText(e.Status)
	}
	if e.Code != "" && !strings.Contains(msg, e.Code) {
		msg = e.Code + ": " + msg
	}
	return fmt.Sprintf("ProxyPanel HTTP %d: %s", e.Status, msg)
}

// Definite reports whether err says the request was refused, as opposed to
// a network error or a server error after which a rotation may still have
// started.
func Definite(err error) bool {
	var e *APIError
	return errors.As(err, &e) && e.Status < 500
}

// IsCooldown reports whether err is the one-rotation-per-minute limit.
func IsCooldown(err error) (time.Duration, bool) {
	var e *APIError
	if errors.As(err, &e) && e.Status == http.StatusConflict && (e.Code == "cooldown" || e.Code == "too_soon") {
		return e.RetryAfter, true
	}
	return 0, false
}

// List returns the account's proxies.
func (c *Client) List(ctx context.Context) ([]Proxy, error) {
	body, err := c.do(ctx, http.MethodGet, "/proxies", nil)
	if err != nil {
		return nil, err
	}
	// Documented as {"proxies":[…]}; a bare array is read too.
	var wrapped struct {
		Proxies []Proxy `json:"proxies"`
		Data    []Proxy `json:"data"`
	}
	if err := json.Unmarshal(body, &wrapped); err == nil {
		if wrapped.Proxies != nil {
			return wrapped.Proxies, nil
		}
		if wrapped.Data != nil {
			return wrapped.Data, nil
		}
	}
	var list []Proxy
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, fmt.Errorf("ProxyPanel: danh sách proxy không đọc được: %w", err)
	}
	return list, nil
}

// Get returns one proxy, with its live exit IP when ProxyPanel has one.
// probe makes ProxyPanel dial the proxy now for a fresh current_ip (slower;
// needs a password set on the proxy).
func (c *Client) Get(ctx context.Context, id string, probe bool) (Proxy, error) {
	path := "/proxies/" + url.PathEscape(id)
	if probe {
		path += "?probe=true"
	}
	body, err := c.do(ctx, http.MethodGet, path, nil)
	if err != nil {
		return Proxy{}, err
	}
	var wrapped struct {
		Proxy *Proxy `json:"proxy"`
	}
	if err := json.Unmarshal(body, &wrapped); err == nil && wrapped.Proxy != nil {
		return *wrapped.Proxy, nil
	}
	var p Proxy
	if err := json.Unmarshal(body, &p); err != nil {
		return Proxy{}, fmt.Errorf("ProxyPanel: proxy %s không đọc được: %w", id, err)
	}
	return p, nil
}

// Credentials returns how to connect to the proxy over SOCKS5.
func (c *Client) Credentials(ctx context.Context, id string) (Credentials, error) {
	body, err := c.do(ctx, http.MethodGet, "/proxies/"+url.PathEscape(id)+"/credentials", nil)
	if err != nil {
		return Credentials{}, err
	}
	return parseCredentials(body)
}

// Rotate starts giving the proxy a new IP. It returns the new IP when
// ProxyPanel says it (the rotation finished), or "" when it is still under
// way or not said: then wait for current_ip to change (Get with probe).
func (c *Client) Rotate(ctx context.Context, id string) (string, error) {
	body, err := c.do(ctx, http.MethodPost, "/proxies/"+url.PathEscape(id)+"/rotate", nil)
	if err != nil {
		return "", err
	}
	var res struct {
		NewIP string `json:"new_ip"`
	}
	_ = json.Unmarshal(body, &res) // a 202 may have no body
	return res.NewIP, nil
}

// SetPassword sets the proxy's SOCKS5 password (6–128 characters).
func (c *Client) SetPassword(ctx context.Context, id, password string) error {
	b, _ := json.Marshal(map[string]string{"password": password})
	_, err := c.do(ctx, http.MethodPut, "/proxies/"+url.PathEscape(id)+"/password", b)
	return err
}

func (c *Client) do(ctx context.Context, method, path string, payload []byte) ([]byte, error) {
	if c.Key == "" {
		return nil, errors.New("chưa có API key ProxyPanel")
	}
	base := c.BaseURL
	if base == "" {
		base = DefaultBaseURL
	}
	var reqBody io.Reader
	if payload != nil {
		reqBody = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(base, "/")+path, reqBody)
	if err != nil {
		return nil, err
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Authorization", "Bearer "+c.Key)
	req.Header.Set("Accept", "application/json")
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 2 * time.Minute}
	}
	if _, ok := ctx.Deadline(); !ok && method == http.MethodGet {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		req = req.WithContext(ctx)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("ProxyPanel: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("ProxyPanel: %w", err)
	}
	if resp.StatusCode/100 != 2 {
		return nil, apiError(resp, body)
	}
	return body, nil
}

func apiError(resp *http.Response, body []byte) error {
	e := &APIError{Status: resp.StatusCode}
	var raw struct {
		Error      string          `json:"error"`
		Code       string          `json:"code"`
		Message    string          `json:"message"`
		Hint       string          `json:"hint"`
		RetryAfter json.RawMessage `json:"retry_after"`
	}
	if json.Unmarshal(body, &raw) == nil {
		e.Code = raw.Code
		// Some answers put the code in "error" ({"error":"too_soon"}).
		if e.Code == "" && raw.Error != "" && !strings.ContainsAny(raw.Error, " .") {
			e.Code = raw.Error
		}
		e.Message = firstNonEmpty(raw.Message, raw.Error, raw.Hint)
		if sec, err := strconv.ParseFloat(strings.Trim(string(raw.RetryAfter), `"`), 64); err == nil && sec > 0 {
			e.RetryAfter = time.Duration(sec * float64(time.Second))
		}
	} else {
		e.Message = strings.TrimSpace(string(bytes.TrimSpace(body)))
		if len(e.Message) > 200 {
			e.Message = e.Message[:200]
		}
	}
	if e.RetryAfter == 0 {
		if sec, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && sec > 0 {
			e.RetryAfter = time.Duration(sec) * time.Second
		}
	}
	return e
}

// parseCredentials reads the credentials answer. Its field names are not
// documented: it reads host/port/username/password (top level or under
// "credentials"), and a socks5:// URL wherever one appears, which wins
// for the parts it has.
func parseCredentials(body []byte) (Credentials, error) {
	var top map[string]any
	if err := json.Unmarshal(body, &top); err != nil {
		return Credentials{}, fmt.Errorf("ProxyPanel: thông tin đăng nhập proxy không đọc được: %w", err)
	}
	obj := top
	for _, k := range []string{"credentials", "proxy", "data"} {
		if inner, ok := top[k].(map[string]any); ok {
			obj = inner
			break
		}
	}
	if conn, ok := obj["connection"].(map[string]any); ok && str(obj["host"]) == "" {
		for k, v := range conn {
			if _, taken := obj[k]; !taken {
				obj[k] = v
			}
		}
	}
	var c Credentials
	c.Host = str(obj["host"])
	c.Port = num(obj["socks5_port"])
	if c.Port == 0 {
		c.Port = num(obj["port"])
	}
	c.Username = firstNonEmpty(str(obj["username"]), str(obj["user"]), str(obj["login"]))
	c.Password = firstNonEmpty(str(obj["password"]), str(obj["pass"]))
	if u := findSOCKS5URL(top); u != nil {
		if h := u.Hostname(); h != "" {
			c.Host = h
		}
		if p, err := strconv.Atoi(u.Port()); err == nil && p > 0 {
			c.Port = p
		}
		if u.User != nil {
			if name := u.User.Username(); name != "" {
				c.Username = name
			}
			if pass, ok := u.User.Password(); ok && pass != "" {
				c.Password = pass
			}
		}
	}
	if c.Host == "" || c.Port == 0 {
		return Credentials{}, errors.New("ProxyPanel: thông tin đăng nhập proxy thiếu host hoặc cổng")
	}
	return c, nil
}

// findSOCKS5URL looks through the answer for a socks5:// (or socks5h://)
// URL string.
func findSOCKS5URL(v any) *url.URL {
	switch t := v.(type) {
	case string:
		if strings.HasPrefix(t, "socks5://") || strings.HasPrefix(t, "socks5h://") {
			if u, err := url.Parse(t); err == nil {
				return u
			}
		}
	case map[string]any:
		for _, inner := range t {
			if u := findSOCKS5URL(inner); u != nil {
				return u
			}
		}
	case []any:
		for _, inner := range t {
			if u := findSOCKS5URL(inner); u != nil {
				return u
			}
		}
	}
	return nil
}

func str(v any) string {
	s, _ := v.(string)
	return strings.TrimSpace(s)
}

func num(v any) int {
	switch t := v.(type) {
	case float64:
		return int(t)
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(t))
		return n
	}
	return 0
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
