package scheduler

import (
	"strings"
	"testing"
	"time"

	"music-orchestrator-be/internal/models"
)

// longItem is a one-track Apple Music album listened to for long enough
// that music stopping on its own is noticed during the track.
func longItem(id string, p models.Platform) models.MediaItem {
	it := fastItem(id, p)
	it.Rule.MinListenSec, it.Rule.MaxListenSec = 400, 400
	it.Rule.MinTracks, it.Rule.MaxTracks = 1, 1
	return it
}

func (d *fakeDevice) reportPlayback(state string) {
	d.send(map[string]string{"type": "playback", "state": state})
}

// Music that stops on its own mid-album (a music app closed from the app
// switcher, a call) gets the album opened again, maxReopens times; then the
// next album is tried, and so on until music plays.
func TestReopensAlbumWhenMusicStops(t *testing.T) {
	h := newHarness(t, []models.MediaItem{
		longItem("a1", models.PlatformAppleMusic),
		longItem("a2", models.PlatformAppleMusic),
	})
	dev := h.connect("ip1", "ack,heartbeat,playback", true, true)
	if err := h.engine.StartDeviceWorker("ip1"); err != nil {
		t.Fatalf("start: %v", err)
	}
	waitFor(t, "album opened", func() bool { return dev.count(models.ActionOpenURL) == 1 })
	dev.reportPlayback(models.PlaybackPlaying)
	time.Sleep((launchSettleSec + 5) * testUnit)
	dev.reportPlayback(models.PlaybackPaused) // the music app was closed

	waitFor(t, "album reopened", func() bool { return dev.count(models.ActionOpenURL) == 2 })
	if n := countTelemetry(h, "MUSIC_REOPENED"); n != 1 {
		t.Fatalf("MUSIC_REOPENED logged %d times, want 1", n)
	}
	// Still paused: one more reopen, then the next album is tried at once.
	waitFor(t, "next album tried", func() bool { return opensOf(dev, "a2") == 1 })
	if n := opensOf(dev, "a1"); n != 1+maxReopens {
		t.Fatalf("album a1 opened %d times, want %d", n, 1+maxReopens)
	}
	if n := countTelemetry(h, "MUSIC_STILL_STOPPED"); n != 1 {
		t.Fatalf("MUSIC_STILL_STOPPED logged %d times, want 1", n)
	}

	// Music plays on the new album: no more reopens.
	dev.reportPlayback(models.PlaybackPlaying)
	time.Sleep(3 * reopenAfterSec * testUnit)
	if n := opensOf(dev, "a2"); n != 1 {
		t.Fatalf("playing album a2 opened %d times, want 1", n)
	}
}

// opensOf counts the open_url commands for one album of fastItem's links.
func opensOf(d *fakeDevice, albumID string) int {
	n := 0
	for _, c := range d.commands() {
		if c.Action == models.ActionOpenURL && strings.HasSuffix(c.URL, "/"+albumID) {
			n++
		}
	}
	return n
}

// A Spotify album reopened after the music stopped gets Play again.
func TestReopenedSpotifyAlbumGetsPlay(t *testing.T) {
	h := newHarness(t, []models.MediaItem{longItem("s1", models.PlatformSpotify)})
	dev := h.connect("ip1", "ack,heartbeat,playback", true, true)
	if err := h.engine.StartDeviceWorker("ip1"); err != nil {
		t.Fatalf("start: %v", err)
	}
	waitFor(t, "first play", func() bool { return dev.count(models.ActionPlay) == 1 })
	dev.reportPlayback(models.PlaybackPaused)
	waitFor(t, "reopen + play", func() bool {
		return dev.count(models.ActionOpenURL) == 2 && dev.count(models.ActionPlay) == 2
	})
}

func TestNoReopenWhileMusicPlays(t *testing.T) {
	h := newHarness(t, []models.MediaItem{longItem("a1", models.PlatformAppleMusic)})
	dev := h.connect("ip1", "ack,heartbeat,playback", true, true)
	if err := h.engine.StartDeviceWorker("ip1"); err != nil {
		t.Fatalf("start: %v", err)
	}
	waitFor(t, "album opened", func() bool { return dev.count(models.ActionOpenURL) == 1 })
	dev.reportPlayback(models.PlaybackPlaying)
	time.Sleep((launchSettleSec + 3*reopenAfterSec) * testUnit)
	if n := dev.count(models.ActionOpenURL); n != 1 {
		t.Fatalf("playing album opened %d times, want 1", n)
	}
}

// Apps that cannot report the playback state never get a reopen.
func TestNoReopenOnOldApp(t *testing.T) {
	h := newHarness(t, []models.MediaItem{longItem("a1", models.PlatformAppleMusic)})
	dev := h.connect("ip1", "ack,heartbeat", true, true)
	if err := h.engine.StartDeviceWorker("ip1"); err != nil {
		t.Fatalf("start: %v", err)
	}
	waitFor(t, "album opened", func() bool { return dev.count(models.ActionOpenURL) == 1 })
	dev.reportPlayback(models.PlaybackPaused) // ignored: no playback capability
	time.Sleep((launchSettleSec + 3*reopenAfterSec) * testUnit)
	if n := dev.count(models.ActionOpenURL); n != 1 {
		t.Fatalf("old app album opened %d times, want 1", n)
	}
}

// A pause pressed on the dashboard is the user's: the album stays paused
// until Play is pressed.
func TestNoReopenAfterDashboardPause(t *testing.T) {
	h := newHarness(t, []models.MediaItem{longItem("a1", models.PlatformAppleMusic)})
	dev := h.connect("ip1", "ack,heartbeat,playback", true, true)
	if err := h.engine.StartDeviceWorker("ip1"); err != nil {
		t.Fatalf("start: %v", err)
	}
	// "Launching" is written once the open is acknowledged, so the pause
	// below comes after the album opened, as on the dashboard.
	waitFor(t, "album opened", func() bool {
		return strings.HasPrefix(deviceRow(h, "ip1").CurrentState, "Launching")
	})
	h.store.SetManualPause("ip1", time.Now())
	dev.reportPlayback(models.PlaybackPaused)
	time.Sleep((launchSettleSec + 3*reopenAfterSec) * testUnit)
	if n := dev.count(models.ActionOpenURL); n != 1 {
		t.Fatalf("album paused by hand was reopened (%d opens)", n)
	}

	h.store.SetManualPause("ip1", time.Time{}) // Play pressed, yet still paused
	waitFor(t, "reopen after Play", func() bool { return dev.count(models.ActionOpenURL) == 2 })
}

// The engine's own pause step is not music that stopped on its own.
func TestPauseStepIsNotReopened(t *testing.T) {
	it := longItem("a1", models.PlatformAppleMusic)
	it.Rule.PauseProbability = 1
	it.Rule.PauseMinSec, it.Rule.PauseMaxSec = 3*reopenAfterSec, 3*reopenAfterSec
	h := newHarness(t, []models.MediaItem{it})
	dev := h.connect("ip1", "ack,heartbeat,playback", true, true)
	if err := h.engine.StartDeviceWorker("ip1"); err != nil {
		t.Fatalf("start: %v", err)
	}
	waitFor(t, "pause step", func() bool { return dev.count(models.ActionPause) == 1 })
	dev.reportPlayback(models.PlaybackPaused)
	waitFor(t, "resume", func() bool { return dev.count(models.ActionPlay) == 1 })
	dev.reportPlayback(models.PlaybackPlaying)
	if n := dev.count(models.ActionOpenURL); n != 1 {
		t.Fatalf("pause step caused %d opens, want 1", n)
	}
}
