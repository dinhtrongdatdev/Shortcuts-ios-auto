// Package proxyrotate manages ProxyPanel proxies for the phones: gives a
// proxy a new IP (one rotation at a time per proxy), keeps its connection
// details current, and builds list entries from ProxyPanel's.
//
// It follows how the team's macOS app drives the same API (demo
// proxypanel.io.md): a rotation is started with POST /rotate, which may
// answer at once (202); the new IP is the first current_ip, read with
// GET /proxies/{id}?probe=true every few seconds, that differs from the
// old one. ProxyPanel can change a proxy's connection details (after a
// rotation, say), so they are read again after each rotation and every
// few minutes, and phones get the new ones.
package proxyrotate

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log"
	"math/big"
	"sync"
	"time"

	"music-orchestrator-be/internal/models"
	"music-orchestrator-be/internal/proxycheck"
	"music-orchestrator-be/internal/proxypanel"
	"music-orchestrator-be/internal/store"
)

var (
	ErrNotProxyPanel = errors.New("proxy này không nhập từ ProxyPanel nên không đổi IP được (bấm Nhập từ ProxyPanel)")
	ErrNoKey         = errors.New("chưa lưu API key ProxyPanel (trang Proxy)")
	ErrNoNewIP       = errors.New("ProxyPanel chưa báo IP mới sau khoảng 2 phút")
)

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
	// rotateTimeout bounds one rotation: cooldown waits, the request, and
	// the wait for the new IP.
	rotateTimeout = 7 * time.Minute
	// maxCooldownWaits is how many times a rotation waits out the
	// one-per-minute limit before it gives up.
	maxCooldownWaits = 3
	// newIPPollSec and newIPPolls: how often and how many times to look
	// for the new IP (as the macOS app: every 3.5 s, about 2 minutes).
	newIPPollSec = 3.5
	newIPPolls   = 35
	// CredentialWatchEvery is how often the connection details of the
	// ProxyPanel proxies phones use are read again.
	CredentialWatchEvery = 5 * time.Minute
)

type Rotator struct {
	store *store.Store
	// NewPanel makes the API client for a key. Tests replace it.
	NewPanel func(key string) Panel
	// Probe returns the proxy's exit IP, seen by connecting through it
	// ("" if that fails). Tests replace it.
	Probe func(ctx context.Context, p models.ProxyEndpoint) string
	// OnCredentialsChanged is called after a proxy's connection details
	// changed, so its phones get them (set before use).
	OnCredentialsChanged func(proxyID string)
	// unit is the real length of one second of waiting. Tests shrink it.
	unit time.Duration

	mu       sync.Mutex
	inflight map[string]*call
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
			ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
			defer cancel()
			return proxycheck.CheckOne(ctx, p, proxycheck.DefaultCheckURL).ExitIP
		},
		unit:     time.Second,
		inflight: make(map[string]*call),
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

// Rotate gives the proxy a new IP and returns it. Every phone on the proxy
// goes out through the new IP. A call for a proxy already rotating waits
// for that rotation and returns its result: phones sharing a proxy share
// one rotation. The rotation itself does not stop when ctx ends (the
// request is under way); the call returns. reason and deviceID go into
// the log.
func (r *Rotator) Rotate(ctx context.Context, proxyID, reason, deviceID string) (string, error) {
	r.mu.Lock()
	c, running := r.inflight[proxyID]
	if !running {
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
	key := r.store.GetSettings().ProxyPanelAPIKey
	if key == "" {
		return p, nil, ErrNoKey
	}
	return p, r.NewPanel(key), nil
}

func (r *Rotator) rotate(ctx context.Context, proxyID, reason, deviceID string) (string, error) {
	p, panel, err := r.panelFor(proxyID)
	if err != nil {
		return "", err
	}
	started := time.Now()

	// The IP now, as ProxyPanel sees it; the one this server saw if it
	// has none.
	oldIP := p.ExitIP
	if d, err := panel.Get(ctx, p.ProxyPanelID, false); err == nil {
		if d.CurrentIP != "" {
			oldIP = d.CurrentIP
		}
		switch d.RotationBlockedReason {
		case "not_active":
			return "", fmt.Errorf("proxy %s đang tạm dừng hoặc hết hạn trên ProxyPanel", p.Name)
		case "capability_unavailable":
			return "", fmt.Errorf("ProxyPanel không cho đổi IP proxy %s", p.Name)
		}
	} else if proxypanel.Definite(err) {
		return "", err
	}

	newIP, err := r.callRotate(ctx, panel, p.ProxyPanelID)
	if err != nil && proxypanel.Definite(err) {
		log.Printf("[ProxyRotate] %s: %v", p.Name, err)
		return "", err
	}
	// A network or server error may come after the rotation started:
	// look for a new IP all the same.
	if newIP == "" || newIP == oldIP {
		newIP = r.waitNewIP(ctx, panel, p, oldIP)
	}
	if newIP == "" {
		if err == nil {
			err = ErrNoNewIP
		}
		log.Printf("[ProxyRotate] %s: %v", p.Name, err)
		return "", err
	}
	r.store.ProxyRotated(proxyID, newIP, time.Now())
	// Connection details can change with the IP.
	if changed, err := r.refreshCredentials(ctx, panel, proxyID); err == nil && changed && r.OnCredentialsChanged != nil {
		r.OnCredentialsChanged(proxyID)
	}

	if oldIP == "" {
		oldIP = "?"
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

// callRotate starts the rotation, waiting out the one-rotation-a-minute
// limit up to maxCooldownWaits times.
func (r *Rotator) callRotate(ctx context.Context, panel Panel, panelID string) (string, error) {
	for waits := 0; ; waits++ {
		ip, err := panel.Rotate(ctx, panelID)
		if err == nil {
			return ip, nil
		}
		wait, cooldown := proxypanel.IsCooldown(err)
		if !cooldown || waits >= maxCooldownWaits {
			return "", err
		}
		if wait <= 0 {
			wait = 60 * time.Second
		}
		if !r.sleep(ctx, wait.Seconds()+2) {
			return "", err
		}
	}
}

// waitNewIP looks for the proxy's new IP: ProxyPanel's current_ip (probed)
// first, and when it still shows the old one, the IP seen through the
// proxy (ProxyPanel can be slow to update). "" if none shows up in time.
func (r *Rotator) waitNewIP(ctx context.Context, panel Panel, p models.ProxyEndpoint, oldIP string) string {
	for try := 0; try < newIPPolls; try++ {
		if !r.sleep(ctx, newIPPollSec) {
			return ""
		}
		if d, err := panel.Get(ctx, p.ProxyPanelID, true); err == nil && d.CurrentIP != "" && d.CurrentIP != oldIP {
			return d.CurrentIP
		}
		if r.Probe != nil {
			if ip := r.Probe(ctx, p); ip != "" && ip != oldIP {
				return ip
			}
		}
	}
	return ""
}

// RefreshCredentials reads the proxy's connection details from ProxyPanel
// again and saves them if they changed (then OnCredentialsChanged runs).
func (r *Rotator) RefreshCredentials(ctx context.Context, proxyID string) (bool, error) {
	_, panel, err := r.panelFor(proxyID)
	if err != nil {
		return false, err
	}
	changed, err := r.refreshCredentials(ctx, panel, proxyID)
	if err == nil && changed && r.OnCredentialsChanged != nil {
		r.OnCredentialsChanged(proxyID)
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
	ep, _, err := EndpointFor(ctx, panel, pp)
	if err != nil {
		return false, err
	}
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
		if r.store.GetSettings().ProxyPanelAPIKey == "" {
			continue
		}
		for _, p := range r.store.AssignedProxies() {
			if !p.CanRotate() || r.Busy(p.ID) {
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

// EndpointFor builds the list entry of a ProxyPanel proxy from its
// connection details. The username falls back to the one in the list,
// then to the proxy ID; a proxy with no password gets a random one set on
// ProxyPanel (passwordSet), since phones log in with one.
func EndpointFor(ctx context.Context, src CredentialSource, pp proxypanel.Proxy) (models.ProxyEndpoint, bool, error) {
	c, err := src.Credentials(ctx, pp.ID)
	if err != nil {
		return models.ProxyEndpoint{}, false, err
	}
	user := c.Username
	if user == "" {
		user = pp.Connection.Username
	}
	if user == "" {
		user = pp.ID
	}
	passwordSet := false
	if c.Password == "" {
		pass := randomPassword()
		if err := src.SetPassword(ctx, pp.ID, pass); err != nil {
			return models.ProxyEndpoint{}, false, fmt.Errorf("proxy chưa có mật khẩu và không đặt được: %w", err)
		}
		c.Password, passwordSet = pass, true
	}
	name := pp.Label
	if name == "" {
		name = pp.ID
	}
	return models.ProxyEndpoint{
		ID:           EndpointID(c.Host, c.Port, user),
		Name:         name,
		Host:         c.Host,
		Port:         c.Port,
		Username:     user,
		Password:     c.Password,
		Status:       models.ProxyStatusUnknown,
		ProxyPanelID: pp.ID,
		Place:        pp.Place(),
	}, passwordSet, nil
}

// EndpointID names a proxy in the list. The login is part of it: one
// ProxyPanel gateway (host and port) serves many proxies, one per login.
func EndpointID(host string, port int, username string) string {
	if username == "" {
		return fmt.Sprintf("proxy_%s_%d", host, port)
	}
	return fmt.Sprintf("proxy_%s_%d_%s", host, port, username)
}

// randomPassword is 20 letters and digits (ProxyPanel takes 6–128).
func randomPassword() string {
	const chars = "abcdefghijkmnopqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	b := make([]byte, 20)
	for i := range b {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(chars))))
		if err != nil {
			panic(err)
		}
		b[i] = chars[n.Int64()]
	}
	return string(b)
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
