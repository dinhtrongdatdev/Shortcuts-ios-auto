package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"music-orchestrator-be/internal/config"
	"music-orchestrator-be/internal/models"
	"music-orchestrator-be/internal/store"
)

func newCatalogHandler(t *testing.T) (*Handler, *store.Store) {
	t.Helper()
	st, err := store.New(&config.Config{
		DefaultDeviceTok: "tok", DefaultAdminUser: "admin", DefaultAdminPass: "admin123",
		DataFile: filepath.Join(t.TempDir(), "state.json"), DefaultPollSec: 6,
	})
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	st.SetCatalog([]models.MediaItem{
		{ID: "keep1", Platform: models.PlatformAppleMusic, Title: "Keep 1", AlbumURL: "https://music.apple.com/us/album/k/1"},
		{ID: "keep2", Platform: models.PlatformSpotify, Title: "Keep 2", AlbumURL: "https://open.spotify.com/album/k2"},
	}, true)
	return &Handler{store: st}, st
}

func call(t *testing.T, fn http.HandlerFunc, target, body string) (int, map[string]any) {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	fn(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func catalogIDs(st *store.Store) []string {
	var ids []string
	for _, it := range st.GetCatalog() {
		ids = append(ids, it.ID)
	}
	return ids
}

func TestImportRefusesToWipeCatalog(t *testing.T) {
	h, st := newCatalogHandler(t)
	for name, tc := range map[string]struct{ target, body string }{
		"garbage json form":  {"/import", `{"format":"txt","mode":"replace","raw":"không phải link\nftp://x/y"}`},
		"empty json form":    {"/import", `{"format":"txt","mode":"replace","raw":""}`},
		"garbage v4 form":    {"/import?format=txt&mode=replace", "<html><body>404 Not Found</body></html>"},
		"empty json catalog": {"/import?format=json&mode=replace", `[]`},
	} {
		code, out := call(t, h.ImportCatalog, tc.target, tc.body)
		if code != http.StatusBadRequest {
			t.Fatalf("%s: status %d, want 400 (%v)", name, code, out)
		}
		if ids := catalogIDs(st); len(ids) != 2 || ids[0] != "keep1" {
			t.Fatalf("%s: catalog changed to %v", name, ids)
		}
	}
}

func TestImportJSONFormWithPreset(t *testing.T) {
	h, st := newCatalogHandler(t)
	body := `{"format":"txt","mode":"append",
	  "raw":"https://music.apple.com/us/album/new-album/9\nhttps://youtu.be/abc\nrác",
	  "preset":{"min_listen_sec":30,"max_listen_sec":40,"min_tracks":2,"max_tracks":2,"full_listen_prob":0}}`
	code, out := call(t, h.ImportCatalog, "/import", body)
	if code != http.StatusOK {
		t.Fatalf("status %d: %v", code, out)
	}
	if out["imported"].(float64) != 2 || out["skipped"].(float64) != 1 || out["total"].(float64) != 4 {
		t.Fatalf("counts wrong: %v", out)
	}
	added := st.GetCatalog()[2]
	if added.Title != "New Album" || added.Rule.MaxListenSec != 40 || added.Rule.MinTracks != 2 {
		t.Fatalf("preset not applied to imported album: %+v", added)
	}

	code, out = call(t, h.ImportCatalog, "/import", `{"raw":"https://youtu.be/x","preset":{"min_tracks":5,"max_tracks":2}}`)
	if code != http.StatusBadRequest || !strings.Contains(out["error"].(string), "Số bài") {
		t.Fatalf("invalid preset should be refused with a message, got %d %v", code, out)
	}
}

func TestImportAppendSkipsAlbumsAlreadyListed(t *testing.T) {
	h, st := newCatalogHandler(t)
	// keep1 and keep2 are already listed; the Spotify share link differs
	// only by ?si=.
	body := `{"format":"txt","mode":"append","raw":"https://music.apple.com/us/album/k/1\nhttps://open.spotify.com/album/k2?si=abc\nhttps://open.spotify.com/album/new\nhttps://open.spotify.com/album/new"}`
	code, out := call(t, h.ImportCatalog, "/import", body)
	if code != http.StatusOK {
		t.Fatalf("status %d: %v", code, out)
	}
	if out["imported"].(float64) != 1 || out["duplicates"].(float64) != 3 || out["total"].(float64) != 3 {
		t.Fatalf("counts wrong: %v", out)
	}
	if ids := catalogIDs(st); len(ids) != 3 || ids[0] != "keep1" || ids[1] != "keep2" {
		t.Fatalf("catalog = %v", ids)
	}

	// Only repeats: 200 with nothing added, the list unchanged.
	code, out = call(t, h.ImportCatalog, "/import", `{"format":"txt","mode":"append","raw":"https://music.apple.com/us/album/k/1"}`)
	if code != http.StatusOK || out["imported"].(float64) != 0 || out["duplicates"].(float64) != 1 || len(st.GetCatalog()) != 3 {
		t.Fatalf("repeat-only import: %d %v", code, out)
	}
}

func TestImportV4BodyStillWorks(t *testing.T) {
	h, st := newCatalogHandler(t)
	code, out := call(t, h.ImportCatalog, "/import?format=txt&mode=replace",
		"apple_music|https://music.apple.com/us/album/a/1|A|45|80|4-6\n")
	if code != http.StatusOK || len(st.GetCatalog()) != 1 {
		t.Fatalf("v4 text body: %d %v", code, out)
	}
}

func TestSyncURLRefusesErrorPageAndAppliesPreset(t *testing.T) {
	h, st := newCatalogHandler(t)
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/broken" {
			_, _ = w.Write([]byte("<html><body>Maintenance</body></html>"))
			return
		}
		_, _ = w.Write([]byte("https://open.spotify.com/album/one\nhttps://music.amazon.com/albums/B0TWO\n"))
	}))
	defer remote.Close()

	code, out := call(t, h.SyncCatalogURL, "/sync", `{"url":"`+remote.URL+`/broken","format":"txt","mode":"replace"}`)
	if code != http.StatusBadRequest {
		t.Fatalf("error page: status %d, want 400 (%v)", code, out)
	}
	if ids := catalogIDs(st); len(ids) != 2 || ids[0] != "keep1" {
		t.Fatalf("error page wiped the catalog: %v", ids)
	}

	code, out = call(t, h.SyncCatalogURL, "/sync",
		`{"url":"`+remote.URL+`/list","format":"txt","mode":"append","preset":{"switch_delay_min_sec":3,"switch_delay_max_sec":4}}`)
	if code != http.StatusOK || out["total"].(float64) != 4 {
		t.Fatalf("append sync: %d %v", code, out)
	}
	last := st.GetCatalog()[3]
	if last.Platform != models.PlatformAmazonMusic || last.Rule.SwitchDelayMinSec != 3 || last.Rule.SwitchDelayMaxSec != 4 {
		t.Fatalf("sync preset not applied: %+v", last)
	}
}
