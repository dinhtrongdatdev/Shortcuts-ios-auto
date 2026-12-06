package ws

import (
	"testing"
	"time"

	"music-orchestrator-be/internal/models"
)

// What the app says when Apple Music would not start (AUTOPLAY_FAILED) is
// kept as a hint for the reason shown if Apple Music gets paused; it is
// still logged as before, and other lines leave no hint.
func TestAutoplayFailedLeavesPlatformHint(t *testing.T) {
	st, hub, base := newHubForTest(t)
	phone := dialFor(t, base+"p1")
	waitUntil(t, "online", func() bool { return hub.IsOnline("p1") })

	_ = phone.WriteJSON(map[string]string{"action": "TRACK_INFO", "status": "OK", "platform": "spotify", "message": "Bài 2"})
	_ = phone.WriteJSON(map[string]string{"action": "AUTOPLAY_FAILED", "status": "WARN", "platform": "apple_music",
		"message": "Apple Music: không phát được album (chưa đăng nhập Apple ID?)"})
	waitUntil(t, "hint", func() bool { return st.PlatformHint("p1", models.PlatformAppleMusic, time.Now()) != "" })
	if h := st.PlatformHint("p1", models.PlatformAppleMusic, time.Now()); h != "Apple Music: không phát được album (chưa đăng nhập Apple ID?)" {
		t.Fatalf("hint = %q", h)
	}
	if h := st.PlatformHint("p1", models.PlatformSpotify, time.Now()); h != "" {
		t.Fatalf("a line that is not AUTOPLAY_FAILED left a hint: %q", h)
	}
	logged := false
	for _, l := range st.ListTelemetry(0) {
		logged = logged || (l.Action == "AUTOPLAY_FAILED" && l.DeviceID == "p1")
	}
	if !logged {
		t.Fatalf("AUTOPLAY_FAILED no longer logged")
	}
}
