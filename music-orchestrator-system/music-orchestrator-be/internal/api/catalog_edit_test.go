package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"music-orchestrator-be/internal/models"
)

func putItem(t *testing.T, h *Handler, id, body string) (int, map[string]any) {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/v1/admin/catalog/"+id, strings.NewReader(body))
	req.SetPathValue("id", id)
	h.UpdateCatalogItem(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

// ruleJSON is the rule the dashboard sends back after editing, starting
// from the stored (normalized) rule of the album.
func ruleJSON(t *testing.T, edit func(r *models.PlaybackRule)) string {
	t.Helper()
	r := models.PlaybackRule{}
	r.Normalize(models.PlatformAppleMusic)
	edit(&r)
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestUpdateCatalogItemRuleAndTotal(t *testing.T) {
	h, st := newCatalogHandler(t)
	rule := ruleJSON(t, func(r *models.PlaybackRule) {
		r.TracksPctMin, r.TracksPctMax = 100, 100
		r.MinListenSec, r.MaxListenSec = 30, 40
	})
	code, out := putItem(t, h, "keep2", `{"rule":`+rule+`,"total_tracks":11}`)
	if code != http.StatusOK || out["updated"].(float64) != 1 {
		t.Fatalf("status %d: %v", code, out)
	}
	cat := st.GetCatalog()
	edited := cat[1]
	if !edited.Rule.UsesPercent() || edited.Rule.MaxListenSec != 40 || edited.TotalTracks != 11 {
		t.Fatalf("edit not saved: %+v", edited)
	}
	if lo, hi := edited.Rule.TrackRange(edited.TotalTracks); lo != 11 || hi != 11 {
		t.Fatalf("100%% of 11 tracks plays %d..%d", lo, hi)
	}
	if cat[0].Rule.UsesPercent() {
		t.Fatalf("the other album changed without apply_all")
	}

	// Back to a count: the percent is cleared and the range is kept as is
	// (not the v3 N-1..N+1 widening).
	rule = ruleJSON(t, func(r *models.PlaybackRule) {
		r.TracksPctMin, r.TracksPctMax = 0, 0 // as the dashboard sends in "bài" mode
		r.MinTracks, r.MaxTracks = 3, 3
	})
	if code, out := putItem(t, h, "keep2", `{"rule":`+rule+`}`); code != http.StatusOK {
		t.Fatalf("status %d: %v", code, out)
	}
	edited = st.GetCatalog()[1]
	if edited.Rule.UsesPercent() || edited.Rule.MinTracks != 3 || edited.Rule.MaxTracks != 3 || edited.TotalTracks != 11 {
		t.Fatalf("count edit: %+v (total must stay 11 when not sent)", edited)
	}
}

func TestUpdateCatalogItemApplyAll(t *testing.T) {
	h, st := newCatalogHandler(t)
	st.FillTotalTracks(map[string]int{"keep1": 8})
	rule := ruleJSON(t, func(r *models.PlaybackRule) { r.TracksPctMin, r.TracksPctMax = 50, 100 })
	code, out := putItem(t, h, "keep2", `{"rule":`+rule+`,"total_tracks":20,"apply_all":true}`)
	if code != http.StatusOK || out["updated"].(float64) != 2 {
		t.Fatalf("status %d: %v", code, out)
	}
	cat := st.GetCatalog()
	for _, it := range cat {
		if it.Rule.TracksPctMin != 50 || it.Rule.TracksPctMax != 100 {
			t.Fatalf("album %s did not get the rule: %+v", it.ID, it.Rule)
		}
	}
	if cat[0].TotalTracks != 8 || cat[1].TotalTracks != 20 {
		t.Fatalf("apply_all must keep each album's own total: %d, %d", cat[0].TotalTracks, cat[1].TotalTracks)
	}
}

func TestUpdateCatalogItemRefusesBadInput(t *testing.T) {
	h, st := newCatalogHandler(t)
	before := st.GetCatalog()[0].Rule
	good := ruleJSON(t, func(*models.PlaybackRule) {})
	for name, tc := range map[string]struct {
		id, body string
		code     int
		want     string
	}{
		"percent over 100": {"keep1", `{"rule":` + ruleJSON(t, func(r *models.PlaybackRule) { r.TracksPctMin, r.TracksPctMax = 50, 150 }) + `}`, 400, "không được quá 100"},
		"listen swapped":   {"keep1", `{"rule":` + ruleJSON(t, func(r *models.PlaybackRule) { r.MinListenSec, r.MaxListenSec = 80, 20 }) + `}`, 400, "nghe ngắn"},
		"negative total":   {"keep1", `{"rule":` + good + `,"total_tracks":-1}`, 400, "Tổng số bài"},
		"not json":         {"keep1", `rule=1`, 400, "không hợp lệ"},
		"missing album":    {"gone", `{"rule":` + good + `}`, 404, "Không tìm thấy"},
	} {
		code, out := putItem(t, h, tc.id, tc.body)
		msg, _ := out["error"].(string)
		if code != tc.code || !strings.Contains(msg, tc.want) {
			t.Fatalf("%s: got %d %q, want %d with %q", name, code, msg, tc.code, tc.want)
		}
	}
	if after := st.GetCatalog()[0].Rule; after.MinListenSec != before.MinListenSec || after.UsesPercent() {
		t.Fatalf("refused edits changed the album: %+v", after)
	}
}
