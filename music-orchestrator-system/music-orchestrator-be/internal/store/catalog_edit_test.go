package store_test

import (
	"testing"

	"music-orchestrator-be/internal/models"
)

func TestReimportKeepsKnownTrackTotals(t *testing.T) {
	st := newStore(t)
	st.SetCatalog([]models.MediaItem{
		{ID: "a", Platform: models.PlatformAppleMusic, AlbumURL: "https://music.apple.com/us/album/a/1", TotalTracks: 12},
	}, true)
	st.SetCatalog([]models.MediaItem{
		{ID: "a2", Platform: models.PlatformAppleMusic, AlbumURL: "https://music.apple.com/us/album/a/1"},
		{ID: "b", Platform: models.PlatformAppleMusic, AlbumURL: "https://music.apple.com/us/album/b/2"},
	}, true)
	cat := st.GetCatalog()
	if cat[0].TotalTracks != 12 || cat[1].TotalTracks != 0 {
		t.Fatalf("totals after re-import: %d, %d; want 12, 0", cat[0].TotalTracks, cat[1].TotalTracks)
	}
}

func linked(id, link string) models.MediaItem {
	return models.MediaItem{ID: id, Platform: models.PlatformSpotify, Title: id, AlbumURL: link}
}

func TestImportCatalogSkipsAlbumsAlreadyListed(t *testing.T) {
	st := newStore(t)
	st.SetCatalog([]models.MediaItem{linked("a", "https://open.spotify.com/album/A")}, true)

	cat, added, dup := st.ImportCatalog([]models.MediaItem{
		linked("a-again", "https://open.spotify.com/album/A?si=share1"), // already listed
		linked("b", "https://open.spotify.com/album/B"),
		linked("b-again", "https://open.spotify.com/album/B/"), // repeated in the batch
	}, false)
	if added != 1 || dup != 2 || len(cat) != 2 || cat[0].ID != "a" || cat[1].ID != "b" {
		t.Fatalf("append: added=%d dup=%d list=%v", added, dup, catalogIDsOf(cat))
	}

	// Nothing new: the list stays as it was.
	cat, added, dup = st.ImportCatalog([]models.MediaItem{linked("x", "https://open.spotify.com/album/A")}, false)
	if added != 0 || dup != 1 || len(cat) != 2 {
		t.Fatalf("all repeats: added=%d dup=%d list=%v", added, dup, catalogIDsOf(cat))
	}

	// Replace: the old list goes away, so only repeats inside the batch count.
	cat, added, dup = st.ImportCatalog([]models.MediaItem{
		linked("a2", "https://open.spotify.com/album/A"),
		linked("a3", "https://open.spotify.com/album/A?si=x"),
	}, true)
	if added != 1 || dup != 1 || len(cat) != 1 || cat[0].ID != "a2" {
		t.Fatalf("replace: added=%d dup=%d list=%v", added, dup, catalogIDsOf(cat))
	}
}

func catalogIDsOf(cat []models.MediaItem) []string {
	ids := make([]string, len(cat))
	for i, it := range cat {
		ids[i] = it.ID
	}
	return ids
}

func TestFillTotalTracksKeepsTypedValue(t *testing.T) {
	st := newStore(t)
	st.SetCatalog([]models.MediaItem{
		{ID: "a", Platform: models.PlatformAppleMusic},
		{ID: "b", Platform: models.PlatformAppleMusic, TotalTracks: 7},
		{ID: "c", Platform: models.PlatformSpotify},
	}, true)
	if missing := st.CatalogMissingTotals(models.PlatformAppleMusic); len(missing) != 1 || missing[0].ID != "a" {
		t.Fatalf("missing Apple totals = %+v, want only a", missing)
	}
	if n := st.FillTotalTracks(map[string]int{"a": 10, "b": 99}); n != 1 {
		t.Fatalf("filled %d, want 1", n)
	}
	cat := st.GetCatalog()
	if cat[0].TotalTracks != 10 || cat[1].TotalTracks != 7 {
		t.Fatalf("totals = %d, %d; want 10, 7 (typed value kept)", cat[0].TotalTracks, cat[1].TotalTracks)
	}
}

func TestUpdateCatalogItemAndSetAllRules(t *testing.T) {
	st := newStore(t)
	st.SetCatalog(items("a", "b"), true)
	it, ok := st.UpdateCatalogItem("b", func(it *models.MediaItem) { it.TotalTracks = 9 })
	if !ok || it.TotalTracks != 9 {
		t.Fatalf("update b: ok=%v item=%+v", ok, it)
	}
	if _, ok := st.UpdateCatalogItem("gone", func(*models.MediaItem) {}); ok {
		t.Fatalf("update of a missing album reported ok")
	}

	prob := 0.5
	rule := models.PlaybackRule{TracksPctMin: 100, TracksPctMax: 100, FullListenProb: &prob}
	rule.Normalize(models.PlatformAppleMusic)
	if n := st.SetAllRules(rule); n != 2 {
		t.Fatalf("SetAllRules changed %d albums, want 2", n)
	}
	prob = 0.9 // must not leak into the stored rules
	cat := st.GetCatalog()
	for _, it := range cat {
		if !it.Rule.UsesPercent() || *it.Rule.FullListenProb != 0.5 {
			t.Fatalf("album %s rule = %+v", it.ID, it.Rule)
		}
	}
	if cat[1].TotalTracks != 9 {
		t.Fatalf("SetAllRules changed the track total of b to %d", cat[1].TotalTracks)
	}
	*cat[0].Rule.FullListenProb = 0.1
	if *st.GetCatalog()[1].Rule.FullListenProb != 0.5 {
		t.Fatalf("albums share one FullListenProb pointer")
	}
}
