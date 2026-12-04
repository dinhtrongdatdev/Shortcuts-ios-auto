package scheduler

import (
	"testing"
	"time"

	"music-orchestrator-be/internal/models"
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
