package alert

import (
	"context"
	"strings"
	"testing"
	"time"

	"music-orchestrator-be/internal/models"
)

// A dead proxy is reported once with its phones, however many checks see
// it dead, and once when it works again.
func TestProxyDeadReportedOnceThenBack(t *testing.T) {
	st, m, rec := setup(t)
	ctx := context.Background()
	st.UpsertProxies([]models.ProxyEndpoint{{ID: "pp", Name: "Phoenix 1", Host: "gw.example", Port: 1080, Status: models.ProxyStatusLive}})
	for _, id := range []string{"ip1", "ip2"} {
		st.UpsertDevice(id, "iPhone "+id, "iOS-18", "")
		st.SetDeviceOnline(id, true)
		if err := st.AssignDeviceProxy(id, "pp"); err != nil {
			t.Fatal(err)
		}
		st.SetDeviceTunnelStatus(id, models.TunnelConnected, "203.0.113.1", time.Now())
	}
	m.check(ctx, time.Now())
	st.UpdateProxyHealth("pp", models.ProxyStatusDead, "", "socks connect: connection refused", 0, time.Now())
	for i := 0; i < 3; i++ {
		m.check(ctx, time.Now())
	}
	m.wait()
	if got := strings.Join(rec.events(), " "); got != "proxy_down:ip1,ip2" {
		t.Fatalf("sent %q, want one proxy_down", got)
	}
	text := rec.sent[0].Text
	for _, want := range []string{"Phoenix 1", "connection refused", "2 iPhone", "tạm dừng", "IP thật"} {
		if !strings.Contains(text, want) {
			t.Fatalf("message lacks %q:\n%s", want, text)
		}
	}
	// The phones' VPN is up but the proxy is dead: no VPN alert as well.
	st.UpdateProxyHealth("pp", models.ProxyStatusLive, "203.0.113.2", "", 100, time.Now())
	m.check(ctx, time.Now())
	m.check(ctx, time.Now())
	m.wait()
	if got := strings.Join(rec.events(), " "); got != "proxy_down:ip1,ip2 proxy_back:ip1,ip2" {
		t.Fatalf("sent %q", got)
	}
}

// A proxy already dead when the server starts was reported before: only
// its recovery is.
func TestProxyDeadAtStartIsNotReportedAgain(t *testing.T) {
	st, _, _ := setup(t)
	st.UpsertProxies([]models.ProxyEndpoint{{ID: "pp", Name: "pp", Host: "gw.example", Port: 1080, Status: models.ProxyStatusLive}})
	st.UpsertDevice("ip1", "iPhone", "iOS-18", "")
	if err := st.AssignDeviceProxy("ip1", "pp"); err != nil {
		t.Fatal(err)
	}
	st.UpdateProxyHealth("pp", models.ProxyStatusDead, "", "timeout", 0, time.Now())
	m := NewMonitor(st, Telegram{})
	rec := &recorder{}
	m.send = rec.send
	m.check(context.Background(), time.Now())
	st.UpdateProxyHealth("pp", models.ProxyStatusLive, "203.0.113.2", "", 100, time.Now())
	m.check(context.Background(), time.Now())
	m.wait()
	if got := strings.Join(rec.events(), " "); got != "proxy_back:ip1" {
		t.Fatalf("sent %q, want only proxy_back", got)
	}
}

// A phone's VPN down past the threshold is reported once; a short drop is
// not; it coming back is.
func TestTunnelDownReportedAfterThreshold(t *testing.T) {
	st, m, rec := setup(t) // threshold 60 s
	ctx := context.Background()
	st.UpsertProxies([]models.ProxyEndpoint{{ID: "pp", Name: "pp", Host: "gw.example", Port: 1080, Status: models.ProxyStatusLive}})
	st.UpsertDevice("ip1", "iPhone", "iOS-18", "")
	st.SetDeviceOnline("ip1", true)
	if err := st.AssignDeviceProxy("ip1", "pp"); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	st.SetDeviceTunnelStatus("ip1", models.TunnelError, "", now)
	m.check(ctx, now.Add(30*time.Second)) // not yet
	m.check(ctx, now.Add(61*time.Second))
	m.check(ctx, now.Add(90*time.Second))
	m.wait()
	if got := strings.Join(rec.events(), " "); got != "tunnel_down:ip1" {
		t.Fatalf("sent %q, want one tunnel_down", got)
	}
	if text := rec.sent[0].Text; !strings.Contains(text, "VPN") || !strings.Contains(text, "lỗi") || !strings.Contains(text, "MusicBridge") {
		t.Fatalf("message:\n%s", text)
	}
	st.SetDeviceTunnelStatus("ip1", models.TunnelConnected, "203.0.113.1", now.Add(95*time.Second))
	m.check(ctx, now.Add(100*time.Second))
	m.wait()
	if got := strings.Join(rec.events(), " "); got != "tunnel_down:ip1 tunnel_back:ip1" {
		t.Fatalf("sent %q", got)
	}

	// Offline phones get the offline alert, not a VPN one.
	st.SetDeviceTunnelStatus("ip1", models.TunnelDisconnected, "", now.Add(110*time.Second))
	st.SetDeviceOnline("ip1", false)
	m.check(ctx, now.Add(200*time.Second))
	m.wait()
	for _, e := range rec.events()[2:] {
		if strings.HasPrefix(e, "tunnel_") {
			t.Fatalf("VPN alert for an offline phone: %v", rec.events())
		}
	}
}

// With alerts off nothing is sent, and turning them on later does not
// send the old outage.
func TestProxyAlertsOff(t *testing.T) {
	st, m, rec := setup(t)
	st.UpdateSettings(func(s *models.SystemSettings) { s.AlertEnabled = false })
	st.UpsertProxies([]models.ProxyEndpoint{{ID: "pp", Name: "pp", Host: "gw.example", Port: 1080, Status: models.ProxyStatusLive}})
	st.UpsertDevice("ip1", "iPhone", "iOS-18", "")
	if err := st.AssignDeviceProxy("ip1", "pp"); err != nil {
		t.Fatal(err)
	}
	st.UpdateProxyHealth("pp", models.ProxyStatusDead, "", "timeout", 0, time.Now())
	m.check(context.Background(), time.Now())
	st.UpdateSettings(func(s *models.SystemSettings) { s.AlertEnabled = true })
	m.check(context.Background(), time.Now())
	m.wait()
	if len(rec.events()) != 0 {
		t.Fatalf("sent %v", rec.events())
	}
}
