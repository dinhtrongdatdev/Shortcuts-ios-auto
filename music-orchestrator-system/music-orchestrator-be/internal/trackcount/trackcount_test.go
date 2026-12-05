package trackcount

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"music-orchestrator-be/internal/config"
	"music-orchestrator-be/internal/models"
	"music-orchestrator-be/internal/store"
)

func TestAppleAlbumRef(t *testing.T) {
	for raw, want := range map[string]string{
		"https://music.apple.com/us/album/midnight-memories-deluxe/710688867":                 "us/710688867",
		"https://music.apple.com/vn/album/710688867":                                          "vn/710688867",
		"https://music.apple.com/gb/album/some-album/1440857781?i=1440857795":                 "gb/1440857781",
		"https://itunes.apple.com/us/album/in-between-dreams/id1440857781?uo=4":               "us/1440857781",
		"https://music.apple.com/album/no-country/123":                                        "us/123",
		"https://music.apple.com/us/playlist/todays-hits/pl.f4d106fed2bd41149aaacabb233eb5eb": "",
		"https://music.apple.com/us/song/some-song/1440857795":                                "",
		"https://music.apple.com/us/album/no-id-here":                                         "",
		"https://open.spotify.com/album/7fJJK56U9fHixgO0HQkhtI":                               "",
	} {
		country, id, ok := AppleAlbumRef(raw)
		got := ""
		if ok {
			got = country + "/" + id
		}
		if got != want {
			t.Fatalf("%s: got %q, want %q", raw, got, want)
		}
	}
}

// fakeApple answers like the iTunes Lookup API for the albums it knows and
// records the requests.
type fakeApple struct {
	mu       sync.Mutex
	requests []string
	counts   map[string]int // "country/albumID" -> trackCount
}

func (f *fakeApple) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.requests = append(f.requests, r.URL.RawQuery)
	f.mu.Unlock()
	country := r.URL.Query().Get("country")
	var results []map[string]any
	for _, id := range strings.Split(r.URL.Query().Get("id"), ",") {
		if n, ok := f.counts[country+"/"+id]; ok {
			var cid int64
			_ = json.Unmarshal([]byte(id), &cid)
			results = append(results, map[string]any{"wrapperType": "collection", "collectionId": cid, "trackCount": n})
		}
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"resultCount": len(results), "results": results})
}

func TestTrackCountsGroupsByStorefront(t *testing.T) {
	fake := &fakeApple{counts: map[string]int{"us/111": 12, "vn/222": 9}}
	srv := httptest.NewServer(fake)
	defer srv.Close()

	got, err := Apple{BaseURL: srv.URL}.TrackCounts(context.Background(), []models.MediaItem{
		{ID: "a", AlbumURL: "https://music.apple.com/us/album/a/111"},
		{ID: "a-again", AlbumURL: "https://music.apple.com/us/album/111"},
		{ID: "b", AlbumURL: "https://music.apple.com/vn/album/b/222"},
		{ID: "unknown", AlbumURL: "https://music.apple.com/us/album/c/333"},
		{ID: "playlist", AlbumURL: "https://music.apple.com/us/playlist/x/pl.abc"},
	})
	if err != nil {
		t.Fatalf("lookup: %v", err)
	}
	if got["a"] != 12 || got["a-again"] != 12 || got["b"] != 9 || len(got) != 3 {
		t.Fatalf("counts = %v", got)
	}
	if len(fake.requests) != 2 {
		t.Fatalf("want one request per storefront, got %v", fake.requests)
	}
}

func TestTrackCountsReportsHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "rate limited", http.StatusForbidden)
	}))
	defer srv.Close()
	_, err := Apple{BaseURL: srv.URL}.TrackCounts(context.Background(), []models.MediaItem{
		{ID: "a", AlbumURL: "https://music.apple.com/us/album/a/111"},
	})
	if err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("want an HTTP 403 error, got %v", err)
	}
}

func TestFillerFillsStore(t *testing.T) {
	st, err := store.New(&config.Config{
		DefaultDeviceTok: "tok", DefaultAdminUser: "admin", DefaultAdminPass: "admin123",
		DataFile: filepath.Join(t.TempDir(), "state.json"),
	})
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	st.SetCatalog([]models.MediaItem{
		{ID: "a", Platform: models.PlatformAppleMusic, AlbumURL: "https://music.apple.com/us/album/a/111"},
		{ID: "typed", Platform: models.PlatformAppleMusic, AlbumURL: "https://music.apple.com/us/album/b/222", TotalTracks: 5},
		{ID: "sp", Platform: models.PlatformSpotify, AlbumURL: "https://open.spotify.com/album/x"},
	}, true)

	fake := &fakeApple{counts: map[string]int{"us/111": 14, "us/222": 99}}
	srv := httptest.NewServer(fake)
	defer srv.Close()

	f := NewFiller(st, Apple{BaseURL: srv.URL})
	if n := f.RunOnce(); n != 1 {
		t.Fatalf("filled %d albums, want 1", n)
	}
	cat := st.GetCatalog()
	if cat[0].TotalTracks != 14 || cat[1].TotalTracks != 5 || cat[2].TotalTracks != 0 {
		t.Fatalf("totals = %d, %d, %d; want 14, 5 (typed), 0 (Spotify)", cat[0].TotalTracks, cat[1].TotalTracks, cat[2].TotalTracks)
	}
	// Nothing left to look up: no request at all.
	before := len(fake.requests)
	if n := f.RunOnce(); n != 0 || len(fake.requests) != before {
		t.Fatalf("second run filled %d and sent %d requests", n, len(fake.requests)-before)
	}

	var nilFiller *Filler
	nilFiller.Kick() // must not panic: handlers in tests have no filler
}
