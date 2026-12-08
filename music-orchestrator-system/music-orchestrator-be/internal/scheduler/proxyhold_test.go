package scheduler

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"music-orchestrator-be/internal/models"
	"music-orchestrator-be/internal/proxycheck"
)

// proxiedPhone connects a phone that plays through proxy pp, with its VPN
// in tunnel. The proxy checks the engine makes answer live unless dead is
// set.
func proxiedPhone(t *testing.T, h *harness, tunnel string) (*fakeDevice, *atomic.Bool) {
	t.Helper()
	h.store.UpsertProxies([]models.ProxyEndpoint{{ID: "pp", Name: "Phoenix 1", Host: "gw.example", Port: 1080,
		Status: models.ProxyStatusLive, ExitIP: "203.0.113.1"}})
	h.store.UpsertDevice("ip1", "test", "iOS-18", "")
	if err := h.store.AssignDeviceProxy("ip1", "pp"); err != nil {
		t.Fatal(err)
	}
	h.store.SetDeviceTunnelStatus("ip1", tunnel, "203.0.113.1", time.Now())
	dead := &atomic.Bool{}
	h.engine.checkProxy = func(ctx context.Context, p models.ProxyEndpoint) proxycheck.Result {
		if dead.Load() {
			return proxycheck.Result{Status: models.ProxyStatusDead, Error: "socks connect: connection refused"}
		}
		return proxycheck.Result{Status: models.ProxyStatusLive, ExitIP: "203.0.113.1"}
	}
	dev := h.connect("ip1", "ack,heartbeat,playback", true, true)
	if err := h.engine.StartDeviceWorker("ip1"); err != nil {
		t.Fatalf("start: %v", err)
	}
	return dev, dead
}

func pausesOf(d *fakeDevice, p models.Platform) int {
	n := 0
	for _, c := range d.commands() {
		if c.Action == models.ActionPause && c.Platform == p {
			n++
		}
	}
	return n
}

func noBlame(t *testing.T, h *harness) {
	t.Helper()
	for _, a := range []string{"ALBUM_NOT_PLAYED", "MUSIC_STILL_STOPPED", "MUSIC_REOPENED"} {
		if hasTelemetry(h.store, a) {
			t.Fatalf("%s logged for a proxy outage", a)
		}
	}
	if d := deviceRow(h, "ip1"); len(d.PlatformIssues) != 0 || d.ConsecutiveFails != 0 {
		t.Fatalf("outage counted against the phone: issues %+v, fails %d", d.PlatformIssues, d.ConsecutiveFails)
	}
}

// The proxy dies mid-album: the music is paused at once, nothing more is
// opened until the proxy works again, then the album starts over.
func TestProxyDeadMidAlbumPausesAndHolds(t *testing.T) {
	h := newHarness(t, []models.MediaItem{longItem("a1", models.PlatformAppleMusic), longItem("a2", models.PlatformAppleMusic)})
	dev, _ := proxiedPhone(t, h, models.TunnelConnected)
	waitFor(t, "album opened", func() bool { return dev.count(models.ActionOpenURL) == 1 })
	dev.reportPlayback(models.PlaybackPlaying)

	h.store.UpdateProxyHealth("pp", models.ProxyStatusDead, "", "timeout", 0, time.Now())
	waitFor(t, "music paused", func() bool { return pausesOf(dev, models.PlatformAppleMusic) == 1 })
	waitFor(t, "hold logged", func() bool { return hasTelemetry(h.store, "PROXY_HOLD") })
	time.Sleep(4 * proxyHoldCheckSec * testUnit)
	if n := dev.count(models.ActionOpenURL); n != 1 {
		t.Fatalf("%d albums opened while the proxy was dead", n)
	}
	if d := deviceRow(h, "ip1"); !strings.Contains(d.CurrentState, "Tạm dừng") || d.LastPlatform != "" {
		t.Fatalf("state %q, last platform %q", d.CurrentState, d.LastPlatform)
	}
	noBlame(t, h)

	h.store.UpdateProxyHealth("pp", models.ProxyStatusLive, "203.0.113.2", "", 100, time.Now())
	waitFor(t, "album opened again", func() bool { return dev.count(models.ActionOpenURL) == 2 })
	if !hasTelemetry(h.store, "PROXY_RESUMED") || opensOf(dev, "a1") != 2 {
		t.Fatalf("resumed %v, a1 opened %d times", hasTelemetry(h.store, "PROXY_RESUMED"), opensOf(dev, "a1"))
	}
}

// A VPN that is not connected: no album opens at all.
func TestVPNDownBeforeAlbumHolds(t *testing.T) {
	h := newHarness(t, []models.MediaItem{longItem("a1", models.PlatformAppleMusic)})
	dev, _ := proxiedPhone(t, h, models.TunnelError)
	waitFor(t, "hold logged", func() bool { return hasTelemetry(h.store, "PROXY_HOLD") })
	time.Sleep(3 * proxyHoldCheckSec * testUnit)
	if n := dev.count(models.ActionOpenURL); n != 0 {
		t.Fatalf("%d albums opened with the VPN down", n)
	}
	if d := deviceRow(h, "ip1"); !strings.Contains(d.CurrentState, "VPN lỗi") {
		t.Fatalf("state %q", d.CurrentState)
	}
	h.store.SetDeviceTunnelStatus("ip1", models.TunnelConnected, "203.0.113.1", time.Now())
	waitFor(t, "album opened", func() bool { return dev.count(models.ActionOpenURL) == 1 })
	noBlame(t, h)
}

// A VPN reconnecting for a moment mid-album (new proxy details) is let be;
// one down past the grace stops the album.
func TestVPNBlipMidAlbumIsLetBe(t *testing.T) {
	h := newHarness(t, []models.MediaItem{longItem("a1", models.PlatformAppleMusic)})
	dev, _ := proxiedPhone(t, h, models.TunnelConnected)
	waitFor(t, "album opened", func() bool { return dev.count(models.ActionOpenURL) == 1 })
	dev.reportPlayback(models.PlaybackPlaying)

	h.store.SetDeviceTunnelStatus("ip1", models.TunnelConnecting, "", time.Now())
	time.Sleep(proxyGraceSec / 3 * testUnit)
	h.store.SetDeviceTunnelStatus("ip1", models.TunnelConnected, "203.0.113.1", time.Now())
	time.Sleep(2 * proxyGraceSec * testUnit)
	if hasTelemetry(h.store, "PROXY_HOLD") || pausesOf(dev, models.PlatformAppleMusic) != 0 {
		t.Fatal("a short VPN reconnect stopped the album")
	}

	h.store.SetDeviceTunnelStatus("ip1", models.TunnelDisconnected, "", time.Now())
	waitFor(t, "music paused", func() bool { return pausesOf(dev, models.PlatformAppleMusic) == 1 })
	if !hasTelemetry(h.store, "PROXY_HOLD") {
		t.Fatal("no PROXY_HOLD")
	}
}

// Music stops on its own while the proxy is broken (not yet seen by the
// monitor): the proxy is checked, found dead, and the phone holds; neither
// the album nor Apple Music is blamed, and the album is not reopened.
func TestStoppedMusicWithBrokenProxyIsNotBlamed(t *testing.T) {
	h := newHarness(t, []models.MediaItem{longItem("a1", models.PlatformAppleMusic), longItem("a2", models.PlatformAppleMusic)})
	dev, dead := proxiedPhone(t, h, models.TunnelConnected)
	waitFor(t, "album opened", func() bool { return dev.count(models.ActionOpenURL) == 1 })
	dev.reportPlayback(models.PlaybackPlaying)
	time.Sleep((launchSettleSec + 5) * testUnit)
	dead.Store(true)
	dev.reportPlayback(models.PlaybackPaused) // nothing loads through the proxy

	waitFor(t, "hold logged", func() bool { return hasTelemetry(h.store, "PROXY_HOLD") })
	if !hasTelemetry(h.store, "PROXY_CHECK_FAILED") {
		t.Fatal("no PROXY_CHECK_FAILED")
	}
	if p, _ := h.store.GetProxy("pp"); p.Status != models.ProxyStatusDead {
		t.Fatalf("proxy status %q, want dead", p.Status)
	}
	time.Sleep(3 * proxyHoldCheckSec * testUnit)
	if n := dev.count(models.ActionOpenURL); n != 1 {
		t.Fatalf("album opened %d times while the proxy was dead", n)
	}
	noBlame(t, h)
}
