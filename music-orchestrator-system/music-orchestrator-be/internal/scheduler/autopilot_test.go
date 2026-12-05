package scheduler

import (
	"strings"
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
	h := newHarness(t, []models.MediaItem{fastItem("a1", models.PlatformAppleMusic)})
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

func (d *fakeDevice) drop() { _ = d.conn.Close() }

func deviceRow(h *harness, id string) *models.Device {
	d, _ := h.store.GetDevice(id)
	return d
}

// A short drop keeps the worker, and the dashboard must say so: it used to
// show the worker off and "Offline" for a phone that was back and playing.
func TestShortDropKeepsWorkerOnDashboard(t *testing.T) {
	h := newHarness(t, []models.MediaItem{fastItem("a1", models.PlatformAppleMusic)})
	dev := h.connect("ip1", "ack,heartbeat", true, true)
	if err := h.engine.StartDeviceWorker("ip1"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "first album opened", func() bool { return dev.count(models.ActionOpenURL) >= 1 })

	dev.drop()
	waitFor(t, "device offline", func() bool { return !h.hub.IsOnline("ip1") })
	if d := deviceRow(h, "ip1"); !d.WorkerRunning {
		t.Fatalf("during a short drop the worker still runs, but worker_running=false")
	}

	dev2 := h.connect("ip1", "ack,heartbeat", true, true)
	if d := deviceRow(h, "ip1"); !d.WorkerRunning || d.CurrentState == "Offline" {
		t.Fatalf("after reconnecting: worker_running=%v state=%q", d.WorkerRunning, d.CurrentState)
	}
	opened := dev2.count(models.ActionOpenURL)
	waitFor(t, "playback goes on after the drop", func() bool {
		return dev2.count(models.ActionNext)+dev2.count(models.ActionOpenURL) > opened
	})
	if countTelemetry(h, "WORKER_STOPPED_OFFLINE") != 0 {
		t.Fatalf("a short drop must not stop the worker")
	}
}

// A drop longer than the grace period ends the worker and the log says why.
// The phone is still On, so it plays again as soon as it is back, even with
// auto start off.
func TestLongDropStopsWorkerAndSaysWhy(t *testing.T) {
	h := newHarness(t, []models.MediaItem{fastItem("a1", models.PlatformAppleMusic)})
	dev := h.connect("ip1", "ack,heartbeat", true, true)
	if err := h.engine.StartDeviceWorker("ip1"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "first album opened", func() bool { return dev.count(models.ActionOpenURL) >= 1 })

	dev.drop()
	waitFor(t, "worker stopped after the grace period", func() bool { return !deviceRow(h, "ip1").WorkerRunning })
	if n := countTelemetry(h, "WORKER_STOPPED_OFFLINE"); n != 1 {
		t.Fatalf("WORKER_STOPPED_OFFLINE logged %d times, want 1", n)
	}
	if d := deviceRow(h, "ip1"); d.CurrentState != "Offline" || !d.Enabled {
		t.Fatalf("still offline: state=%q enabled=%v, want Offline and still On", d.CurrentState, d.Enabled)
	}
	if !strings.Contains(lastTelemetry(h, "WORKER_STOPPED_OFFLINE"), "tự phát lại") {
		t.Fatalf("the log should say the phone plays again when back: %q", lastTelemetry(h, "WORKER_STOPPED_OFFLINE"))
	}

	dev2 := h.connect("ip1", "ack,heartbeat", true, true)
	waitFor(t, "plays again on reconnect", func() bool { return dev2.count(models.ActionOpenURL) >= 1 })
	if n := countTelemetry(h, "RESUMED_ON_CONNECT"); n != 1 {
		t.Fatalf("RESUMED_ON_CONNECT logged %d times, want 1", n)
	}
}

func TestAutoStartOffByDefault(t *testing.T) {
	h := newHarness(t, []models.MediaItem{fastItem("a1", models.PlatformAppleMusic)})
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
