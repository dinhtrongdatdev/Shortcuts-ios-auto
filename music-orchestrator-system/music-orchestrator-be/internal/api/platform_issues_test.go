package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"music-orchestrator-be/internal/models"
)

func postRetry(t *testing.T, h *Handler, id, platform string) (int, map[string]any) {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/devices/"+id+"/platforms/"+platform+"/retry", nil)
	req.SetPathValue("id", id)
	req.SetPathValue("platform", platform)
	h.RetryPlatform(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func TestRetryPlatform(t *testing.T) {
	h, st := newCatalogHandler(t)
	st.UpsertDevice("ip1", "iPhone", "iOS 17", "")
	now := time.Now()

	if code, _ := postRetry(t, h, "ip1", "tidal"); code != http.StatusBadRequest {
		t.Fatalf("unknown platform -> %d, want 400", code)
	}
	if code, _ := postRetry(t, h, "gone", "spotify"); code != http.StatusNotFound {
		t.Fatalf("unknown phone -> %d, want 404", code)
	}
	st.RecordPlatformSilent("ip1", models.PlatformSpotify, "a1", "x", now) // counting, not paused
	if code, out := postRetry(t, h, "ip1", "spotify"); code != http.StatusNotFound || !strings.Contains(out["error"].(string), "không bị tạm ngưng") {
		t.Fatalf("platform not paused -> %d %v", code, out)
	}

	st.RecordPlatformSilent("ip1", models.PlatformSpotify, "a2", "x", now)
	code, out := postRetry(t, h, "ip1", "spotify")
	issues, _ := out["platform_issues"].([]any)
	if code != http.StatusOK || len(issues) != 1 {
		t.Fatalf("retry -> %d %v", code, out)
	}
	if d, _ := st.GetDevice("ip1"); !d.PlatformUsable(models.PlatformSpotify, time.Now()) {
		t.Fatalf("Spotify still paused after Đã sửa tài khoản: %+v", d.PlatformIssues)
	}
	n, l := logCount(st, "PLATFORM_RETRY_MANUAL")
	if n != 1 || l.DeviceID != "ip1" || l.Platform != models.PlatformSpotify || !strings.Contains(l.Message, "Đã sửa tài khoản Spotify") {
		t.Fatalf("PLATFORM_RETRY_MANUAL logged %d times: %+v", n, l)
	}
}

// "Đã sửa tài khoản" cannot end a pause for a missing app: the link would open
// in Safari again. The answer says what to do instead.
func TestRetryPlatformWaitsForApp(t *testing.T) {
	h, st := newCatalogHandler(t)
	st.UpsertDevice("ip1", "iPhone", "iOS 18", "")
	st.PlatformAppMissing("ip1", models.PlatformSpotify, "chưa cài app Spotify", time.Now())

	code, out := postRetry(t, h, "ip1", "spotify")
	msg, _ := out["error"].(string)
	if code != http.StatusConflict || !strings.Contains(msg, "cài app Spotify") || !strings.Contains(msg, "mở MusicBridgeApp") {
		t.Fatalf("retry of a missing app -> %d %v", code, out)
	}
	if d, _ := st.GetDevice("ip1"); d.PlatformUsable(models.PlatformSpotify, time.Now()) {
		t.Fatalf("the refused retry ended the pause")
	}
	if n, _ := logCount(st, "PLATFORM_RETRY_MANUAL"); n != 0 {
		t.Fatalf("a refused retry was logged")
	}
}
