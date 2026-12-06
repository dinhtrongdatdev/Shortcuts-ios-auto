package scheduler

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"music-orchestrator-be/internal/models"
)

// fakeSpotifyLinks answers every Spotify album with link (or err).
type fakeSpotifyLinks struct {
	link string
	err  error

	mu    sync.Mutex
	asked []string
}

func (f *fakeSpotifyLinks) Link(_ context.Context, rawURL string) (string, error) {
	f.mu.Lock()
	f.asked = append(f.asked, rawURL)
	f.mu.Unlock()
	return f.link, f.err
}

func (f *fakeSpotifyLinks) calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.asked...)
}

const testPlayLink = "https://open.spotify.com/track/T1?context=spotify%3Aalbum%3AA1"

// A Spotify album opens with its play link and gets no Play: the link
// starts the music, and Play/Pause is a toggle that could stop it. Other
// platforms are not looked up.
func TestSpotifyAlbumOpensWithPlayLink(t *testing.T) {
	links := &fakeSpotifyLinks{link: testPlayLink}
	h := newHarness(t, []models.MediaItem{
		fastItem("sp", models.PlatformSpotify),
		fastItem("yt", models.PlatformYouTube),
	})
	h.engine.SetSpotifyLinks(links)
	dev := h.connect("ip1", "ack,heartbeat,playback", true, true)

	if err := h.engine.StartDeviceWorker("ip1"); err != nil {
		t.Fatalf("start: %v", err)
	}
	waitFor(t, "YouTube's play", func() bool { return dev.count(models.ActionPlay) >= 1 })
	h.engine.StopDeviceWorker("ip1")

	opened := false
	for _, c := range dev.commands() {
		if c.Platform != models.PlatformSpotify {
			continue
		}
		switch c.Action {
		case models.ActionOpenURL:
			opened = true
			if c.URL != testPlayLink {
				t.Fatalf("open_url sent %q, want the play link %q", c.URL, testPlayLink)
			}
		case models.ActionPlay:
			t.Fatalf("Spotify album got a Play after its play link")
		}
	}
	if !opened {
		t.Fatalf("Spotify album never opened")
	}
	for _, u := range links.calls() {
		if u != "https://example.com/sp" {
			t.Fatalf("looked up %q, want only the Spotify album", u)
		}
	}
}

// When the play link cannot be found the album opens as before, gets Play,
// and the dashboard says why.
func TestSpotifyLinkFailureFallsBackToPlay(t *testing.T) {
	h := newHarness(t, []models.MediaItem{fastItem("sp", models.PlatformSpotify)})
	h.engine.SetSpotifyLinks(&fakeSpotifyLinks{err: errors.New("HTTP 503")})
	dev := h.connect("ip1", "ack,heartbeat,playback", true, true)

	if err := h.engine.StartDeviceWorker("ip1"); err != nil {
		t.Fatalf("start: %v", err)
	}
	waitFor(t, "Play", func() bool { return dev.count(models.ActionPlay) >= 1 })
	h.engine.StopDeviceWorker("ip1")

	for _, c := range dev.commands() {
		if c.Action == models.ActionOpenURL && c.URL != "https://example.com/sp" {
			t.Fatalf("open_url sent %q, want the album link", c.URL)
		}
	}
	if n := countTelemetry(h, "SPOTIFY_LINK_FAILED"); n < 1 {
		t.Fatalf("SPOTIFY_LINK_FAILED not logged")
	}
}

// A Spotify album reopened after the music stopped opens with the same play
// link, looked up once, and still gets no Play.
func TestReopenedSpotifyAlbumUsesPlayLink(t *testing.T) {
	links := &fakeSpotifyLinks{link: testPlayLink}
	h := newHarness(t, []models.MediaItem{longItem("s1", models.PlatformSpotify)})
	h.engine.SetSpotifyLinks(links)
	dev := h.connect("ip1", "ack,heartbeat,playback", true, true)
	if err := h.engine.StartDeviceWorker("ip1"); err != nil {
		t.Fatalf("start: %v", err)
	}
	waitFor(t, "album opened", func() bool { return dev.count(models.ActionOpenURL) == 1 })
	dev.reportPlayback(models.PlaybackPlaying)
	time.Sleep((launchSettleSec + 5) * testUnit)
	dev.reportPlayback(models.PlaybackPaused) // Spotify was closed

	waitFor(t, "album reopened", func() bool { return dev.count(models.ActionOpenURL) == 2 })
	h.engine.StopDeviceWorker("ip1")

	for _, c := range dev.commands() {
		if c.Action == models.ActionOpenURL && c.URL != testPlayLink {
			t.Fatalf("open_url sent %q, want the play link", c.URL)
		}
	}
	if n := dev.count(models.ActionPlay); n != 0 {
		t.Fatalf("got %d Play, want none", n)
	}
	if n := len(links.calls()); n != 1 {
		t.Fatalf("play link looked up %d times for one album, want 1", n)
	}
}

func waitPlayback(t *testing.T, h *harness, state string) {
	t.Helper()
	waitFor(t, "playback "+state, func() bool {
		d, ok := h.store.GetDevice("ip1")
		return ok && d.PlaybackState == state
	})
}

// Spotify sometimes ignores a play link: the phone still reports paused
// startCheckSec after it was sent. The link is sent once more right away,
// not after reopenAfterSec of silence, and that is no reopen. The same goes
// for the link of a reopen.
func TestSpotifyLinkSentAgainWhenIgnored(t *testing.T) {
	h := newHarness(t, []models.MediaItem{longItem("s1", models.PlatformSpotify)})
	h.engine.SetSpotifyLinks(&fakeSpotifyLinks{link: testPlayLink})
	dev := h.connect("ip1", "ack,heartbeat,playback", true, true)
	dev.reportPlayback(models.PlaybackPaused) // nothing playing before the album
	waitPlayback(t, h, models.PlaybackPaused)

	start := time.Now()
	if err := h.engine.StartDeviceWorker("ip1"); err != nil {
		t.Fatalf("start: %v", err)
	}
	waitFor(t, "link sent again", func() bool { return dev.count(models.ActionOpenURL) == 2 })
	if took := time.Since(start); took >= reopenAfterSec*testUnit {
		t.Fatalf("link sent again after %v, want before the reopen at %v", took, reopenAfterSec*testUnit)
	}
	if n := countTelemetry(h, "SPOTIFY_START_RETRY"); n != 1 {
		t.Fatalf("SPOTIFY_START_RETRY logged %d times, want 1", n)
	}
	if n := countTelemetry(h, "MUSIC_REOPENED"); n != 0 {
		t.Fatalf("MUSIC_REOPENED logged %d times, want 0: the retry is no reopen", n)
	}
	dev.reportPlayback(models.PlaybackPlaying) // the second link played
	time.Sleep((startCheckSec + 2*reopenCheckSec) * testUnit)
	if n := dev.count(models.ActionOpenURL); n != 2 {
		t.Fatalf("open_url sent %d times while the music played, want 2", n)
	}

	// Spotify closed mid-album: the reopen's link is ignored too.
	dev.reportPlayback(models.PlaybackPaused)
	waitFor(t, "reopen and its retry", func() bool { return dev.count(models.ActionOpenURL) == 4 })
	dev.reportPlayback(models.PlaybackPlaying)
	time.Sleep((startCheckSec + 2*reopenCheckSec) * testUnit)
	h.engine.StopDeviceWorker("ip1")

	if n := countTelemetry(h, "MUSIC_REOPENED"); n != 1 {
		t.Fatalf("MUSIC_REOPENED logged %d times, want 1", n)
	}
	if n := countTelemetry(h, "SPOTIFY_START_RETRY"); n != 2 {
		t.Fatalf("SPOTIFY_START_RETRY logged %d times, want 2", n)
	}
	for _, c := range dev.commands() {
		switch c.Action {
		case models.ActionOpenURL:
			if c.URL != testPlayLink {
				t.Fatalf("open_url sent %q, want the play link", c.URL)
			}
		case models.ActionPlay, models.ActionPlayPause, models.ActionNext:
			t.Fatalf("got %s, want only open_url", c.Action)
		}
	}
	if n := dev.count(models.ActionOpenURL); n != 4 {
		t.Fatalf("open_url sent %d times, want 4", n)
	}
}

// A play link that starts the music is sent once, even though the phone
// reported paused (the music before it) when it was sent.
func TestSpotifyLinkNotSentAgainWhenPlaying(t *testing.T) {
	h := newHarness(t, []models.MediaItem{longItem("s1", models.PlatformSpotify)})
	h.engine.SetSpotifyLinks(&fakeSpotifyLinks{link: testPlayLink})
	dev := h.connect("ip1", "ack,heartbeat,playback", true, true)
	dev.reportPlayback(models.PlaybackPaused)
	waitPlayback(t, h, models.PlaybackPaused)

	if err := h.engine.StartDeviceWorker("ip1"); err != nil {
		t.Fatalf("start: %v", err)
	}
	waitFor(t, "album opened", func() bool { return dev.count(models.ActionOpenURL) == 1 })
	time.Sleep((launchSettleSec + 1) * testUnit) // a cold start: plays late
	dev.reportPlayback(models.PlaybackPlaying)
	time.Sleep((startCheckSec + 2*reopenCheckSec) * testUnit)
	h.engine.StopDeviceWorker("ip1")

	if n := dev.count(models.ActionOpenURL); n != 1 {
		t.Fatalf("open_url sent %d times, want 1", n)
	}
	if n := countTelemetry(h, "SPOTIFY_START_RETRY"); n != 0 {
		t.Fatalf("SPOTIFY_START_RETRY logged %d times, want 0", n)
	}
}
