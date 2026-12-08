package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"music-orchestrator-be/internal/config"
	"music-orchestrator-be/internal/models"
	"music-orchestrator-be/internal/proxypanel"
	"music-orchestrator-be/internal/proxyrotate"
	"music-orchestrator-be/internal/store"
)

type fakePanelAPI struct {
	mu    sync.Mutex
	key   string
	list  []proxypanel.Proxy
	creds map[string]proxypanel.Credentials
}

func (f *fakePanelAPI) List(ctx context.Context) ([]proxypanel.Proxy, error) {
	if f.key != "pt_live_good" {
		return nil, &proxypanel.APIError{Status: 401, Message: "bad key"}
	}
	return f.list, nil
}

func (f *fakePanelAPI) Credentials(ctx context.Context, id string) (proxypanel.Credentials, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, ok := f.creds[id]
	if !ok {
		return c, errors.New("no credentials")
	}
	return c, nil
}

func (f *fakePanelAPI) SetPassword(ctx context.Context, id, password string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.creds[id]
	c.Password = password
	f.creds[id] = c
	return nil
}

func panelProxy(id, label, state string) proxypanel.Proxy {
	var p proxypanel.Proxy
	p.ID, p.Label, p.State = id, label, state
	p.Location.City, p.Location.StateCode, p.Location.Carrier = "Phoenix", "AZ", "T-Mobile"
	return p
}

func newPanelHandler(t *testing.T) (*Handler, *store.Store) {
	t.Helper()
	st, err := store.New(&config.Config{DefaultDeviceTok: "tok", DefaultAdminUser: "admin", DefaultAdminPass: "admin123",
		DataFile: filepath.Join(t.TempDir(), "state.json")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	h := &Handler{store: st}
	h.newPanel = func(key string) proxyPanelAPI {
		return &fakePanelAPI{
			key: key,
			list: []proxypanel.Proxy{
				panelProxy("pp1", "Proxy A", "active"),
				panelProxy("pp2", "", "active"),
				panelProxy("pp3", "Old", "expired"),
			},
			creds: map[string]proxypanel.Credentials{
				"pp1": {Host: "gw.example", Port: 1080, Username: "pp1", Password: "s1"},
				"pp2": {Host: "gw.example", Port: 1080, Username: "pp2"},
			},
		}
	}
	return h, st
}

func panelCall(h http.HandlerFunc, method, path, body string) (*httptest.ResponseRecorder, map[string]any) {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	rec := httptest.NewRecorder()
	h(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec, out
}

func TestImportProxyPanel(t *testing.T) {
	proxyrotate.ForgetPasswordTries()
	h, st := newPanelHandler(t)
	// A proxy pasted by hand earlier, with a phone on it.
	st.UpsertProxies(parseProxyLines("gw.example:1080:pp1:s1"))
	st.UpsertDevice("ph", "iPhone", "iOS 17", "")
	if err := st.AssignDeviceProxy("ph", proxyEndpointID("gw.example", 1080, "pp1")); err != nil {
		t.Fatal(err)
	}

	if rec, _ := panelCall(h.ImportProxyPanel, "POST", "/", `{}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("without a key: %d %s", rec.Code, rec.Body)
	}
	if rec, _ := panelCall(h.ImportProxyPanel, "POST", "/", `{"api_key":"pt_live_wrong"}`); rec.Code != http.StatusBadGateway {
		t.Fatalf("wrong key: %d %s", rec.Code, rec.Body)
	}
	if st.GetSettings().ProxyPanelAPIKey != "" {
		t.Fatal("a key that does not work was saved")
	}

	rec, out := panelCall(h.ImportProxyPanel, "POST", "/", `{"api_key":"pt_live_good"}`)
	if rec.Code != http.StatusOK || out["added"] != 1.0 || out["updated"] != 1.0 {
		t.Fatalf("import: %d %s", rec.Code, rec.Body)
	}
	if st.GetSettings().ProxyPanelAPIKey != "pt_live_good" {
		t.Fatal("the working key was not saved")
	}
	if inactive, _ := out["inactive"].([]any); len(inactive) != 1 {
		t.Fatalf("inactive = %v", out["inactive"])
	}
	if set, _ := out["password_set"].([]any); len(set) != 1 || set[0] != "pp2" {
		t.Fatalf("password_set = %v", out["password_set"])
	}
	// As the macOS app: the default password, set on ProxyPanel.
	if p2, ok := st.GetProxy(proxyEndpointID("gw.example", 1080, "pp2")); !ok || p2.Password != proxyrotate.BuiltinDefaultPass {
		t.Fatalf("pp2 password: %+v", p2)
	}
	p, ok := st.GetProxy(proxyEndpointID("gw.example", 1080, "pp1"))
	if !ok || p.ProxyPanelID != "pp1" || p.Name != "Proxy A" || p.Place != "Phoenix, AZ · T-Mobile" || len(p.AssignedDeviceIDs) != 1 {
		t.Fatalf("pasted proxy after import = %+v", p)
	}
	if len(st.ListProxies()) != 2 {
		t.Fatalf("%d proxies, want 2", len(st.ListProxies()))
	}

	// Again with the saved key: nothing new.
	if rec, out := panelCall(h.ImportProxyPanel, "POST", "/", ``); rec.Code != http.StatusOK || out["added"] != 0.0 || out["updated"] != 2.0 {
		t.Fatalf("second import: %d %s", rec.Code, rec.Body)
	}
}

func TestProxyPanelKeyIsNeverSentBack(t *testing.T) {
	h, st := newPanelHandler(t)
	rec, out := panelCall(h.UpdateSettings, "PUT", "/", `{"proxypanel_api_key":"pt_live_secret_key"}`)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "pt_live_secret_key") || out["proxypanel_key_set"] != true {
		t.Fatalf("save: %d %s", rec.Code, rec.Body)
	}
	if st.GetSettings().ProxyPanelAPIKey != "pt_live_secret_key" {
		t.Fatal("key not saved")
	}
	// An empty key keeps it; the switch turns the rule off.
	panelCall(h.UpdateSettings, "PUT", "/", `{"proxypanel_api_key":"","proxy_rotate_off":true}`)
	if s := st.GetSettings(); s.ProxyPanelAPIKey != "pt_live_secret_key" || s.ProxyRotateOn() {
		t.Fatalf("settings = %+v", s)
	}
	if rec, _ := panelCall(h.UpdateSettings, "PUT", "/", `{"proxypanel_api_key":"has spaces in it"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad key accepted: %d", rec.Code)
	}
	panelCall(h.UpdateSettings, "PUT", "/", `{"proxypanel_key_clear":true}`)
	if st.GetSettings().ProxyPanelAPIKey != "" {
		t.Fatal("key not cleared")
	}
}

// The default proxy login: the user is shown, the password never.
func TestProxyDefaultLogin(t *testing.T) {
	h, st := newPanelHandler(t)
	rec, out := panelCall(h.UpdateSettings, "PUT", "/", `{"proxy_default_user":" team ","proxy_default_pass":"Secret-pass9"}`)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "Secret-pass9") || out["proxy_default_pass_set"] != true || out["proxy_default_user"] != "team" {
		t.Fatalf("save: %d %s", rec.Code, rec.Body)
	}
	if d := proxyrotate.DefaultsFrom(st.GetSettings()); d.User != "team" || d.Pass != "Secret-pass9" {
		t.Fatalf("defaults = %+v", d)
	}
	for _, bad := range []string{`{"proxy_default_pass":"abc"}`, `{"proxy_default_pass":"has space1"}`, `{"proxy_default_user":"a:b"}`} {
		if rec, _ := panelCall(h.UpdateSettings, "PUT", "/", bad); rec.Code != http.StatusBadRequest {
			t.Fatalf("%s accepted: %d", bad, rec.Code)
		}
	}
	// An empty password keeps the saved one; clearing goes back to the
	// built-in one.
	panelCall(h.UpdateSettings, "PUT", "/", `{"proxy_default_pass":""}`)
	if st.GetSettings().ProxyDefaultPass != "Secret-pass9" {
		t.Fatal("empty password replaced the saved one")
	}
	panelCall(h.UpdateSettings, "PUT", "/", `{"proxy_default_pass_clear":true}`)
	if d := proxyrotate.DefaultsFrom(st.GetSettings()); d.Pass != proxyrotate.BuiltinDefaultPass {
		t.Fatalf("after clear: %+v", d)
	}
}

func TestRotateProxyWithoutRotator(t *testing.T) {
	h, st := newPanelHandler(t)
	st.UpsertProxies([]models.ProxyEndpoint{{ID: "p", Host: "h", Port: 1}})
	req := httptest.NewRequest("POST", "/api/v1/admin/proxies/p/rotate", nil)
	req.SetPathValue("id", "p")
	rec := httptest.NewRecorder()
	h.RotateProxy(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("code %d", rec.Code)
	}
}

func TestPastedLoginsOnOneGatewayStaySeparate(t *testing.T) {
	items := parseProxyLines("gw.example:1080:u1:p1\ngw.example:1080:u2:p2\n10.0.0.1:1080")
	if len(items) != 3 || items[0].ID == items[1].ID || items[2].ID != "proxy_10.0.0.1_1080" {
		t.Fatalf("ids = %q %q %q", items[0].ID, items[1].ID, items[2].ID)
	}
}

// rotatingPanel is a ProxyPanel whose rotations finish at once.
type rotatingPanel struct{ fakePanelAPI }

func (f *rotatingPanel) Rotate(ctx context.Context, id string) (string, error) {
	return "203.0.113.50", nil
}
func (f *rotatingPanel) Get(ctx context.Context, id string, probe bool) (proxypanel.Proxy, error) {
	return proxypanel.Proxy{ID: id, CurrentIP: "198.51.100.1"}, nil
}

func TestRotateProxyRunsInBackground(t *testing.T) {
	h, st := newPanelHandler(t)
	st.UpdateSettings(func(s *models.SystemSettings) { s.ProxyPanelAPIKey = "pt_live_good" })
	st.UpsertProxies([]models.ProxyEndpoint{
		{ID: "pp", Name: "pp", Host: "gw.example", Port: 1080, Username: "pp1", Password: "s1", ProxyPanelID: "pp1", Status: models.ProxyStatusLive, ExitIP: "198.51.100.1"},
		{ID: "plain", Name: "plain", Host: "10.0.0.1", Port: 1080},
	})
	rot := proxyrotate.New(st)
	rot.Probe = nil
	rot.NewPanel = func(string) proxyrotate.Panel {
		return &rotatingPanel{fakePanelAPI{creds: map[string]proxypanel.Credentials{"pp1": {Host: "gw.example", Port: 1080, Username: "pp1", Password: "s1"}}}}
	}
	h.SetRotator(rot)

	post := func(id string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/api/v1/admin/proxies/"+id+"/rotate", nil)
		req.SetPathValue("id", id)
		rec := httptest.NewRecorder()
		h.RotateProxy(rec, req)
		return rec
	}
	if rec := post("plain"); rec.Code != http.StatusBadRequest {
		t.Fatalf("proxy not from ProxyPanel: %d", rec.Code)
	}
	if rec := post("pp"); rec.Code != http.StatusAccepted {
		t.Fatalf("rotate: %d %s", rec.Code, rec.Body)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		if p, _ := st.GetProxy("pp"); p.ExitIP == "203.0.113.50" && !rot.Busy("pp") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the rotation never finished")
		}
		time.Sleep(10 * time.Millisecond)
	}
	// Within 3 minutes: refused, and the list says how long to wait.
	if rec := post("pp"); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "3 phút") {
		t.Fatalf("second rotate: %d %s", rec.Code, rec.Body)
	}
	rec := httptest.NewRecorder()
	h.ListProxies(rec, httptest.NewRequest("GET", "/", nil))
	var list []models.ProxyEndpoint
	_ = json.Unmarshal(rec.Body.Bytes(), &list)
	for _, p := range list {
		if p.ID == "pp" && (p.RotateWaitSec < 170 || p.RotateWaitSec > 180) {
			t.Fatalf("rotate_wait_sec = %d", p.RotateWaitSec)
		}
	}
}
