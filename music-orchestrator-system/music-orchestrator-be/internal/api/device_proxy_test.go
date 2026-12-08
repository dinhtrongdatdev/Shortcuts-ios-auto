package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"music-orchestrator-be/internal/models"
)

func getDeviceProxy(t *testing.T, h *Handler, id string) (int, models.ProxyConfig) {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/device/proxy?device_id="+id, nil)
	req.Header.Set("X-Real-IP", "192.0.2.50") // the phone's own IP, outside the tunnel
	h.DeviceProxy(rec, req)
	var cfg models.ProxyConfig
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &cfg); err != nil {
			t.Fatalf("body %q: %v", rec.Body.String(), err)
		}
	}
	return rec.Code, cfg
}

// A phone cut off by a dead proxy asks, outside the tunnel, which proxy to
// use: the new one once assigned, "keep as is" while it has none working,
// "off" when its proxy was removed. The asking IP is its own.
func TestDeviceProxyForAPhoneOffItsProxy(t *testing.T) {
	h, st, _ := newIdentifyHandler(t)
	if code, _ := getDeviceProxy(t, h, "nobody"); code != http.StatusNotFound {
		t.Fatalf("unknown phone: %d", code)
	}

	st.UpsertProxies([]models.ProxyEndpoint{
		{ID: "old", Name: "old", Host: "gw1.example", Port: 1080, Status: models.ProxyStatusLive},
		{ID: "new", Name: "new", Host: "gw2.example", Port: 2080, Username: "u", Password: "p", Status: models.ProxyStatusLive, ExitIP: "203.0.113.9"},
	})
	st.UpsertDevice("ip1", "iPhone", "iOS-16", "198.51.100.7")
	if err := st.AssignDeviceProxy("ip1", "old"); err != nil {
		t.Fatal(err)
	}
	st.UpdateProxyHealth("old", models.ProxyStatusDead, "", "timeout", 0, time.Now())
	if code, _ := getDeviceProxy(t, h, "ip1"); code != http.StatusNoContent {
		t.Fatalf("dead proxy: %d, want 204", code)
	}
	if d, _ := st.GetDevice("ip1"); d.RemoteIP != "192.0.2.50" {
		t.Fatalf("own IP %q", d.RemoteIP)
	}

	if err := st.AssignDeviceProxy("ip1", "new"); err != nil {
		t.Fatal(err)
	}
	code, cfg := getDeviceProxy(t, h, "ip1")
	if code != http.StatusOK || !cfg.Enabled || cfg.Host != "gw2.example" || cfg.Port != 2080 || cfg.Username != "u" || cfg.Password != "p" {
		t.Fatalf("new proxy: %d %+v", code, cfg)
	}

	if err := st.AssignDeviceProxy("ip1", ""); err != nil {
		t.Fatal(err)
	}
	if code, cfg := getDeviceProxy(t, h, "ip1"); code != http.StatusOK || cfg.Enabled {
		t.Fatalf("no proxy: %d %+v", code, cfg)
	}
}

// From app 5.1 the socket comes through the proxy while the VPN is up: its
// address is the proxy's and does not replace the phone's own.
func TestSocketThroughProxyKeepsOwnIP(t *testing.T) {
	_, st, dial := newIdentifyHandler(t)
	st.UpsertProxies([]models.ProxyEndpoint{{ID: "pp", Name: "pp", Host: "gw.example", Port: 1080, Status: models.ProxyStatusLive}})
	for _, id := range []string{"v51", "v50", "off"} {
		st.UpsertDevice(id, id, "iOS-16", "198.51.100.7")
		if err := st.AssignDeviceProxy(id, "pp"); err != nil {
			t.Fatal(err)
		}
		state := models.TunnelConnected
		if id == "off" {
			state = models.TunnelDisconnected
		}
		st.SetDeviceTunnelStatus(id, state, "", time.Now())
	}
	dial("v51", "v51", "5.1", "proxy")
	dial("v50", "v50", "5.0", "proxy")
	dial("off", "off", "5.1", "proxy")
	for id, want := range map[string]string{"v51": "198.51.100.7", "v50": "127.0.0.1", "off": "127.0.0.1"} {
		if d, _ := st.GetDevice(id); d.RemoteIP != want {
			t.Errorf("%s: own IP %q, want %q", id, d.RemoteIP, want)
		}
	}
}
