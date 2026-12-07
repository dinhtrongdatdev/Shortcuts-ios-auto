package scheduler

import (
	"testing"
	"time"

	"music-orchestrator-be/internal/models"
)

// Every track that plays its listening time counts as one listen of today.
func TestTracksCountAsListens(t *testing.T) {
	h := newHarness(t, []models.MediaItem{fastItem("am1", models.PlatformAppleMusic)})
	dev := h.connect("ip1", "ack,heartbeat", true, true)
	if err := h.engine.StartDeviceWorker("ip1"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "a second album", func() bool { return dev.count(models.ActionOpenURL) >= 2 })
	h.engine.StopAll()
	got := h.store.ListensOn(time.Now())
	// fastItem albums have 2 tracks; the first album is done.
	if got.Total < 2 || got.ByPlatform[models.PlatformAppleMusic] != got.Total {
		t.Fatalf("listens: %+v, want at least the 2 tracks of the first album", got)
	}
}

// A phone that reports the music never played counts no listens.
func TestSilentAlbumCountsNoListens(t *testing.T) {
	h := newHarness(t, []models.MediaItem{fastItem("am1", models.PlatformAppleMusic)})
	dev := h.connect("ip1", "ack,heartbeat,playback", true, true)
	dev.reportPlayback("paused")
	if err := h.engine.StartDeviceWorker("ip1"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the album opened", func() bool { return dev.count(models.ActionOpenURL) >= 1 })
	time.Sleep(200 * testUnit)
	h.engine.StopAll()
	if got := h.store.ListensOn(time.Now()); got.Total != 0 {
		t.Fatalf("listens %+v, want none while the phone says paused", got)
	}
}
