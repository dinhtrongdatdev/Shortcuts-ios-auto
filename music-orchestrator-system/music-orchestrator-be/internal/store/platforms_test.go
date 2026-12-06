package store_test

import (
	"math/rand"
	"path/filepath"
	"testing"

	"music-orchestrator-be/internal/config"
	"music-orchestrator-be/internal/models"
	"music-orchestrator-be/internal/store"
)

func mixedItems() []models.MediaItem {
	return []models.MediaItem{
		{ID: "am1", Platform: models.PlatformAppleMusic, Title: "am1"},
		{ID: "sp1", Platform: models.PlatformSpotify, Title: "sp1"},
		{ID: "az1", Platform: models.PlatformAmazonMusic, Title: "az1"},
		{ID: "yt1", Platform: models.PlatformYouTube, Title: "yt1"},
		{ID: "sp2", Platform: models.PlatformSpotify, Title: "sp2"},
	}
}

func catalogPlatform(t *testing.T, st *store.Store, id string) models.Platform {
	t.Helper()
	return st.GetCatalog()[albumIdx(t, st, id)].Platform
}

// Every way of choosing the next album skips the platforms turned off for
// the phone.
func TestAlbumPickingSkipsPlatformsTurnedOff(t *testing.T) {
	off := map[models.Platform]bool{models.PlatformSpotify: false, models.PlatformYouTube: false}
	allowed := func(p models.Platform) bool {
		return p == models.PlatformAppleMusic || p == models.PlatformAmazonMusic
	}

	t.Run("random", func(t *testing.T) {
		st := newStore(t)
		st.SetCatalog(mixedItems(), true)
		st.UpdateSettings(func(s *models.SystemSettings) { s.RandomAlbumOrder = true })
		st.UpsertDevice("ip1", "iPhone", "iOS 17", "")
		if _, _, err := st.SetDevicePlatforms("ip1", off); err != nil {
			t.Fatal(err)
		}
		rng := rand.New(rand.NewSource(1))
		for i := 0; i < 50; i++ {
			st.RandomizeStartAlbum("ip1", rng)
			if p := catalogPlatform(t, st, "ip1"); !allowed(p) {
				t.Fatalf("random start on %s", p)
			}
			cur := st.GetCatalog()[albumIdx(t, st, "ip1")]
			st.AdvanceAlbum("ip1", cur, rng)
			if p := catalogPlatform(t, st, "ip1"); !allowed(p) {
				t.Fatalf("random advance to %s", p)
			}
		}
	})

	t.Run("in order", func(t *testing.T) {
		st := newStore(t)
		st.SetCatalog(mixedItems(), true)
		st.UpsertDevice("ip1", "iPhone", "iOS 17", "")
		if _, _, err := st.SetDevicePlatforms("ip1", off); err != nil {
			t.Fatal(err)
		}
		// am1 -> az1 -> am1: sp1, yt1 and sp2 are skipped.
		st.AdvanceAlbum("ip1", models.MediaItem{ID: "am1"}, nil)
		if got := st.GetCatalog()[albumIdx(t, st, "ip1")].ID; got != "az1" {
			t.Fatalf("after am1: %s, want az1", got)
		}
		st.AdvanceAlbum("ip1", models.MediaItem{ID: "az1"}, nil)
		if got := st.GetCatalog()[albumIdx(t, st, "ip1")].ID; got != "am1" {
			t.Fatalf("after az1: %s, want am1", got)
		}
		// The watchdog skip after three failures also lands on an allowed album.
		for i := 0; i < 3; i++ {
			st.RecordAlbumFailure("ip1")
		}
		if got := st.GetCatalog()[albumIdx(t, st, "ip1")].ID; got != "az1" {
			t.Fatalf("after the watchdog skip: %s, want az1", got)
		}
	})
}

func TestMoveToAllowedAlbum(t *testing.T) {
	st := newStore(t)
	st.SetCatalog(mixedItems(), true)
	st.UpsertDevice("ip1", "iPhone", "iOS 17", "")
	st.AdvanceAlbum("ip1", models.MediaItem{ID: "am1"}, nil) // on sp1

	if _, _, err := st.SetDevicePlatforms("ip1", map[models.Platform]bool{models.PlatformSpotify: false}); err != nil {
		t.Fatal(err)
	}
	if !st.MoveToAllowedAlbum("ip1", nil) {
		t.Fatal("az1, yt1 and am1 are allowed")
	}
	if got := st.GetCatalog()[albumIdx(t, st, "ip1")].ID; got != "az1" {
		t.Fatalf("moved to %s, want az1 (next in the list)", got)
	}

	// A list with only Spotify albums: nothing to play.
	st.SetCatalog([]models.MediaItem{{ID: "sp9", Platform: models.PlatformSpotify, Title: "sp9"}}, true)
	if st.MoveToAllowedAlbum("ip1", nil) {
		t.Fatal("no album of the platforms left on, yet a move was reported")
	}
}

// Platform changes apply on top of the saved setting, the last platform
// cannot be turned off, and the setting survives a restart.
func TestSetDevicePlatforms(t *testing.T) {
	cfg := &config.Config{DefaultDeviceTok: "tok", DefaultAdminUser: "admin", DefaultAdminPass: "admin123",
		DataFile: filepath.Join(t.TempDir(), "state.json")}
	st, err := store.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	st.UpsertDevice("ip1", "iPhone", "iOS 17", "")

	st.SetDevicePlatforms("ip1", map[models.Platform]bool{models.PlatformSpotify: false})
	dev, ok, err := st.SetDevicePlatforms("ip1", map[models.Platform]bool{models.PlatformYouTube: false})
	if !ok || err != nil || len(dev.DisabledPlatforms) != 2 {
		t.Fatalf("two switches in a row must both count: %v %v %v", dev.DisabledPlatforms, ok, err)
	}
	st.SetDevicePlatforms("ip1", map[models.Platform]bool{models.PlatformAmazonMusic: false})
	if _, _, err := st.SetDevicePlatforms("ip1", map[models.Platform]bool{models.PlatformAppleMusic: false}); err == nil {
		t.Fatal("the last platform on was turned off")
	}
	if _, ok, _ := st.SetDevicePlatforms("gone", map[models.Platform]bool{models.PlatformSpotify: false}); ok {
		t.Fatal("an unknown phone reported ok")
	}

	st.UpsertDevice("ip1", "iPhone", "iOS 17", "") // reconnect
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	again, err := store.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = again.Close() })
	got, _ := again.GetDevice("ip1")
	if !got.PlatformOn(models.PlatformAppleMusic) || got.PlatformOn(models.PlatformSpotify) ||
		got.PlatformOn(models.PlatformAmazonMusic) || got.PlatformOn(models.PlatformYouTube) {
		t.Fatalf("after reconnect and restart: %v", got.DisabledPlatforms)
	}
}
