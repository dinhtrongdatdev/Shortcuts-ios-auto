package api

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"music-orchestrator-be/internal/config"
	"music-orchestrator-be/internal/models"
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

	put(`{"alert_on_recovery":true}`)
	got = st.GetSettings()
	if !got.AlertOnRecovery || got.DefaultPollSec != 10 {
		t.Fatalf("alert_on_recovery update wrong or changed the poll interval: %+v", got)
	}

	// Fields of removed features (quiet hours, Voice Control) from an old
	// dashboard are ignored, not rejected.
	put(`{"quiet_start_hour":1,"quiet_end_hour":7,"voice_control_sleep":true}`)
	if got = st.GetSettings(); !got.AlertOnRecovery || got.DefaultPollSec != 10 {
		t.Fatalf("settings left out were reset: %+v", got)
	}
}

// Random album order and auto start are always on: the server pins them,
// and an old dashboard sending them off changes nothing. The device token
// never reaches the dashboard.
func TestAlwaysOnSettingsAndHiddenToken(t *testing.T) {
	st, err := store.New(&config.Config{
		DefaultDeviceTok: "tok", DefaultAdminUser: "admin", DefaultAdminPass: "admin123",
		DataFile: filepath.Join(t.TempDir(), "state.json"), DefaultPollSec: 6,
	})
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	st.UpdateSettings(func(s *models.SystemSettings) { s.PinAlwaysOn() }) // as main does
	h := &Handler{store: st}
	put := func(body string) string {
		t.Helper()
		rec := httptest.NewRecorder()
		h.UpdateSettings(rec, httptest.NewRequest(http.MethodPut, "/api/v1/admin/settings", strings.NewReader(body)))
		if rec.Code != http.StatusOK {
			t.Fatalf("PUT %s -> %d %s", body, rec.Code, rec.Body.String())
		}
		return rec.Body.String()
	}

	body := put(`{"auto_start_devices":false,"random_album_order":false,"default_poll_sec":8}`)
	got := st.GetSettings()
	if !got.AutoStartDevices || !got.RandomAlbumOrder || got.DefaultPollSec != 8 {
		t.Fatalf("always-on settings turned off, or the poll interval not saved: %+v", got)
	}
	if strings.Contains(body, `"tok"`) || strings.Contains(body, "device_api_token") {
		t.Fatalf("PUT answer carries the device token: %s", body)
	}

	rec := httptest.NewRecorder()
	h.GetAdminProfileAndSettings(rec, httptest.NewRequest(http.MethodGet, "/api/v1/admin/settings", nil))
	if strings.Contains(rec.Body.String(), "device_api_token") {
		t.Fatalf("GET settings carries the device token: %s", rec.Body.String())
	}
	if st.GetSettings().DeviceAPIToken != "tok" {
		t.Fatalf("hiding the token from the dashboard changed it")
	}
}

func TestDashboardPauseIsRemembered(t *testing.T) {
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
	st.UpsertDevice("ip1", "iPhone", "iOS-16", "")
	st.SetDeviceClient("ip1", "4.3", models.ClientCaps{Ack: true, Playback: true})
	h := &Handler{store: st}
	paused := func() bool {
		d, _ := st.GetDevice("ip1")
		return !d.ManualPauseAt.IsZero()
	}

	h.noteManualPlayback("ip1", models.ActionPause)
	if !paused() {
		t.Fatalf("pause not remembered")
	}
	h.noteManualPlayback("ip1", models.ActionNext)
	if !paused() {
		t.Fatalf("next cleared the pause")
	}
	h.noteManualPlayback("ip1", models.ActionPlay)
	if paused() {
		t.Fatalf("play did not clear the pause")
	}

	// A toggle pauses only when the phone reports music playing.
	h.noteManualPlayback("ip1", models.ActionPlayPause)
	if paused() {
		t.Fatalf("toggle with unknown state counted as a pause")
	}
	st.SetPlaybackState("ip1", models.PlaybackPlaying, time.Now())
	h.noteManualPlayback("ip1", models.ActionPlayPause)
	if !paused() {
		t.Fatalf("toggle while playing not remembered as a pause")
	}
}
