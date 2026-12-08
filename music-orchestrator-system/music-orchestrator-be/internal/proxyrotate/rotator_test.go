package proxyrotate

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"music-orchestrator-be/internal/config"
	"music-orchestrator-be/internal/models"
	"music-orchestrator-be/internal/proxypanel"
	"music-orchestrator-be/internal/store"
)

// fakePanel plays ProxyPanel for one proxy whose IP is current. A rotation
// moves it to next: at once in the answer when reportNew, otherwise after
// delay probed reads (an async rotation, answered 202).
type fakePanel struct {
	mu        sync.Mutex
	calls     atomic.Int32
	errs      []error // Rotate's answer per call; nil = accepted
	gate      chan struct{}
	current   string
	last      string
	next      string
	reportNew bool
	// answer is the new_ip Rotate answers without the IP changing.
	answer string
	// stale is the current_ip a read without a probe shows.
	stale string
	delay int
	// rotated: a rotation was asked for, probed reads count in polls.
	// pending: the IP has not moved to next yet.
	rotated, pending bool
	polls            int
	cred             proxypanel.Credentials
	passSet          []string
	passErr          error
	blocked          string
}

func (f *fakePanel) Rotate(ctx context.Context, id string) (string, error) {
	n := int(f.calls.Add(1)) - 1
	if f.gate != nil {
		<-f.gate
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if n < len(f.errs) && f.errs[n] != nil {
		err := f.errs[n]
		var e *proxypanel.APIError
		if errors.As(err, &e) && e.Status >= 500 {
			f.rotated, f.pending = true, true // failed answer, rotation under way
		}
		return "", err
	}
	f.rotated, f.pending, f.polls = true, true, 0
	if f.reportNew {
		f.current, f.pending = f.next, false
		return f.next, nil
	}
	return f.answer, nil
}

func (f *fakePanel) Get(ctx context.Context, id string, probe bool) (proxypanel.Proxy, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.rotated && probe {
		f.polls++
		if f.pending && f.polls > f.delay && f.next != "" {
			f.current, f.pending = f.next, false
		}
	}
	current := f.current
	if !probe && f.stale != "" {
		current = f.stale
	}
	return proxypanel.Proxy{ID: id, CurrentIP: current, LastIP: f.last, RotationBlockedReason: f.blocked}, nil
}

func (f *fakePanel) Credentials(ctx context.Context, id string) (proxypanel.Credentials, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cred, nil
}

func (f *fakePanel) SetPassword(ctx context.Context, id, password string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.passSet = append(f.passSet, password)
	if f.passErr != nil {
		return f.passErr
	}
	f.cred.Password = password
	return nil
}

func newPanel() *fakePanel {
	return &fakePanel{current: "198.51.100.1", next: "203.0.113.5",
		cred: proxypanel.Credentials{Host: "gw.example", Port: 1080, Username: "pp1", Password: "pw"}}
}

func setup(t *testing.T, panel *fakePanel) (*Rotator, *store.Store) {
	t.Helper()
	st, err := store.New(&config.Config{DefaultDeviceTok: "tok", DefaultAdminUser: "admin", DefaultAdminPass: "admin123",
		DataFile: filepath.Join(t.TempDir(), "state.json")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	key, err := st.SaveProxyPanelKey("", "pt_live_test")
	if err != nil {
		t.Fatal(err)
	}
	st.UpsertProxies([]models.ProxyEndpoint{
		{ID: "pp", Name: "pp", Host: "gw.example", Port: 1080, Username: "pp1", Password: "pw", Status: models.ProxyStatusLive, ExitIP: "198.51.100.1", ProxyPanelID: "pp1", PanelKeyID: key.ID},
		{ID: "plain", Name: "plain", Host: "10.0.0.1", Port: 1080, Status: models.ProxyStatusLive},
	})
	for _, id := range []string{"a", "b"} {
		st.UpsertDevice(id, "iPhone "+id, "iOS 17", "")
		if err := st.AssignDeviceProxy(id, "pp"); err != nil {
			t.Fatal(err)
		}
		st.SetDeviceTunnelStatus(id, models.TunnelConnected, "198.51.100.1", time.Now())
	}
	r := New(st)
	r.NewPanel = func(string) Panel { return panel }
	r.Probe = nil
	r.SetUnit(time.Millisecond)
	return r, st
}

func TestRotateRecordsTheNewIP(t *testing.T) {
	panel := newPanel()
	panel.reportNew = true
	r, st := setup(t, panel)
	pushed := 0
	r.OnProxyChanged = func(string) { pushed++ }
	ip, err := r.Rotate(context.Background(), "pp", "test", "a")
	if err != nil || ip != "203.0.113.5" {
		t.Fatalf("Rotate = %q, %v", ip, err)
	}
	p, _ := st.GetProxy("pp")
	if p.ExitIP != "203.0.113.5" || p.LastRotatedAt.IsZero() {
		t.Fatalf("proxy after rotation: %+v", p)
	}
	for _, id := range []string{"a", "b"} {
		dev, _ := st.GetDevice(id)
		if dev.ProxyExitIP != "203.0.113.5" || dev.TunnelExitIP != "203.0.113.5" {
			t.Fatalf("device %s: proxy IP %q, tunnel IP %q", id, dev.ProxyExitIP, dev.TunnelExitIP)
		}
	}
	if logs := st.ListTelemetry(10); len(logs) == 0 || logs[0].Action != "PROXY_ROTATED" {
		t.Fatalf("no PROXY_ROTATED log: %+v", logs)
	}
	// The phones are told of the new IP, with when it came, so their
	// tunnels drop the old IP's sessions.
	if pushed != 1 {
		t.Fatalf("phones told %d times, want 1", pushed)
	}
	if cfg := st.ProxyConfigForDevice("a"); cfg == nil || cfg.RotatedAt != p.LastRotatedAt.Unix() || cfg.ExitIP != "203.0.113.5" {
		t.Fatalf("config sent to phones = %+v, want rotated_at %d", cfg, p.LastRotatedAt.Unix())
	}
}

// POST /rotate answers at once (202); the new IP is the first probed
// current_ip that differs from the old one.
func TestAsyncRotationWaitsForTheNewIP(t *testing.T) {
	panel := newPanel()
	panel.delay = 3
	r, _ := setup(t, panel)
	ip, err := r.Rotate(context.Background(), "pp", "", "")
	if err != nil || ip != "203.0.113.5" || panel.polls != 4 {
		t.Fatalf("Rotate = %q, %v after %d polls", ip, err, panel.polls)
	}
}

// ProxyPanel slow to show it: the IP seen through the proxy counts.
func TestProbeSeesTheNewIPFirst(t *testing.T) {
	panel := newPanel()
	panel.delay = 1000
	r, _ := setup(t, panel)
	probes := 0
	r.Probe = func(ctx context.Context, p models.ProxyEndpoint) string {
		probes++
		if probes < 3 {
			return "198.51.100.1" // still the old one
		}
		return "203.0.113.8"
	}
	if ip, err := r.Rotate(context.Background(), "pp", "", ""); err != nil || ip != "203.0.113.8" {
		t.Fatalf("Rotate = %q, %v", ip, err)
	}
}

func TestNoNewIPIsAnError(t *testing.T) {
	panel := newPanel()
	panel.next = ""
	r, st := setup(t, panel)
	if _, err := r.Rotate(context.Background(), "pp", "", ""); !errors.Is(err, ErrNoNewIP) {
		t.Fatalf("err = %v, want ErrNoNewIP", err)
	}
	if p, _ := st.GetProxy("pp"); p.ExitIP != "198.51.100.1" || !p.LastRotatedAt.IsZero() {
		t.Fatalf("proxy changed: %+v", p)
	}
}

// A server error after the request: the rotation may have started, so the
// new IP is looked for all the same.
func TestServerErrorStillLooksForTheNewIP(t *testing.T) {
	panel := newPanel()
	panel.errs = []error{&proxypanel.APIError{Status: http.StatusBadGateway}}
	r, _ := setup(t, panel)
	if ip, err := r.Rotate(context.Background(), "pp", "", ""); err != nil || ip != "203.0.113.5" {
		t.Fatalf("Rotate = %q, %v", ip, err)
	}
}

// No answer, a bad key or a proxy not in the account: no wait for a new
// IP, and no lock (the rotation did not start).
func TestRefusalsFailAtOnce(t *testing.T) {
	for _, refusal := range []error{
		&proxypanel.APIError{Status: http.StatusNotFound},
		&proxypanel.APIError{Status: http.StatusUnauthorized},
		errors.New("ProxyPanel: dial tcp: i/o timeout"),
	} {
		panel := newPanel()
		panel.errs = []error{refusal}
		r, _ := setup(t, panel)
		_, err := r.Rotate(context.Background(), "pp", "", "")
		if err == nil || panel.polls != 0 || r.RotateWait("pp") != 0 {
			t.Fatalf("%v: err = %v after %d polls, lock %v", refusal, err, panel.polls, r.RotateWait("pp"))
		}
	}

	paused := newPanel()
	paused.blocked = "not_active"
	r2, _ := setup(t, paused)
	if _, err := r2.Rotate(context.Background(), "pp", "", ""); err == nil || paused.calls.Load() != 0 {
		t.Fatalf("paused proxy: err = %v, %d rotate calls", err, paused.calls.Load())
	}
}

// Phones sharing a proxy that ask at the same time share one rotation.
func TestConcurrentCallsShareOneRotation(t *testing.T) {
	panel := newPanel()
	panel.reportNew = true
	panel.gate = make(chan struct{})
	r, _ := setup(t, panel)
	var wg sync.WaitGroup
	ips := make([]string, 3)
	for i := range ips {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ips[i], _ = r.Rotate(context.Background(), "pp", "", "")
		}(i)
	}
	deadline := time.Now().Add(2 * time.Second)
	for panel.calls.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if !r.Busy("pp") {
		t.Fatal("Busy is false during a rotation")
	}
	time.Sleep(20 * time.Millisecond) // let the other callers join
	close(panel.gate)
	wg.Wait()
	if n := panel.calls.Load(); n != 1 {
		t.Fatalf("%d rotations, want 1", n)
	}
	for _, ip := range ips {
		if ip != "203.0.113.5" {
			t.Fatalf("callers got %v", ips)
		}
	}
	if r.Busy("pp") {
		t.Fatal("still busy after the rotation")
	}
}

// Any other answer (a cooldown here): as the macOS app, no second rotate
// call, the new IP is waited for all the same. Someone else rotated the
// proxy just now: the IP it already shows is new to the phones.
func TestOtherAnswersStillWaitForTheNewIP(t *testing.T) {
	panel := newPanel()
	panel.errs = []error{&proxypanel.APIError{Status: http.StatusConflict, Code: "cooldown"}}
	panel.rotated, panel.pending = true, true // a rotation started by someone else
	r, _ := setup(t, panel)
	ip, err := r.Rotate(context.Background(), "pp", "", "")
	if err != nil || ip != "203.0.113.5" || panel.calls.Load() != 1 {
		t.Fatalf("Rotate = %q, %v after %d calls", ip, err, panel.calls.Load())
	}
}

// A proxy rotates at most once every 3 minutes (RotateLockSec units).
func TestLockAfterRotation(t *testing.T) {
	panel := newPanel()
	panel.reportNew = true
	r, _ := setup(t, panel)
	if _, err := r.Rotate(context.Background(), "pp", "", ""); err != nil {
		t.Fatal(err)
	}
	var locked *LockedError
	if _, err := r.Rotate(context.Background(), "pp", "", ""); !errors.As(err, &locked) || locked.RetryAfter() <= 0 || r.RotateWait("pp") <= 0 {
		t.Fatalf("second rotation: %v, wait %v", err, r.RotateWait("pp"))
	}
	if panel.calls.Load() != 1 {
		t.Fatalf("%d rotate calls, want 1", panel.calls.Load())
	}
	time.Sleep(time.Duration(RotateLockSec+20) * time.Millisecond)
	panel.next = "203.0.113.6"
	if ip, err := r.Rotate(context.Background(), "pp", "", ""); err != nil || ip != "203.0.113.6" {
		t.Fatalf("after the lock: %q, %v", ip, err)
	}
}

// With no current_ip the old IP is last_ip: the same IP coming back is not
// a new one.
func TestOldIPFallsBackToLastIP(t *testing.T) {
	panel := newPanel()
	panel.current, panel.last = "", "203.0.113.5"
	r, _ := setup(t, panel)
	if ip, err := r.Rotate(context.Background(), "pp", "", ""); !errors.Is(err, ErrNoNewIP) {
		t.Fatalf("Rotate = %q, %v; want ErrNoNewIP", ip, err)
	}
	if panel.polls != newIPPolls {
		t.Fatalf("%d polls, want %d", panel.polls, newIPPolls)
	}
}

// rotatedLog is the newest PROXY_ROTATED message, "" if none.
func rotatedLog(st *store.Store) string {
	for _, l := range st.ListTelemetry(50) {
		if l.Action == "PROXY_ROTATED" {
			return l.Message
		}
	}
	return ""
}

// As seen on 2026-12-09: ProxyPanel's current_ip read without a probe was
// an old IP (172.58.1.100), and the rotate answer's new_ip was the IP the
// proxy already had (172.58.1.226), which stayed. That is no new IP, and
// the log said "172.58.1.100 → 172.58.1.226, sau 1s".
func TestAnswerWithTheSameIPIsNoNewIP(t *testing.T) {
	panel := newPanel()
	panel.current, panel.stale, panel.answer, panel.next = "172.58.1.226", "172.58.1.100", "172.58.1.226", ""
	r, st := setup(t, panel)
	st.UpdateProxyHealth("pp", models.ProxyStatusLive, "172.58.1.226", "", 120, time.Now())

	_, err := r.Rotate(context.Background(), "pp", "", "a")
	if !errors.Is(err, ErrNoNewIP) || !strings.Contains(err.Error(), "IP vẫn là 172.58.1.226") ||
		!strings.Contains(err.Error(), "trả lời IP mới 172.58.1.226 nhưng đó là IP cũ") {
		t.Fatalf("err = %v", err)
	}
	if p, _ := st.GetProxy("pp"); p.ExitIP != "172.58.1.226" || !p.LastRotatedAt.IsZero() {
		t.Fatalf("proxy recorded a rotation: %+v", p)
	}
	if msg := rotatedLog(st); msg != "" {
		t.Fatalf("logged a rotation: %s", msg)
	}

	// Once the lock is over and the IP really changes, the log shows the
	// IP it had.
	time.Sleep(time.Duration(RotateLockSec+20) * time.Millisecond)
	panel.pending, panel.next = false, "172.58.7.7" // the first one is over
	if ip, err := r.Rotate(context.Background(), "pp", "", "a"); err != nil || ip != "172.58.7.7" {
		t.Fatalf("second rotation: %q, %v", ip, err)
	}
	if msg := rotatedLog(st); !strings.Contains(msg, "'pp': 172.58.1.226 → 172.58.7.7") {
		t.Fatalf("log = %q", msg)
	}
}

// ProxyPanel's probed current_ip can be stale too: an IP seen through the
// proxy decides, and ProxyPanel's old IP never counts as new.
func TestStalePanelIPIsNoNewIP(t *testing.T) {
	panel := newPanel()
	panel.current, panel.next = "172.58.1.100", "" // ProxyPanel never updates
	r, st := setup(t, panel)
	probes := 0
	r.Probe = func(ctx context.Context, p models.ProxyEndpoint) string {
		if probes++; probes <= 3 {
			return "172.58.1.226" // before, then twice unchanged
		}
		return "172.58.7.7"
	}
	if ip, err := r.Rotate(context.Background(), "pp", "", ""); err != nil || ip != "172.58.7.7" {
		t.Fatalf("Rotate = %q, %v", ip, err)
	}
	if msg := rotatedLog(st); !strings.Contains(msg, "172.58.1.226 → 172.58.7.7") {
		t.Fatalf("log = %q", msg)
	}
}

// ProxyPanel shows a new IP while the proxy still goes out from the old
// one: not done for the phones yet.
func TestPanelNewIPWaitsForTheProxy(t *testing.T) {
	panel := newPanel()
	r, _ := setup(t, panel)
	probes := 0
	r.Probe = func(ctx context.Context, p models.ProxyEndpoint) string {
		if probes++; probes <= 3 {
			return "198.51.100.1"
		}
		return "203.0.113.5"
	}
	if ip, err := r.Rotate(context.Background(), "pp", "", ""); err != nil || ip != "203.0.113.5" || probes != 4 {
		t.Fatalf("Rotate = %q, %v after %d probes", ip, err, probes)
	}
}

func TestRotateRefusesWithoutProxyPanel(t *testing.T) {
	panel := newPanel()
	r, st := setup(t, panel)
	if _, err := r.Rotate(context.Background(), "plain", "", ""); !errors.Is(err, ErrNotProxyPanel) {
		t.Fatalf("plain proxy: err = %v", err)
	}
	if _, err := r.Rotate(context.Background(), "gone", "", ""); !errors.Is(err, store.ErrProxyNotFound) {
		t.Fatalf("unknown proxy: err = %v", err)
	}
	st.UpdateSettings(func(s *models.SystemSettings) { s.ProxyPanelKeys = nil })
	if _, err := r.Rotate(context.Background(), "pp", "", ""); !errors.Is(err, ErrNoKey) {
		t.Fatalf("no key: err = %v", err)
	}
	if panel.calls.Load() != 0 {
		t.Fatal("the API was called")
	}
}

// New connection details after a rotation are saved and sent to phones.
func TestCredentialsChangeAfterRotation(t *testing.T) {
	panel := newPanel()
	panel.reportNew = true
	panel.cred.Port = 2080
	r, st := setup(t, panel)
	var pushed []string
	r.OnProxyChanged = func(id string) { pushed = append(pushed, id) }
	if _, err := r.Rotate(context.Background(), "pp", "", ""); err != nil {
		t.Fatal(err)
	}
	p, _ := st.GetProxy("pp")
	if p.Port != 2080 || p.ID != "pp" || len(p.AssignedDeviceIDs) != 2 || p.Status != models.ProxyStatusLive {
		t.Fatalf("proxy = %+v", p)
	}
	if len(pushed) != 1 || pushed[0] != "pp" {
		t.Fatalf("pushed = %v", pushed)
	}
	// Reading them again with nothing new changes nothing.
	if changed, err := r.RefreshCredentials(context.Background(), "pp"); err != nil || changed || len(pushed) != 1 {
		t.Fatalf("refresh: changed=%v err=%v pushed=%v", changed, err, pushed)
	}
}

func TestEndpointFor(t *testing.T) {
	ForgetPasswordTries()
	def := DefaultsFrom(models.SystemSettings{})
	if def.Pass != BuiltinDefaultPass || def.User != "" {
		t.Fatalf("defaults = %+v", def)
	}
	src := newPanel()
	src.cred = proxypanel.Credentials{Host: "gw.example", Port: 1080} // no login, no password
	pp := proxypanel.Proxy{ID: "pp9", Label: "Phoenix 9"}
	pp.Location.City, pp.Location.StateCode, pp.Location.Carrier = "Phoenix", "AZ", "T-Mobile"

	// No password: the default one, set on ProxyPanel.
	ep, err := EndpointFor(context.Background(), src, pp, def)
	if err != nil || !ep.PasswordSet || ep.PasswordErr != nil || len(src.passSet) != 1 || src.passSet[0] != BuiltinDefaultPass {
		t.Fatalf("EndpointFor: %+v %v, set %v", ep, err, src.passSet)
	}
	if ep.Username != "pp9" || ep.Password != BuiltinDefaultPass || ep.Name != "Phoenix 9" || ep.ProxyPanelID != "pp9" ||
		ep.Place != "Phoenix, AZ · T-Mobile" || ep.ID != "proxy_gw.example_1080_pp9" {
		t.Fatalf("endpoint = %+v", ep)
	}
	// Once per proxy per run: no second try, the default all the same.
	src.cred.Password = ""
	if ep, _ := EndpointFor(context.Background(), src, pp, def); ep.PasswordSet || len(src.passSet) != 1 || ep.Password != BuiltinDefaultPass {
		t.Fatalf("second time: %+v, set %v", ep, src.passSet)
	}
	// Username: the API's, else the list's, else the default, else the ID.
	src.cred = proxypanel.Credentials{Host: "gw.example", Port: 1080, Password: "set"}
	if ep, _ := EndpointFor(context.Background(), src, pp, Defaults{User: "team", Pass: "x"}); ep.Username != "team" || ep.Password != "set" {
		t.Fatalf("default user: %+v", ep)
	}
	pp.Connection.Username = "pp9.group"
	if ep, _ := EndpointFor(context.Background(), src, pp, Defaults{User: "team"}); ep.Username != "pp9.group" || ep.PasswordSet {
		t.Fatalf("list user: %+v", ep)
	}
	src.cred.Username = "api-user"
	if ep, _ := EndpointFor(context.Background(), src, pp, Defaults{User: "team"}); ep.Username != "api-user" {
		t.Fatalf("API user: %+v", ep)
	}
}

// Setting the default password fails, or it is too short: the proxy is
// still added with it, and the failure is told.
func TestEndpointForPasswordFailures(t *testing.T) {
	ForgetPasswordTries()
	src := newPanel()
	src.cred = proxypanel.Credentials{Host: "gw.example", Port: 1080}
	src.passErr = &proxypanel.APIError{Status: http.StatusUnprocessableEntity}
	ep, err := EndpointFor(context.Background(), src, proxypanel.Proxy{ID: "pp7"}, Defaults{Pass: "secret123"})
	if err != nil || ep.PasswordSet || ep.PasswordErr == nil || ep.Password != "secret123" {
		t.Fatalf("failed set: %+v, %v", ep, err)
	}
	ep, err = EndpointFor(context.Background(), src, proxypanel.Proxy{ID: "pp8"}, Defaults{Pass: "abc"})
	if err != nil || ep.PasswordErr == nil || len(src.passSet) != 1 {
		t.Fatalf("short default: %+v, %v, PUT %d times", ep, err, len(src.passSet))
	}
}

// Each proxy gets its new IP through the key it was imported with (its own
// ProxyPanel account).
func TestRotateUsesTheProxysOwnKey(t *testing.T) {
	panel := newPanel()
	r, st := setup(t, panel)
	second, err := st.SaveProxyPanelKey("Acc 2", "pt_live_second")
	if err != nil {
		t.Fatal(err)
	}
	st.UpsertProxies([]models.ProxyEndpoint{{ID: "pp2", Name: "pp2", Host: "gw2.example", Port: 1080, Username: "u2",
		Status: models.ProxyStatusLive, ExitIP: "198.51.100.1", ProxyPanelID: "pp2", PanelKeyID: second.ID}})
	// One account per key, each with its own IPs.
	var used []string
	panels := map[string]*fakePanel{}
	r.NewPanel = func(key string) Panel {
		used = append(used, key)
		if panels[key] == nil {
			panels[key] = newPanel()
		}
		return panels[key]
	}
	if _, err := r.Rotate(context.Background(), "pp2", "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Rotate(context.Background(), "pp", "", ""); err != nil {
		t.Fatal(err)
	}
	if len(used) < 2 || used[0] != "pt_live_second" || used[len(used)-1] != "pt_live_test" {
		t.Fatalf("keys used = %v, want pt_live_second for pp2 then pt_live_test for pp", used)
	}
}
