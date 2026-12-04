package api

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"music-orchestrator-be/internal/config"
	"music-orchestrator-be/internal/store"
)

func TestUpdateSettingsKeepsFieldsLeftOut(t *testing.T) {
	st, err := store.New(&config.Config{
		DefaultDeviceTok: "tok",
		DefaultAdminUser: "admin",
		DefaultAdminPass: "admin123",
		DataFile:         filepath.Join(t.TempDir(), "state.json"),
		QuietStartHour:   1,
		QuietEndHour:     7,
		DefaultPollSec:   6,
	})
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	h := &Handler{store: st}

	put := func(body string) {
		t.Helper()
		rec := httptest.NewRecorder()
		h.UpdateSettings(rec, httptest.NewRequest(http.MethodPut, "/api/v1/admin/settings", strings.NewReader(body)))
		if rec.Code != http.StatusOK {
			t.Fatalf("PUT %s -> %d %s", body, rec.Code, rec.Body.String())
		}
	}

	put(`{"voice_control_sleep":true}`)
	got := st.GetSettings()
	if got.QuietStartHour != 1 || got.QuietEndHour != 7 || got.DefaultPollSec != 6 || !got.VoiceControlSleep {
		t.Fatalf("partial update changed other fields: %+v", got)
	}

	put(`{"quiet_start_hour":0,"default_poll_sec":99}`)
	got = st.GetSettings()
	if got.QuietStartHour != 0 || got.QuietEndHour != 7 {
		t.Fatalf("explicit 0 for quiet_start_hour not applied: %+v", got)
	}
	if got.DefaultPollSec != 6 {
		t.Fatalf("out-of-range poll should be ignored, got %d", got.DefaultPollSec)
	}
	if !got.VoiceControlSleep {
		t.Fatalf("voice_control_sleep left out but was reset")
	}

	put(`{"random_album_order":true}`)
	got = st.GetSettings()
	if !got.RandomAlbumOrder {
		t.Fatalf("random_album_order not applied")
	}
	if got.QuietStartHour != 0 || got.QuietEndHour != 7 || got.DefaultPollSec != 6 || !got.VoiceControlSleep {
		t.Fatalf("random_album_order update changed other fields: %+v", got)
	}

	put(`{"quiet_end_hour":8}`)
	if got = st.GetSettings(); !got.RandomAlbumOrder {
		t.Fatalf("random_album_order left out but was reset")
	}
}

func TestUpdateSettingsSyncAndAutoStart(t *testing.T) {
	st, err := store.New(&config.Config{
		DefaultDeviceTok: "tok", DefaultAdminUser: "admin", DefaultAdminPass: "admin123",
		DataFile: filepath.Join(t.TempDir(), "state.json"), QuietStartHour: 1, QuietEndHour: 7, DefaultPollSec: 6,
	})
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	h := &Handler{store: st}
	put := func(body string) int {
		t.Helper()
		rec := httptest.NewRecorder()
		h.UpdateSettings(rec, httptest.NewRequest(http.MethodPut, "/api/v1/admin/settings", strings.NewReader(body)))
		return rec.Code
	}

	for body, why := range map[string]string{
		`{"sync_interval_min":30}`:                                  "interval without a URL",
		`{"sync_url":"ftp://x/list.txt","sync_interval_min":30}`:    "non-http URL",
		`{"sync_url":"https://x/l.txt","sync_interval_min":2}`:      "interval below 5 minutes",
		`{"sync_url":"https://x/l.txt","sync_format":"csv"}`:        "unknown format",
		`{"sync_preset":{"min_listen_sec":90,"max_listen_sec":10}}`: "inverted preset range",
	} {
		if code := put(body); code != http.StatusBadRequest {
			t.Fatalf("%s: status %d, want 400", why, code)
		}
	}
	if got := st.GetSettings(); got.SyncIntervalMin != 0 || got.SyncURL != "" || got.QuietStartHour != 1 {
		t.Fatalf("rejected requests changed settings: %+v", got)
	}

	if code := put(`{"auto_start_devices":true,"sync_url":" https://x/l.txt ","sync_format":"TXT","sync_interval_min":30,
		"sync_preset":{"min_tracks":2,"max_tracks":3}}`); code != http.StatusOK {
		t.Fatalf("valid sync settings refused: %d", code)
	}
	got := st.GetSettings()
	if !got.AutoStartDevices || got.SyncURL != "https://x/l.txt" || got.SyncFormat != "txt" || got.SyncIntervalMin != 30 ||
		got.SyncPreset == nil || *got.SyncPreset.MaxTracks != 3 || got.QuietEndHour != 7 {
		t.Fatalf("sync settings not stored as given: %+v", got)
	}

	put(`{"random_album_order":true}`)
	if got = st.GetSettings(); got.SyncPreset == nil || got.SyncIntervalMin != 30 || !got.AutoStartDevices {
		t.Fatalf("unrelated update changed sync settings: %+v", got)
	}
	put(`{"sync_preset":null,"sync_interval_min":0}`)
	if got = st.GetSettings(); got.SyncPreset != nil || got.SyncIntervalMin != 0 || got.SyncURL != "https://x/l.txt" {
		t.Fatalf("null should clear the preset and 0 turn sync off: %+v", got)
	}
}
