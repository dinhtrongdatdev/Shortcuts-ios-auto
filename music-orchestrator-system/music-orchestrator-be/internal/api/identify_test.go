package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"music-orchestrator-be/internal/config"
	"music-orchestrator-be/internal/models"
	"music-orchestrator-be/internal/store"
	"music-orchestrator-be/internal/ws"
)

// newIdentifyHandler gives a handler with a real hub; dial connects a fake
// phone to it.
func newIdentifyHandler(t *testing.T) (*Handler, *store.Store, func(id, name, appVer, caps string) *websocket.Conn) {
	t.Helper()
	st, err := store.New(&config.Config{
		DefaultDeviceTok: "tok", DefaultAdminUser: "admin", DefaultAdminPass: "admin123",
		DataFile: filepath.Join(t.TempDir(), "state.json"), DefaultPollSec: 6,
	})
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	hub := ws.NewHub(st)
	mux := http.NewServeMux()
	mux.HandleFunc("/ws", hub.ServeWS)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	h := &Handler{store: st, hub: hub}

	dial := func(id, name, appVer, caps string) *websocket.Conn {
		t.Helper()
		q := url.Values{"device_id": {id}, "name": {name}, "app_ver": {appVer}, "caps": {caps}}
		c, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/ws?"+q.Encode(), nil)
		if err != nil {
			t.Fatalf("dial %s: %v", id, err)
		}
		t.Cleanup(func() { _ = c.Close() })
		deadline := time.Now().Add(5 * time.Second)
		for !hub.IsOnline(id) {
			if time.Now().After(deadline) {
				t.Fatalf("%s never came online", id)
			}
			time.Sleep(5 * time.Millisecond)
		}
		return c
	}
	return h, st, dial
}

const (
	capsV44 = "ack,heartbeat,playback,autoplay"
	capsV45 = "ack,heartbeat,playback,autoplay,identify"
)

func postIdentify(t *testing.T, h *Handler, id string) (int, map[string]any) {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/devices/"+id+"/identify", nil)
	req.SetPathValue("id", id)
	h.IdentifyDevice(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func readIdentify(t *testing.T, c *websocket.Conn) models.IdentifyPayload {
	t.Helper()
	_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
	var p models.IdentifyPayload
	if err := c.ReadJSON(&p); err != nil {
		t.Fatalf("read ping: %v", err)
	}
	return p
}

func logCount(st *store.Store, action string) (n int, last models.TelemetryLog) {
	for _, l := range st.ListTelemetry(0) {
		if l.Action == action {
			if n == 0 {
				last = l // newest first
			}
			n++
		}
	}
	return n, last
}

func TestIdentifyDevice(t *testing.T) {
	h, st, dial := newIdentifyHandler(t)

	if code, _ := postIdentify(t, h, "gone"); code != http.StatusNotFound {
		t.Fatalf("unknown phone -> %d, want 404", code)
	}
	st.UpsertDevice("off", "iPhone", "iOS-17", "")
	if code, out := postIdentify(t, h, "off"); code != http.StatusConflict || !strings.Contains(out["error"].(string), "offline") {
		t.Fatalf("offline phone -> %d %v", code, out)
	}
	dial("old", "iPhone", "4.4", capsV44)
	if code, out := postIdentify(t, h, "old"); code != http.StatusConflict ||
		!strings.Contains(out["error"].(string), "4.4") || !strings.Contains(out["error"].(string), "4.5") {
		t.Fatalf("old app -> %d %v", code, out)
	}
	if n, _ := logCount(st, "IDENTIFY_SENT"); n != 0 {
		t.Fatalf("refused pings were logged as sent (%d)", n)
	}

	phone := dial("new", "iPhone", "4.5", capsV45)
	st.SetDeviceDisplayName("new", "Máy 03")
	code, out := postIdentify(t, h, "new")
	if code != http.StatusOK || out["sent"] != true || out["label"] != "Máy 03" || out["ping_id"] == "" {
		t.Fatalf("ping -> %d %v", code, out)
	}
	p := readIdentify(t, phone)
	if p.Type != models.IdentifyType || p.PingID != out["ping_id"] || p.Label != "Máy 03" || p.DurationSec != models.IdentifyDurationSec {
		t.Fatalf("phone got %+v", p)
	}
	if d, _ := st.GetDevice("new"); d.IdentifyPingID != p.PingID || d.IdentifyState != models.IdentifySent {
		t.Fatalf("row after ping: %q/%q", d.IdentifyPingID, d.IdentifyState)
	}
	if n, l := logCount(st, "IDENTIFY_SENT"); n != 1 || l.DeviceID != "new" || !strings.Contains(l.Message, "Máy 03") {
		t.Fatalf("IDENTIFY_SENT logged %d times: %+v", n, l)
	}

	// The phone's answer to it is recorded (round trip through the hub).
	_ = phone.WriteJSON(map[string]string{"type": "identify", "ping_id": p.PingID, "state": "seen"})
	deadline := time.Now().Add(3 * time.Second)
	for {
		if d, _ := st.GetDevice("new"); d.IdentifyState == models.IdentifySeen {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("seen never recorded")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestIdentifyAll(t *testing.T) {
	h, st, dial := newIdentifyHandler(t)

	// No phone online: nothing sent, nothing logged.
	code, out := call(t, h.BatchDeviceAction, "/api/v1/admin/devices/batch-action", `{"action":"identify_all"}`)
	if code != http.StatusOK || out["sent"] != float64(0) || out["old_app"] != float64(0) {
		t.Fatalf("empty identify_all -> %d %v", code, out)
	}
	if n, _ := logCount(st, "IDENTIFY_ALL_SENT"); n != 0 {
		t.Fatalf("logged with no phone online")
	}

	named := dial("a", "iPhone", "4.5", capsV45)
	st.SetDeviceDisplayName("a", "Máy 01")
	unnamed := dial("b", "", "4.5", capsV45)
	dial("old", "iPhone", "4.4", capsV44)
	st.UpsertDevice("off", "iPhone", "iOS-17", "")

	code, out = call(t, h.BatchDeviceAction, "/api/v1/admin/devices/batch-action", `{"action":"identify_all"}`)
	if code != http.StatusOK || out["sent"] != float64(2) || out["old_app"] != float64(1) {
		t.Fatalf("identify_all -> %d %v", code, out)
	}
	if p := readIdentify(t, named); p.Label != "Máy 01" {
		t.Fatalf("named phone shows %q", p.Label)
	}
	if p := readIdentify(t, unnamed); p.Label != "Chưa đặt tên" {
		t.Fatalf("unnamed phone shows %q", p.Label)
	}
	for _, id := range []string{"old", "off"} {
		if d, _ := st.GetDevice(id); d.IdentifyState != "" {
			t.Fatalf("%s marked %q", id, d.IdentifyState)
		}
	}
	n, l := logCount(st, "IDENTIFY_ALL_SENT")
	if n != 1 || l.Status != "WARN" || !strings.Contains(l.Message, "2 iPhone") || !strings.Contains(l.Message, "1 máy dùng app cũ") {
		t.Fatalf("IDENTIFY_ALL_SENT logged %d times: %+v", n, l)
	}
	if n, _ := logCount(st, "IDENTIFY_SENT"); n != 0 {
		t.Fatalf("identify_all logged one line per phone (%d)", n)
	}
}
