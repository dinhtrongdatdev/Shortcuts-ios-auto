package scheduler

import (
	"testing"
	"time"

	"music-orchestrator-be/internal/models"
)

// Stop pauses the phone at once and keeps it stopped: auto-start used to
// restart it on the next reconnect, which happens every few minutes.
func TestStopSurvivesReconnectUntilStart(t *testing.T) {
	h := newHarness(t, []models.MediaItem{fastItem("a1", models.PlatformAppleMusic)})
	h.store.UpdateSettings(func(st *models.SystemSettings) { st.AutoStartDevices = true })
	dev := h.connect("ip1", "ack,heartbeat", true, true)
	waitFor(t, "auto-started album", func() bool { return dev.count(models.ActionOpenURL) >= 1 })

	h.engine.StopDeviceWorker("ip1")
	waitFor(t, "stop reaches the phone", func() bool { return dev.count(models.ActionStop) == 1 })
	time.Sleep(20 * testUnit) // let the worker finish its last state write
	if d := deviceRow(h, "ip1"); !d.StoppedByUser || d.WorkerRunning || d.CurrentState != "Stopped" {
		t.Fatalf("after Stop: stopped_by_user=%v worker_running=%v state=%q", d.StoppedByUser, d.WorkerRunning, d.CurrentState)
	}

	dev.drop()
	waitFor(t, "device offline", func() bool { return !h.hub.IsOnline("ip1") })
	dev2 := h.connect("ip1", "ack,heartbeat", true, true)
	time.Sleep(40 * testUnit)
	if n := len(dev2.commands()); n != 0 {
		t.Fatalf("a stopped phone got %d commands after reconnecting", n)
	}
	if n := countTelemetry(h, "AUTO_STARTED"); n != 1 {
		t.Fatalf("auto-start ran %d times, want only the first connect", n)
	}
	if d := deviceRow(h, "ip1"); d.CurrentState != "Stopped" {
		t.Fatalf("back online after Stop: state=%q, want Stopped", d.CurrentState)
	}

	if err := h.engine.StartDeviceWorker("ip1"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "Start plays again", func() bool { return dev2.count(models.ActionOpenURL) >= 1 })
	if d := deviceRow(h, "ip1"); d.StoppedByUser {
		t.Fatalf("Start must clear stopped_by_user")
	}
}

// The music may play with no worker (server restarted, worker ended): Stop
// must still reach the phone.
func TestStopWithoutWorkerStillTellsPhone(t *testing.T) {
	h := newHarness(t, []models.MediaItem{fastItem("a1", models.PlatformAppleMusic)})
	dev := h.connect("ip1", "ack,heartbeat", true, true)

	h.engine.StopDeviceWorker("ip1")
	waitFor(t, "stop reaches the phone", func() bool { return dev.count(models.ActionStop) == 1 })
	if countTelemetry(h, "STOPPED") != 1 {
		t.Fatalf("Stop not logged")
	}
}

// A Stop pressed while the phone is offline is sent once it reconnects.
func TestStopWhileOfflineIsSentOnReconnect(t *testing.T) {
	h := newHarness(t, []models.MediaItem{fastItem("a1", models.PlatformAppleMusic)})
	h.store.UpdateSettings(func(st *models.SystemSettings) { st.AutoStartDevices = true })
	dev := h.connect("ip1", "ack,heartbeat", true, true)
	waitFor(t, "auto-started album", func() bool { return dev.count(models.ActionOpenURL) >= 1 })

	dev.drop()
	waitFor(t, "device offline", func() bool { return !h.hub.IsOnline("ip1") })
	h.engine.StopDeviceWorker("ip1")
	if d := deviceRow(h, "ip1"); !d.StopUndelivered {
		t.Fatalf("offline Stop not remembered")
	}

	dev2 := h.connect("ip1", "ack,heartbeat", true, true)
	waitFor(t, "missed stop delivered", func() bool { return dev2.count(models.ActionStop) == 1 })
	waitFor(t, "delivery recorded", func() bool { return !deviceRow(h, "ip1").StopUndelivered })
	time.Sleep(30 * testUnit)
	if n := dev2.count(models.ActionOpenURL); n != 0 {
		t.Fatalf("stopped phone was auto-started (%d open_url)", n)
	}
	if countTelemetry(h, "STOP_DELIVERED") != 1 {
		t.Fatalf("STOP_DELIVERED not logged once")
	}

	// Later reconnects send nothing more.
	dev2.drop()
	waitFor(t, "device offline again", func() bool { return !h.hub.IsOnline("ip1") })
	dev3 := h.connect("ip1", "ack,heartbeat", true, true)
	time.Sleep(30 * testUnit)
	if n := len(dev3.commands()); n != 0 {
		t.Fatalf("got %d commands on a later reconnect", n)
	}
}

func TestStopAllCountsOfflinePhones(t *testing.T) {
	h := newHarness(t, []models.MediaItem{fastItem("a1", models.PlatformAppleMusic)})
	on := h.connect("ip1", "ack,heartbeat", true, true)
	off := h.connect("ip2", "ack,heartbeat", true, true)
	off.drop()
	waitFor(t, "ip2 offline", func() bool { return !h.hub.IsOnline("ip2") })

	stopped, offline := h.engine.StopAll()
	if stopped != 2 || offline != 1 {
		t.Fatalf("StopAll = (%d stopped, %d offline), want (2, 1)", stopped, offline)
	}
	waitFor(t, "online phone stopped", func() bool { return on.count(models.ActionStop) == 1 })
	if countTelemetry(h, "STOP_ALL") != 1 || countTelemetry(h, "STOPPED") != 0 {
		t.Fatalf("Stop All should log one STOP_ALL line and no per-phone lines")
	}
}
