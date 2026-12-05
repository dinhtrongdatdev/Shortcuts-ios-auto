package scheduler

import (
	"strings"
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

// Switching platform pauses the old app before the new album opens, and an
// album on a platform the iOS app cannot start itself gets Play.
func TestPlatformSwitchPausesOldAppAndPressesPlay(t *testing.T) {
	h := newHarness(t, []models.MediaItem{
		fastItem("a1", models.PlatformAppleMusic),
		fastItem("s1", models.PlatformSpotify),
	})
	dev := h.connect("ip1", "ack,heartbeat,playback", true, true)
	if err := h.engine.StartDeviceWorker("ip1"); err != nil {
		t.Fatalf("start: %v", err)
	}
	waitFor(t, "third album", func() bool { return dev.count(models.ActionOpenURL) >= 3 })
	h.engine.StopDeviceWorker("ip1")

	var got []models.CommandPayload
	opens := 0
	for _, c := range dev.commands() {
		got = append(got, c)
		if c.Action == models.ActionOpenURL {
			if opens++; opens == 3 {
				break
			}
		}
	}
	type step struct {
		action   models.ActionType
		platform models.Platform
	}
	want := []step{
		{models.ActionOpenURL, models.PlatformAppleMusic},
		{models.ActionNext, models.PlatformAppleMusic},
		{models.ActionPause, models.PlatformAppleMusic}, // switch: pause Apple Music
		{models.ActionOpenURL, models.PlatformSpotify},
		{models.ActionPlay, models.PlatformSpotify}, // Spotify only shows the album
		{models.ActionNext, models.PlatformSpotify},
		{models.ActionPause, models.PlatformSpotify}, // switch back: pause Spotify
		{models.ActionOpenURL, models.PlatformAppleMusic},
	}
	ok := len(got) == len(want)
	for i := 0; ok && i < len(want); i++ {
		ok = got[i].Action == want[i].action && got[i].Platform == want[i].platform
	}
	if !ok {
		var seq []string
		for _, c := range got {
			seq = append(seq, string(c.Action)+"/"+string(c.Platform))
		}
		t.Fatalf("commands = %v, want %v", seq, want)
	}
	if n := countTelemetry(h, "PLATFORM_SWITCH"); n < 2 {
		t.Fatalf("PLATFORM_SWITCH logged %d times, want 2", n)
	}
	if d := deviceRow(h, "ip1"); d.LastPlatform != models.PlatformAppleMusic {
		t.Fatalf("last_platform = %q, want apple_music", d.LastPlatform)
	}
}

// Apple Music → Amazon Music → Apple Music: Apple Music is paused, the
// Amazon album opens by its app link and gets no Play, which on the iPhone
// would resume Apple Music (the app that played last), not Amazon.
func TestSwitchFromAppleMusicToAmazonSendsNoPlay(t *testing.T) {
	az := fastItem("az", models.PlatformAmazonMusic)
	az.AlbumURL = "https://www.amazon.com/music/player/albums/B0FW5SLPC1"
	h := newHarness(t, []models.MediaItem{fastItem("a1", models.PlatformAppleMusic), az})
	dev := h.connect("ip1", "ack,heartbeat,playback", true, true)
	if err := h.engine.StartDeviceWorker("ip1"); err != nil {
		t.Fatalf("start: %v", err)
	}
	waitFor(t, "third album", func() bool { return dev.count(models.ActionOpenURL) >= 3 })
	h.engine.StopDeviceWorker("ip1")

	var seq []string
	opens := 0
	for _, c := range dev.commands() {
		s := string(c.Action) + "/" + string(c.Platform)
		if c.Action == models.ActionOpenURL {
			s += " " + c.URL
		}
		seq = append(seq, s)
		if c.Action == models.ActionOpenURL {
			if opens++; opens == 3 {
				break
			}
		}
	}
	want := []string{
		"open_url/apple_music https://example.com/a1",
		"next/apple_music",
		"pause/apple_music", // switch: pause Apple Music
		"open_url/amazon_music amznmp3://albums/B0FW5SLPC1?do=play",
		"next/amazon_music",  // no play before it
		"pause/amazon_music", // switch back: pause Amazon Music
		"open_url/apple_music https://example.com/a1",
	}
	if strings.Join(seq, "\n") != strings.Join(want, "\n") {
		t.Fatalf("commands:\n%s\nwant:\n%s", strings.Join(seq, "\n"), strings.Join(want, "\n"))
	}
}

// Albums on the same platform need no pause in between; each Spotify album
// still gets Play.
func TestSamePlatformNoSwitchPause(t *testing.T) {
	h := newHarness(t, []models.MediaItem{
		fastItem("s1", models.PlatformSpotify),
		fastItem("s2", models.PlatformSpotify),
	})
	dev := h.connect("ip1", "ack,heartbeat,playback", true, true)
	if err := h.engine.StartDeviceWorker("ip1"); err != nil {
		t.Fatalf("start: %v", err)
	}
	waitFor(t, "second play", func() bool { return dev.count(models.ActionPlay) >= 2 })
	h.engine.StopDeviceWorker("ip1")
	// The pause after the stop is Stop's own.
	if n := dev.count(models.ActionPause); n > 1 {
		t.Fatalf("got %d pauses between Spotify albums, want none", n)
	}
	if countTelemetry(h, "PLATFORM_SWITCH") != 0 {
		t.Fatalf("PLATFORM_SWITCH logged without a platform change")
	}
}

// Apps that cannot report the playback state would get a blind toggle,
// which could start paused music: they get neither the switch pause nor
// the Play.
func TestOldAppGetsNoSwitchPauseOrPlay(t *testing.T) {
	h := newHarness(t, []models.MediaItem{
		fastItem("a1", models.PlatformAppleMusic),
		fastItem("s1", models.PlatformSpotify),
	})
	dev := h.connect("ip1", "ack,heartbeat", true, true)
	if err := h.engine.StartDeviceWorker("ip1"); err != nil {
		t.Fatalf("start: %v", err)
	}
	waitFor(t, "third album", func() bool { return dev.count(models.ActionOpenURL) >= 3 })
	h.engine.StopDeviceWorker("ip1")
	if n := dev.count(models.ActionPlayPause) + dev.count(models.ActionPause) + dev.count(models.ActionPlay); n != 0 {
		t.Fatalf("old app got %d play/pause commands", n)
	}
}
