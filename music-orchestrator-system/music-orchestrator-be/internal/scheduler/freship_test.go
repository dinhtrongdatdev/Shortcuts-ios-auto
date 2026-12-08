package scheduler

import (
	"context"
	"errors"
	"testing"
	"time"

	"music-orchestrator-be/internal/models"
	"music-orchestrator-be/internal/proxyrotate"
)

type fakeRotator struct {
	calls []string // proxy IDs
	ips   []string // new IPs, one per call
	err   error
	st    interface {
		ProxyRotated(id, newIP string, at time.Time)
	}
}

func (f *fakeRotator) Rotate(ctx context.Context, proxyID, reason, deviceID string) (string, error) {
	f.calls = append(f.calls, proxyID)
	if f.err != nil {
		return "", f.err
	}
	ip := ""
	if len(f.ips) > 0 {
		ip, f.ips = f.ips[0], f.ips[1:]
	}
	f.st.ProxyRotated(proxyID, ip, time.Now())
	return ip, nil
}

var albumA = models.MediaItem{ID: "a1", Platform: models.PlatformAppleMusic, Title: "Album A", AlbumURL: "https://music.apple.com/album/a"}

// newIPHarness: phone "p1" on ProxyPanel proxy "pp" (IP 198.51.100.1),
// tunnel connected, the rule on.
func newIPHarness(t *testing.T) (*harness, *fakeRotator) {
	h := newHarness(t, []models.MediaItem{albumA})
	key, err := h.store.SaveProxyPanelKey("", "pt_live_test")
	if err != nil {
		t.Fatal(err)
	}
	h.store.UpsertProxies([]models.ProxyEndpoint{{ID: "pp", Name: "pp", Host: "gw.example", Port: 1080, Username: "pp1",
		Status: models.ProxyStatusLive, ExitIP: "198.51.100.1", ProxyPanelID: "pp1", PanelKeyID: key.ID}})
	h.store.UpsertDevice("p1", "iPhone", "iOS 17", "192.0.2.10")
	if err := h.store.AssignDeviceProxy("p1", "pp"); err != nil {
		t.Fatal(err)
	}
	h.store.SetDeviceTunnelStatus("p1", models.TunnelConnected, "198.51.100.1", time.Now())
	rot := &fakeRotator{st: h.store}
	h.engine.SetIPRotator(rot)
	return h, rot
}

func TestFreshIPRotatesBeforeAnAlbumAgainFromTheSameIP(t *testing.T) {
	h, rot := newIPHarness(t)
	var logged bool
	if _, ok := h.engine.freshIP(context.Background(), "p1", albumA, &logged); !ok || len(rot.calls) != 0 {
		t.Fatalf("first time: ok=%v rotations=%v", ok, rot.calls)
	}
	// A new ID for the same link (TXT re-import) is the same album.
	again := albumA
	again.ID = "a1-new"
	rot.ips = []string{"203.0.113.5"}
	if _, ok := h.engine.freshIP(context.Background(), "p1", again, &logged); !ok || len(rot.calls) != 1 {
		t.Fatalf("second time: ok=%v rotations=%v", ok, rot.calls)
	}
	if !h.store.AlbumPlayedFromIP("p1", albumA.AlbumKey(), "203.0.113.5") {
		t.Fatal("the new IP was not noted")
	}
	// Played from the new IP now: no rotation the third time... until it
	// comes round again.
	rot.ips = []string{"203.0.113.6"}
	if _, ok := h.engine.freshIP(context.Background(), "p1", albumA, &logged); !ok || len(rot.calls) != 2 {
		t.Fatalf("third time: ok=%v rotations=%v", ok, rot.calls)
	}
}

func TestFreshIPGetsAnotherIPWhenTheNewOneWasUsed(t *testing.T) {
	h, rot := newIPHarness(t)
	h.store.RecordAlbumIP("p1", albumA.AlbumKey(), "203.0.113.5")
	h.store.RecordAlbumIP("p1", albumA.AlbumKey(), "198.51.100.1")
	rot.ips = []string{"203.0.113.5"}
	var logged bool
	if wait, ok := h.engine.freshIP(context.Background(), "p1", albumA, &logged); ok || wait <= 0 {
		t.Fatalf("an IP the album was played from: ok=%v wait=%v", ok, wait)
	}
}

func TestFreshIPFailureWaitsAndLogsOnce(t *testing.T) {
	h, rot := newIPHarness(t)
	h.store.RecordAlbumIP("p1", albumA.AlbumKey(), "198.51.100.1")
	rot.err = errors.New("ProxyPanel 503")
	var logged bool
	for i := 0; i < 3; i++ {
		if wait, ok := h.engine.freshIP(context.Background(), "p1", albumA, &logged); ok || wait != rotateRetrySec {
			t.Fatalf("try %d: ok=%v wait=%v", i, ok, wait)
		}
	}
	n := 0
	for _, l := range h.store.ListTelemetry(50) {
		if l.Action == "PROXY_ROTATE_FAILED" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d PROXY_ROTATE_FAILED logs, want 1", n)
	}
	if dev, _ := h.store.GetDevice("p1"); dev.CurrentState == "" {
		t.Fatal("no state shown while waiting")
	}
}

// The proxy changed IP less than 3 minutes ago: wait for the rest of the
// lock, not logged as a failure.
func TestFreshIPWaitsOutTheRotateLock(t *testing.T) {
	h, rot := newIPHarness(t)
	h.store.RecordAlbumIP("p1", albumA.AlbumKey(), "198.51.100.1")
	rot.err = &proxyrotate.LockedError{Left: 94200 * time.Millisecond}
	var logged bool
	if wait, ok := h.engine.freshIP(context.Background(), "p1", albumA, &logged); ok || wait != 95 || logged {
		t.Fatalf("ok=%v wait=%v logged=%v", ok, wait, logged)
	}
	for _, l := range h.store.ListTelemetry(50) {
		if l.Action == "PROXY_ROTATE_FAILED" {
			t.Fatalf("lock logged as a failure: %+v", l)
		}
	}
}

func TestFreshIPLeavesAlone(t *testing.T) {
	t.Run("rule off", func(t *testing.T) {
		h, rot := newIPHarness(t)
		h.store.UpdateSettings(func(s *models.SystemSettings) { s.ProxyRotateOff = true })
		h.store.RecordAlbumIP("p1", albumA.AlbumKey(), "198.51.100.1")
		var logged bool
		if _, ok := h.engine.freshIP(context.Background(), "p1", albumA, &logged); !ok || len(rot.calls) != 0 {
			t.Fatalf("ok=%v rotations=%v", ok, rot.calls)
		}
	})
	t.Run("proxy not from ProxyPanel", func(t *testing.T) {
		h, rot := newIPHarness(t)
		h.store.UpsertProxies([]models.ProxyEndpoint{{ID: "plain", Name: "plain", Host: "10.0.0.1", Port: 1080, Status: models.ProxyStatusLive, ExitIP: "198.51.100.9"}})
		_ = h.store.AssignDeviceProxy("p1", "plain")
		h.store.RecordAlbumIP("p1", albumA.AlbumKey(), "198.51.100.9")
		var logged bool
		if _, ok := h.engine.freshIP(context.Background(), "p1", albumA, &logged); !ok || len(rot.calls) != 0 {
			t.Fatalf("ok=%v rotations=%v", ok, rot.calls)
		}
	})
	t.Run("no VPN: the phone's own IP is noted", func(t *testing.T) {
		h, rot := newIPHarness(t)
		_ = h.store.AssignDeviceProxy("p1", "")
		var logged bool
		for i := 0; i < 2; i++ {
			if _, ok := h.engine.freshIP(context.Background(), "p1", albumA, &logged); !ok || len(rot.calls) != 0 {
				t.Fatalf("ok=%v rotations=%v", ok, rot.calls)
			}
		}
		if !h.store.AlbumPlayedFromIP("p1", albumA.AlbumKey(), "192.0.2.10") {
			t.Fatal("own IP not noted")
		}
	})
}
