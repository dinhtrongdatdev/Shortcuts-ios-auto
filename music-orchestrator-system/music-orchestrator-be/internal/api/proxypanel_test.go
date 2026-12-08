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
	if len(st.GetSettings().ProxyPanelKeys) != 0 {
		t.Fatal("a key that does not work was saved")
	}

	rec, out := panelCall(h.ImportProxyPanel, "POST", "/", `{"api_key":"pt_live_good"}`)
	if rec.Code != http.StatusOK || out["added"] != 1.0 || out["updated"] != 1.0 {
		t.Fatalf("import: %d %s", rec.Code, rec.Body)
	}
	keys := st.GetSettings().ProxyPanelKeys
	if len(keys) != 1 || keys[0].APIKey != "pt_live_good" || keys[0].Name != "Key 1" || strings.Contains(rec.Body.String(), "pt_live_good") {
		t.Fatalf("saved keys = %+v, answer %s", keys, rec.Body)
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
	if !ok || p.ProxyPanelID != "pp1" || p.PanelKeyID != keys[0].ID || p.Name != "Proxy A" || p.Place != "Phoenix, AZ · T-Mobile" || len(p.AssignedDeviceIDs) != 1 {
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

func TestProxyPanelKeysAreNeverSentBack(t *testing.T) {
	h, st := newPanelHandler(t)
	if _, err := st.SaveProxyPanelKey("Acc 1", "pt_live_secret_one"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveProxyPanelKey("", "pt_live_secret_two"); err != nil {
		t.Fatal(err)
	}
	rec, out := panelCall(h.UpdateSettings, "PUT", "/", `{"proxy_rotate_off":true}`)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "pt_live_secret") || out["proxypanel_key_set"] != true {
		t.Fatalf("settings: %d %s", rec.Code, rec.Body)
	}
	keys, _ := out["proxypanel_keys"].([]any)
	if len(keys) != 2 || keys[0].(map[string]any)["name"] != "Acc 1" || keys[1].(map[string]any)["name"] != "Key 2" {
		t.Fatalf("proxypanel_keys = %v", out["proxypanel_keys"])
	}
	if s := st.GetSettings(); s.ProxyRotateOn() || len(s.ProxyPanelKeys) != 2 {
		t.Fatalf("settings = %+v", s)
	}
	// An old dashboard's single key is ignored.
	panelCall(h.UpdateSettings, "PUT", "/", `{"proxypanel_key_clear":true,"proxy_rotate_off":false}`)
	if s := st.GetSettings(); len(s.ProxyPanelKeys) != 2 || !s.ProxyRotateOn() {
		t.Fatalf("after an old request: %+v", s)
	}
}

// twoAccounts serves two ProxyPanel accounts, one per key.
func twoAccounts(h *Handler, one, two *[]proxypanel.Proxy) {
	creds := map[string]proxypanel.Credentials{
		"a1": {Host: "gw.example", Port: 1080, Username: "a1", Password: "x"},
		"a2": {Host: "gw.example", Port: 1080, Username: "a2", Password: "x"},
		"b1": {Host: "gw2.example", Port: 1080, Username: "b1", Password: "y"},
	}
	h.newPanel = func(key string) proxyPanelAPI {
		f := &fakePanelAPI{key: "pt_live_good", creds: creds}
		switch key {
		case "pt_live_account_one":
			f.list = *one
		case "pt_live_account_two":
			f.list = *two
		default:
			f.key = key
		}
		return f
	}
}

// Each key's proxies are grouped under it; pasted ones under none.
func TestImportProxyPanelGroupsProxiesByKey(t *testing.T) {
	proxyrotate.ForgetPasswordTries()
	h, st := newPanelHandler(t)
	one := []proxypanel.Proxy{panelProxy("a1", "A1", "active"), panelProxy("a2", "A2", "active")}
	two := []proxypanel.Proxy{panelProxy("b1", "B1", "active")}
	twoAccounts(h, &one, &two)
	st.UpsertProxies(parseProxyLines("10.9.9.9:1080:me:pw"))

	rec, out := panelCall(h.ImportProxyPanel, "POST", "/", `{"api_key":"pt_live_account_one","name":" Acc  1 "}`)
	if rec.Code != http.StatusOK || out["added"] != 2.0 {
		t.Fatalf("import 1: %d %s", rec.Code, rec.Body)
	}
	if rec, _ := panelCall(h.ImportProxyPanel, "POST", "/", `{"api_key":"pt_live_account_two","name":"acc 1"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("a name already used: %d %s", rec.Code, rec.Body)
	}
	rec, out = panelCall(h.ImportProxyPanel, "POST", "/", `{"api_key":"pt_live_account_two","name":"Acc 2"}`)
	if rec.Code != http.StatusOK || out["added"] != 1.0 {
		t.Fatalf("import 2: %d %s", rec.Code, rec.Body)
	}
	keys := st.GetSettings().ProxyPanelKeys
	if len(keys) != 2 || keys[0].Name != "Acc 1" || keys[1].Name != "Acc 2" {
		t.Fatalf("keys = %+v", keys)
	}
	if k, _ := out["key"].(map[string]any); k["id"] != keys[1].ID || k["name"] != "Acc 2" {
		t.Fatalf("key in the answer = %v", out["key"])
	}
	group := map[string]string{}
	for _, p := range st.ListProxies() {
		group[p.Name] = p.PanelKeyID
	}
	if group["A1"] != keys[0].ID || group["A2"] != keys[0].ID || group["B1"] != keys[1].ID || group["10.9.9.9:1080"] != "" {
		t.Fatalf("groups = %v", group)
	}

	// Several keys: an import names one. The other account's proxies are
	// not "gone" from this one.
	if rec, _ := panelCall(h.ImportProxyPanel, "POST", "/", `{}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("no key named: %d", rec.Code)
	}
	one = one[:1]
	rec, out = panelCall(h.ImportProxyPanel, "POST", "/", `{"key_id":"`+keys[0].ID+`"}`)
	if gone, _ := out["gone"].([]any); rec.Code != http.StatusOK || len(gone) != 1 || gone[0] != "A2" {
		t.Fatalf("re-import 1: %d %s", rec.Code, rec.Body)
	}
	// The same API key again is the same key (renamed), not a third one.
	if rec, _ := panelCall(h.ImportProxyPanel, "POST", "/", `{"api_key":"pt_live_account_two","name":"Team B"}`); rec.Code != http.StatusOK {
		t.Fatalf("same key again: %d %s", rec.Code, rec.Body)
	}
	if keys := st.GetSettings().ProxyPanelKeys; len(keys) != 2 || keys[1].Name != "Team B" {
		t.Fatalf("keys = %+v", keys)
	}
	if rec, _ := panelCall(h.ImportProxyPanel, "POST", "/", `{"key_id":"ppk_nope"}`); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown key: %d", rec.Code)
	}
}

func keyCall(h http.HandlerFunc, method, id, body string) (*httptest.ResponseRecorder, map[string]any) {
	req := httptest.NewRequest(method, "/api/v1/admin/proxypanel/keys/"+id, strings.NewReader(body))
	req.SetPathValue("id", id)
	rec := httptest.NewRecorder()
	h(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec, out
}

func TestUpdateProxyPanelKey(t *testing.T) {
	h, st := newPanelHandler(t)
	one := []proxypanel.Proxy{panelProxy("a1", "A1", "active")}
	twoAccounts(h, &one, &one)
	k1, _ := st.SaveProxyPanelKey("Acc 1", "pt_live_account_one")
	k2, _ := st.SaveProxyPanelKey("Acc 2", "pt_live_account_two")

	if rec, _ := keyCall(h.UpdateProxyPanelKey, "PUT", k1.ID, `{"name":"Main"}`); rec.Code != http.StatusOK {
		t.Fatalf("rename: %d %s", rec.Code, rec.Body)
	}
	if rec, _ := keyCall(h.UpdateProxyPanelKey, "PUT", k2.ID, `{"name":"main"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("a name already used: %d", rec.Code)
	}
	// A new API key is checked with ProxyPanel first.
	if rec, _ := keyCall(h.UpdateProxyPanelKey, "PUT", k2.ID, `{"api_key":"pt_live_rejected"}`); rec.Code != http.StatusBadGateway {
		t.Fatalf("a key ProxyPanel refuses: %d", rec.Code)
	}
	rec, _ := keyCall(h.UpdateProxyPanelKey, "PUT", k2.ID, `{"api_key":"pt_live_account_one"}`)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "pt_live") {
		t.Fatalf("new key: %d %s", rec.Code, rec.Body)
	}
	if k, _ := st.GetSettings().PanelKey(k2.ID); k.APIKey != "pt_live_account_one" || k.Name != "Acc 2" {
		t.Fatalf("key 2 = %+v", k)
	}
	if k, _ := st.GetSettings().PanelKey(k1.ID); k.Name != "Main" {
		t.Fatalf("key 1 = %+v", k)
	}
	if rec, _ := keyCall(h.UpdateProxyPanelKey, "PUT", "ppk_nope", `{"name":"x"}`); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown key: %d", rec.Code)
	}
}

// Deleting a key deletes its proxies, never while a phone uses one.
func TestDeleteProxyPanelKey(t *testing.T) {
	h, st := newPanelHandler(t)
	k1, _ := st.SaveProxyPanelKey("Acc 1", "pt_live_account_one")
	k2, _ := st.SaveProxyPanelKey("Acc 2", "pt_live_account_two")
	st.UpsertProxies([]models.ProxyEndpoint{
		{ID: "a1", Name: "A1", Host: "gw.example", Port: 1080, Username: "a1", ProxyPanelID: "a1", PanelKeyID: k1.ID, Status: models.ProxyStatusLive},
		{ID: "a2", Name: "A2", Host: "gw.example", Port: 1080, Username: "a2", ProxyPanelID: "a2", PanelKeyID: k1.ID, Status: models.ProxyStatusLive},
		{ID: "b1", Name: "B1", Host: "gw2.example", Port: 1080, Username: "b1", ProxyPanelID: "b1", PanelKeyID: k2.ID, Status: models.ProxyStatusLive},
		{ID: "mine", Name: "Mine", Host: "10.9.9.9", Port: 1080, Status: models.ProxyStatusLive},
	})
	st.UpsertDevice("ph", "iPhone", "iOS 17", "")
	if err := st.AssignDeviceProxy("ph", "a2"); err != nil {
		t.Fatal(err)
	}
	rec, _ := keyCall(h.DeleteProxyPanelKey, "DELETE", k1.ID, ``)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "1 máy đang dùng 1 proxy") {
		t.Fatalf("delete while in use: %d %s", rec.Code, rec.Body)
	}
	if len(st.ListProxies()) != 4 || len(st.GetSettings().ProxyPanelKeys) != 2 {
		t.Fatal("a refused delete changed something")
	}
	if err := st.AssignDeviceProxy("ph", "mine"); err != nil {
		t.Fatal(err)
	}
	rec, out := keyCall(h.DeleteProxyPanelKey, "DELETE", k1.ID, ``)
	if rec.Code != http.StatusOK || out["removed"] != 2.0 {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body)
	}
	var left []string
	for _, p := range st.ListProxies() {
		left = append(left, p.ID)
	}
	if strings.Join(left, ",") != "b1,mine" {
		t.Fatalf("proxies left = %v", left)
	}
	if keys := st.GetSettings().ProxyPanelKeys; len(keys) != 1 || keys[0].ID != k2.ID {
		t.Fatalf("keys left = %+v", keys)
	}
	if rec, _ := keyCall(h.DeleteProxyPanelKey, "DELETE", k1.ID, ``); rec.Code != http.StatusNotFound {
		t.Fatalf("delete again: %d", rec.Code)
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

// rotatingPanel is a ProxyPanel whose rotations finish at once: probed
// reads show the new IP from then on.
type rotatingPanel struct {
	fakePanelAPI
	rotated bool
}

func (f *rotatingPanel) Rotate(ctx context.Context, id string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rotated = true
	return "203.0.113.50", nil
}
func (f *rotatingPanel) Get(ctx context.Context, id string, probe bool) (proxypanel.Proxy, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if probe && f.rotated {
		return proxypanel.Proxy{ID: id, CurrentIP: "203.0.113.50"}, nil
	}
	return proxypanel.Proxy{ID: id, CurrentIP: "198.51.100.1"}, nil
}

func TestRotateProxyRunsInBackground(t *testing.T) {
	h, st := newPanelHandler(t)
	key, _ := st.SaveProxyPanelKey("", "pt_live_good")
	st.UpsertProxies([]models.ProxyEndpoint{
		{ID: "pp", Name: "pp", Host: "gw.example", Port: 1080, Username: "pp1", Password: "s1", ProxyPanelID: "pp1", PanelKeyID: key.ID, Status: models.ProxyStatusLive, ExitIP: "198.51.100.1"},
		{ID: "plain", Name: "plain", Host: "10.0.0.1", Port: 1080},
	})
	rot := proxyrotate.New(st)
	rot.Probe = nil
	rot.NewPanel = func(string) proxyrotate.Panel {
		return &rotatingPanel{fakePanelAPI: fakePanelAPI{creds: map[string]proxypanel.Credentials{"pp1": {Host: "gw.example", Port: 1080, Username: "pp1", Password: "s1"}}}}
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
	// The new IP is first looked for 3.5 s after the request.
	deadline := time.Now().Add(8 * time.Second)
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
