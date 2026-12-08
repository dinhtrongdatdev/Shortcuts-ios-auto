package store_test

import (
	"os"
	"path/filepath"
	"testing"

	"music-orchestrator-be/internal/config"
	"music-orchestrator-be/internal/models"
	"music-orchestrator-be/internal/store"
)

func openStore(t *testing.T, path string) *store.Store {
	t.Helper()
	st, err := store.New(&config.Config{DefaultDeviceTok: "tok", DefaultAdminUser: "admin", DefaultAdminPass: "admin123", DataFile: path})
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// The one key of older versions becomes the first key, and the proxies
// imported with it go under it; proxies added by hand stay under none.
func TestOldProxyPanelKeyBecomesTheFirstKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	old := `{"settings":{"proxypanel_api_key":"pt_live_old_key"},"proxies":[
		{"id":"pp","name":"pp","host":"gw.example","port":1080,"username":"u","status":"live","proxypanel_id":"pp1"},
		{"id":"mine","name":"mine","host":"10.0.0.1","port":1080,"status":"live"}]}`
	if err := os.WriteFile(path, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	st := openStore(t, path)
	defer st.Close()
	s := st.GetSettings()
	if len(s.ProxyPanelKeys) != 1 || s.ProxyPanelKeys[0].APIKey != "pt_live_old_key" || s.ProxyPanelKeys[0].Name != "Key 1" || s.ProxyPanelAPIKey != "" {
		t.Fatalf("settings = %+v", s)
	}
	if !s.ProxyRotateOn() {
		t.Fatal("the rule is off after the move")
	}
	pp, _ := st.GetProxy("pp")
	mine, _ := st.GetProxy("mine")
	if pp.PanelKeyID != s.ProxyPanelKeys[0].ID || mine.PanelKeyID != "" {
		t.Fatalf("pp under %q, mine under %q", pp.PanelKeyID, mine.PanelKeyID)
	}
}

// Proxy passwords (and keys) survive a restart; the dashboard's JSON of a
// proxy still has no password.
func TestProxyPasswordsSurviveARestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	st := openStore(t, path)
	k, err := st.SaveProxyPanelKey("Acc", "pt_live_k")
	if err != nil {
		t.Fatal(err)
	}
	st.UpsertProxies([]models.ProxyEndpoint{
		{ID: "mine", Name: "mine", Host: "10.0.0.1", Port: 1080, Username: "me", Password: "s3cret"},
		{ID: "pp", Name: "pp", Host: "gw.example", Port: 1080, Username: "u", Password: "pw2", ProxyPanelID: "pp1", PanelKeyID: k.ID},
	})
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st = openStore(t, path)
	defer st.Close()
	mine, _ := st.GetProxy("mine")
	pp, _ := st.GetProxy("pp")
	if mine.Password != "s3cret" || pp.Password != "pw2" || pp.PanelKeyID != k.ID {
		t.Fatalf("after restart: mine %+v, pp %+v", mine, pp)
	}
	if got, ok := st.GetSettings().PanelKey(k.ID); !ok || got.APIKey != "pt_live_k" {
		t.Fatalf("key after restart = %+v", got)
	}
}
