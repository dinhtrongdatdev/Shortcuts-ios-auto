package ws

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"music-orchestrator-be/internal/models"
)

// withIdentify adds the "identify" capability (app v4.5) to the test URL.
func withIdentify(base string) string {
	return strings.Replace(base, "caps=ack,heartbeat", "caps=ack,heartbeat,playback,autoplay,identify", 1)
}

// The identify ping goes down as its own message type (never a command for
// Shortcuts), and the phone's answers land on its row without being taken
// for Shortcuts activity.
func TestIdentifyPingRoundTrip(t *testing.T) {
	st, hub, base := newHubForTest(t)
	phone := dialFor(t, withIdentify(base)+"p1")
	dialFor(t, base+"old") // app v4.1: no identify
	waitUntil(t, "online", func() bool { return hub.IsOnline("p1") && hub.IsOnline("old") })
	if d, _ := st.GetDevice("p1"); !d.SupportsIdentify {
		t.Fatalf("caps identify not recorded")
	}
	if d, _ := st.GetDevice("old"); d.SupportsIdentify {
		t.Fatalf("old app marked as supporting identify")
	}

	st.SetIdentifyState("p1", "idf_1", models.IdentifySent, time.Now())
	if err := hub.SendIdentify("p1", models.IdentifyPayload{PingID: "idf_1", Label: "Máy 03", DurationSec: 60}); err != nil {
		t.Fatal(err)
	}
	_ = phone.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, raw, err := phone.ReadMessage()
	if err != nil {
		t.Fatalf("read ping: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if ts, _ := got["timestamp"].(float64); got["type"] != "identify" || got["ping_id"] != "idf_1" ||
		got["label"] != "Máy 03" || got["duration_sec"] != float64(60) || ts == 0 {
		t.Fatalf("ping sent as %s", raw)
	}
	// Apps before v4.5 decode every message as a command: without these
	// fields they drop it instead of handing it to Shortcuts.
	for _, k := range []string{"task_id", "action", "next_poll_sec"} {
		if _, has := got[k]; has {
			t.Fatalf("ping carries command field %q: %s", k, raw)
		}
	}

	before, _ := st.GetDevice("p1")
	_ = phone.WriteJSON(map[string]string{"type": "identify", "ping_id": "idf_1", "state": "shown"})
	waitUntil(t, "shown", func() bool { d, _ := st.GetDevice("p1"); return d.IdentifyState == models.IdentifyShown })
	_ = phone.WriteJSON(map[string]string{"type": "identify", "ping_id": "idf_0", "state": "seen"}) // an older ping
	_ = phone.WriteJSON(map[string]string{"type": "identify", "ping_id": "idf_1", "state": "seen"})
	waitUntil(t, "seen", func() bool { d, _ := st.GetDevice("p1"); return d.IdentifyState == models.IdentifySeen })
	_ = phone.WriteJSON(map[string]string{"type": "identify", "ping_id": "idf_1", "state": "shown"}) // late, from the outbox
	time.Sleep(50 * time.Millisecond)

	d, _ := st.GetDevice("p1")
	if d.IdentifyState != models.IdentifySeen || d.IdentifyPingID != "idf_1" || d.IdentifyAt.IsZero() {
		t.Fatalf("after answers: state=%q ping=%q at=%v", d.IdentifyState, d.IdentifyPingID, d.IdentifyAt)
	}
	if !d.LastShortcutPollAt.Equal(before.LastShortcutPollAt) || d.LastAckAction != before.LastAckAction {
		t.Fatalf("identify answers counted as Shortcuts activity: poll %v -> %v, ack %q -> %q",
			before.LastShortcutPollAt, d.LastShortcutPollAt, before.LastAckAction, d.LastAckAction)
	}
	if n := countActions(st, "IDENTIFY_SEEN"); n != 1 {
		t.Fatalf("IDENTIFY_SEEN logged %d times, want 1", n)
	}
	// "shown" and the ignored answers stay off the log.
	for _, l := range st.ListTelemetry(0) {
		if strings.HasPrefix(l.Action, "IDENTIFY") && l.Action != "IDENTIFY_SEEN" {
			t.Fatalf("unexpected log line %q", l.Action)
		}
	}

	if err := hub.SendIdentify("nobody", models.IdentifyPayload{PingID: "idf_2"}); err == nil {
		t.Fatalf("ping to an offline phone reported sent")
	}
}
