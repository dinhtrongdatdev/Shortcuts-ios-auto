package scheduler

import (
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"music-orchestrator-be/internal/config"
	"music-orchestrator-be/internal/models"
	"music-orchestrator-be/internal/store"
	"music-orchestrator-be/internal/ws"
)

const testUnit = 5 * time.Millisecond

type harness struct {
	t      *testing.T
	store  *store.Store
	hub    *ws.Hub
	engine *Engine
	srv    *httptest.Server
}

func newHarness(t *testing.T, catalog []models.MediaItem) *harness {
	t.Helper()
	st, err := store.New(&config.Config{
		DefaultDeviceTok: "tok",
		DefaultAdminUser: "admin",
		DefaultAdminPass: "admin123",
		DataFile:         filepath.Join(t.TempDir(), "state.json"),
		DefaultPollSec:   6,
		SessionTTLHours:  1,
	})
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	st.SetCatalog(catalog, true)
	hub := ws.NewHub(st)
	eng := NewEngine(st, hub)
	eng.unit = testUnit
	hub.OnDeviceConnected = eng.AutoStartOnConnect // as in main.go
	srv := httptest.NewServer(httpHandler(hub))
	t.Cleanup(srv.Close)
	// Runs before srv.Close and the TempDir removal: stop workers and give
	// them a moment to finish their last state.json write.
	t.Cleanup(func() {
		eng.StopAll()
		time.Sleep(50 * time.Millisecond)
	})
	return &harness{t: t, store: st, hub: hub, engine: eng, srv: srv}
}

// fakeDevice plays the iOS app: it reads commands and optionally ACKs them
// and sends Shortcuts heartbeats.
type fakeDevice struct {
	conn *websocket.Conn
	mu   sync.Mutex
	cmds []models.CommandPayload
	ack  bool
	beat bool
	done chan struct{}
}

func (h *harness) connect(id, caps string, ack, beat bool) *fakeDevice {
	h.t.Helper()
	url := "ws" + strings.TrimPrefix(h.srv.URL, "http") + "/ws?device_id=" + id + "&name=test&os=iOS-18&app_ver=4.0&caps=" + caps
	conn, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		h.t.Fatalf("dial: %v", err)
	}
	d := &fakeDevice{conn: conn, ack: ack, done: make(chan struct{})}
	d.setBeat(beat)
	h.t.Cleanup(func() { close(d.done); _ = conn.Close() })
	waitFor(h.t, "device online", func() bool { return h.hub.IsOnline(id) })

	go func() {
		for {
			_, raw, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var cmd models.CommandPayload
			if json.Unmarshal(raw, &cmd) != nil {
				continue
			}
			d.mu.Lock()
			d.cmds = append(d.cmds, cmd)
			ack := d.ack
			d.mu.Unlock()
			if ack && cmd.Action != models.ActionStop {
				d.send(map[string]any{
					"type": "ack", "task_id": cmd.TaskID, "platform": cmd.Platform,
					"action": "ACK_" + strings.ToUpper(string(cmd.Action)), "status": "OK",
				})
			}
		}
	}()
	go func() {
		tick := time.NewTicker(10 * testUnit)
		defer tick.Stop()
		for {
			select {
			case <-d.done:
				return
			case <-tick.C:
				d.mu.Lock()
				beat := d.beat
				d.mu.Unlock()
				if beat {
					d.send(map[string]any{"type": "heartbeat"})
				}
			}
		}
	}()
	return d
}

func (d *fakeDevice) setBeat(on bool) {
	d.mu.Lock()
	d.beat = on
	d.mu.Unlock()
}

func (d *fakeDevice) send(v any) {
	d.mu.Lock()
	defer d.mu.Unlock()
	_ = d.conn.WriteJSON(v)
}

func (d *fakeDevice) commands() []models.CommandPayload {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]models.CommandPayload(nil), d.cmds...)
}

func (d *fakeDevice) count(action models.ActionType) int {
	n := 0
	for _, c := range d.commands() {
		if c.Action == action {
			n++
		}
	}
	return n
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func hasTelemetry(st *store.Store, action string) bool {
	for _, l := range st.ListTelemetry(0) {
		if l.Action == action {
			return true
		}
	}
	return false
}

func fastItem(id string, p models.Platform) models.MediaItem {
	zero := 0.0
	return models.MediaItem{
		ID: id, Platform: p, Title: id, AlbumURL: "https://example.com/" + id,
		Rule: models.PlaybackRule{
			MinListenSec: 1, MaxListenSec: 1,
			MinTracks: 2, MaxTracks: 2,
			SwitchDelayMinSec: 1, SwitchDelayMaxSec: 1,
			FullListenProb: &zero,
		},
	}
}

func TestEngineWaitsForAckAndCyclesAlbums(t *testing.T) {
	h := newHarness(t, []models.MediaItem{
		fastItem("a1", models.PlatformAmazonMusic),
		fastItem("a2", models.PlatformYouTube),
	})
	dev := h.connect("ip1", "ack,heartbeat", true, true)
	h.store.UpdateSettings(func(st *models.SystemSettings) { st.DefaultPollSec = 9 })

	if err := h.engine.StartDeviceWorker("ip1"); err != nil {
		t.Fatalf("start: %v", err)
	}
	waitFor(t, "third open_url", func() bool { return dev.count(models.ActionOpenURL) >= 3 })
	h.engine.StopDeviceWorker("ip1")

	cmds := dev.commands()
	if cmds[0].Action != models.ActionOpenURL || cmds[0].URL != "https://example.com/a1" {
		t.Fatalf("first command = %+v, want open_url a1", cmds[0])
	}
	// 2 tracks per album: open, next, open, next, open
	want := []models.ActionType{models.ActionOpenURL, models.ActionNext, models.ActionOpenURL, models.ActionNext, models.ActionOpenURL}
	for i, a := range want {
		if cmds[i].Action != a {
			t.Fatalf("command %d = %s, want %s (all: %+v)", i, cmds[i].Action, a, cmds)
		}
	}
	for _, c := range cmds {
		if c.NextPollSec != 9 {
			t.Fatalf("%s sent next_poll_sec=%d, want the dashboard value 9", c.Action, c.NextPollSec)
		}
	}
	seen := map[string]bool{}
	for _, c := range cmds {
		if seen[c.TaskID] {
			t.Fatalf("task id %s reused; ACKs could match the wrong command", c.TaskID)
		}
		seen[c.TaskID] = true
	}
	// ACKs update the device row; they are no longer logged one by one.
	if !hasTelemetry(h.store, "ALBUM_COMPLETED") || hasTelemetry(h.store, "ACK_OPEN_URL") {
		t.Fatalf("want ALBUM_COMPLETED logged and no per-command ACK lines")
	}
	d, _ := h.store.GetDevice("ip1")
	if !d.SupportsAck || d.ClientVersion != "4.0" || d.LastAckAction == "" {
		t.Fatalf("device ack info not recorded: %+v", d)
	}
}

// Amazon Music albums go out as the app's own link, which plays the album;
// a Play after it would go to the app that played last (Apple Music after a
// switch), so the album gets none. Spotify after it still gets its Play.
func TestEngineOpensAmazonAlbumsInTheApp(t *testing.T) {
	az := fastItem("az", models.PlatformAmazonMusic)
	az.AlbumURL = "https://www.amazon.com/music/player/albums/B08XYZ123"
	h := newHarness(t, []models.MediaItem{az, fastItem("sp", models.PlatformSpotify)})
	dev := h.connect("ip1", "ack,heartbeat,playback", true, true)

	if err := h.engine.StartDeviceWorker("ip1"); err != nil {
		t.Fatalf("start: %v", err)
	}
	waitFor(t, "Spotify's play", func() bool { return dev.count(models.ActionPlay) >= 1 })
	h.engine.StopDeviceWorker("ip1")

	opened := false
	for _, c := range dev.commands() {
		if c.Platform != models.PlatformAmazonMusic {
			continue
		}
		switch c.Action {
		case models.ActionOpenURL:
			opened = true
			if want := "amznmp3://albums/B08XYZ123?do=play"; c.URL != want {
				t.Fatalf("open_url sent %q, want the app link %q", c.URL, want)
			}
		case models.ActionPlay:
			t.Fatalf("Amazon album got a Play after its app link")
		}
	}
	if !opened {
		t.Fatalf("Amazon album never opened")
	}
}

func TestEngineRandomAlbumOrderAvoidsImmediateRepeat(t *testing.T) {
	h := newHarness(t, []models.MediaItem{
		fastItem("am", models.PlatformAppleMusic),
		fastItem("az", models.PlatformAmazonMusic),
		fastItem("sp", models.PlatformSpotify),
	})
	h.store.UpdateSettings(func(st *models.SystemSettings) { st.RandomAlbumOrder = true })
	dev := h.connect("ip1", "ack,heartbeat", true, true)

	if err := h.engine.StartDeviceWorker("ip1"); err != nil {
		t.Fatalf("start: %v", err)
	}
	waitFor(t, "7 open_url (6 transitions)", func() bool { return dev.count(models.ActionOpenURL) >= 7 })
	h.engine.StopDeviceWorker("ip1")

	var urls []string
	for _, c := range dev.commands() {
		if c.Action == models.ActionOpenURL {
			urls = append(urls, c.URL)
		}
	}
	for i := 1; i < len(urls); i++ {
		if urls[i] == urls[i-1] {
			t.Fatalf("album opened twice in a row at %d: %v", i, urls)
		}
	}
}

func TestEngineRandomOrderSpreadsDevicesAtStart(t *testing.T) {
	h := newHarness(t, []models.MediaItem{
		fastItem("am", models.PlatformAppleMusic),
		fastItem("az", models.PlatformAmazonMusic),
		fastItem("sp", models.PlatformSpotify),
	})
	h.store.UpdateSettings(func(st *models.SystemSettings) { st.RandomAlbumOrder = true })
	d1 := h.connect("ip1", "ack,heartbeat", true, true)
	d2 := h.connect("ip2", "ack,heartbeat", true, true)

	if n := h.engine.StartAllOnline(); n != 2 {
		t.Fatalf("started %d workers, want 2", n)
	}
	waitFor(t, "first open_url on both devices", func() bool {
		return d1.count(models.ActionOpenURL) >= 1 && d2.count(models.ActionOpenURL) >= 1
	})
	h.engine.StopAll()

	first := func(d *fakeDevice) string {
		for _, c := range d.commands() {
			if c.Action == models.ActionOpenURL {
				return c.URL
			}
		}
		return ""
	}
	if a, b := first(d1), first(d2); a == b {
		t.Fatalf("both devices started on the same album %s", a)
	}
}

func TestEngineNoAckTriggersWatchdogSkip(t *testing.T) {
	h := newHarness(t, []models.MediaItem{
		fastItem("a1", models.PlatformAppleMusic),
		fastItem("a2", models.PlatformAppleMusic),
	})
	dev := h.connect("ip1", "ack", false, true) // polls, but never ACKs

	if err := h.engine.StartDeviceWorker("ip1"); err != nil {
		t.Fatalf("start: %v", err)
	}
	waitFor(t, "4 open_url attempts", func() bool { return dev.count(models.ActionOpenURL) >= 4 })
	h.engine.StopDeviceWorker("ip1")

	cmds := dev.commands()
	for i := 0; i < 3; i++ {
		if !strings.HasSuffix(cmds[i].URL, "/a1") {
			t.Fatalf("attempt %d opened %s, want a1", i, cmds[i].URL)
		}
	}
	if !strings.HasSuffix(cmds[3].URL, "/a2") {
		t.Fatalf("after 3 failures the watchdog should skip to a2, got %s", cmds[3].URL)
	}
	if dev.count(models.ActionNext) != 0 {
		t.Fatalf("no track should start without an ACK")
	}
	if !hasTelemetry(h.store, "NO_ACK") {
		t.Fatalf("missing NO_ACK telemetry")
	}
}

func TestEngineHoldsWhileShortcutStalled(t *testing.T) {
	h := newHarness(t, []models.MediaItem{fastItem("a1", models.PlatformSpotify)})
	dev := h.connect("ip1", "ack", true, false) // Shortcuts not polling yet

	if err := h.engine.StartDeviceWorker("ip1"); err != nil {
		t.Fatalf("start: %v", err)
	}
	waitFor(t, "SHORTCUT_STALLED", func() bool { return hasTelemetry(h.store, "SHORTCUT_STALLED") })
	time.Sleep(20 * testUnit)
	if n := len(dev.commands()); n != 0 {
		t.Fatalf("sent %d commands while Shortcuts was not polling", n)
	}

	dev.setBeat(true)
	waitFor(t, "open_url after resume", func() bool { return dev.count(models.ActionOpenURL) >= 1 })
	h.engine.StopDeviceWorker("ip1")
	if !hasTelemetry(h.store, "SHORTCUT_RESUMED") {
		t.Fatalf("missing SHORTCUT_RESUMED telemetry")
	}
}

func TestEngineLegacyClientRunsWithoutAck(t *testing.T) {
	h := newHarness(t, []models.MediaItem{fastItem("a1", models.PlatformAppleMusic)})
	dev := h.connect("old", "", false, false) // v3 app: no caps, no ACK, no heartbeat

	if err := h.engine.StartDeviceWorker("old"); err != nil {
		t.Fatalf("start: %v", err)
	}
	waitFor(t, "second open_url", func() bool { return dev.count(models.ActionOpenURL) >= 2 })
	h.engine.StopDeviceWorker("old")
	if dev.count(models.ActionNext) < 1 {
		t.Fatalf("legacy client should get next commands on timers")
	}
}

func TestRestartDoesNotOrphanWorker(t *testing.T) {
	h := newHarness(t, []models.MediaItem{fastItem("a1", models.PlatformAppleMusic)})
	h.connect("ip1", "", false, false)

	for i := 0; i < 3; i++ {
		if err := h.engine.StartDeviceWorker("ip1"); err != nil {
			t.Fatalf("start %d: %v", i, err)
		}
	}
	time.Sleep(20 * testUnit) // let the replaced workers exit
	h.engine.mu.Lock()
	_, tracked := h.engine.workers["ip1"]
	h.engine.mu.Unlock()
	if !tracked {
		t.Fatalf("latest worker lost from the map; Stop would not reach it")
	}
	h.engine.StopDeviceWorker("ip1")
	time.Sleep(20 * testUnit)
	if d, _ := h.store.GetDevice("ip1"); d.WorkerRunning {
		t.Fatalf("worker still marked running after stop")
	}
}
