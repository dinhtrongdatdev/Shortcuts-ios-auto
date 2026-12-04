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
	t.Cleanup(func() { _ = st.Close() })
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

func TestUpdateSettingsAutoStart(t *testing.T) {
	st, err := store.New(&config.Config{
		DefaultDeviceTok: "tok", DefaultAdminUser: "admin", DefaultAdminPass: "admin123",
		DataFile: filepath.Join(t.TempDir(), "state.json"), QuietStartHour: 1, QuietEndHour: 7, DefaultPollSec: 6,
	})
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	h := &Handler{store: st}
	put := func(body string) {
		t.Helper()
		rec := httptest.NewRecorder()
		h.UpdateSettings(rec, httptest.NewRequest(http.MethodPut, "/api/v1/admin/settings", strings.NewReader(body)))
		if rec.Code != http.StatusOK {
			t.Fatalf("PUT %s -> %d %s", body, rec.Code, rec.Body.String())
		}
	}

	put(`{"auto_start_devices":true}`)
	got := st.GetSettings()
	if !got.AutoStartDevices || got.QuietStartHour != 1 || got.QuietEndHour != 7 || got.DefaultPollSec != 6 {
		t.Fatalf("auto_start_devices update changed other fields: %+v", got)
	}
	put(`{"random_album_order":true}`)
	if !st.GetSettings().AutoStartDevices {
		t.Fatalf("auto_start_devices left out but was reset")
	}
	put(`{"auto_start_devices":false}`)
	if st.GetSettings().AutoStartDevices {
		t.Fatalf("auto_start_devices could not be turned off")
	}
}
