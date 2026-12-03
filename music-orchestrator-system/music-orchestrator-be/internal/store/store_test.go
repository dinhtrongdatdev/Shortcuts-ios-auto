package store_test

import (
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

	st.AdvanceAlbum("ip1", "b")
	if got := albumIdx(t, st, "ip1"); got != 2 {
		t.Fatalf("after b want c (2), got %d", got)
	}
	st.AdvanceAlbum("ip1", "c")
	if got := albumIdx(t, st, "ip1"); got != 0 {
		t.Fatalf("after the last album want wrap to 0, got %d", got)
	}

	// The album finished while the list was replaced: keep the reset pointer.
	st.SetCatalog(items("x", "y", "z"), true)
	st.AdvanceAlbum("ip1", "b")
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
