package ws

import (
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"music-orchestrator-be/internal/models"
)

func dialFor(t *testing.T, url string) *websocket.Conn {
	t.Helper()
	c, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

// withPlayback adds the "playback" capability (app v4.2) to the test URL.
func withPlayback(base string) string {
	return strings.Replace(base, "caps=ack,heartbeat", "caps=ack,heartbeat,playback", 1)
}

func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestPlaybackStateIsRecorded(t *testing.T) {
	st, hub, base := newHubForTest(t)
	c := dialFor(t, withPlayback(base)+"p1")
	waitUntil(t, "online", func() bool { return hub.IsOnline("p1") })
	if d, _ := st.GetDevice("p1"); !d.SupportsPlayback || d.PlaybackState != "" {
		t.Fatalf("after connect: supports=%v state=%q", d.SupportsPlayback, d.PlaybackState)
	}

	_ = c.WriteJSON(map[string]string{"type": "playback", "state": "playing"})
	waitUntil(t, "playing", func() bool { d, _ := st.GetDevice("p1"); return d.PlaybackState == models.PlaybackPlaying })
	_ = c.WriteJSON(map[string]string{"type": "playback", "state": "paused"})
	waitUntil(t, "paused", func() bool { d, _ := st.GetDevice("p1"); return d.PlaybackState == models.PlaybackPaused })
	_ = c.WriteJSON(map[string]string{"type": "playback", "state": "loud"}) // ignored
	_ = c.WriteJSON(map[string]string{"type": "heartbeat"})
	time.Sleep(50 * time.Millisecond)
	if d, _ := st.GetDevice("p1"); d.PlaybackState != models.PlaybackPaused || d.PlaybackStateAt.IsZero() {
		t.Fatalf("unknown state changed the record: %q", d.PlaybackState)
	}
	if n := countActions(st, ""); n != 0 {
		t.Fatalf("playback reports must not be logged as telemetry (%d lines)", n)
	}
}

func readAction(t *testing.T, c *websocket.Conn) models.ActionType {
	t.Helper()
	_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
	var cmd models.CommandPayload
	if err := c.ReadJSON(&cmd); err != nil {
		t.Fatalf("read command: %v", err)
	}
	return cmd.Action
}

func TestPlayPauseFallsBackToToggleForOldApps(t *testing.T) {
	_, hub, base := newHubForTest(t)
	oldPhone := dialFor(t, base+"old") // caps=ack,heartbeat: app v4.1
	newPhone := dialFor(t, withPlayback(base)+"new")
	waitUntil(t, "online", func() bool { return hub.IsOnline("old") && hub.IsOnline("new") })

	for _, a := range []models.ActionType{models.ActionPause, models.ActionPlay} {
		if err := hub.SendCommand("old", models.CommandPayload{TaskID: "t", Action: a}); err != nil {
			t.Fatal(err)
		}
		if got := readAction(t, oldPhone); got != models.ActionPlayPause {
			t.Fatalf("old app got %s for %s, want play_pause", got, a)
		}
		if err := hub.SendCommand("new", models.CommandPayload{TaskID: "t", Action: a}); err != nil {
			t.Fatal(err)
		}
		if got := readAction(t, newPhone); got != a {
			t.Fatalf("new app got %s, want %s", got, a)
		}
	}
}
