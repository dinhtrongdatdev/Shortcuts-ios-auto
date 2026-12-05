package scheduler

import (
	"testing"
	"time"

	"music-orchestrator-be/internal/models"
)

// pausingItem always pauses once in the middle of its single track.
func pausingItem(id string) models.MediaItem {
	it := fastItem(id, models.PlatformAppleMusic)
	it.Rule.MinListenSec, it.Rule.MaxListenSec = 30, 30
	it.Rule.MinTracks, it.Rule.MaxTracks = 1, 1
	it.Rule.PauseProbability = 1
	it.Rule.PauseMinSec, it.Rule.PauseMaxSec = 1, 1
	return it
}

func actionsUntil(d *fakeDevice, stop models.ActionType, nth int) []models.ActionType {
	var out []models.ActionType
	seen := 0
	for _, c := range d.commands() {
		out = append(out, c.Action)
		if c.Action == stop {
			seen++
			if seen == nth {
				break
			}
		}
	}
	return out
}

func TestPauseStepSendsExplicitPauseAndPlay(t *testing.T) {
	h := newHarness(t, []models.MediaItem{pausingItem("a1")})
	dev := h.connect("ip1", "ack,heartbeat,playback", true, true)
	if err := h.engine.StartDeviceWorker("ip1"); err != nil {
		t.Fatalf("start: %v", err)
	}
	waitFor(t, "second album", func() bool { return dev.count(models.ActionOpenURL) >= 2 })
	h.engine.StopDeviceWorker("ip1")

	got := actionsUntil(dev, models.ActionOpenURL, 2)
	want := []models.ActionType{models.ActionOpenURL, models.ActionPause, models.ActionPlay, models.ActionOpenURL}
	if len(got) != len(want) {
		t.Fatalf("commands = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("commands = %v, want %v", got, want)
		}
	}
}

func TestPauseStepTogglesOnOldApp(t *testing.T) {
	h := newHarness(t, []models.MediaItem{pausingItem("a1")})
	dev := h.connect("ip1", "ack,heartbeat", true, true) // app v4.1: no playback state
	if err := h.engine.StartDeviceWorker("ip1"); err != nil {
		t.Fatalf("start: %v", err)
	}
	waitFor(t, "second album", func() bool { return dev.count(models.ActionOpenURL) >= 2 })
	h.engine.StopDeviceWorker("ip1")

	if dev.count(models.ActionPause)+dev.count(models.ActionPlay) != 0 || dev.count(models.ActionPlayPause) < 2 {
		t.Fatalf("old app must get play_pause twice, got %v", actionsUntil(dev, models.ActionOpenURL, 2))
	}
}

func TestStopPausesMusicOnlyWhenTheAppKnowsTheState(t *testing.T) {
	h := newHarness(t, []models.MediaItem{fastItem("a1", models.PlatformAppleMusic)})
	newApp := h.connect("new", "ack,heartbeat,playback", true, true)
	oldApp := h.connect("old", "ack,heartbeat", true, true)
	for _, id := range []string{"new", "old"} {
		if err := h.engine.StartDeviceWorker(id); err != nil {
			t.Fatalf("start %s: %v", id, err)
		}
	}
	waitFor(t, "albums opened", func() bool {
		return newApp.count(models.ActionOpenURL) >= 1 && oldApp.count(models.ActionOpenURL) >= 1
	})
	h.engine.StopAll()
	waitFor(t, "stop + pause on the new app", func() bool {
		return newApp.count(models.ActionStop) == 1 && newApp.count(models.ActionPause) == 1
	})
	waitFor(t, "stop on the old app", func() bool { return oldApp.count(models.ActionStop) == 1 })
	time.Sleep(20 * testUnit)
	if n := oldApp.count(models.ActionPlayPause); n != 0 {
		t.Fatalf("Stop toggled the old app %d times: it could start paused music", n)
	}

	// Stop with no worker running still stops and pauses the music: it may
	// still be playing after a server restart.
	h.engine.StopDeviceWorker("new")
	waitFor(t, "second stop + pause", func() bool {
		return newApp.count(models.ActionStop) == 2 && newApp.count(models.ActionPause) == 2
	})
}

// A Stop pressed while the phone was offline also pauses the music once it
// reconnects, on an app that reports its playback state.
func TestMissedStopPausesOnReconnect(t *testing.T) {
	h := newHarness(t, []models.MediaItem{fastItem("a1", models.PlatformAppleMusic)})
	dev := h.connect("ip1", "ack,heartbeat,playback", true, true)
	if err := h.engine.StartDeviceWorker("ip1"); err != nil {
		t.Fatalf("start: %v", err)
	}
	waitFor(t, "album opened", func() bool { return dev.count(models.ActionOpenURL) >= 1 })
	dev.drop()
	waitFor(t, "device offline", func() bool { return !h.hub.IsOnline("ip1") })
	h.engine.StopDeviceWorker("ip1")

	dev2 := h.connect("ip1", "ack,heartbeat,playback", true, true)
	waitFor(t, "stop + pause after reconnect", func() bool {
		return dev2.count(models.ActionStop) == 1 && dev2.count(models.ActionPause) == 1
	})
	time.Sleep(20 * testUnit)
	if n := dev2.count(models.ActionOpenURL); n != 0 {
		t.Fatalf("stopped phone got %d open_url after reconnecting", n)
	}
}

func TestRestartDoesNotPauseMusic(t *testing.T) {
	h := newHarness(t, []models.MediaItem{fastItem("a1", models.PlatformAppleMusic)})
	dev := h.connect("ip1", "ack,heartbeat,playback", true, true)
	for i := 0; i < 2; i++ {
		if err := h.engine.StartDeviceWorker("ip1"); err != nil {
			t.Fatalf("start: %v", err)
		}
	}
	waitFor(t, "album opened", func() bool { return dev.count(models.ActionOpenURL) >= 1 })
	if n := dev.count(models.ActionPause); n != 0 {
		t.Fatalf("a restart sent pause %d times", n)
	}
}

func TestPercentPlaysShareOfAlbum(t *testing.T) {
	it := fastItem("a1", models.PlatformAppleMusic)
	it.Rule.TracksPctMin, it.Rule.TracksPctMax = 100, 100
	it.TotalTracks = 4
	h := newHarness(t, []models.MediaItem{it})
	dev := h.connect("ip1", "ack,heartbeat,playback", true, true)
	if err := h.engine.StartDeviceWorker("ip1"); err != nil {
		t.Fatalf("start: %v", err)
	}
	waitFor(t, "second album", func() bool { return dev.count(models.ActionOpenURL) >= 2 })
	h.engine.StopDeviceWorker("ip1")

	nexts := 0
	for _, a := range actionsUntil(dev, models.ActionOpenURL, 2) {
		if a == models.ActionNext {
			nexts++
		}
	}
	if nexts != 3 {
		t.Fatalf("100%% of a 4-track album should press next 3 times, pressed %d", nexts)
	}
	if !hasTelemetry(h.store, "ALBUM_COMPLETED") {
		t.Fatalf("missing ALBUM_COMPLETED")
	}
}
