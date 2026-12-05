package scheduler

import (
	"testing"
	"time"

	"music-orchestrator-be/internal/models"
)

// lastTelemetry is the message of the newest log line with this action.
func lastTelemetry(h *harness, action string) string {
	for _, l := range h.store.ListTelemetry(0) {
		if l.Action == action {
			return l.Message
		}
	}
	return ""
}

// Turning On a phone that is offline is kept: it plays as soon as it
// connects, with auto start off.
func TestEnableOfflinePhoneStartsOnConnect(t *testing.T) {
	h := newHarness(t, []models.MediaItem{fastItem("a1", models.PlatformAppleMusic)})
	dev := h.connect("ip1", "ack,heartbeat", true, true)
	dev.drop()
	waitFor(t, "device offline", func() bool { return !h.hub.IsOnline("ip1") })

	res, err := h.engine.EnableOne("ip1")
	if err != nil || res != EnabledOffline {
		t.Fatalf("EnableOne offline = %v, %v; want EnabledOffline", res, err)
	}
	if d := deviceRow(h, "ip1"); !d.Enabled || d.StoppedByUser {
		t.Fatalf("after On: enabled=%v stopped_by_user=%v", d.Enabled, d.StoppedByUser)
	}

	dev2 := h.connect("ip1", "ack,heartbeat", true, true)
	waitFor(t, "plays once connected", func() bool { return dev2.count(models.ActionOpenURL) >= 1 })
	if _, err := h.engine.EnableOne("gone"); err == nil {
		t.Fatalf("turning On an unknown phone must fail")
	}
}

// A phone left On before a server restart (Enabled saved, no worker) plays
// again when it reconnects, even with auto start off.
func TestEnabledPhonePlaysAfterServerRestart(t *testing.T) {
	h := newHarness(t, []models.MediaItem{fastItem("a1", models.PlatformAppleMusic)})
	h.store.UpsertDevice("ip1", "iPhone", "iOS 18", "")
	h.store.UpdateDeviceProgress("ip1", func(d *models.Device) { d.Enabled = true })

	dev := h.connect("ip1", "ack,heartbeat", true, true)
	waitFor(t, "plays on connect", func() bool { return dev.count(models.ActionOpenURL) >= 1 })
	if n := countTelemetry(h, "RESUMED_ON_CONNECT"); n != 1 {
		t.Fatalf("RESUMED_ON_CONNECT logged %d times, want 1", n)
	}
}

// Off ends playback and stays off; On again plays.
func TestOffThenOn(t *testing.T) {
	h := newHarness(t, []models.MediaItem{fastItem("a1", models.PlatformAppleMusic)})
	dev := h.connect("ip1", "ack,heartbeat", true, true)
	if res, err := h.engine.EnableOne("ip1"); err != nil || res != EnabledStarted {
		t.Fatalf("On = %v, %v; want EnabledStarted", res, err)
	}
	waitFor(t, "playing", func() bool { return dev.count(models.ActionOpenURL) >= 1 })

	h.engine.StopDeviceWorker("ip1")
	waitFor(t, "stop reaches the phone", func() bool { return dev.count(models.ActionStop) == 1 })
	if d := deviceRow(h, "ip1"); d.Enabled || !d.StoppedByUser {
		t.Fatalf("after Off: enabled=%v stopped_by_user=%v", d.Enabled, d.StoppedByUser)
	}

	opened := dev.count(models.ActionOpenURL)
	if res, err := h.engine.EnableOne("ip1"); err != nil || res != EnabledStarted {
		t.Fatalf("On again = %v, %v", res, err)
	}
	waitFor(t, "plays again", func() bool { return dev.count(models.ActionOpenURL) > opened })
}

// On with no album yet waits for the list instead of failing.
func TestEnableWithEmptyListWaitsForAlbums(t *testing.T) {
	h := newHarness(t, nil)
	dev := h.connect("ip1", "ack,heartbeat", true, true)
	if res, err := h.engine.EnableOne("ip1"); err != nil || res != EnabledStarted {
		t.Fatalf("On with an empty list = %v, %v", res, err)
	}
	waitFor(t, "waiting state", func() bool { return deviceRow(h, "ip1").CurrentState == "Chờ danh sách album" })

	h.store.SetCatalog([]models.MediaItem{fastItem("a1", models.PlatformAppleMusic)}, true)
	waitFor(t, "plays once albums arrive", func() bool { return dev.count(models.ActionOpenURL) >= 1 })
}

// "Bật phát hàng loạt" turns every phone On: phones playing keep their
// album, offline phones start when they connect.
func TestEnableAllLeavesPlayingPhonesAlone(t *testing.T) {
	h := newHarness(t, []models.MediaItem{longItem("a1", models.PlatformAppleMusic)})
	playing := h.connect("ip1", "ack,heartbeat", true, true)
	idle := h.connect("ip2", "ack,heartbeat", true, true)
	gone := h.connect("ip3", "ack,heartbeat", true, true)
	gone.drop()
	waitFor(t, "ip3 offline", func() bool { return !h.hub.IsOnline("ip3") })

	if err := h.engine.StartDeviceWorker("ip1"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "ip1 playing", func() bool { return playing.count(models.ActionOpenURL) == 1 })

	started, waiting, running := h.engine.EnableAll()
	if started != 1 || waiting != 1 || running != 1 {
		t.Fatalf("EnableAll = started %d, waiting %d, running %d; want 1, 1, 1", started, waiting, running)
	}
	waitFor(t, "ip2 plays", func() bool { return idle.count(models.ActionOpenURL) == 1 })
	time.Sleep(20 * testUnit)
	if n := playing.count(models.ActionOpenURL); n != 1 {
		t.Fatalf("the playing phone was restarted (%d opens)", n)
	}
	if d := deviceRow(h, "ip3"); !d.Enabled {
		t.Fatalf("offline phone not turned On")
	}
	if countTelemetry(h, "ENABLE_ALL") != 1 {
		t.Fatalf("Bật phát hàng loạt should log one ENABLE_ALL line")
	}
}

func TestSilentRetryBacksOff(t *testing.T) {
	want := []int{0, 0, 30, 60, 120, 240, 300, 300}
	for n, w := range want {
		if got := silentRetrySec(n); got != w {
			t.Errorf("silentRetrySec(%d) = %d, want %d", n, got, w)
		}
	}
}
