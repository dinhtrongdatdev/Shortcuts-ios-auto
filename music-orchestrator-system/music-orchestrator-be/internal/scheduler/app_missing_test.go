package scheduler

import (
	"strings"
	"sync"
	"testing"
	"time"

	"music-orchestrator-be/internal/models"
)

// appPhone plays the iOS app v4.6 on an iPhone where some music apps are
// missing: it ACKs every command, plays every album it opens, and does
// what the real app does with a link of a missing app (PlatformProbe):
// says the app is missing, then ACKs with SKIP_OPEN_URL without opening it.
type appPhone struct {
	*fakeDevice
	amu     sync.Mutex
	missing map[models.Platform]bool
}

func (h *harness) appPhone(id string, missing ...models.Platform) *appPhone {
	h.t.Helper()
	a := &appPhone{
		fakeDevice: h.connect(id, "ack,heartbeat,playback,platform_status", false, true),
		missing:    map[models.Platform]bool{},
	}
	for _, p := range missing {
		a.missing[p] = true
	}
	a.reportPlayback(models.PlaybackPaused)
	waitFor(h.t, "Shortcuts polling", func() bool { return !deviceRow(h, id).LastShortcutPollAt.IsZero() })
	go func() {
		seen := 0
		tick := time.NewTicker(testUnit)
		defer tick.Stop()
		for {
			select {
			case <-a.done:
				return
			case <-tick.C:
			}
			cmds := a.commands()
			for ; seen < len(cmds); seen++ {
				c := cmds[seen]
				if c.Action == models.ActionStop {
					continue
				}
				a.amu.Lock()
				skip := c.Action == models.ActionOpenURL && a.missing[c.Platform]
				a.amu.Unlock()
				if skip {
					a.sendStatus(c.Platform, false)
					a.send(map[string]any{
						"type": "ack", "task_id": c.TaskID, "platform": c.Platform,
						"action": "SKIP_OPEN_URL", "status": "WARN",
						"message": "Không mở album: chưa cài app trên iPhone này",
					})
					continue
				}
				a.send(map[string]any{
					"type": "ack", "task_id": c.TaskID, "platform": c.Platform,
					"action": "ACK_" + strings.ToUpper(string(c.Action)), "status": "OK",
				})
				switch c.Action {
				case models.ActionOpenURL, models.ActionPlay:
					a.reportPlayback(models.PlaybackPlaying)
				case models.ActionPause:
					a.reportPlayback(models.PlaybackPaused)
				}
			}
		}
	}()
	return a
}

// sendStatus is the app's "platform_status" message for one music app.
func (a *appPhone) sendStatus(p models.Platform, installed bool) {
	if installed {
		a.send(map[string]string{"type": "platform_status", "platform": string(p), "state": "ok"})
		return
	}
	a.send(map[string]string{"type": "platform_status", "platform": string(p), "state": "error",
		"reason": models.IssueNotInstalled, "message": "Chưa cài app trên iPhone này"})
}

// setInstalled installs or deletes a music app and reports it, as the app
// does when its check finds a change.
func (a *appPhone) setInstalled(p models.Platform, installed bool) {
	a.amu.Lock()
	a.missing[p] = !installed
	a.amu.Unlock()
	a.sendStatus(p, installed)
}

func platformPlays(d *fakeDevice, p models.Platform) int {
	n := 0
	for _, c := range d.commands() {
		if c.Action == models.ActionPlay && c.Platform == p {
			n++
		}
	}
	return n
}

// A link of a music app the iPhone does not have is skipped by the app:
// the server pauses the platform at once, with no NO_ACK wait, no Play
// (it would start whatever played last), and no timed retry. The phone
// plays its other platforms until it says the app is installed.
func TestMissingAppPausesPlatformUntilInstalled(t *testing.T) {
	h := newIssueHarness(t, []models.MediaItem{
		longItem("sp1", models.PlatformSpotify),
		fastItem("am1", models.PlatformAppleMusic),
		longItem("sp2", models.PlatformSpotify),
		fastItem("am2", models.PlatformAppleMusic),
	})
	// Deleted after the app's last report: the server learns it from the
	// skipped link.
	dev := h.appPhone("ip1", models.PlatformSpotify)
	if err := h.engine.StartDeviceWorker("ip1"); err != nil {
		t.Fatalf("start: %v", err)
	}

	waitFor(t, "Spotify paused", func() bool { return hasTelemetry(h.store, "PLATFORM_BLOCKED") })
	iss, ok := spotifyIssue(h, "ip1")
	if !ok || !iss.WaitsForApp() || iss.Level != 1 || !iss.BlockedUntil.Equal(models.NoRetry) {
		t.Fatalf("Spotify issue = %+v (found %v)", iss, ok)
	}
	if !strings.Contains(iss.Message, "chưa cài app Spotify") {
		t.Fatalf("issue message: %q", iss.Message)
	}
	if l := lastTelemetry(h, "PLATFORM_BLOCKED"); !strings.Contains(l, "cài app Spotify rồi mở MusicBridgeApp") {
		t.Fatalf("PLATFORM_BLOCKED: %q", l)
	}

	apple := dev.count(models.ActionOpenURL) - spotifyOpens(dev.fakeDevice)
	waitFor(t, "3 more Apple Music albums", func() bool {
		return dev.count(models.ActionOpenURL)-spotifyOpens(dev.fakeDevice) >= apple+3
	})
	if n := spotifyOpens(dev.fakeDevice); n != 1 {
		t.Fatalf("Spotify links sent %d times, want 1 (%v)", n, openedPlatforms(dev.fakeDevice))
	}
	if n := platformPlays(dev.fakeDevice, models.PlatformSpotify); n != 0 {
		t.Fatalf("Play sent for a Spotify album that never opened (%d)", n)
	}
	for _, action := range []string{"NO_ACK", "MUSIC_STILL_STOPPED", "SHORTCUT_STALLED"} {
		if hasTelemetry(h.store, action) {
			t.Fatalf("%s logged for a skipped link", action)
		}
	}
	if l := lastTelemetry(h, "PLATFORM_OFF"); !strings.Contains(l, "chưa cài app Spotify") || strings.Contains(l, "tắt nhạc") {
		t.Fatalf("PLATFORM_OFF: %q", l)
	}
	if !deviceRow(h, "ip1").PlatformOn(models.PlatformSpotify) {
		t.Fatalf("the pause turned the operator's Spotify switch off")
	}

	// Installed: the app says so and Spotify albums open again.
	dev.setInstalled(models.PlatformSpotify, true)
	waitFor(t, "Spotify back", func() bool { return hasTelemetry(h.store, "PLATFORM_RECOVERED") })
	if _, still := spotifyIssue(h, "ip1"); still {
		t.Fatalf("issue kept after the app was installed")
	}
	waitFor(t, "a Spotify album opened", func() bool { return spotifyOpens(dev.fakeDevice) >= 2 })
	h.engine.StopDeviceWorker("ip1")
	if n := countTelemetry(h, "PLATFORM_BLOCKED"); n != 1 {
		t.Fatalf("PLATFORM_BLOCKED logged %d times", n)
	}
	if l := lastTelemetry(h, "PLATFORM_RECOVERED"); !strings.Contains(l, "đã cài app Spotify") {
		t.Fatalf("PLATFORM_RECOVERED: %q", l)
	}
}

// A phone whose albums are all on a platform it lacks the app of opens
// nothing and says it waits for the app, not for a retry time.
func TestAllPlatformsWaitForApp(t *testing.T) {
	h := newIssueHarness(t, []models.MediaItem{
		fastItem("sp1", models.PlatformSpotify),
		fastItem("sp2", models.PlatformSpotify),
	})
	dev := h.appPhone("ip1", models.PlatformSpotify)
	dev.sendStatus(models.PlatformSpotify, false) // the app's report on connect
	waitFor(t, "Spotify paused", func() bool { _, ok := spotifyIssue(h, "ip1"); return ok })
	if err := h.engine.StartDeviceWorker("ip1"); err != nil {
		t.Fatalf("start: %v", err)
	}

	waitFor(t, "waiting for the app", func() bool { return hasTelemetry(h.store, "PLATFORMS_ALL_BLOCKED") })
	if l := lastTelemetry(h, "PLATFORMS_ALL_BLOCKED"); !strings.Contains(l, "tới khi cài app nhạc trên iPhone") {
		t.Fatalf("PLATFORMS_ALL_BLOCKED: %q", l)
	}
	if s := deviceRow(h, "ip1").CurrentState; !strings.Contains(s, "chờ cài app nhạc trên iPhone") {
		t.Fatalf("state %q", s)
	}
	time.Sleep(40 * testUnit)
	if n := dev.count(models.ActionOpenURL); n != 0 {
		t.Fatalf("%d albums opened on a phone without their app", n)
	}

	dev.setInstalled(models.PlatformSpotify, true)
	waitFor(t, "a Spotify album opened", func() bool { return spotifyOpens(dev.fakeDevice) >= 1 })
	h.engine.StopDeviceWorker("ip1")
	if n := countTelemetry(h, "PLATFORMS_ALL_BLOCKED"); n != 1 {
		t.Fatalf("PLATFORMS_ALL_BLOCKED logged %d times", n)
	}
}
