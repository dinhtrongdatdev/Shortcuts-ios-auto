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

	put(`{"default_poll_sec":10}`)
	got := st.GetSettings()
	if got.DefaultPollSec != 10 || got.RandomAlbumOrder || got.AutoStartDevices {
		t.Fatalf("poll update wrong or changed other fields: %+v", got)
	}

	put(`{"default_poll_sec":99}`)
	if got = st.GetSettings(); got.DefaultPollSec != 10 {
		t.Fatalf("out-of-range poll should be ignored, got %d", got.DefaultPollSec)
	}

	put(`{"random_album_order":true}`)
	got = st.GetSettings()
	if !got.RandomAlbumOrder {
		t.Fatalf("random_album_order not applied")
	}
	if got.DefaultPollSec != 10 {
		t.Fatalf("random_album_order update changed the poll interval: %+v", got)
	}

	// Fields of removed features (quiet hours, Voice Control) from an old
	// dashboard are ignored, not rejected.
	put(`{"quiet_start_hour":1,"quiet_end_hour":7,"voice_control_sleep":true}`)
	if got = st.GetSettings(); !got.RandomAlbumOrder || got.DefaultPollSec != 10 {
		t.Fatalf("settings left out were reset: %+v", got)
	}
}

func TestUpdateSettingsAutoStart(t *testing.T) {
	st, err := store.New(&config.Config{
		DefaultDeviceTok: "tok", DefaultAdminUser: "admin", DefaultAdminPass: "admin123",
		DataFile: filepath.Join(t.TempDir(), "state.json"), DefaultPollSec: 6,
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
	if !got.AutoStartDevices || got.DefaultPollSec != 6 {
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
