package scheduler

import (
	"testing"

	"music-orchestrator-be/internal/models"
)

// A YouTube playlist opens as the player (watch?list=), which starts at its
// first track, instead of the playlist page, after which Play resumed what
// the app had queued before. Play still follows, in case the link leaves
// the player paused.
func TestYouTubePlaylistOpensFromFirstTrack(t *testing.T) {
	it := fastItem("yt", models.PlatformYouTube)
	it.AlbumURL = "https://music.youtube.com/playlist?list=OLAK5uy_abc&si=x"
	h := newHarness(t, []models.MediaItem{it})
	dev := h.connect("ip1", "ack,heartbeat,playback", true, true)

	if err := h.engine.StartDeviceWorker("ip1"); err != nil {
		t.Fatalf("start: %v", err)
	}
	waitFor(t, "YouTube's play", func() bool { return dev.count(models.ActionPlay) >= 1 })
	h.engine.StopDeviceWorker("ip1")

	const want = "https://music.youtube.com/watch?list=OLAK5uy_abc&si=x"
	opened := false
	for _, c := range dev.commands() {
		if c.Action != models.ActionOpenURL {
			continue
		}
		opened = true
		if c.URL != want {
			t.Fatalf("open_url sent %q, want %q", c.URL, want)
		}
	}
	if !opened {
		t.Fatalf("YouTube playlist never opened")
	}
}
