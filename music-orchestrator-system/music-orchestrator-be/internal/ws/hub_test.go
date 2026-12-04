package ws

import (
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"music-orchestrator-be/internal/config"
	"music-orchestrator-be/internal/store"
)

// A phone that reconnects many times in a row (flaky network, app
// restarts) must end up online in the store while its last socket is open.
// Before the fix, a closing socket could mark it offline after the new one
// had connected.
func TestQuickReconnectsEndOnline(t *testing.T) {
	st, err := store.New(&config.Config{
		DefaultDeviceTok: "tok", DefaultAdminUser: "admin", DefaultAdminPass: "admin123",
		DataFile: filepath.Join(t.TempDir(), "state.json"),
	})
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	hub := NewHub(st)
	srv := httptest.NewServer(httpHandlerFor(hub))
	defer srv.Close()
	url := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws?device_id=storm&app_ver=4.1&caps=ack,heartbeat"

	for round := 0; round < 5; round++ {
		var last *websocket.Conn
		for i := 0; i < 40; i++ {
			c, _, err := websocket.DefaultDialer.Dial(url, nil)
			if err != nil {
				t.Fatalf("dial: %v", err)
			}
			if i < 39 {
				_ = c.Close()
			} else {
				last = c
			}
		}
		time.Sleep(150 * time.Millisecond) // let the closed sockets clean up
		dev, ok := st.GetDevice("storm")
		if !ok || !dev.Online || !hub.IsOnline("storm") {
			t.Fatalf("round %d: last socket open but store online=%v, hub online=%v", round, ok && dev.Online, hub.IsOnline("storm"))
		}
		_ = last.Close()
		time.Sleep(50 * time.Millisecond)
	}
}

func newHubForTest(t *testing.T) (*store.Store, *Hub, string) {
	t.Helper()
	st, err := store.New(&config.Config{
		DefaultDeviceTok: "tok", DefaultAdminUser: "admin", DefaultAdminPass: "admin123",
		DataFile: filepath.Join(t.TempDir(), "state.json"),
	})
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	hub := NewHub(st)
	srv := httptest.NewServer(httpHandlerFor(hub))
	t.Cleanup(srv.Close)
	return st, hub, "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws?app_ver=4.1&caps=ack,heartbeat&device_id="
}

func countActions(st *store.Store, action string) int {
	n := 0
	for _, l := range st.ListTelemetry(0) {
		if l.Action == action {
			n++
		}
	}
	return n
}

// Two phones configured with one ID keep replacing each other (234 times in
// 4 minutes in the 200-phone run). The ID gets flagged once, and the
// replacements stop filling the log with WS_CONNECTED lines.
func TestSharedDeviceIDIsFlagged(t *testing.T) {
	st, _, base := newHubForTest(t)
	var conns []*websocket.Conn
	for i := 0; i < 8; i++ { // phone A and phone B, taking turns
		c, _, err := websocket.DefaultDialer.Dial(base+"shared", nil)
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		conns = append(conns, c)
		time.Sleep(20 * time.Millisecond)
	}
	defer func() {
		for _, c := range conns {
			_ = c.Close()
		}
	}()
	time.Sleep(100 * time.Millisecond)

	if n := countActions(st, "DUPLICATE_DEVICE_ID"); n != 1 {
		t.Fatalf("DUPLICATE_DEVICE_ID logged %d times, want 1", n)
	}
	if n := countActions(st, "WS_CONNECTED"); n >= 8 {
		t.Fatalf("every replacement still logged WS_CONNECTED (%d)", n)
	}
	d, _ := st.GetDevice("shared")
	if d.DuplicateSuspectedAt.IsZero() {
		t.Fatalf("device not flagged as a shared ID")
	}

	// A single reconnect (network change) is not a shared ID.
	for i := 0; i < 2; i++ {
		c, _, err := websocket.DefaultDialer.Dial(base+"single", nil)
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		defer c.Close()
	}
	time.Sleep(50 * time.Millisecond)
	if d, _ := st.GetDevice("single"); !d.DuplicateSuspectedAt.IsZero() {
		t.Fatalf("one reconnect wrongly flagged as a shared ID")
	}
}

// ACKs update the device row but are not logged one by one; a spoken
// "Tap Play" is not logged either, a skipped one is.
func TestRoutineEventsAreNotLogged(t *testing.T) {
	st, _, base := newHubForTest(t)
	c, _, err := websocket.DefaultDialer.Dial(base+"p1", nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer c.Close()
	for _, m := range []string{
		`{"type":"ack","task_id":"t1","action":"ACK_OPEN_URL","status":"OK"}`,
		`{"type":"telemetry","action":"ASSISTIVE_SPOKEN","status":"OK","message":"spoken"}`,
		`{"type":"telemetry","action":"ASSISTIVE_SKIPPED","status":"WARN","message":"headphones"}`,
	} {
		if err := c.WriteMessage(websocket.TextMessage, []byte(m)); err != nil {
			t.Fatalf("write: %v", err)
		}
	}
	time.Sleep(150 * time.Millisecond)
	if d, _ := st.GetDevice("p1"); d.LastAckAction != "ACK_OPEN_URL" {
		t.Fatalf("ACK not recorded on the device: %q", d.LastAckAction)
	}
	if countActions(st, "ACK_OPEN_URL") != 0 || countActions(st, "ASSISTIVE_SPOKEN") != 0 {
		t.Fatalf("routine events were logged")
	}
	if countActions(st, "ASSISTIVE_SKIPPED") != 1 {
		t.Fatalf("a skipped Voice Control command must still be logged")
	}
}
