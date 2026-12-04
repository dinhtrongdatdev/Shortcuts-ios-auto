package store_test

import (
	"math/rand"
	"path/filepath"
	"testing"

	"music-orchestrator-be/internal/config"
	"music-orchestrator-be/internal/models"
	"music-orchestrator-be/internal/store"
)

func newStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.New(&config.Config{
		DefaultDeviceTok: "tok",
		DefaultAdminUser: "admin",
		DefaultAdminPass: "admin123",
		DataFile:         filepath.Join(t.TempDir(), "state.json"),
	})
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	return st
}

func items(ids ...string) []models.MediaItem {
	out := make([]models.MediaItem, len(ids))
	for i, id := range ids {
		out[i] = models.MediaItem{ID: id, Platform: models.PlatformAppleMusic, Title: id}
	}
	return out
}

func albumIdx(t *testing.T, st *store.Store, id string) int {
	t.Helper()
	d, ok := st.GetDevice(id)
	if !ok {
		t.Fatalf("device %s missing", id)
	}
	return d.CurrentAlbumIdx
}

func TestReplaceCatalogResetsPointers(t *testing.T) {
	st := newStore(t)
	st.SetCatalog(items("a", "b", "c", "d", "e", "f"), true)
	st.UpsertDevice("ip1", "iPhone", "iOS", "")
	st.UpdateDeviceProgress("ip1", func(d *models.Device) {
		d.CurrentAlbumIdx = 5
		d.CurrentTrackNum = 3
	})

	st.SetCatalog(items("x", "y"), false) // append keeps the position
	if got := albumIdx(t, st, "ip1"); got != 5 {
		t.Fatalf("append moved pointer to %d", got)
	}

	st.SetCatalog(items("x", "y"), true)
	d, _ := st.GetDevice("ip1")
	if d.CurrentAlbumIdx != 0 || d.CurrentTrackNum != 0 {
		t.Fatalf("replace should reset to album 0 track 0, got %d/%d", d.CurrentAlbumIdx, d.CurrentTrackNum)
	}
}

func TestDeleteCatalogItemShiftsPointers(t *testing.T) {
	st := newStore(t)
	st.SetCatalog(items("a", "b", "c", "d"), true)
	for id, idx := range map[string]int{"before": 0, "on": 1, "after": 3} {
		st.UpsertDevice(id, id, "iOS", "")
		i := idx
		st.UpdateDeviceProgress(id, func(d *models.Device) { d.CurrentAlbumIdx = i })
	}

	st.DeleteCatalogItem("b") // list is now a, c, d

	if got := albumIdx(t, st, "before"); got != 0 {
		t.Fatalf("device before the deleted album moved to %d", got)
	}
	if got := albumIdx(t, st, "on"); got != 1 {
		t.Fatalf("device on the deleted album should point at the next one (c=1), got %d", got)
	}
	if got := albumIdx(t, st, "after"); got != 2 {
		t.Fatalf("device after the deleted album should still point at d (2), got %d", got)
	}

	st.DeleteCatalogItem("d") // list is now a, c; "after" pointed at d
	if got := albumIdx(t, st, "after"); got != 0 {
		t.Fatalf("pointer past the end should wrap to 0, got %d", got)
	}
}

func TestAdvanceAlbumUsesIDNotStaleIndex(t *testing.T) {
	st := newStore(t)
	st.SetCatalog(items("a", "b", "c"), true)
	st.UpsertDevice("ip1", "iPhone", "iOS", "")

	st.AdvanceAlbum("ip1", "b", nil)
	if got := albumIdx(t, st, "ip1"); got != 2 {
		t.Fatalf("after b want c (2), got %d", got)
	}
	st.AdvanceAlbum("ip1", "c", nil)
	if got := albumIdx(t, st, "ip1"); got != 0 {
		t.Fatalf("after the last album want wrap to 0, got %d", got)
	}

	// The album finished while the list was replaced: keep the reset pointer.
	st.SetCatalog(items("x", "y", "z"), true)
	st.AdvanceAlbum("ip1", "b", nil)
	if got := albumIdx(t, st, "ip1"); got != 0 {
		t.Fatalf("finished album no longer listed; pointer should stay at 0, got %d", got)
	}
}

func TestLoadNormalizesLegacyRules(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	cfg := &config.Config{DefaultDeviceTok: "tok", DefaultAdminUser: "admin", DefaultAdminPass: "admin123", DataFile: path}
	st, err := store.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	// A v3 rule: only the old fields.
	st.SetCatalog([]models.MediaItem{{ID: "old", Platform: models.PlatformAppleMusic,
		Rule: models.PlaybackRule{MinListenSec: 45, MaxListenSec: 80, TracksPerAlbum: 5}}}, true)

	st2, err := store.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	r := st2.GetCatalog()[0].Rule
	if r.MinTracks != 4 || r.MaxTracks != 6 || r.SwitchDelayMaxSec == 0 || r.FullListenProb == nil || r.AssistivePlay == nil || !*r.AssistivePlay {
		t.Fatalf("legacy rule not normalized on load: %+v", r)
	}
}

func enableRandomOrder(st *store.Store) {
	st.UpdateSettings(func(s *models.SystemSettings) { s.RandomAlbumOrder = true })
}

func TestRandomStartAndAdvanceAlbum(t *testing.T) {
	rng := rand.New(rand.NewSource(1))

	t.Run("single album stays at 0", func(t *testing.T) {
		st := newStore(t)
		enableRandomOrder(st)
		st.SetCatalog(items("only"), true)
		st.UpsertDevice("ip1", "iPhone", "iOS", "")
		st.RandomizeStartAlbum("ip1", rng)
		if got := albumIdx(t, st, "ip1"); got != 0 {
			t.Fatalf("start idx %d, want 0", got)
		}
		st.AdvanceAlbum("ip1", "only", rng)
		if got := albumIdx(t, st, "ip1"); got != 0 {
			t.Fatalf("advance idx %d, want 0", got)
		}
	})

	t.Run("never repeats the album just finished", func(t *testing.T) {
		st := newStore(t)
		enableRandomOrder(st)
		cat := items("a", "b", "c", "d")
		st.SetCatalog(cat, true)
		st.UpsertDevice("ip1", "iPhone", "iOS", "")
		seen := map[int]bool{}
		for i := 0; i < 400; i++ {
			cur := albumIdx(t, st, "ip1")
			st.AdvanceAlbum("ip1", cat[cur].ID, rng)
			next := albumIdx(t, st, "ip1")
			if next == cur {
				t.Fatalf("round %d: picked the finished album %d again", i, cur)
			}
			if next < 0 || next >= len(cat) {
				t.Fatalf("index %d out of range", next)
			}
			seen[next] = true
		}
		if len(seen) != len(cat) {
			t.Fatalf("random order should reach every album, reached %v", seen)
		}
	})

	t.Run("finished album deleted mid-play", func(t *testing.T) {
		st := newStore(t)
		enableRandomOrder(st)
		st.SetCatalog(items("a", "b", "c"), true)
		st.UpsertDevice("ip1", "iPhone", "iOS", "")
		st.DeleteCatalogItem("b")
		for i := 0; i < 50; i++ {
			st.AdvanceAlbum("ip1", "b", rng)
			if got := albumIdx(t, st, "ip1"); got < 0 || got >= 2 {
				t.Fatalf("index %d out of range for 2 albums", got)
			}
		}
	})

	t.Run("devices started together spread out", func(t *testing.T) {
		for seed := int64(0); seed < 50; seed++ {
			st := newStore(t)
			enableRandomOrder(st)
			st.SetCatalog(items("a", "b", "c"), true)
			for _, id := range []string{"ip1", "ip2", "ip3"} {
				st.UpsertDevice(id, id, "iOS", "")
				st.UpdateDeviceProgress(id, func(d *models.Device) { d.WorkerRunning = true })
			}
			r := rand.New(rand.NewSource(seed))
			got := map[int]string{}
			for _, id := range []string{"ip1", "ip2", "ip3"} {
				st.RandomizeStartAlbum(id, r)
				idx := albumIdx(t, st, id)
				if other, dup := got[idx]; dup {
					t.Fatalf("seed %d: %s and %s both start at album %d", seed, other, id, idx)
				}
				got[idx] = id
			}
		}
	})

	t.Run("option off keeps sequential order", func(t *testing.T) {
		st := newStore(t)
		st.SetCatalog(items("a", "b", "c"), true)
		st.UpsertDevice("ip1", "iPhone", "iOS", "")
		st.RandomizeStartAlbum("ip1", rng)
		if got := albumIdx(t, st, "ip1"); got != 0 {
			t.Fatalf("start moved to %d with the option off", got)
		}
		st.AdvanceAlbum("ip1", "a", rng)
		if got := albumIdx(t, st, "ip1"); got != 1 {
			t.Fatalf("after a want b (1) with the option off, got %d", got)
		}
	})
}

func TestReplaceCatalogIfChangedKeepsIDsAndPositions(t *testing.T) {
	st := newStore(t)
	mk := func(id, link string) models.MediaItem {
		it := models.MediaItem{ID: id, Platform: models.PlatformSpotify, Title: link, AlbumURL: "https://open.spotify.com/album/" + link}
		it.Rule.Normalize(it.Platform)
		return it
	}
	st.SetCatalog([]models.MediaItem{mk("a", "A"), mk("b", "B"), mk("c", "C")}, true)
	st.UpsertDevice("ip1", "iPhone", "iOS", "")
	st.UpdateDeviceProgress("ip1", func(d *models.Device) { d.CurrentAlbumIdx = 2 }) // on C

	// Same content, new IDs (as a TXT re-parse produces): nothing changes.
	if changed, _ := st.ReplaceCatalogIfChanged([]models.MediaItem{mk("x1", "A"), mk("x2", "B"), mk("x3", "C")}); changed {
		t.Fatalf("identical content reported as changed")
	}
	if ids := []string{st.GetCatalog()[0].ID}; ids[0] != "a" {
		t.Fatalf("unchanged sync replaced IDs: %v", ids)
	}

	// New order with one album dropped and one added.
	changed, total := st.ReplaceCatalogIfChanged([]models.MediaItem{mk("n1", "D"), mk("n2", "C"), mk("n3", "A")})
	if !changed || total != 3 {
		t.Fatalf("changed=%v total=%d", changed, total)
	}
	cat := st.GetCatalog()
	if cat[1].ID != "c" || cat[2].ID != "a" || cat[0].ID != "n1" {
		t.Fatalf("existing links should keep their IDs: %s %s %s", cat[0].ID, cat[1].ID, cat[2].ID)
	}
	if !st.HasCatalogItem("c") {
		t.Fatalf("the album being played must still be listed under its ID")
	}
	if got := albumIdx(t, st, "ip1"); got != 1 {
		t.Fatalf("device was on C, which moved to index 1; got %d", got)
	}
}
