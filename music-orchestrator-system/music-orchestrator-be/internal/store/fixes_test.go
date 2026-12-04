package store_test

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"music-orchestrator-be/internal/config"
	"music-orchestrator-be/internal/models"
	"music-orchestrator-be/internal/store"
)

// Frequent updates are batched, but nothing is lost: Close writes what is
// pending, and admin changes are on disk at once.
func TestBatchedSavesAreFlushedOnClose(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	cfg := &config.Config{DefaultDeviceTok: "tok", DefaultAdminUser: "admin", DefaultAdminPass: "admin123", DataFile: path}
	st, err := store.New(cfg)
	if err != nil {
		t.Fatal(err)
	}

	st.UpdateSettings(func(s *models.SystemSettings) { s.DefaultPollSec = 17 })
	raw, _ := os.ReadFile(path)
	if !strings.Contains(string(raw), `"default_poll_sec": 17`) {
		t.Fatalf("settings should be written at once")
	}

	st.UpsertDevice("ip1", "iPhone", "iOS", "")
	st.UpdateDeviceProgress("ip1", func(d *models.Device) { d.CurrentState = "Playing Track 1/2" })
	st.AddTelemetry(models.TelemetryLog{ID: "tel-batched", Action: "ALBUM_COMPLETED"})
	if err := st.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	again, err := store.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = again.Close() })
	found := false
	for _, l := range again.ListTelemetry(0) {
		if l.ID == "tel-batched" {
			found = true
		}
	}
	if _, ok := again.GetDevice("ip1"); !ok || !found {
		t.Fatalf("batched device/telemetry lost: device=%v telemetry=%v", ok, found)
	}
}

// The device token is fixed: a token rotated by an older version and saved
// in state.json is replaced by the configured one on start.
func TestDeviceTokenIsAlwaysTheConfiguredOne(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	cfg := &config.Config{DefaultDeviceTok: "dev-token-2026-change-me", DefaultAdminUser: "admin", DefaultAdminPass: "admin123", DataFile: path}
	st, err := store.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	st.UpdateSettings(func(s *models.SystemSettings) { s.DeviceAPIToken = "mo_dev_rotated" })
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	again, err := store.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = again.Close() })
	if got := again.GetSettings().DeviceAPIToken; got != "dev-token-2026-change-me" {
		t.Fatalf("device token after restart = %q, want the configured one", got)
	}
}

// Only the newest 200 log lines are kept, also from an older state.json
// that kept up to 1000.
func TestTelemetryKeepsNewest200(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	cfg := &config.Config{DefaultDeviceTok: "tok", DefaultAdminUser: "admin", DefaultAdminPass: "admin123", DataFile: path}
	st, err := store.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 250; i++ {
		st.AddTelemetry(models.TelemetryLog{ID: fmt.Sprintf("t%d", i), Action: "X"})
	}
	logs := st.ListTelemetry(0)
	if len(logs) != store.MaxTelemetry || logs[0].ID != "t249" || logs[len(logs)-1].ID != "t50" {
		t.Fatalf("kept %d lines, first %s, last %s; want 200 lines t249..t50", len(logs), logs[0].ID, logs[len(logs)-1].ID)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	// A state.json written by an older version with 1000 lines.
	raw, _ := os.ReadFile(path)
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	old := make([]map[string]any, 1000)
	for i := range old {
		old[i] = map[string]any{"id": fmt.Sprintf("old%d", i), "action": "X"}
	}
	doc["telemetry"] = old
	raw, _ = json.Marshal(doc)
	if err := os.WriteFile(path, raw, 0644); err != nil {
		t.Fatal(err)
	}
	again, err := store.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = again.Close() })
	logs = again.ListTelemetry(0)
	if len(logs) != store.MaxTelemetry || logs[0].ID != "old0" {
		t.Fatalf("after loading 1000 old lines kept %d, first %s; want 200 from old0", len(logs), logs[0].ID)
	}
}

// A drop does not touch worker_running (the scheduler owns it), and coming
// back clears "Offline".
func TestReconnectClearsOffline(t *testing.T) {
	st := newRandomStore(t, false)
	st.UpsertDevice("run", "run", "iOS", "")
	st.UpsertDevice("idle", "idle", "iOS", "")
	st.UpdateDeviceProgress("run", func(d *models.Device) { d.WorkerRunning = true })

	for _, id := range []string{"run", "idle"} {
		st.SetDeviceOnline(id, false)
	}
	if d, _ := st.GetDevice("run"); !d.WorkerRunning || d.CurrentState != "Offline" {
		t.Fatalf("after a drop: worker_running=%v state=%q", d.WorkerRunning, d.CurrentState)
	}

	for _, id := range []string{"run", "idle"} {
		st.SetDeviceOnline(id, true)
	}
	if d, _ := st.GetDevice("run"); d.CurrentState != "Đã kết nối lại" {
		t.Fatalf("running device back online: state=%q", d.CurrentState)
	}
	if d, _ := st.GetDevice("idle"); d.CurrentState != "Idle" {
		t.Fatalf("idle device back online: state=%q", d.CurrentState)
	}

	// A pong on a device that is already online keeps the worker's state.
	st.UpdateDeviceProgress("run", func(d *models.Device) { d.CurrentState = "Playing Track 2/5" })
	st.SetDeviceOnline("run", true)
	if d, _ := st.GetDevice("run"); d.CurrentState != "Playing Track 2/5" {
		t.Fatalf("pong overwrote the state: %q", d.CurrentState)
	}
}

func newRandomStore(t *testing.T, random bool) *store.Store {
	t.Helper()
	st, err := store.New(&config.Config{
		DefaultDeviceTok: "tok", DefaultAdminUser: "admin", DefaultAdminPass: "admin123",
		DataFile: filepath.Join(t.TempDir(), "state.json"),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	st.UpdateSettings(func(s *models.SystemSettings) { s.RandomAlbumOrder = random })
	return st
}

// Replacing the list used to send every device to album 1 at once (159 of
// 275 opens on one album in the 200-phone run).
func TestReplaceSpreadsDevicesWithRandomOrder(t *testing.T) {
	st := newRandomStore(t, true)
	st.SetCatalog(items("a", "b", "c", "d", "e", "f", "g", "h"), true)
	ids := []string{"p1", "p2", "p3", "p4", "p5", "p6", "p7", "p8"}
	for _, id := range ids {
		st.UpsertDevice(id, id, "iOS", "")
		st.UpdateDeviceProgress(id, func(d *models.Device) { d.WorkerRunning = true })
	}
	for round := 0; round < 20; round++ {
		st.SetCatalog(items("n1", "n2", "n3", "n4", "n5", "n6", "n7", "n8"), true)
		seen := map[int]string{}
		for _, id := range ids {
			idx := albumIdx(t, st, id)
			if idx < 0 || idx >= 8 {
				t.Fatalf("round %d: %s placed at %d", round, id, idx)
			}
			if other, dup := seen[idx]; dup {
				t.Fatalf("round %d: %s and %s both placed on album %d", round, other, id, idx)
			}
			seen[idx] = id
		}
	}

	plain := newRandomStore(t, false)
	plain.SetCatalog(items("a", "b"), true)
	plain.UpsertDevice("p1", "p1", "iOS", "")
	plain.UpdateDeviceProgress("p1", func(d *models.Device) { d.CurrentAlbumIdx = 1 })
	plain.SetCatalog(items("x", "y"), true)
	if got := albumIdx(t, plain, "p1"); got != 0 {
		t.Fatalf("without random order a replace starts at album 0, got %d", got)
	}
}

// A worker that read the list just before it was replaced must not write
// its old position back (the album was then played twice in a row).
func TestPointAtAlbumIgnoresAlbumsNoLongerListed(t *testing.T) {
	st := newRandomStore(t, false)
	st.SetCatalog(items("a", "b", "c"), true)
	st.UpsertDevice("p1", "p1", "iOS", "")

	st.PointAtAlbum("p1", "c")
	if got := albumIdx(t, st, "p1"); got != 2 {
		t.Fatalf("pointing at c: got %d, want 2", got)
	}
	st.SetCatalog(items("x", "y", "z"), true) // resets p1 to 0
	st.PointAtAlbum("p1", "c")                // stale worker, album gone
	if got := albumIdx(t, st, "p1"); got != 0 {
		t.Fatalf("stale album must not move the device, got %d", got)
	}
}

func TestRecordAlbumFailureSkipsOnThird(t *testing.T) {
	st := newRandomStore(t, false)
	st.SetCatalog(items("a", "b", "c"), true)
	st.UpsertDevice("p1", "p1", "iOS", "")
	st.UpdateDeviceProgress("p1", func(d *models.Device) { d.CurrentAlbumIdx = 2 })
	if st.RecordAlbumFailure("p1") || st.RecordAlbumFailure("p1") {
		t.Fatalf("skipped before the third failure")
	}
	if !st.RecordAlbumFailure("p1") {
		t.Fatalf("third failure should skip")
	}
	d, _ := st.GetDevice("p1")
	if d.CurrentAlbumIdx != 0 || d.ConsecutiveFails != 0 || d.CurrentState != "WatchdogSkippedAlbum" {
		t.Fatalf("after skip: %+v", d)
	}
}

func withLinks(ids ...string) []models.MediaItem {
	out := make([]models.MediaItem, len(ids))
	for i, id := range ids {
		// "old-a" and "new-a" share the link of album "a".
		link := id[strings.Index(id, "-")+1:]
		out[i] = models.MediaItem{ID: id, Platform: models.PlatformSpotify, Title: id, AlbumURL: "https://open.spotify.com/album/" + link}
	}
	return out
}

// A new list that still holds the album a phone is on (same link, new ID,
// as TXT imports do) must not hand that album back to it (seen as the same
// album opened twice in a row, and 6 retries in a row for a failing one).
func TestReplaceNeverHandsBackTheCurrentAlbum(t *testing.T) {
	st := newRandomStore(t, true)
	st.UpsertDevice("p1", "p1", "iOS", "")
	st.UpdateDeviceProgress("p1", func(d *models.Device) { d.WorkerRunning = true })
	newList := withLinks("new-x", "new-a", "new-y", "new-z")
	for round := 0; round < 60; round++ {
		st.SetCatalog(withLinks("old-a", "old-b", "old-c"), true)
		st.UpdateDeviceProgress("p1", func(d *models.Device) { d.CurrentAlbumIdx = 0 }) // on album "a"
		st.SetCatalog(newList, true)
		if got := albumIdx(t, st, "p1"); got == 1 {
			t.Fatalf("round %d: placed back on album a (new-a) right after the swap", round)
		}
	}
}

func TestAdvanceAlbumMatchesByLink(t *testing.T) {
	st := newRandomStore(t, false)
	st.SetCatalog(withLinks("new-x", "new-a", "new-y"), true)
	st.UpsertDevice("p1", "p1", "iOS", "")
	// The album was started from the old list: its ID is gone, its link is not.
	st.AdvanceAlbum("p1", models.MediaItem{ID: "old-a", AlbumURL: "https://open.spotify.com/album/a"}, nil)
	if got := albumIdx(t, st, "p1"); got != 2 {
		t.Fatalf("after album a (index 1 by link) want index 2, got %d", got)
	}

	rnd := newRandomStore(t, true)
	rnd.SetCatalog(withLinks("new-x", "new-a"), true)
	rnd.UpsertDevice("p1", "p1", "iOS", "")
	for i := 0; i < 30; i++ {
		rnd.AdvanceAlbum("p1", models.MediaItem{ID: "old-a", AlbumURL: "https://open.spotify.com/album/a"}, rand.New(rand.NewSource(int64(i))))
		if got := albumIdx(t, rnd, "p1"); got != 0 {
			t.Fatalf("random order picked album a again right after it (got %d)", got)
		}
	}
}
