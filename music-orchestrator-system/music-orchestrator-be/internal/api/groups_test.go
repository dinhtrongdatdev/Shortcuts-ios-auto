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
	first := st.ListGroups()[0]

	var created groupView
	if code := callID(t, h.CreateGroup, "", `{"name":"Kệ B"}`, &created); code != 200 || created.Name != "Kệ B" || !created.Enabled {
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
	code := callID(t, h.UpdateGroup, created.ID, `{"shares":{"apple_music":60,"amazon_music":30,"spotify":10}}`, &updated)
	if code != 200 || updated.Shares[models.PlatformAppleMusic] != 60 {
		t.Fatalf("set shares: %d %+v", code, updated)
	}
	if !hasLog(st, "SHARES_CHANGED") {
		t.Fatal("SHARES_CHANGED not logged")
	}
	if code := callID(t, h.UpdateGroup, "nope", `{"name":"x"}`, nil); code != 404 {
		t.Fatalf("unknown group: %d", code)
	}

	// Import into the new group: the same link as in the first group is
	// added there too.
	code, out := call(t, h.ImportCatalog, "/api/v1/admin/catalog/import",
		`{"format":"txt","mode":"append","group_id":"`+created.ID+`","raw":"https://music.apple.com/us/album/k/1\nhttps://open.spotify.com/album/b2"}`)
	if code != 200 || out["imported"] != float64(2) || out["group_total"] != float64(2) {
		t.Fatalf("import into group: %d %v", code, out)
	}
	code, out = call(t, h.ImportCatalog, "/api/v1/admin/catalog/import", `{"format":"txt","group_id":"nope","raw":"https://open.spotify.com/album/z"}`)
	if code != 404 {
		t.Fatalf("import into unknown group: %d %v", code, out)
	}
	var groups []groupView
	callID(t, h.ListGroups, "", "", &groups)
	if len(groups) != 2 || groups[1].AlbumCount != 2 || groups[1].PlatformCounts[models.PlatformSpotify] != 1 ||
		groups[0].PhoneShare != 50 || groups[1].PhoneShare != 50 {
		t.Fatalf("list: %+v", groups)
	}

	// Switching the new group off: logged, and the first group gets every
	// phone.
	if code := callID(t, h.UpdateGroup, created.ID, `{"enabled":false}`, &updated); code != 200 || updated.Enabled || updated.PhoneShare != 0 {
		t.Fatalf("switch off: %d %+v", code, updated)
	}
	if !hasLog(st, "GROUP_OFF") {
		t.Fatal("GROUP_OFF not logged")
	}
	callID(t, h.ListGroups, "", "", &groups)
	if groups[0].PhoneShare != 100 {
		t.Fatalf("first group share %v, want 100", groups[0].PhoneShare)
	}

	// A group switched on can be deleted.
	var deleted map[string]any
	if code := callID(t, h.DeleteGroup, first.ID, "", &deleted); code != 200 || deleted["albums_removed"] != float64(2) {
		t.Fatalf("delete the first group: %d %v", code, deleted)
	}
	if n := len(st.GetCatalog()); n != 2 {
		t.Fatalf("%d albums left, want the 2 of Kệ B", n)
	}

	var alloc store.Allocation
	callID(t, h.GetAllocation, "", "", &alloc)
	if alloc.Mode != models.ShortageShare || len(alloc.Groups) != 0 {
		t.Fatalf("allocation with no group on: %+v", alloc)
	}

	// The shortage mode is one setting for every group.
	code, out = call(t, h.UpdateSettings, "/api/v1/admin/settings", `{"shortage_mode":"later"}`)
	if code != 400 {
		t.Fatalf("bad mode: %d %v", code, out)
	}
	code, out = call(t, h.UpdateSettings, "/api/v1/admin/settings", `{"shortage_mode":"wait"}`)
	if code != 200 || out["shortage_mode"] != "wait" || !hasLog(st, "SHORTAGE_MODE_CHANGED") {
		t.Fatalf("set mode: %d %v", code, out)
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

func TestSetGroupRules(t *testing.T) {
	h, st := newCatalogHandler(t)
	g := st.ListGroups()[0]
	ruleFor := func(lo, hi int) string {
		var r models.PlaybackRule
		r.Normalize("")
		r.MinListenSec, r.MaxListenSec = lo, hi
		b, _ := json.Marshal(r)
		return string(b)
	}
	listen := func(id string) int {
		for _, it := range st.GetCatalog() {
			if it.ID == id {
				return it.Rule.MinListenSec
			}
		}
		return -1
	}

	// One platform: only its albums change.
	var out map[string]any
	if code := callID(t, h.SetGroupRules, g.ID, `{"platform":"apple_music","rule":`+ruleFor(20, 30)+`}`, &out); code != 200 || out["updated"] != float64(1) {
		t.Fatalf("platform rule: %d %v", code, out)
	}
	if listen("keep1") != 20 || listen("keep2") == 20 {
		t.Fatalf("platform rule hit the wrong albums: apple %d, spotify %d", listen("keep1"), listen("keep2"))
	}
	if !hasLog(st, "RULES_CHANGED") {
		t.Fatal("RULES_CHANGED not logged")
	}
	// The whole group.
	if code := callID(t, h.SetGroupRules, g.ID, `{"rule":`+ruleFor(33, 44)+`}`, &out); code != 200 || out["updated"] != float64(2) {
		t.Fatalf("group rule: %d %v", code, out)
	}
	if listen("keep1") != 33 || listen("keep2") != 33 {
		t.Fatalf("group rule not applied: %d %d", listen("keep1"), listen("keep2"))
	}
	if code := callID(t, h.SetGroupRules, g.ID, `{"platform":"tidal","rule":`+ruleFor(20, 30)+`}`, nil); code != 400 {
		t.Fatalf("unknown platform: %d", code)
	}
	if code := callID(t, h.SetGroupRules, g.ID, `{"rule":`+ruleFor(50, 10)+`}`, nil); code != 400 {
		t.Fatalf("bad range: %d", code)
	}
	if code := callID(t, h.SetGroupRules, "nope", `{"rule":`+ruleFor(20, 30)+`}`, nil); code != 404 {
		t.Fatalf("unknown group: %d", code)
	}

	// Albums added without a rhythm take the group's: the platform's when it
	// has one of its own, else the group's.
	if code := callID(t, h.SetGroupRules, g.ID, `{"platform":"spotify","rule":`+ruleFor(61, 62)+`}`, nil); code != 200 {
		t.Fatalf("spotify rule: %d", code)
	}
	raw := `https://open.spotify.com/album/new2\nhttps://music.amazon.com/albums/B0NEW00001` // JSON newline
	if code, out := call(t, h.ImportCatalog, "/x", `{"format":"txt","mode":"append","group_id":"`+g.ID+`","raw":"`+raw+`"}`); code != 200 || out["imported"] != float64(2) {
		t.Fatalf("import: %d %v", code, out)
	}
	for _, it := range st.GetCatalog() {
		switch it.AlbumURL {
		case "https://open.spotify.com/album/new2":
			if it.Rule.MinListenSec != 61 {
				t.Fatalf("new Spotify album took %d, want the Spotify rhythm 61", it.Rule.MinListenSec)
			}
		case "https://music.amazon.com/albums/B0NEW00001":
			if it.Rule.MinListenSec != 33 && it.Rule.MinListenSec != 61 {
				t.Fatalf("new Amazon album took %d, want a rhythm of the group", it.Rule.MinListenSec)
			}
		}
	}
}
