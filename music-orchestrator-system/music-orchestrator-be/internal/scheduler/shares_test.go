package scheduler

import (
	"fmt"
	"testing"

	"music-orchestrator-be/internal/models"
)

func setShares(t *testing.T, h *harness, shares map[models.Platform]int, mode string) {
	t.Helper()
	if _, err := h.store.SetGroupShares(h.store.ActiveGroup().ID, shares, mode); err != nil {
		t.Fatalf("shares: %v", err)
	}
}

func firstOpen(d *fakeDevice) (models.Platform, bool) {
	for _, c := range d.commands() {
		if c.Action == models.ActionOpenURL {
			return c.Platform, true
		}
	}
	return "", false
}

func appleSpotifyItems() []models.MediaItem {
	return []models.MediaItem{
		fastItem("am1", models.PlatformAppleMusic),
		fastItem("am2", models.PlatformAppleMusic),
		fastItem("am3", models.PlatformAppleMusic),
		fastItem("sp1", models.PlatformSpotify),
		fastItem("sp2", models.PlatformSpotify),
	}
}

// Five phones at 60% Apple Music / 40% Spotify: three open Apple Music
// albums first and two open Spotify.
func TestSharesSplitPhonesAtStart(t *testing.T) {
	h := newHarness(t, appleSpotifyItems())
	h.store.UpdateSettings(func(s *models.SystemSettings) { s.RandomAlbumOrder = true })
	setShares(t, h, map[models.Platform]int{models.PlatformAppleMusic: 60, models.PlatformSpotify: 40}, models.ShortageShare)

	devs := make([]*fakeDevice, 5)
	for i := range devs {
		devs[i] = h.connect(fmt.Sprintf("ip%d", i), "ack,heartbeat", true, true)
	}
	if n := h.engine.StartAllOnline(); n != 5 {
		t.Fatalf("started %d", n)
	}
	waitFor(t, "a first album on every phone", func() bool {
		for _, d := range devs {
			if _, ok := firstOpen(d); !ok {
				return false
			}
		}
		return true
	})
	got := map[models.Platform]int{}
	for _, d := range devs {
		p, _ := firstOpen(d)
		got[p]++
	}
	if got[models.PlatformAppleMusic] != 3 || got[models.PlatformSpotify] != 2 {
		t.Fatalf("first albums by platform: %v, want 3 Apple Music and 2 Spotify", got)
	}
}

// Phones change platform from one album to the next (rotation).
func TestSharesRotatePhones(t *testing.T) {
	h := newHarness(t, appleSpotifyItems())
	h.store.UpdateSettings(func(s *models.SystemSettings) { s.RandomAlbumOrder = true })
	setShares(t, h, map[models.Platform]int{models.PlatformAppleMusic: 50, models.PlatformSpotify: 50}, models.ShortageShare)

	devs := make([]*fakeDevice, 4)
	for i := range devs {
		devs[i] = h.connect(fmt.Sprintf("ip%d", i), "ack,heartbeat", true, true)
	}
	h.engine.StartAllOnline()
	waitFor(t, "6 albums on every phone", func() bool {
		for _, d := range devs {
			if d.count(models.ActionOpenURL) < 6 {
				return false
			}
		}
		return true
	})
	h.engine.StopAll()
	both := 0
	for _, d := range devs {
		seen := map[models.Platform]bool{}
		for _, p := range openedPlatforms(d) {
			seen[p] = true
		}
		if len(seen) == 2 {
			both++
		}
	}
	if both < 3 {
		t.Fatalf("only %d of 4 phones played both platforms", both)
	}
}

// Keeping shares exactly: of three phones at 50/50, two cannot play Apple
// Music; Apple Music gets the one phone that can, Spotify one, and the third
// waits without opening anything. Turning Apple Music on for it gives it a
// place.
func TestSharesWaitKeepsSparePhoneWaiting(t *testing.T) {
	h := newHarness(t, appleSpotifyItems())
	h.store.UpdateSettings(func(s *models.SystemSettings) { s.RandomAlbumOrder = true })
	setShares(t, h, map[models.Platform]int{models.PlatformAppleMusic: 50, models.PlatformSpotify: 50}, models.ShortageWait)

	devs := map[string]*fakeDevice{}
	for _, id := range []string{"ip0", "ip1", "ip2"} {
		devs[id] = h.connect(id, "ack,heartbeat", true, true)
	}
	for _, id := range []string{"ip1", "ip2"} {
		turnPlatforms(t, h, id, map[models.Platform]bool{models.PlatformAppleMusic: false})
	}
	h.engine.StartAllOnline()

	waitFor(t, "SHARE_WAIT", func() bool { return hasTelemetry(h.store, "SHARE_WAIT") })
	waitFor(t, "albums on two phones", func() bool {
		return devs["ip0"].count(models.ActionOpenURL) >= 3 &&
			devs["ip1"].count(models.ActionOpenURL)+devs["ip2"].count(models.ActionOpenURL) >= 3
	})
	// One of ip1/ip2 plays Spotify, the other has opened nothing.
	waiting := ""
	for _, id := range []string{"ip1", "ip2"} {
		if devs[id].count(models.ActionOpenURL) == 0 {
			waiting = id
		}
		for _, p := range openedPlatforms(devs[id]) {
			if p != models.PlatformSpotify {
				t.Fatalf("%s opened %s with Apple Music off", id, p)
			}
		}
	}
	if waiting == "" {
		t.Fatalf("no phone waits: ip1 %v, ip2 %v", openedPlatforms(devs["ip1"]), openedPlatforms(devs["ip2"]))
	}
	for _, p := range openedPlatforms(devs["ip0"]) {
		if p != models.PlatformAppleMusic {
			t.Fatalf("ip0 left Apple Music for %s while its place is the only one there", p)
		}
	}

	// Apple Music back on for the waiting phone: two phones can play it now
	// (targets 2 Apple Music / 1 Spotify), so it gets a place.
	turnPlatforms(t, h, waiting, map[models.Platform]bool{models.PlatformAppleMusic: true})
	waitFor(t, "the waiting phone to play", func() bool { return devs[waiting].count(models.ActionOpenURL) >= 1 })
}

// Making another group the one playing: from the next album on, phones play
// only albums of the new group.
func TestActivateGroupSwitchesAlbums(t *testing.T) {
	h := newHarness(t, []models.MediaItem{fastItem("am1", models.PlatformAppleMusic), fastItem("am2", models.PlatformAppleMusic)})
	h.store.UpdateSettings(func(s *models.SystemSettings) { s.RandomAlbumOrder = true })
	b, err := h.store.CreateGroup("B")
	if err != nil {
		t.Fatal(err)
	}
	h.store.ImportCatalogTo(b.ID, []models.MediaItem{fastItem("sp1", models.PlatformSpotify), fastItem("sp2", models.PlatformSpotify)}, false)

	dev := h.connect("ip1", "ack,heartbeat", true, true)
	if err := h.engine.StartDeviceWorker("ip1"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "2 albums of the first group", func() bool { return dev.count(models.ActionOpenURL) >= 2 })
	if _, _, err := h.store.ActivateGroup(b.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "a Spotify album", func() bool {
		for _, p := range openedPlatforms(dev) {
			if p == models.PlatformSpotify {
				return true
			}
		}
		return false
	})
	start := len(openedPlatforms(dev))
	waitFor(t, "3 more albums", func() bool { return len(openedPlatforms(dev)) >= start+3 })
	h.engine.StopAll()
	opened := openedPlatforms(dev)
	switched := false
	for _, p := range opened {
		if p == models.PlatformSpotify {
			switched = true
		} else if switched {
			t.Fatalf("an album of the old group opened after the switch: %v", opened)
		}
	}
}
