package store_test

import (
	"path/filepath"
	"testing"

	"music-orchestrator-be/internal/config"
	"music-orchestrator-be/internal/store"
)

// The display name belongs to the dashboard: the phone reconnecting with a
// new iPhone name updates Name only, and a restart keeps both.
func TestDisplayNameSurvivesReconnectAndRestart(t *testing.T) {
	cfg := &config.Config{DefaultDeviceTok: "tok", DefaultAdminUser: "admin", DefaultAdminPass: "admin123",
		DataFile: filepath.Join(t.TempDir(), "state.json")}
	st, err := store.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	st.UpsertDevice("ip1", "iPhone", "iOS 17", "")

	dev, ok := st.SetDeviceDisplayName("ip1", "Máy 01")
	if !ok || dev.DisplayName != "Máy 01" || dev.Name != "iPhone" {
		t.Fatalf("rename: ok=%v device=%+v", ok, dev)
	}
	if _, ok := st.SetDeviceDisplayName("gone", "X"); ok {
		t.Fatalf("renaming an unknown phone reported ok")
	}

	st.UpsertDevice("ip1", "iPhone của Tuấn", "iOS 17", "") // renamed in iOS Settings
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	again, err := store.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = again.Close() })
	got, _ := again.GetDevice("ip1")
	if got.DisplayName != "Máy 01" || got.Name != "iPhone của Tuấn" {
		t.Fatalf("after reconnect and restart: display=%q name=%q", got.DisplayName, got.Name)
	}

	cleared, _ := again.SetDeviceDisplayName("ip1", "")
	if cleared.DisplayName != "" || cleared.Label() != "iPhone của Tuấn" {
		t.Fatalf("cleared: %+v", cleared)
	}
}
