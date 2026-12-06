package store_test

import (
	"path/filepath"
	"testing"
	"time"

	"music-orchestrator-be/internal/config"
	"music-orchestrator-be/internal/models"
	"music-orchestrator-be/internal/store"
)

// Platform issues: counted, paused, kept across a restart, retried and
// cleared; copies handed out before a change keep what they had.
func TestPlatformIssues(t *testing.T) {
	cfg := &config.Config{DefaultDeviceTok: "tok", DefaultAdminUser: "admin", DefaultAdminPass: "admin123",
		DataFile: filepath.Join(t.TempDir(), "state.json")}
	st, err := store.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	st.UpsertDevice("ip1", "iPhone", "iOS 17", "")
	st.SetCatalog([]models.MediaItem{
		{ID: "sp", Platform: models.PlatformSpotify, Title: "S", AlbumURL: "https://open.spotify.com/album/s"},
		{ID: "am", Platform: models.PlatformAppleMusic, Title: "A", AlbumURL: "https://music.apple.com/us/album/a/1"},
	}, true)
	retry := func(int) time.Duration { return time.Hour }
	now := time.Now()

	if _, paused := st.RecordPlatformSilent("gone", models.PlatformSpotify, "a1", "x", now, retry); paused {
		t.Fatalf("unknown phone paused")
	}
	if _, paused := st.RecordPlatformSilent("ip1", models.PlatformSpotify, "a1", "x", now, retry); paused {
		t.Fatalf("paused after one failure")
	}
	if _, paused := st.RecordPlatformSilent("ip1", models.PlatformSpotify, "a1", "x", now, retry); paused {
		t.Fatalf("paused after the same album failed twice")
	}
	before, _ := st.GetDevice("ip1")
	iss, paused := st.RecordPlatformSilent("ip1", models.PlatformSpotify, "a2", "logged out", now, retry)
	if !paused || iss.Level != 1 || iss.Message != "logged out" {
		t.Fatalf("second failure: %+v paused=%v", iss, paused)
	}
	if got, _ := before.IssueFor(models.PlatformSpotify); got.Level != 0 || got.Fails != 1 {
		t.Fatalf("a copy handed out earlier changed: %+v", got)
	}

	// The album chosen skips the paused platform.
	if !st.MoveToAllowedAlbum("ip1", nil) {
		t.Fatalf("no album allowed: Apple Music is not paused")
	}
	if d, _ := st.GetDevice("ip1"); d.CurrentAlbumIdx != 1 {
		t.Fatalf("current album %d after the pause, want 1 (Apple Music)", d.CurrentAlbumIdx)
	}

	// Kept across a restart; hints are not (memory only).
	st.NotePlatformHint("ip1", models.PlatformAppleMusic, "Apple Music: chưa đăng nhập", now)
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st, err = store.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	d, _ := st.GetDevice("ip1")
	if got, ok := d.IssueFor(models.PlatformSpotify); !ok || got.Level != 1 || got.Message != "logged out" || !got.BlockedUntil.Equal(iss.BlockedUntil) {
		t.Fatalf("after restart: %+v (found %v)", got, ok)
	}
	if h := st.PlatformHint("ip1", models.PlatformAppleMusic, now); h != "" {
		t.Fatalf("hint kept across a restart: %q", h)
	}

	// "Thử lại ngay": the pause ends, the issue stays until an album plays.
	if _, ok := st.RetryPlatformNow("ip1", models.PlatformAppleMusic, now); ok {
		t.Fatalf("retried a platform that is not paused")
	}
	if got, ok := st.RetryPlatformNow("ip1", models.PlatformSpotify, now); !ok || got.Level != 1 || got.BlockedUntil.After(now) {
		t.Fatalf("retry now: %+v ok=%v", got, ok)
	}
	if d, _ := st.GetDevice("ip1"); !d.PlatformUsable(models.PlatformSpotify, now) || len(d.PlatformIssues) != 1 {
		t.Fatalf("after retry now: usable=%v issues=%+v", d.PlatformUsable(models.PlatformSpotify, now), d.PlatformIssues)
	}

	if got, was := st.PlatformPlayed("ip1", models.PlatformSpotify); !was || got.Level != 1 {
		t.Fatalf("played: %+v was=%v", got, was)
	}
	if _, was := st.PlatformPlayed("ip1", models.PlatformSpotify); was {
		t.Fatalf("played twice reported twice")
	}
	if d, _ := st.GetDevice("ip1"); d.PlatformIssues != nil {
		t.Fatalf("issues left: %+v", d.PlatformIssues)
	}
	// A platform only counting (not paused) that plays: cleared, not news.
	st.RecordPlatformSilent("ip1", models.PlatformSpotify, "a1", "x", now, retry)
	if _, was := st.PlatformPlayed("ip1", models.PlatformSpotify); was {
		t.Fatalf("a count of one reported as a recovery")
	}
}

func TestPlatformHints(t *testing.T) {
	st, err := store.New(&config.Config{DefaultDeviceTok: "tok", DefaultAdminUser: "admin", DefaultAdminPass: "admin123",
		DataFile: filepath.Join(t.TempDir(), "state.json")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	st.UpsertDevice("ip1", "iPhone", "iOS 17", "")
	at := time.Now()
	st.NotePlatformHint("ip1", models.PlatformAppleMusic, "", at) // nothing said: kept nothing
	if h := st.PlatformHint("ip1", models.PlatformAppleMusic, at); h != "" {
		t.Fatalf("empty hint kept: %q", h)
	}
	st.NotePlatformHint("ip1", models.PlatformAppleMusic, "không mở được album", at)
	if h := st.PlatformHint("ip1", models.PlatformAppleMusic, at.Add(9*time.Minute)); h != "không mở được album" {
		t.Fatalf("hint within 10 min: %q", h)
	}
	if h := st.PlatformHint("ip1", models.PlatformAppleMusic, at.Add(11*time.Minute)); h != "" {
		t.Fatalf("hint older than 10 min: %q", h)
	}
	if h := st.PlatformHint("ip1", models.PlatformSpotify, at); h != "" {
		t.Fatalf("hint of another platform: %q", h)
	}
	st.DeleteDevice("ip1")
	if h := st.PlatformHint("ip1", models.PlatformAppleMusic, at); h != "" {
		t.Fatalf("hint kept after the phone was deleted: %q", h)
	}
}
