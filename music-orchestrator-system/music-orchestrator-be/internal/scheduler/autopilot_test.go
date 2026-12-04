package scheduler

import (
	"errors"
	"testing"
	"time"

	"music-orchestrator-be/internal/models"
	"music-orchestrator-be/internal/parser"
)

func countTelemetry(h *harness, action string) int {
	n := 0
	for _, l := range h.store.ListTelemetry(0) {
		if l.Action == action {
			n++
		}
	}
	return n
}

func TestAutoStartOnConnect(t *testing.T) {
	h := newHarness(t, []models.MediaItem{fastItem("a1", models.PlatformAppleMusic, false)})
	h.store.UpdateSettings(func(st *models.SystemSettings) { st.AutoStartDevices = true })

	dev := h.connect("ip1", "ack,heartbeat", true, true)
	// No call to StartDeviceWorker: connecting alone must start playback.
	waitFor(t, "open_url without pressing Start", func() bool { return dev.count(models.ActionOpenURL) >= 1 })
	if n := countTelemetry(h, "AUTO_STARTED"); n != 1 {
		t.Fatalf("AUTO_STARTED logged %d times, want 1", n)
	}

	// The iPhone drops and reconnects while its worker is still alive: keep
	// that worker rather than restarting the album.
	dev2 := h.connect("ip1", "ack,heartbeat", true, true)
	time.Sleep(40 * testUnit)
	if dev2.count(models.ActionStop) != 0 {
		t.Fatalf("reconnect restarted the worker (got a stop command)")
	}
	if n := countTelemetry(h, "AUTO_STARTED"); n != 1 {
		t.Fatalf("reconnect auto-started again (%d times)", n)
	}
}

func TestAutoStartOffByDefault(t *testing.T) {
	h := newHarness(t, []models.MediaItem{fastItem("a1", models.PlatformAppleMusic, false)})
	dev := h.connect("ip1", "ack,heartbeat", true, true)
	time.Sleep(60 * testUnit)
	if n := len(dev.commands()); n != 0 {
		t.Fatalf("auto start is off but the device got %d commands", n)
	}
}

func TestAutoStartSkipsEmptyCatalog(t *testing.T) {
	h := newHarness(t, nil)
	h.store.UpdateSettings(func(st *models.SystemSettings) { st.AutoStartDevices = true })
	h.connect("ip1", "ack,heartbeat", true, true)
	time.Sleep(30 * testUnit)
	if countTelemetry(h, "AUTO_STARTED")+countTelemetry(h, "AUTO_START_FAILED") != 0 {
		t.Fatalf("nothing to play, so auto start should stay quiet")
	}
}

// stubFetch serves canned catalog text through the real parser.
type stubFetch struct {
	body  string
	err   error
	calls int
}

func (s *stubFetch) fetch(_ string, format string, preset *models.RulePreset) ([]models.MediaItem, int, error) {
	s.calls++
	if s.err != nil {
		return nil, 0, s.err
	}
	return parser.ParseCatalogWithPreset(format, []byte(s.body), preset)
}

func TestCatalogSyncerSchedule(t *testing.T) {
	h := newHarness(t, []models.MediaItem{fastItem("old", models.PlatformAppleMusic, false)})
	stub := &stubFetch{body: "https://open.spotify.com/album/one\nhttps://music.amazon.com/albums/B0TWO\n"}
	syncer := NewCatalogSyncer(h.store)
	syncer.fetch = stub.fetch
	syncer.minute = time.Millisecond * 10

	t0 := time.Now()
	syncer.tick(t0)
	if stub.calls != 0 {
		t.Fatalf("sync is off by default but fetched %d times", stub.calls)
	}

	h.store.UpdateSettings(func(st *models.SystemSettings) {
		st.SyncURL, st.SyncFormat, st.SyncIntervalMin = "https://example.com/list.txt", "txt", 30
	})
	syncer.tick(t0)
	if stub.calls != 1 || len(h.store.GetCatalog()) != 2 || countTelemetry(h, "CATALOG_AUTO_SYNCED") != 1 {
		t.Fatalf("first sync: calls=%d catalog=%d", stub.calls, len(h.store.GetCatalog()))
	}

	syncer.tick(t0.Add(10 * syncer.minute)) // too early
	if stub.calls != 1 {
		t.Fatalf("fetched before the interval passed")
	}

	syncer.tick(t0.Add(31 * syncer.minute)) // due, same content
	if stub.calls != 2 || countTelemetry(h, "CATALOG_AUTO_SYNCED") != 1 {
		t.Fatalf("unchanged list should not be logged as synced again (calls=%d)", stub.calls)
	}

	stub.body = "<html>maintenance</html>"
	syncer.tick(t0.Add(62 * syncer.minute))
	stub.err = errors.New("timeout")
	syncer.tick(t0.Add(93 * syncer.minute))
	if len(h.store.GetCatalog()) != 2 {
		t.Fatalf("a bad fetch must keep the current list")
	}
	if n := countTelemetry(h, "CATALOG_AUTO_SYNC_FAILED"); n != 1 {
		t.Fatalf("two failures in a row should log once, got %d", n)
	}

	stub.err = nil
	stub.body = "https://open.spotify.com/album/one\nhttps://youtu.be/three\n"
	syncer.tick(t0.Add(124 * syncer.minute))
	if countTelemetry(h, "CATALOG_AUTO_SYNC_RECOVERED") != 1 || countTelemetry(h, "CATALOG_AUTO_SYNCED") != 2 {
		t.Fatalf("recovery or change not logged")
	}

	// Changing the settings syncs right away, without waiting the interval.
	h.store.UpdateSettings(func(st *models.SystemSettings) { st.SyncIntervalMin = 60 })
	before := stub.calls
	syncer.tick(t0.Add(125 * syncer.minute))
	if stub.calls != before+1 {
		t.Fatalf("settings change should trigger an immediate sync")
	}
}
