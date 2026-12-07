package scheduler

import (
	"fmt"
	"testing"
	"time"

	"music-orchestrator-be/internal/models"
)

func firstGroupID(h *harness) string { return h.store.ListGroups()[0].ID }

func setShares(t *testing.T, h *harness, shares map[models.Platform]int, mode string) {
	t.Helper()
	if _, err := h.store.SetGroupShares(firstGroupID(h), shares); err != nil {
		t.Fatalf("shares: %v", err)
	}
	if _, err := h.store.SetShortageMode(mode); err != nil {
		t.Fatalf("mode: %v", err)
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

// Keeping shares exactly: of four phones at 50/50, three cannot play Apple
// Music; Apple Music gets the one phone that can, Spotify two, and the
// fourth waits without opening anything. Turning Apple Music on for it
// gives it a place.
func TestSharesWaitKeepsSparePhoneWaiting(t *testing.T) {
	h := newHarness(t, appleSpotifyItems())
	h.store.UpdateSettings(func(s *models.SystemSettings) { s.RandomAlbumOrder = true })
	setShares(t, h, map[models.Platform]int{models.PlatformAppleMusic: 50, models.PlatformSpotify: 50}, models.ShortageWait)

	ids := []string{"ip0", "ip1", "ip2", "ip3"}
	noApple := ids[1:]
	devs := map[string]*fakeDevice{}
	for _, id := range ids {
		devs[id] = h.connect(id, "ack,heartbeat", true, true)
	}
	for _, id := range noApple {
		turnPlatforms(t, h, id, map[models.Platform]bool{models.PlatformAppleMusic: false})
	}
	h.engine.StartAllOnline()

	waitFor(t, "SHARE_WAIT", func() bool { return hasTelemetry(h.store, "SHARE_WAIT") })
	waitFor(t, "albums on three phones", func() bool {
		playing := 0
		for _, id := range noApple {
			if devs[id].count(models.ActionOpenURL) >= 2 {
				playing++
			}
		}
		return devs["ip0"].count(models.ActionOpenURL) >= 3 && playing >= 2
	})
	// Two of ip1..ip3 play Spotify, the third has opened nothing.
	waiting := ""
	for _, id := range noApple {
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
		t.Fatalf("no phone waits: %v, %v, %v", openedPlatforms(devs["ip1"]), openedPlatforms(devs["ip2"]), openedPlatforms(devs["ip3"]))
	}
	for _, p := range openedPlatforms(devs["ip0"]) {
		if p != models.PlatformAppleMusic {
			t.Fatalf("ip0 left Apple Music for %s while its place is the only one there", p)
		}
	}

	// Apple Music back on for the waiting phone: two phones can play it now
	// (2 Apple Music / 2 Spotify), so it gets a place.
	turnPlatforms(t, h, waiting, map[models.Platform]bool{models.PlatformAppleMusic: true})
	waitFor(t, "the waiting phone to play", func() bool { return devs[waiting].count(models.ActionOpenURL) >= 1 })
}

// Two groups on: phones go to them by number of albums (4 and 2).
func TestTwoGroupsSplitPhonesAtStart(t *testing.T) {
	h := newHarness(t, []models.MediaItem{
		fastItem("am1", models.PlatformAppleMusic),
		fastItem("am2", models.PlatformAppleMusic),
		fastItem("am3", models.PlatformAppleMusic),
		fastItem("am4", models.PlatformAppleMusic),
	})
	h.store.UpdateSettings(func(s *models.SystemSettings) { s.RandomAlbumOrder = true })
	b, err := h.store.CreateGroup("B")
	if err != nil {
		t.Fatal(err)
	}
	h.store.ImportCatalogTo(b.ID, []models.MediaItem{fastItem("sp1", models.PlatformSpotify), fastItem("sp2", models.PlatformSpotify)}, false)

	devs := make([]*fakeDevice, 6)
	for i := range devs {
		devs[i] = h.connect(fmt.Sprintf("ip%d", i), "ack,heartbeat", true, true)
	}
	h.engine.StartAllOnline()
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
	if got[models.PlatformAppleMusic] != 4 || got[models.PlatformSpotify] != 2 {
		t.Fatalf("first albums: %v, want 4 of the first group (Apple Music) and 2 of B (Spotify)", got)
	}
}

// Switching a group off mid-album stops it at once: the phone gets a pause
// for its music, then an album of the group still on.
func TestSwitchingGroupOffStopsItsAlbum(t *testing.T) {
	long := fastItem("am", models.PlatformAppleMusic)
	long.Rule.MinListenSec, long.Rule.MaxListenSec = 2000, 2000 // 10 s: still playing when switched off
	h := newHarness(t, []models.MediaItem{long})
	h.store.UpdateSettings(func(s *models.SystemSettings) { s.RandomAlbumOrder = true })
	b, err := h.store.CreateGroup("B")
	if err != nil {
		t.Fatal(err)
	}
	h.store.ImportCatalogTo(b.ID, []models.MediaItem{fastItem("sp1", models.PlatformSpotify), fastItem("sp2", models.PlatformSpotify)}, false)
	h.store.SetGroupEnabled(b.ID, false)

	dev := h.connect("ip1", "ack,heartbeat,playback", true, true)
	if err := h.engine.StartDeviceWorker("ip1"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the Apple Music album", func() bool { return dev.count(models.ActionOpenURL) >= 1 })
	time.Sleep(50 * testUnit) // into the listening time
	h.store.SetGroupEnabled(b.ID, true)
	if _, _, err := h.store.SetGroupEnabled(firstGroupID(h), false); err != nil {
		t.Fatal(err)
	}
	switchedAt := time.Now()
	waitFor(t, "a Spotify album", func() bool {
		for _, p := range openedPlatforms(dev) {
			if p == models.PlatformSpotify {
				return true
			}
		}
		return false
	})
	if took := time.Since(switchedAt); took > 1500*testUnit {
		t.Fatalf("took %v to leave the group switched off", took)
	}
	paused := false
	for _, c := range dev.commands() {
		if c.Action == models.ActionPause && c.Platform == models.PlatformAppleMusic {
			paused = true
		}
	}
	if !paused || !hasTelemetry(h.store, "GROUP_OFF") {
		t.Fatalf("pause of Apple Music sent: %v, GROUP_OFF logged: %v", paused, hasTelemetry(h.store, "GROUP_OFF"))
	}
	h.engine.StopAll()
	for _, p := range openedPlatforms(dev)[1:] {
		if p != models.PlatformSpotify {
			t.Fatalf("an album of the group switched off opened again: %v", openedPlatforms(dev))
		}
	}
}

// A group switched on while every phone plays another one gets its share
// of the phones within a few albums (rotation moves them over).
func TestGroupSwitchedOnTakesItsShare(t *testing.T) {
	var aItems []models.MediaItem
	for i := 0; i < 4; i++ {
		aItems = append(aItems, fastItem(fmt.Sprintf("am%d", i), models.PlatformAppleMusic))
	}
	h := newHarness(t, aItems)
	h.store.UpdateSettings(func(s *models.SystemSettings) { s.RandomAlbumOrder = true })
	b, err := h.store.CreateGroup("B")
	if err != nil {
		t.Fatal(err)
	}
	h.store.ImportCatalogTo(b.ID, []models.MediaItem{fastItem("sp1", models.PlatformSpotify), fastItem("sp2", models.PlatformSpotify)}, false)
	h.store.SetGroupEnabled(b.ID, false)

	devs := make([]*fakeDevice, 6)
	for i := range devs {
		devs[i] = h.connect(fmt.Sprintf("ip%d", i), "ack,heartbeat", true, true)
	}
	h.engine.StartAllOnline()
	waitFor(t, "2 albums on every phone", func() bool {
		for _, d := range devs {
			if d.count(models.ActionOpenURL) < 2 {
				return false
			}
		}
		return true
	})
	h.store.SetGroupEnabled(b.ID, true)
	waitFor(t, "group B at its share (2 of 6 phones)", func() bool {
		for _, g := range h.store.AllocationStatus().Groups {
			if g.GroupID == b.ID {
				return g.Target == 2 && g.Playing == 2
			}
		}
		return false
	})
}
