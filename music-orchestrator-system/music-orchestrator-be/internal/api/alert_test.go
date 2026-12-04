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

func newAlertHandler(t *testing.T) (*Handler, *store.Store) {
	t.Helper()
	st, err := store.New(&config.Config{
		DefaultDeviceTok: "tok", DefaultAdminUser: "admin", DefaultAdminPass: "admin123",
		DataFile: filepath.Join(t.TempDir(), "state.json"), QuietStartHour: 1, QuietEndHour: 7, DefaultPollSec: 6,
	})
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return &Handler{store: st}, st
}

func TestAlertSettingsValidation(t *testing.T) {
	h, st := newAlertHandler(t)
	put := func(body string) int {
		rec := httptest.NewRecorder()
		h.UpdateSettings(rec, httptest.NewRequest(http.MethodPut, "/api/v1/admin/settings", strings.NewReader(body)))
		return rec.Code
	}

	for body, why := range map[string]string{
		`{"alert_enabled":true}`:                                                        "enabled without a webhook URL",
		`{"alert_webhook_url":"ftp://n8n.example/hook"}`:                                "non-http URL",
		`{"alert_webhook_url":"https://n8n.example/hook","alert_offline_after_sec":10}`: "threshold below 30s",
	} {
		if code := put(body); code != http.StatusBadRequest {
			t.Fatalf("%s: status %d, want 400", why, code)
		}
	}
	if got := st.GetSettings(); got.AlertEnabled || got.AlertWebhookURL != "" {
		t.Fatalf("rejected requests changed settings: %+v", got)
	}

	if code := put(`{"alert_enabled":true,"alert_webhook_url":" https://n8n.example/webhook/mb ","alert_offline_after_sec":120,"alert_on_recovery":true,"alert_webhook_secret":" abc ","alert_zalo_group_id":" 999 "}`); code != http.StatusOK {
		t.Fatalf("valid alert settings refused: %d", code)
	}
	got := st.GetSettings()
	if !got.AlertEnabled || got.AlertWebhookURL != "https://n8n.example/webhook/mb" || got.AlertOfflineAfterSec != 120 || !got.AlertOnRecovery ||
		got.AlertWebhookSecret != "abc" || got.AlertZaloGroupID != "999" {
		t.Fatalf("alert settings not stored: %+v", got)
	}

	put(`{"quiet_end_hour":8}`)
	if got = st.GetSettings(); !got.AlertEnabled || got.AlertWebhookURL == "" {
		t.Fatalf("unrelated update changed alert settings: %+v", got)
	}
	if code := put(`{"alert_webhook_url":""}`); code != http.StatusBadRequest {
		t.Fatalf("clearing the URL while alerts are on should be refused, got %d", code)
	}
	if code := put(`{"alert_enabled":false,"alert_webhook_url":""}`); code != http.StatusOK {
		t.Fatalf("turning alerts off and clearing the URL should work, got %d", code)
	}
}

func TestAlertTestEndpoint(t *testing.T) {
	h, st := newAlertHandler(t)
	var gotText, gotSecret, gotGroup string
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotSecret = r.Header.Get("X-Webhook-Secret")
		if r.URL.Path == "/off" {
			http.Error(w, `{"message":"The requested webhook is not registered."}`, http.StatusNotFound)
			return
		}
		var p struct {
			Text  string `json:"text"`
			Group string `json:"zalo_group_id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&p)
		gotText, gotGroup = p.Text, p.Group
	}))
	defer hook.Close()

	call := func(body string) (int, map[string]any) {
		rec := httptest.NewRecorder()
		h.TestAlert(rec, httptest.NewRequest(http.MethodPost, "/api/v1/admin/alert/test", strings.NewReader(body)))
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}

	if code, _ := call(`{}`); code != http.StatusBadRequest {
		t.Fatalf("no URL anywhere: status %d, want 400", code)
	}
	if code, out := call(`{"webhook_url":"` + hook.URL + `/ok"}`); code != http.StatusOK || !strings.Contains(gotText, "tin nhắn thử") {
		t.Fatalf("test send: %d %v, text %q", code, out, gotText)
	}
	code, out := call(`{"webhook_url":"` + hook.URL + `/off"}`)
	if code != http.StatusBadGateway || !strings.Contains(out["error"].(string), "not registered") {
		t.Fatalf("inactive webhook should surface n8n's answer, got %d %v", code, out)
	}

	// Unsaved form values win; what the body leaves out comes from settings.
	st.UpdateSettings(func(s *models.SystemSettings) {
		s.AlertWebhookURL, s.AlertWebhookSecret, s.AlertZaloGroupID = hook.URL+"/ok", "saved-secret", "111"
	})
	if code, _ := call(`{"webhook_url":"` + hook.URL + `/ok","secret":"form-secret","zalo_group_id":"222"}`); code != http.StatusOK || gotSecret != "form-secret" || gotGroup != "222" {
		t.Fatalf("form values not used: secret %q group %q", gotSecret, gotGroup)
	}
	gotText = ""
	if code, out := call(`{}`); code != http.StatusOK || gotText == "" || gotSecret != "saved-secret" || gotGroup != "111" {
		t.Fatalf("saved target not used: %d %v secret %q group %q", code, out, gotSecret, gotGroup)
	}
}
