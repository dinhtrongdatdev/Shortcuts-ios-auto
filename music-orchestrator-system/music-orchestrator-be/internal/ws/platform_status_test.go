package ws

import (
	"strings"
	"testing"
	"time"

	"music-orchestrator-be/internal/models"
)

// "platform_status" (app v4.6): an app reported missing pauses its
// platform on the phone at once, logged once however often it is said
// again; "ok" ends only that pause. Unknown platforms and reasons change
// nothing.
func TestPlatformStatus(t *testing.T) {
	st, hub, base := newHubForTest(t)
	phone := dialFor(t, base+"p1")
	waitUntil(t, "online", func() bool { return hub.IsOnline("p1") })
	issue := func(p models.Platform) (models.PlatformIssue, bool) {
		d, _ := st.GetDevice("p1")
		return d.IssueFor(p)
	}
	missing := func(p string) map[string]string {
		return map[string]string{"type": "platform_status", "platform": p, "state": "error",
			"reason": "not_installed", "message": "Chưa cài app trên iPhone này"}
	}

	_ = phone.WriteJSON(map[string]string{"type": "platform_status", "platform": "deezer", "state": "error", "reason": "not_installed"})
	_ = phone.WriteJSON(map[string]string{"type": "platform_status", "platform": "spotify", "state": "error", "reason": "no_idea"})
	_ = phone.WriteJSON(map[string]string{"type": "platform_status", "platform": "spotify", "state": "ok"})
	_ = phone.WriteJSON(missing("spotify"))
	_ = phone.WriteJSON(missing("spotify")) // every reconnect says it again
	waitUntil(t, "Spotify paused", func() bool { _, ok := issue(models.PlatformSpotify); return ok })
	time.Sleep(50 * time.Millisecond)
	if n := countActions(st, "PLATFORM_BLOCKED"); n != 1 {
		t.Fatalf("PLATFORM_BLOCKED logged %d times, want 1", n)
	}
	if n := countActions(st, "PLATFORM_RECOVERED"); n != 0 {
		t.Fatalf("an ok with nothing paused was logged")
	}
	iss, _ := issue(models.PlatformSpotify)
	if !iss.WaitsForApp() || !iss.BlockedUntil.Equal(models.NoRetry) || !strings.Contains(iss.Message, "chưa cài app Spotify") {
		t.Fatalf("Spotify issue: %+v", iss)
	}
	if d, _ := st.GetDevice("p1"); len(d.PlatformIssues) != 1 {
		t.Fatalf("issues: %+v", d.PlatformIssues)
	}

	// An Amazon pause for silent albums is not the app's to end.
	st.RecordPlatformSilent("p1", models.PlatformAmazonMusic, "a1", "x", time.Now())
	st.RecordPlatformSilent("p1", models.PlatformAmazonMusic, "a2", "x", time.Now())
	_ = phone.WriteJSON(map[string]string{"type": "platform_status", "platform": "amazon_music", "state": "ok"})
	_ = phone.WriteJSON(map[string]string{"type": "platform_status", "platform": "spotify", "state": "ok"})
	waitUntil(t, "Spotify back", func() bool { _, ok := issue(models.PlatformSpotify); return !ok })
	if iss, ok := issue(models.PlatformAmazonMusic); !ok || iss.Reason != models.IssueSilent {
		t.Fatalf("ok from the app ended a pause for silent albums: %+v (found %v)", iss, ok)
	}
	if n := countActions(st, "PLATFORM_RECOVERED"); n != 1 {
		t.Fatalf("PLATFORM_RECOVERED logged %d times, want 1", n)
	}
	for _, l := range st.ListTelemetry(0) {
		if l.Action == "PLATFORM_RECOVERED" && (l.Platform != models.PlatformSpotify || !strings.Contains(l.Message, "đã cài app Spotify")) {
			t.Fatalf("PLATFORM_RECOVERED: %+v", l)
		}
	}
}
