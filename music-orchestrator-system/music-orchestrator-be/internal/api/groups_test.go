package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"music-orchestrator-be/internal/models"
	"music-orchestrator-be/internal/store"
)

// callID calls a handler with the {id} path value set and decodes the JSON
// answer into out (when not nil).
func callID(t *testing.T, fn http.HandlerFunc, id, body string, out any) int {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(body))
	req.SetPathValue("id", id)
	fn(rec, req)
	if out != nil {
		_ = json.Unmarshal(rec.Body.Bytes(), out)
	}
	return rec.Code
}

func TestGroupEndpoints(t *testing.T) {
	h, st := newCatalogHandler(t)
	active := st.ActiveGroup()

	var created groupView
	if code := callID(t, h.CreateGroup, "", `{"name":"Kệ B"}`, &created); code != 200 || created.Name != "Kệ B" || created.Active {
		t.Fatalf("create: %d %+v", code, created)
	}
	var errOut map[string]string
	if code := callID(t, h.CreateGroup, "", `{"name":"kệ b"}`, &errOut); code != 400 || !strings.Contains(errOut["error"], "Đã có nhóm") {
		t.Fatalf("duplicate name: %d %v", code, errOut)
	}

	// Shares must add up to 100; nothing changes when they do not, even the
	// name sent with them.
	if code := callID(t, h.UpdateGroup, created.ID, `{"name":"Khác","shares":{"apple_music":60,"spotify":30}}`, &errOut); code != 400 || !strings.Contains(errOut["error"], "đang là 90") {
		t.Fatalf("bad total: %d %v", code, errOut)
	}
	if g, _ := st.GetGroup(created.ID); g.Name != "Kệ B" {
		t.Fatalf("name changed by a refused update: %q", g.Name)
	}
	var updated groupView
	code := callID(t, h.UpdateGroup, created.ID, `{"shares":{"apple_music":60,"amazon_music":30,"spotify":10},"shortage_mode":"wait"}`, &updated)
	if code != 200 || updated.Shares[models.PlatformAppleMusic] != 60 || updated.ShortageMode != models.ShortageWait {
		t.Fatalf("set shares: %d %+v", code, updated)
	}
	if !hasLog(st, "SHARES_CHANGED") {
		t.Fatal("SHARES_CHANGED not logged")
	}
	if code := callID(t, h.UpdateGroup, created.ID, `{"shortage_mode":"later"}`, &errOut); code != 400 {
		t.Fatalf("bad mode: %d %v", code, errOut)
	}
	if code := callID(t, h.UpdateGroup, "nope", `{"name":"x"}`, nil); code != 404 {
		t.Fatalf("unknown group: %d", code)
	}

	// Import into the new group: the same link as in the group playing is
	// added there too.
	code, out := call(t, h.ImportCatalog, "/api/v1/admin/catalog/import",
		`{"format":"txt","mode":"append","group_id":"`+created.ID+`","raw":"https://music.apple.com/us/album/k/1\nhttps://open.spotify.com/album/b2"}`)
	if code != 200 || out["imported"] != float64(2) {
		t.Fatalf("import into group: %d %v", code, out)
	}
	code, out = call(t, h.ImportCatalog, "/api/v1/admin/catalog/import", `{"format":"txt","group_id":"nope","raw":"https://open.spotify.com/album/z"}`)
	if code != 404 {
		t.Fatalf("import into unknown group: %d %v", code, out)
	}
	var groups []groupView
	callID(t, h.ListGroups, "", "", &groups)
	if len(groups) != 2 || groups[1].AlbumCount != 2 || groups[1].PlatformCounts[models.PlatformSpotify] != 1 || !groups[0].Active {
		t.Fatalf("list: %+v", groups)
	}

	if code := callID(t, h.DeleteGroup, active.ID, "", &errOut); code != 409 {
		t.Fatalf("delete the group playing: %d %v", code, errOut)
	}
	var activated groupView
	if code := callID(t, h.ActivateGroup, created.ID, "", &activated); code != 200 || !activated.Active {
		t.Fatalf("activate: %d %+v", code, activated)
	}
	if !hasLog(st, "GROUP_ACTIVATED") {
		t.Fatal("GROUP_ACTIVATED not logged")
	}
	var deleted map[string]any
	if code := callID(t, h.DeleteGroup, active.ID, "", &deleted); code != 200 || deleted["albums_removed"] != float64(2) {
		t.Fatalf("delete old group: %d %v", code, deleted)
	}
	if n := len(st.GetCatalog()); n != 2 {
		t.Fatalf("%d albums left, want the 2 of the group playing", n)
	}

	var alloc store.Allocation
	callID(t, h.GetAllocation, "", "", &alloc)
	if alloc.GroupID != created.ID || !alloc.SharesOn || alloc.Mode != models.ShortageWait {
		t.Fatalf("allocation: %+v", alloc)
	}
}

func hasLog(st *store.Store, action string) bool {
	for _, l := range st.ListTelemetry(0) {
		if l.Action == action {
			return true
		}
	}
	return false
}

// "Áp dụng cho tất cả album" changes the albums of the album's group only.
func TestApplyAllStaysInGroup(t *testing.T) {
	h, st := newCatalogHandler(t)
	b, _ := st.CreateGroup("B")
	st.ImportCatalogTo(b.ID, []models.MediaItem{{ID: "b1", Platform: models.PlatformSpotify, Title: "b1", AlbumURL: "https://open.spotify.com/album/b1"}}, false)

	rule := ruleJSON(t, func(r *models.PlaybackRule) { r.MinListenSec, r.MaxListenSec = 30, 40 })
	code, out := putItem(t, h, "keep1", `{"rule":`+rule+`,"apply_all":true}`)
	if code != 200 || out["updated"] != float64(2) {
		t.Fatalf("apply all: %d %v", code, out)
	}
	for _, it := range st.GetCatalog() {
		changed := it.Rule.MinListenSec == 30
		if inB := it.GroupID == b.ID; inB == changed {
			t.Fatalf("album %s (group %s): rule changed = %v", it.ID, it.GroupID, changed)
		}
	}
}
