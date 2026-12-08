// Package proxyrotate manages ProxyPanel proxies for the phones: gives a
// proxy a new IP (one rotation at a time per proxy), keeps its connection
// details current, and builds list entries from ProxyPanel's.
//
// It follows how the team's macOS app drives the same API (demo
// proxypanel.io.md):
//   - a proxy rotates at most once every 3 minutes;
//   - POST /rotate may answer at once (202), and the new_ip of its answer
//     is not taken on trust (it can be the IP the proxy already had). The
//     new IP is the first one, read with GET /proxies/{id}?probe=true or
//     seen through the proxy every 3.5 s (30 times), that is none of the
//     old ones: what the proxy showed just before (seen through it, and
//     ProxyPanel's probed current_ip, else last_ip) and what this server
//     and the phones last saw. Seen through the proxy beats ProxyPanel;
//   - no answer, a bad key (401, 403) or a proxy not in the account (404)
//     stop at once; after any other answer the new IP is waited for all
//     the same;
//   - connection details are read again after each rotation and every 5
//     minutes, and phones get the new ones. A proxy with no password uses
//     the default one ("Pass mặc định"), set on ProxyPanel once per run.
package proxyrotate

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"music-orchestrator-be/internal/models"
	"music-orchestrator-be/internal/proxycheck"
	"music-orchestrator-be/internal/proxypanel"
	"music-orchestrator-be/internal/store"
)

var (
	ErrNotProxyPanel = errors.New("proxy này không nhập từ ProxyPanel nên không đổi IP được (bấm Nhập từ ProxyPanel)")
	ErrNoKey         = errors.New("key ProxyPanel của proxy này không còn (trang Proxy)")
	ErrNoNewIP       = errors.New("ProxyPanel chưa đổi được IP mới")
)

// LockedError is a rotation asked for within RotateLockSec of the last
// one of the same proxy.
type LockedError struct{ Left time.Duration }

func (e *LockedError) Error() string {
	return fmt.Sprintf("proxy vừa đổi IP, đổi lại được sau %ds (mỗi proxy tối đa 1 lần / 3 phút)", int(math.Ceil(e.Left.Seconds())))
}

// RetryAfter is how long until the proxy can rotate again.
func (e *LockedError) RetryAfter() time.Duration { return e.Left }

// Panel is the part of the ProxyPanel API used here.
type Panel interface {
	Rotate(ctx context.Context, id string) (string, error)
	Get(ctx context.Context, id string, probe bool) (proxypanel.Proxy, error)
	Credentials(ctx context.Context, id string) (proxypanel.Credentials, error)
	SetPassword(ctx context.Context, id, password string) error
}

// CredentialSource is what EndpointFor needs: read a proxy's connection
// details, and set a password on one that has none.
type CredentialSource interface {
	Credentials(ctx context.Context, id string) (proxypanel.Credentials, error)
	SetPassword(ctx context.Context, id, password string) error
}

const (
	// rotateTimeout bounds one rotation: the request and the wait for the
	// new IP.
	rotateTimeout = 7 * time.Minute
	// RotateLockSec is how long after a rotation is sent before the same
	// proxy can rotate again (the macOS app's 3-minute countdown).
	RotateLockSec = 180
	// newIPPollSec and newIPPolls: how often and how many times to look
	// for the new IP (as the macOS app: every 3.5 s, 30 times).
	newIPPollSec = 3.5
	newIPPolls   = 30
	// probeTimeout bounds one look at the IP through the proxy (the macOS
	// app's IP check: 6 s).
	probeTimeout = 6 * time.Second
	// CredentialWatchEvery is how often the connection details of the
	// ProxyPanel proxies phones use are read again.
	CredentialWatchEvery = 5 * time.Minute
	// BuiltinDefaultPass is the macOS app's default proxy password, used
	// when none is set in the settings.
	BuiltinDefaultPass = "anhyeuem1"
)

type Rotator struct {
	store *store.Store
	// NewPanel makes the API client for a key. Tests replace it.
	NewPanel func(key string) Panel
	// Probe returns the proxy's exit IP, seen by connecting through it
	// ("" if that fails). Tests replace it.
	Probe func(ctx context.Context, p models.ProxyEndpoint) string
	// OnProxyChanged is called after a proxy's connection details changed,
	// and after every new IP, so its phones get them (set before use). On
	// a new IP, apps from 5.5 restart their tunnel's engine (rotated_at).
	OnProxyChanged func(proxyID string)
	// unit is the real length of one second of waiting. Tests shrink it.
	unit time.Duration

	mu       sync.Mutex
	inflight map[string]*call
	// lockedUntil is when each proxy can rotate again.
	lockedUntil map[string]time.Time
}

type call struct {
	done chan struct{}
	ip   string
	err  error
}

func New(st *store.Store) *Rotator {
	return &Rotator{
		store:    st,
		NewPanel: func(key string) Panel { return proxypanel.New(key) },
		Probe: func(ctx context.Context, p models.ProxyEndpoint) string {
			ctx, cancel := context.WithTimeout(ctx, probeTimeout)
			defer cancel()
			return proxycheck.CheckOne(ctx, p, proxycheck.DefaultCheckURL).ExitIP
		},
		unit:        time.Second,
		inflight:    make(map[string]*call),
		lockedUntil: make(map[string]time.Time),
	}
}

// SetUnit makes every wait last n times unit instead of n seconds (tests).
func (r *Rotator) SetUnit(unit time.Duration) { r.unit = unit }

// Busy reports whether the proxy is getting a new IP right now.
func (r *Rotator) Busy(proxyID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.inflight[proxyID]
	return ok
}

// RotateWait is how long until the proxy can rotate again (0: now).
func (r *Rotator) RotateWait(proxyID string) time.Duration {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.lockLeftLocked(proxyID)
}

func (r *Rotator) lockLeftLocked(proxyID string) time.Duration {
	left := time.Until(r.lockedUntil[proxyID])
	if left <= 0 {
		delete(r.lockedUntil, proxyID)
		return 0
	}
	return left
}

func (r *Rotator) lock(proxyID string) {
	r.mu.Lock()
	r.lockedUntil[proxyID] = time.Now().Add(time.Duration(RotateLockSec) * r.unit)
	r.mu.Unlock()
}

func (r *Rotator) unlock(proxyID string) {
	r.mu.Lock()
	delete(r.lockedUntil, proxyID)
	r.mu.Unlock()
}

// Rotate gives the proxy a new IP and returns it. Every phone on the proxy
// goes out through the new IP. A call for a proxy already rotating waits
// for that rotation and returns its result: phones sharing a proxy share
// one rotation. Within RotateLockSec of the last rotation it returns a
// *LockedError. The rotation itself does not stop when ctx ends (the
// request is under way); the call returns. reason and deviceID go into
// the log.
func (r *Rotator) Rotate(ctx context.Context, proxyID, reason, deviceID string) (string, error) {
	r.mu.Lock()
	c, running := r.inflight[proxyID]
	if !running {
		if left := r.lockLeftLocked(proxyID); left > 0 {
			r.mu.Unlock()
			return "", &LockedError{Left: left}
		}
		c = &call{done: make(chan struct{})}
		r.inflight[proxyID] = c
		go func() {
			rctx, cancel := context.WithTimeout(context.Background(), rotateTimeout)
			defer cancel()
			c.ip, c.err = r.rotate(rctx, proxyID, reason, deviceID)
			r.mu.Lock()
			delete(r.inflight, proxyID)
			r.mu.Unlock()
			close(c.done)
		}()
	}
	r.mu.Unlock()
	select {
	case <-c.done:
		return c.ip, c.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func (r *Rotator) panelFor(proxyID string) (models.ProxyEndpoint, Panel, error) {
	p, ok := r.store.GetProxy(proxyID)
	if !ok {
		return p, nil, store.ErrProxyNotFound
	}
	if !p.CanRotate() {
		return p, nil, ErrNotProxyPanel
	}
	// The key the proxy was imported with: each key is its own ProxyPanel
	// account.
	key, ok := r.store.GetSettings().PanelKey(p.PanelKeyID)
	if !ok || key.APIKey == "" {
		return p, nil, ErrNoKey
	}
	return p, r.NewPanel(key.APIKey), nil
}

func (r *Rotator) rotate(ctx context.Context, proxyID, reason, deviceID string) (string, error) {
	p, panel, err := r.panelFor(proxyID)
	if err != nil {
		return "", err
	}
	started := time.Now()

	// The IP the proxy has now. ProxyPanel's current_ip without a probe can
	// be minutes old, so it is probed, and the IP is also looked at
	// through the proxy. What this server and the phones last saw counts
	// as old too: any of them coming back is not a new IP.
	panelIP := ""
	if d, err := panel.Get(ctx, p.ProxyPanelID, true); err == nil {
		switch d.RotationBlockedReason {
		case "not_active":
			return "", fmt.Errorf("proxy %s đang tạm dừng hoặc hết hạn trên ProxyPanel", p.Name)
		case "capability_unavailable":
			return "", fmt.Errorf("ProxyPanel không cho đổi IP proxy %s", p.Name)
		}
		panelIP = d.IP()
	} else if proxypanel.Refused(err) {
		return "", err
	}
	var old ipSet
	if r.Probe != nil {
		// Seen through the proxy beats ProxyPanel: first, so it is the one
		// the log shows.
		old.add(r.Probe(ctx, p))
	}
	old.add(panelIP)
	known := r.knownIPs(p)
	old.add(known...)
	oldIP := old.first()

	// As the macOS app: the 3-minute lock starts when the request goes
	// out, and ends at once if the rotation surely did not start.
	r.lock(proxyID)
	answered, err := panel.Rotate(ctx, p.ProxyPanelID)
	if proxypanel.Final(err) {
		r.unlock(proxyID)
		log.Printf("[ProxyRotate] %s: %v", p.Name, err)
		return "", err
	}
	if err != nil {
		log.Printf("[ProxyRotate] %s: %v; waiting for a new IP all the same", p.Name, err)
	}
	if answered != "" {
		log.Printf("[ProxyRotate] %s: ProxyPanel answered new_ip %s (old %v); waiting to see it", p.Name, answered, old)
	}
	if proxypanel.Cooldown(err) && len(known) > 0 {
		// Someone else gave the proxy a new IP less than a minute ago: the
		// one it has now is new if the phones have not used it.
		old = known
	}
	newIP := r.waitNewIP(ctx, panel, p, old)
	if newIP == "" {
		mins := max(1, int(time.Since(started).Minutes()+0.5))
		e := fmt.Errorf("%w: đã chờ ~%d phút, IP vẫn là %s", ErrNoNewIP, mins, oldIP)
		if answered != "" && old.has(answered) {
			e = fmt.Errorf("%w (ProxyPanel trả lời IP mới %s nhưng đó là IP cũ)", e, answered)
		}
		if err != nil {
			e = fmt.Errorf("%w (ProxyPanel trả lời: %v)", e, err)
		}
		log.Printf("[ProxyRotate] %s: %v", p.Name, e)
		return "", e
	}
	r.store.ProxyRotated(proxyID, newIP, time.Now())
	// Connection details can change with the IP. The phones are told
	// either way: the sessions their tunnels hold through the old IP are
	// dead.
	if _, err := r.refreshCredentials(ctx, panel, proxyID); err != nil {
		log.Printf("[ProxyRotate] %s: connection details after the new IP: %v", p.Name, err)
	}
	if r.OnProxyChanged != nil {
		r.OnProxyChanged(proxyID)
	}

	msg := fmt.Sprintf("Đã đổi IP proxy '%s': %s → %s, sau %ds.", p.Name, oldIP, newIP, int(time.Since(started).Seconds()))
	if n := len(p.AssignedDeviceIDs); n > 1 {
		msg += fmt.Sprintf(" %d máy dùng proxy này cùng sang IP mới.", n)
	}
	if reason != "" {
		msg += " Lý do: " + reason
	}
	r.store.AddTelemetry(models.TelemetryLog{
		ID:       fmt.Sprintf("rotate_%d", time.Now().UnixNano()),
		DeviceID: deviceID,
		Action:   "PROXY_ROTATED",
		Status:   "OK",
		Message:  msg,
	})
	return newIP, nil
}

// waitNewIP looks for the proxy's new IP, an IP not in old: the IP seen
// through the proxy, which is the one phones go out from, else
// ProxyPanel's probed current_ip when the proxy cannot be reached through
// (it can be mid-change). While the proxy still shows an old IP, the
// rotation has not happened for the phones, whatever ProxyPanel says. ""
// if no new IP shows up in time.
func (r *Rotator) waitNewIP(ctx context.Context, panel Panel, p models.ProxyEndpoint, old ipSet) string {
	for try := 0; try < newIPPolls; try++ {
		if !r.sleep(ctx, newIPPollSec) {
			return ""
		}
		panelIP := ""
		if d, err := panel.Get(ctx, p.ProxyPanelID, true); err == nil && d.CurrentIP != "" && !old.has(d.CurrentIP) {
			panelIP = d.CurrentIP
		}
		seen := ""
		if r.Probe != nil {
			seen = r.Probe(ctx, p)
		}
		switch {
		case seen != "" && !old.has(seen):
			return seen
		case seen == "" && panelIP != "":
			return panelIP
		}
	}
	return ""
}

// knownIPs are the proxy's IPs as this server and its phones last saw
// them.
func (r *Rotator) knownIPs(p models.ProxyEndpoint) ipSet {
	var ips ipSet
	ips.add(p.ExitIP)
	for _, id := range p.AssignedDeviceIDs {
		if dev, ok := r.store.GetDevice(id); ok {
			ips.add(dev.TunnelExitIP, dev.ProxyExitIP)
		}
	}
	return ips
}

// ipSet is a few IPs, in the order they were added, each once.
type ipSet []string

func (s *ipSet) add(ips ...string) {
	for _, ip := range ips {
		if ip != "" && !s.has(ip) {
			*s = append(*s, ip)
		}
	}
}

func (s ipSet) has(ip string) bool { return slices.Contains(s, ip) }

// first is the IP to show for the set: "?" when it is empty.
func (s ipSet) first() string {
	if len(s) == 0 {
		return "?"
	}
	return s[0]
}

// RefreshCredentials reads the proxy's connection details from ProxyPanel
// again and saves them if they changed (then OnProxyChanged runs).
func (r *Rotator) RefreshCredentials(ctx context.Context, proxyID string) (bool, error) {
	_, panel, err := r.panelFor(proxyID)
	if err != nil {
		return false, err
	}
	changed, err := r.refreshCredentials(ctx, panel, proxyID)
	if err == nil && changed && r.OnProxyChanged != nil {
		r.OnProxyChanged(proxyID)
	}
	return changed, err
}

func (r *Rotator) refreshCredentials(ctx context.Context, panel Panel, proxyID string) (bool, error) {
	p, ok := r.store.GetProxy(proxyID)
	if !ok {
		return false, store.ErrProxyNotFound
	}
	pp := proxypanel.Proxy{ID: p.ProxyPanelID, Label: p.Name}
	pp.Connection.Username = p.Username
	ep, err := EndpointFor(ctx, panel, pp, DefaultsFrom(r.store.GetSettings()))
	if err != nil {
		return false, err
	}
	LogPassword(r.store, p.Name, ep)
	changed := r.store.UpdateProxyConnection(proxyID, ep.Host, ep.Port, ep.Username, ep.Password)
	if changed {
		r.store.AddTelemetry(models.TelemetryLog{
			ID:      fmt.Sprintf("ppcred_%d", time.Now().UnixNano()),
			Action:  "PROXY_CREDENTIALS_CHANGED",
			Status:  "OK",
			Message: fmt.Sprintf("ProxyPanel đổi thông tin kết nối của proxy '%s' (%s:%d → %s:%d): đã gửi cho các máy đang dùng.", p.Name, p.Host, p.Port, ep.Host, ep.Port),
		})
	}
	return changed, nil
}

// RunCredentialWatch reads the connection details of the ProxyPanel
// proxies that phones use every CredentialWatchEvery, until ctx ends.
func (r *Rotator) RunCredentialWatch(ctx context.Context) {
	t := time.NewTicker(CredentialWatchEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		settings := r.store.GetSettings()
		for _, p := range r.store.AssignedProxies() {
			if _, ok := settings.PanelKey(p.PanelKeyID); !ok || !p.CanRotate() || r.Busy(p.ID) {
				continue
			}
			cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			if _, err := r.RefreshCredentials(cctx, p.ID); err != nil {
				log.Printf("[ProxyPanel] credentials of %s: %v", p.Name, err)
			}
			cancel()
		}
	}
}

// Defaults is the login of a proxy when ProxyPanel gives none (the macOS
// app's "User mặc định" and "Pass mặc định").
type Defaults struct{ User, Pass string }

// DefaultsFrom reads them from the settings; no password set there means
// BuiltinDefaultPass.
func DefaultsFrom(s models.SystemSettings) Defaults {
	pass := strings.TrimSpace(s.ProxyDefaultPass)
	if pass == "" {
		pass = BuiltinDefaultPass
	}
	return Defaults{User: strings.TrimSpace(s.ProxyDefaultUser), Pass: pass}
}

// ValidDefaultPass reports whether ProxyPanel takes p as a password
// (6–128 characters).
func ValidDefaultPass(p string) bool {
	n := utf8.RuneCountInString(p)
	return n >= 6 && n <= 128
}

// Endpoint is a list entry built from ProxyPanel, and what happened when
// the proxy had no password.
type Endpoint struct {
	models.ProxyEndpoint
	// PasswordSet: the default password was set on ProxyPanel now.
	PasswordSet bool
	// PasswordErr: setting it failed (the default is used all the same).
	PasswordErr error
}

// passwordTries holds the proxies this server has tried to set the
// default password on: one try per proxy per run, as the macOS app.
var passwordTries = struct {
	sync.Mutex
	ids map[string]bool
}{ids: make(map[string]bool)}

// ForgetPasswordTries lets every proxy be tried again (tests).
func ForgetPasswordTries() {
	passwordTries.Lock()
	passwordTries.ids = make(map[string]bool)
	passwordTries.Unlock()
}

func firstPasswordTry(panelID string) bool {
	passwordTries.Lock()
	defer passwordTries.Unlock()
	if passwordTries.ids[panelID] {
		return false
	}
	passwordTries.ids[panelID] = true
	return true
}

// EndpointFor builds the list entry of a ProxyPanel proxy from its
// connection details, as the macOS app: the username is the API's, else
// the list's, else def.User, else the proxy ID; the password is the
// API's, else def.Pass, which is then set on ProxyPanel (the first time
// only) so that it works.
func EndpointFor(ctx context.Context, src CredentialSource, pp proxypanel.Proxy, def Defaults) (Endpoint, error) {
	c, err := src.Credentials(ctx, pp.ID)
	if err != nil {
		return Endpoint{}, err
	}
	user := firstNonEmpty(c.Username, pp.Connection.Username, def.User, pp.ID)
	out := Endpoint{ProxyEndpoint: models.ProxyEndpoint{
		ID:           EndpointID(c.Host, c.Port, user),
		Name:         firstNonEmpty(pp.Label, pp.ID),
		Host:         c.Host,
		Port:         c.Port,
		Username:     user,
		Password:     c.Password,
		Status:       models.ProxyStatusUnknown,
		ProxyPanelID: pp.ID,
		Place:        pp.Place(),
	}}
	if c.Password == "" {
		out.Password = def.Pass
		if firstPasswordTry(pp.ID) {
			if !ValidDefaultPass(def.Pass) {
				out.PasswordErr = errors.New("Pass mặc định phải dài 6–128 ký tự")
			} else if err := src.SetPassword(ctx, pp.ID, def.Pass); err != nil {
				out.PasswordErr = err
			} else {
				out.PasswordSet = true
			}
		}
	}
	return out, nil
}

// LogPassword notes in the log that the default password was set on the
// proxy, or could not be.
func LogPassword(st *store.Store, name string, ep Endpoint) {
	switch {
	case ep.PasswordSet:
		st.AddTelemetry(models.TelemetryLog{
			ID:      fmt.Sprintf("pppass_%d", time.Now().UnixNano()),
			Action:  "PROXY_PASSWORD_SET",
			Status:  "OK",
			Message: fmt.Sprintf("Proxy '%s' chưa có mật khẩu trên ProxyPanel: đã đặt Pass mặc định.", name),
		})
	case ep.PasswordErr != nil:
		st.AddTelemetry(models.TelemetryLog{
			ID:      fmt.Sprintf("pppass_%d", time.Now().UnixNano()),
			Action:  "PROXY_PASSWORD_FAILED",
			Status:  "WARN",
			Message: fmt.Sprintf("Proxy '%s' chưa có mật khẩu trên ProxyPanel và không đặt được Pass mặc định: %v. Máy vẫn dùng Pass mặc định; đặt mật khẩu đó trong ProxyPanel.", name, ep.PasswordErr),
		})
	}
}

// EndpointID names a proxy in the list. The login is part of it: one
// ProxyPanel gateway (host and port) serves many proxies, one per login.
func EndpointID(host string, port int, username string) string {
	if username == "" {
		return fmt.Sprintf("proxy_%s_%d", host, port)
	}
	return fmt.Sprintf("proxy_%s_%d_%s", host, port, username)
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func (r *Rotator) sleep(ctx context.Context, sec float64) bool {
	t := time.NewTimer(time.Duration(sec * float64(r.unit)))
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
