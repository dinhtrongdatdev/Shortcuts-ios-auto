package scheduler

import (
	"strings"
	"testing"
	"time"

	"music-orchestrator-be/internal/models"
)

func turnPlatforms(t *testing.T, h *harness, id string, change map[models.Platform]bool) {
	t.Helper()
	if _, ok, err := h.store.SetDevicePlatforms(id, change); !ok || err != nil {
		t.Fatalf("platforms: ok=%v err=%v", ok, err)
	}
}

func openedPlatforms(d *fakeDevice) []models.Platform {
	var out []models.Platform
	for _, c := range d.commands() {
		if c.Action == models.ActionOpenURL {
			out = append(out, c.Platform)
		}
	}
	return out
}

// A phone without Spotify and YouTube Music only gets Apple Music and
// Amazon Music albums, in random order and in list order.
func TestPlatformsTurnedOffAreNeverOpened(t *testing.T) {
	for _, random := range []bool{true, false} {
		h := newHarness(t, []models.MediaItem{
			fastItem("sp", models.PlatformSpotify),
			fastItem("am", models.PlatformAppleMusic),
			fastItem("yt", models.PlatformYouTube),
			fastItem("az", models.PlatformAmazonMusic),
		})
		h.store.UpdateSettings(func(s *models.SystemSettings) { s.RandomAlbumOrder = random })
		dev := h.connect("ip1", "ack,heartbeat,playback", true, true)
		turnPlatforms(t, h, "ip1", map[models.Platform]bool{models.PlatformSpotify: false, models.PlatformYouTube: false})
		if err := h.engine.StartDeviceWorker("ip1"); err != nil {
			t.Fatalf("start: %v", err)
		}
		waitFor(t, "6 albums", func() bool { return dev.count(models.ActionOpenURL) >= 6 })
		h.engine.StopDeviceWorker("ip1")
		for _, p := range openedPlatforms(dev) {
			if p == models.PlatformSpotify || p == models.PlatformYouTube {
				t.Fatalf("random=%v: opened a %s album: %v", random, p, openedPlatforms(dev))
			}
		}
	}
}

// Turning off the platform of the album playing ends it at once: its music
// is paused and the phone moves to an album of another platform, with no
// second pause before it.
func TestPlatformTurnedOffMidAlbum(t *testing.T) {
	long := fastItem("sp", models.PlatformSpotify)
	long.Rule.MinListenSec, long.Rule.MaxListenSec = 2000, 2000 // 10 s: still playing when turned off
	h := newHarness(t, []models.MediaItem{long, fastItem("am", models.PlatformAppleMusic)})
	dev := h.connect("ip1", "ack,heartbeat,playback", true, true)
	if err := h.engine.StartDeviceWorker("ip1"); err != nil {
		t.Fatalf("start: %v", err)
	}
	waitFor(t, "Spotify album playing", func() bool {
		d, _ := h.store.GetDevice("ip1")
		return dev.count(models.ActionOpenURL) == 1 && strings.HasPrefix(d.CurrentState, "Playing Track")
	})

	turnPlatforms(t, h, "ip1", map[models.Platform]bool{models.PlatformSpotify: false})
	waitFor(t, "Apple Music album", func() bool { return dev.count(models.ActionOpenURL) >= 2 })
	h.engine.StopDeviceWorker("ip1")

	var after []models.CommandPayload
	opens := 0
	for _, c := range dev.commands() {
		if c.Action == models.ActionOpenURL {
			opens++
			if opens == 2 {
				break
			}
			continue
		}
		if opens == 1 && c.Action != models.ActionPlay {
			after = append(after, c)
		}
	}
	if len(after) != 1 || after[0].Action != models.ActionPause || after[0].Platform != models.PlatformSpotify {
		t.Fatalf("between the Spotify album and the next one: %+v, want one pause of Spotify", after)
	}
	if got := openedPlatforms(dev); got[1] != models.PlatformAppleMusic {
		t.Fatalf("opened %v", got)
	}
	if !hasTelemetry(h.store, "PLATFORM_OFF") {
		t.Fatal("no PLATFORM_OFF in the log")
	}
}

// With no album of the platforms left on, the phone waits (logged once) and
// plays as soon as a platform it has albums of is turned on again.
func TestNoAlbumOfPlatformsOnWaits(t *testing.T) {
	h := newHarness(t, []models.MediaItem{fastItem("sp", models.PlatformSpotify)})
	dev := h.connect("ip1", "ack,heartbeat,playback", true, true)
	turnPlatforms(t, h, "ip1", map[models.Platform]bool{models.PlatformSpotify: false})
	if err := h.engine.StartDeviceWorker("ip1"); err != nil {
		t.Fatalf("start: %v", err)
	}
	waitFor(t, "waiting state", func() bool {
		d, _ := h.store.GetDevice("ip1")
		return d.CurrentState == "Chờ album thuộc nền tảng đang bật cho máy này"
	})
	time.Sleep(60 * testUnit) // several 10-unit waits
	if n := dev.count(models.ActionOpenURL); n != 0 {
		t.Fatalf("opened %d albums of a platform turned off", n)
	}
	if n := countTelemetry(h, "NO_ALBUM_FOR_PLATFORMS"); n != 1 {
		t.Fatalf("NO_ALBUM_FOR_PLATFORMS logged %d times, want once", n)
	}

	turnPlatforms(t, h, "ip1", map[models.Platform]bool{models.PlatformSpotify: true})
	waitFor(t, "Spotify album after turning it on", func() bool { return dev.count(models.ActionOpenURL) >= 1 })
}
