package store_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"testing"

	"music-orchestrator-be/internal/config"
	"music-orchestrator-be/internal/models"
	"music-orchestrator-be/internal/store"
)

var share631 = map[models.Platform]int{
	models.PlatformAppleMusic:  60,
	models.PlatformAmazonMusic: 30,
	models.PlatformSpotify:     10,
}

func linkedItem(id string, p models.Platform) models.MediaItem {
	return models.MediaItem{ID: id, Platform: p, Title: id, AlbumURL: "https://example.com/" + id}
}

// Three Apple Music albums, two Amazon, two Spotify.
func shareItems() []models.MediaItem {
	return []models.MediaItem{
		linkedItem("am1", models.PlatformAppleMusic),
		linkedItem("am2", models.PlatformAppleMusic),
		linkedItem("am3", models.PlatformAppleMusic),
		linkedItem("az1", models.PlatformAmazonMusic),
		linkedItem("az2", models.PlatformAmazonMusic),
		linkedItem("sp1", models.PlatformSpotify),
		linkedItem("sp2", models.PlatformSpotify),
	}
}

func phoneID(i int) string { return fmt.Sprintf("ip%02d", i) }

func firstGroup(st *store.Store) models.AlbumGroup { return st.ListGroups()[0] }

// shareStore has the share albums in the default group at 60/30/10, the
// shortage mode set to mode, and phones running phones not placed yet.
func shareStore(t *testing.T, mode string, phones int) *store.Store {
	t.Helper()
	st := newStore(t)
	enableRandomOrder(st)
	st.SetCatalog(shareItems(), true)
	if _, err := st.SetGroupShares(firstGroup(st).ID, share631); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetShortageMode(mode); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < phones; i++ {
		st.UpsertDevice(phoneID(i), phoneID(i), "iOS", "")
		st.UpdateDeviceProgress(phoneID(i), func(d *models.Device) {
			d.WorkerRunning = true
			d.CurrentAlbumIdx = -1
		})
	}
	return st
}

// held counts the phones on an album of each platform.
func held(t *testing.T, st *store.Store) map[models.Platform]int {
	t.Helper()
	cat := st.GetCatalog()
	out := map[models.Platform]int{}
	for _, d := range st.ListDevices() {
		if d.CurrentAlbumIdx >= 0 && d.CurrentAlbumIdx < len(cat) {
			out[cat[d.CurrentAlbumIdx].Platform]++
		}
	}
	return out
}

func wantHeld(t *testing.T, st *store.Store, apple, amazon, spotify int) {
	t.Helper()
	got := held(t, st)
	if got[models.PlatformAppleMusic] != apple || got[models.PlatformAmazonMusic] != amazon || got[models.PlatformSpotify] != spotify {
		t.Fatalf("phones per platform: got %v, want Apple %d, Amazon %d, Spotify %d", got, apple, amazon, spotify)
	}
}

func TestOldStateGetsDefaultGroup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	cfg := &config.Config{DefaultDeviceTok: "tok", DefaultAdminUser: "admin", DefaultAdminPass: "admin123", DataFile: path}
	// A state.json from before groups: albums without group_id, no groups.
	old := map[string]any{
		"admin": map[string]any{"username": "admin", "password_hash": "x"},
		"catalog": []map[string]any{
			{"id": "a", "platform": "apple_music", "title": "a", "album_url": "https://music.apple.com/us/album/a/1"},
			{"id": "b", "platform": "spotify", "title": "b", "album_url": "https://open.spotify.com/album/b"},
		},
	}
	raw, _ := json.Marshal(old)
	if err := os.WriteFile(path, raw, 0644); err != nil {
		t.Fatal(err)
	}
	st, err := store.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	groups := st.ListGroups()
	if len(groups) != 1 || groups[0].Name != models.DefaultGroupName || groups[0].SharesOn() || !groups[0].Enabled {
		t.Fatalf("want one default group, switched on, with no shares, got %+v", groups)
	}
	for _, it := range st.GetCatalog() {
		if it.GroupID != groups[0].ID {
			t.Fatalf("album %s in group %q, want the default group", it.ID, it.GroupID)
		}
	}
	if got := len(st.EnabledCatalog()); got != 2 {
		t.Fatalf("enabled catalog has %d albums, want 2", got)
	}
	if got := st.GetSettings().ShortageMode; got != models.ShortageShare {
		t.Fatalf("shortage mode %q, want share", got)
	}
}

// A state.json of the version where one group played at a time: that group
// is switched on, the others off, and its shortage mode becomes the
// setting for every group.
func TestOneGroupPlayingStateMigrates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	cfg := &config.Config{DefaultDeviceTok: "tok", DefaultAdminUser: "admin", DefaultAdminPass: "admin123", DataFile: path}
	old := map[string]any{
		"admin":    map[string]any{"username": "admin", "password_hash": "x"},
		"settings": map[string]any{"active_group_id": "grp_b"},
		"groups": []map[string]any{
			{"id": "grp_default", "name": "Nhóm mặc định"},
			{"id": "grp_b", "name": "B", "shortage_mode": "wait", "shares": map[string]int{"apple_music": 100}},
		},
		"catalog": []map[string]any{
			{"id": "a", "platform": "apple_music", "title": "a", "album_url": "https://music.apple.com/us/album/a/1", "group_id": "grp_default"},
			{"id": "b", "platform": "apple_music", "title": "b", "album_url": "https://music.apple.com/us/album/b/2", "group_id": "grp_b"},
		},
	}
	raw, _ := json.Marshal(old)
	if err := os.WriteFile(path, raw, 0644); err != nil {
		t.Fatal(err)
	}
	st, err := store.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	on := map[string]bool{}
	for _, g := range st.ListGroups() {
		on[g.ID] = g.Enabled
		if g.ShortageMode != "" {
			t.Fatalf("group %s keeps its old shortage mode %q", g.ID, g.ShortageMode)
		}
	}
	if on["grp_default"] || !on["grp_b"] {
		t.Fatalf("enabled: %v, want only grp_b", on)
	}
	set := st.GetSettings()
	if set.ShortageMode != models.ShortageWait || set.ActiveGroupID != "" {
		t.Fatalf("settings: mode %q, active %q", set.ShortageMode, set.ActiveGroupID)
	}
	if cat := st.EnabledCatalog(); len(cat) != 1 || cat[0].ID != "b" {
		t.Fatalf("enabled catalog: %v", cat)
	}
}

func TestGroupsCRUDAndImport(t *testing.T) {
	st := newStore(t)
	a := firstGroup(st)
	b, err := st.CreateGroup("  Nhóm B ")
	if err != nil || b.Name != "Nhóm B" || !b.Enabled {
		t.Fatalf("create: %+v %v", b, err)
	}
	if _, err := st.CreateGroup("nhóm b"); err == nil {
		t.Fatal("a name already used (case ignored) must be refused")
	}
	if _, err := st.RenameGroup(b.ID, "Kệ B"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.RenameGroup("nope", "x"); !errors.Is(err, store.ErrGroupNotFound) {
		t.Fatalf("rename unknown group: %v", err)
	}

	shared := linkedItem("x1", models.PlatformAppleMusic)
	_, added, _, _ := st.ImportCatalogTo(a.ID, []models.MediaItem{shared, linkedItem("a2", models.PlatformSpotify)}, false)
	if added != 2 {
		t.Fatalf("import into A added %d", added)
	}
	// The same link may be in another group, but only once per group.
	dupInB := shared
	dupInB.ID = "x1b"
	_, added, dup, _ := st.ImportCatalogTo(b.ID, []models.MediaItem{dupInB, linkedItem("b2", models.PlatformAmazonMusic)}, false)
	if added != 2 || dup != 0 {
		t.Fatalf("import into B: added %d dup %d", added, dup)
	}
	again := shared
	again.ID = "x1c"
	if _, added, dup, _ = st.ImportCatalogTo(b.ID, []models.MediaItem{again}, false); added != 0 || dup != 1 {
		t.Fatalf("repeat in B: added %d dup %d", added, dup)
	}
	if _, _, _, err := st.ImportCatalogTo("nope", items("z"), false); !errors.Is(err, store.ErrGroupNotFound) {
		t.Fatalf("import into unknown group: %v", err)
	}

	// A phone on A's album a2 keeps it when B is replaced, though its index
	// moves.
	st.UpsertDevice("ip1", "ip1", "iOS", "")
	st.PointAtAlbum("ip1", "a2")
	st.ImportCatalogTo(b.ID, []models.MediaItem{linkedItem("b9", models.PlatformSpotify)}, true)
	cat := st.GetCatalog()
	if got := cat[albumIdx(t, st, "ip1")].ID; got != "a2" {
		t.Fatalf("phone moved to %s after replacing another group", got)
	}
	inB := 0
	for _, it := range cat {
		if it.GroupID == b.ID {
			inB++
		}
	}
	if inB != 1 || len(cat) != 3 {
		t.Fatalf("after replacing B: %d albums in B, %d in all (%v)", inB, len(cat), cat)
	}

	// A group switched on can be deleted; a phone on an album of it loses
	// its place.
	st.UpsertDevice("ip2", "ip2", "iOS", "")
	st.PointAtAlbum("ip2", "b9")
	removed, err := st.DeleteGroup(b.ID)
	if err != nil || removed != 1 {
		t.Fatalf("delete B: removed %d, %v", removed, err)
	}
	if got := albumIdx(t, st, "ip2"); got != -1 {
		t.Fatalf("phone on a deleted album at %d, want -1", got)
	}
	if got := st.GetCatalog()[albumIdx(t, st, "ip1")].ID; got != "a2" {
		t.Fatalf("phone on A moved to %s", got)
	}
	if len(st.ListGroups()) != 1 {
		t.Fatalf("groups left: %v", st.ListGroups())
	}
}

func TestSwitchedOffGroupIsLeft(t *testing.T) {
	st := newStore(t)
	enableRandomOrder(st)
	st.SetCatalog(items("a1", "a2"), true)
	a := firstGroup(st)
	b, _ := st.CreateGroup("B")
	st.ImportCatalogTo(b.ID, []models.MediaItem{linkedItem("b1", models.PlatformAppleMusic), linkedItem("b2", models.PlatformAppleMusic)}, false)
	st.UpsertDevice("ip1", "ip1", "iOS", "")
	st.PointAtAlbum("ip1", "a1")

	if _, changed, err := st.SetGroupEnabled(a.ID, false); err != nil || !changed {
		t.Fatalf("switch off: %v %v", changed, err)
	}
	rng := rand.New(rand.NewSource(1))
	for i := 0; i < 20; i++ {
		cur := st.GetCatalog()[max(albumIdx(t, st, "ip1"), 0)]
		st.AdvanceAlbum("ip1", cur, rng)
		if got := st.GetCatalog()[albumIdx(t, st, "ip1")]; got.GroupID != b.ID {
			t.Fatalf("next album %s is in the group switched off", got.ID)
		}
	}
	// A phone still on an album of the group switched off is moved.
	st.PointAtAlbum("ip1", "a2")
	if res := st.PlaceDevice("ip1", rng); res != store.Placed {
		t.Fatalf("place: %v", res)
	}
	if got := st.GetCatalog()[albumIdx(t, st, "ip1")]; got.GroupID != b.ID {
		t.Fatalf("placed on %s, in the group switched off", got.ID)
	}

	// Every group off: nothing to place the phone on.
	st.SetGroupEnabled(b.ID, false)
	st.UpdateDeviceProgress("ip1", func(d *models.Device) { d.CurrentAlbumIdx = -1 })
	if res := st.PlaceDevice("ip1", rng); res != store.NoAlbum {
		t.Fatalf("no group on: %v, want NoAlbum", res)
	}
	if len(st.EnabledCatalog()) != 0 || st.AnyGroupEnabled() {
		t.Fatal("no group should be on")
	}
}

// Two groups on: phones go to them by number of albums (10 and 5), and in
// the first group by its shares (Apple Music 60 / Spotify 40).
func TestTwoGroupsSplitByAlbums(t *testing.T) {
	for seed := int64(0); seed < 10; seed++ {
		st := newStore(t)
		enableRandomOrder(st)
		var aItems, bItems []models.MediaItem
		for i := 0; i < 6; i++ {
			aItems = append(aItems, linkedItem(fmt.Sprintf("am%d", i), models.PlatformAppleMusic))
		}
		for i := 0; i < 4; i++ {
			aItems = append(aItems, linkedItem(fmt.Sprintf("sa%d", i), models.PlatformSpotify))
		}
		for i := 0; i < 5; i++ {
			bItems = append(bItems, linkedItem(fmt.Sprintf("sb%d", i), models.PlatformSpotify))
		}
		a := firstGroup(st)
		st.ImportCatalogTo(a.ID, aItems, true)
		st.SetGroupShares(a.ID, map[models.Platform]int{models.PlatformAppleMusic: 60, models.PlatformSpotify: 40})
		b, _ := st.CreateGroup("B")
		st.ImportCatalogTo(b.ID, bItems, false)
		for i := 0; i < 15; i++ {
			st.UpsertDevice(phoneID(i), phoneID(i), "iOS", "")
			st.UpdateDeviceProgress(phoneID(i), func(d *models.Device) {
				d.WorkerRunning = true
				d.CurrentAlbumIdx = -1
			})
		}
		rng := rand.New(rand.NewSource(seed))
		for i := 0; i < 15; i++ {
			st.RandomizeStartAlbum(phoneID(i), rng)
		}
		cat := st.GetCatalog()
		bySlot := map[models.Slot]int{}
		for _, d := range st.ListDevices() {
			it := cat[d.CurrentAlbumIdx]
			bySlot[models.Slot{Group: it.GroupID, Platform: it.Platform}]++
		}
		want := map[models.Slot]int{
			{Group: a.ID, Platform: models.PlatformAppleMusic}: 6,
			{Group: a.ID, Platform: models.PlatformSpotify}:    4,
			{Group: b.ID, Platform: models.PlatformSpotify}:    5,
		}
		for s, n := range want {
			if bySlot[s] != n {
				t.Fatalf("seed %d: %v has %d phones, want %d (%v)", seed, s, bySlot[s], n, bySlot)
			}
		}
		alloc := st.AllocationStatus()
		if len(alloc.Groups) != 2 || alloc.Groups[0].Target != 10 || alloc.Groups[1].Target != 5 ||
			alloc.Groups[0].PhoneShare != 66.7 || alloc.Groups[1].Playing != 5 {
			t.Fatalf("seed %d: allocation %+v", seed, alloc.Groups)
		}
	}
}

func TestSharesSplitPhones(t *testing.T) {
	for seed := int64(0); seed < 20; seed++ {
		st := shareStore(t, models.ShortageShare, 10)
		rng := rand.New(rand.NewSource(seed))
		for i := 0; i < 10; i++ {
			st.RandomizeStartAlbum(phoneID(i), rng)
		}
		wantHeld(t, st, 6, 3, 1)
	}
}

func TestSharesShortage(t *testing.T) {
	// Five of ten phones cannot play Apple Music.
	noApple := func(st *store.Store) {
		for i := 0; i < 5; i++ {
			if _, _, err := st.SetDevicePlatforms(phoneID(i), map[models.Platform]bool{models.PlatformAppleMusic: false}); err != nil {
				t.Fatal(err)
			}
		}
	}

	t.Run("share", func(t *testing.T) {
		st := shareStore(t, models.ShortageShare, 10)
		noApple(st)
		rng := rand.New(rand.NewSource(2))
		for i := 0; i < 10; i++ {
			if res := st.PlaceDevice(phoneID(i), rng); res != store.Placed {
				t.Fatalf("%s: %v", phoneID(i), res)
			}
		}
		wantHeld(t, st, 5, 4, 1)

		a := st.AllocationStatus()
		if a.Phones != 10 || a.Waiting != 0 || len(a.Groups) != 1 || !a.Groups[0].SharesOn {
			t.Fatalf("allocation: %+v", a)
		}
		for _, line := range a.Platforms {
			if line.Platform == models.PlatformAppleMusic &&
				(line.Target != 5 || line.Playing != 5 || line.Able != 5 || line.Off != 5) {
				t.Fatalf("Apple line: %+v", line)
			}
		}
		for _, line := range a.Groups[0].Platforms {
			if line.Platform == models.PlatformAppleMusic && (line.Share != 60 || line.Target != 5) {
				t.Fatalf("Apple line of the group: %+v", line)
			}
		}
	})

	t.Run("wait", func(t *testing.T) {
		st := shareStore(t, models.ShortageWait, 10)
		noApple(st)
		rng := rand.New(rand.NewSource(2))
		waiting := 0
		for i := 0; i < 10; i++ {
			switch st.PlaceDevice(phoneID(i), rng) {
			case store.WaitForShare:
				waiting++
				if got := albumIdx(t, st, phoneID(i)); got != -1 {
					t.Fatalf("waiting phone at %d, want -1", got)
				}
			case store.NoAlbum:
				t.Fatalf("%s: no album", phoneID(i))
			}
		}
		if waiting != 1 {
			t.Fatalf("%d phones wait, want 1", waiting)
		}
		wantHeld(t, st, 5, 3, 1)
		if a := st.AllocationStatus(); a.Waiting != 1 {
			t.Fatalf("allocation waiting %d, want 1", a.Waiting)
		}
	})
}

// Phones finishing albums in turn keep each platform within one phone of
// its share, and do change platform.
func TestSharesRotate(t *testing.T) {
	st := shareStore(t, models.ShortageShare, 10)
	rng := rand.New(rand.NewSource(5))
	for i := 0; i < 10; i++ {
		st.RandomizeStartAlbum(phoneID(i), rng)
	}
	targets := map[models.Platform]int{models.PlatformAppleMusic: 6, models.PlatformAmazonMusic: 3, models.PlatformSpotify: 1}
	moves := 0
	for round := 0; round < 400; round++ {
		id := phoneID(rng.Intn(10))
		cat := st.GetCatalog()
		cur := cat[albumIdx(t, st, id)]
		st.AdvanceAlbum(id, cur, rng)
		next := st.GetCatalog()[albumIdx(t, st, id)]
		if next.ID == cur.ID {
			t.Fatalf("round %d: %s got the album it just finished", round, id)
		}
		if next.Platform != cur.Platform {
			moves++
		}
		for p, n := range held(t, st) {
			if d := n - targets[p]; d > 1 || d < -1 {
				t.Fatalf("round %d: %s has %d phones for %d (%v)", round, p, n, targets[p], held(t, st))
			}
		}
	}
	if moves < 100 {
		t.Fatalf("only %d platform changes in 400 albums", moves)
	}
}

func TestSetGroupSharesValidates(t *testing.T) {
	st := newStore(t)
	id := firstGroup(st).ID
	if _, err := st.SetGroupShares(id, map[models.Platform]int{models.PlatformAppleMusic: 50}); err == nil {
		t.Fatal("a total of 50 must be refused")
	}
	if _, err := st.SetShortageMode("later"); err == nil {
		t.Fatal("an unknown mode must be refused")
	}
	if changed, err := st.SetShortageMode(models.ShortageWait); err != nil || !changed {
		t.Fatalf("mode: %v %v", changed, err)
	}
	g, err := st.SetGroupShares(id, share631)
	if err != nil || g.Shares[models.PlatformAppleMusic] != 60 {
		t.Fatalf("set: %+v %v", g, err)
	}
	g, err = st.SetGroupShares(id, map[models.Platform]int{models.PlatformAppleMusic: 0})
	if err != nil || g.SharesOn() || st.GetSettings().ShortageMode != models.ShortageWait {
		t.Fatalf("off: %+v %v", g, err)
	}
}
