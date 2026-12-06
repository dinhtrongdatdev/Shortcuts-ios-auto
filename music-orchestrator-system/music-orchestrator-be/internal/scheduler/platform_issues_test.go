package scheduler

import (
	"strings"
	"sync"
	"testing"
	"time"

	"music-orchestrator-be/internal/models"
)

// flakyPhone is an iPhone on which some albums play and others do not (a
// platform logged out, its app stuck): after each open_url or Play it
// reports the music playing or paused, as plays(album ID) says.
type flakyPhone struct {
	*fakeDevice
	pmu   sync.Mutex
	plays func(album string) bool
}

func (f *flakyPhone) setPlays(fn func(album string) bool) {
	f.pmu.Lock()
	f.plays = fn
	f.pmu.Unlock()
}

func (h *harness) flakyPhone(id string, plays func(album string) bool) *flakyPhone {
	h.t.Helper()
	f := &flakyPhone{fakeDevice: h.connect(id, "ack,heartbeat,playback", true, true), plays: plays}
	f.reportPlayback(models.PlaybackPaused)
	go func() {
		seen, album := 0, ""
		tick := time.NewTicker(testUnit)
		defer tick.Stop()
		for {
			select {
			case <-f.done:
				return
			case <-tick.C:
			}
			cmds := f.commands()
			for ; seen < len(cmds); seen++ {
				c := cmds[seen]
				switch c.Action {
				case models.ActionOpenURL:
					album = c.URL[strings.LastIndex(c.URL, "/")+1:]
					fallthrough
				case models.ActionPlay:
					f.pmu.Lock()
					ok := f.plays(album)
					f.pmu.Unlock()
					if ok {
						f.reportPlayback(models.PlaybackPlaying)
					} else {
						f.reportPlayback(models.PlaybackPaused)
					}
				case models.ActionPause:
					f.reportPlayback(models.PlaybackPaused)
				}
			}
		}
	}()
	return f
}

// Albums named "am…" play; Spotify ("sp…") is logged out.
func onlyApple(album string) bool { return strings.HasPrefix(album, "am") }

func newIssueHarness(t *testing.T, catalog []models.MediaItem) *harness {
	t.Helper()
	h := newHarness(t, catalog)
	h.store.UpdateSettings(func(s *models.SystemSettings) { s.RandomAlbumOrder = false })
	return h
}

func spotifyIssue(h *harness, id string) (models.PlatformIssue, bool) {
	return deviceRow(h, id).IssueFor(models.PlatformSpotify)
}

func spotifyOpens(d *fakeDevice) int {
	n := 0
	for _, p := range openedPlatforms(d) {
		if p == models.PlatformSpotify {
			n++
		}
	}
	return n
}

// Two Spotify albums in a row that open but never play pause Spotify on the
// phone: it plays its Apple Music albums only, and the dashboard and the
// log say why.
func TestPlatformPausedAfterTwoSilentAlbums(t *testing.T) {
	h := newIssueHarness(t, []models.MediaItem{
		longItem("sp1", models.PlatformSpotify),
		longItem("sp2", models.PlatformSpotify),
		fastItem("am1", models.PlatformAppleMusic),
		longItem("sp3", models.PlatformSpotify),
		fastItem("am2", models.PlatformAppleMusic),
	})
	dev := h.flakyPhone("ip1", onlyApple)
	if err := h.engine.StartDeviceWorker("ip1"); err != nil {
		t.Fatalf("start: %v", err)
	}

	waitFor(t, "Spotify paused", func() bool { return hasTelemetry(h.store, "PLATFORM_BLOCKED") })
	iss, ok := spotifyIssue(h, "ip1")
	if !ok || iss.Level != 1 || iss.Fails != 0 || iss.Reason != models.IssueSilent || !iss.WaitsForFix() {
		t.Fatalf("Spotify issue = %+v (found %v)", iss, ok)
	}
	if !strings.Contains(iss.Message, "2 album khác nhau liền mở mà không phát") || !strings.Contains(iss.Message, "Spotify") {
		t.Fatalf("issue message: %q", iss.Message)
	}
	if !deviceRow(h, "ip1").PlatformOn(models.PlatformSpotify) {
		t.Fatalf("the pause turned the operator's Spotify switch off")
	}
	if n := countTelemetry(h, "MUSIC_STILL_STOPPED"); n != 2 {
		t.Fatalf("paused after %d silent albums, want 2", n)
	}

	spotify := spotifyOpens(dev.fakeDevice)
	apple := dev.count(models.ActionOpenURL) - spotify
	waitFor(t, "4 more Apple Music albums", func() bool { return dev.count(models.ActionOpenURL)-spotify >= apple+4 })
	h.engine.StopDeviceWorker("ip1")
	if n := spotifyOpens(dev.fakeDevice); n != spotify {
		t.Fatalf("Spotify albums opened while paused: %d opens, want %d (%v)", n, spotify, openedPlatforms(dev.fakeDevice))
	}
	if n := countTelemetry(h, "PLATFORM_BLOCKED"); n != 1 {
		t.Fatalf("PLATFORM_BLOCKED logged %d times", n)
	}
}

// A paused platform is not tried again on its own. "Đã sửa tài khoản"
// makes the next album of it the retry: one that does not play pauses it
// again (and says the fix did not work); one that plays clears the error.
func TestPausedPlatformWaitsForFix(t *testing.T) {
	h := newIssueHarness(t, []models.MediaItem{
		longItem("sp1", models.PlatformSpotify),
		longItem("sp2", models.PlatformSpotify),
		fastItem("am1", models.PlatformAppleMusic),
	})
	dev := h.flakyPhone("ip1", onlyApple)
	if err := h.engine.StartDeviceWorker("ip1"); err != nil {
		t.Fatalf("start: %v", err)
	}

	waitFor(t, "first pause", func() bool { return countTelemetry(h, "PLATFORM_BLOCKED") == 1 })
	if l := lastTelemetry(h, "PLATFORM_BLOCKED"); !strings.Contains(l, "không tự thử lại") || !strings.Contains(l, "Đã sửa tài khoản") {
		t.Fatalf("PLATFORM_BLOCKED: %q", l)
	}
	spotify := spotifyOpens(dev.fakeDevice)
	apple := dev.count(models.ActionOpenURL) - spotify
	waitFor(t, "6 more Apple Music albums", func() bool { return dev.count(models.ActionOpenURL)-spotify >= apple+6 })
	if n := spotifyOpens(dev.fakeDevice); n != spotify {
		t.Fatalf("Spotify tried again on its own (%d → %d opens)", spotify, n)
	}

	// Fixed, says the operator, but it is not: the album tried does not
	// play, Spotify is paused again.
	silent := countTelemetry(h, "MUSIC_STILL_STOPPED")
	if _, ok := h.store.RetryPlatformNow("ip1", models.PlatformSpotify, time.Now()); !ok {
		t.Fatalf("Đã sửa tài khoản refused")
	}
	waitFor(t, "failed fix paused again", func() bool { return countTelemetry(h, "PLATFORM_BLOCKED") == 2 })
	if n := countTelemetry(h, "MUSIC_STILL_STOPPED"); n != silent+1 {
		t.Fatalf("the retry took %d silent albums, want 1", n-silent)
	}
	iss, _ := spotifyIssue(h, "ip1")
	if iss.Level != 2 || !iss.WaitsForFix() || !strings.Contains(iss.Message, "album thử sau khi bấm Đã sửa tài khoản vẫn không phát") {
		t.Fatalf("after the failed fix: %+v", iss)
	}
	if l := lastTelemetry(h, "PLATFORM_BLOCKED"); !strings.Contains(l, "(lần 2)") {
		t.Fatalf("second PLATFORM_BLOCKED: %q", l)
	}

	// Logged back in for real: the next retry plays.
	dev.setPlays(func(string) bool { return true })
	h.store.RetryPlatformNow("ip1", models.PlatformSpotify, time.Now())
	waitFor(t, "Spotify plays again", func() bool { return hasTelemetry(h.store, "PLATFORM_RECOVERED") })
	h.engine.StopDeviceWorker("ip1")
	if _, still := spotifyIssue(h, "ip1"); still {
		t.Fatalf("issue kept after Spotify played")
	}
	if l := lastTelemetry(h, "PLATFORM_RECOVERED"); !strings.Contains(l, "Spotify phát lại được") || !strings.Contains(l, "sau 2 lần tạm ngưng") {
		t.Fatalf("PLATFORM_RECOVERED: %q", l)
	}
}

// An album that plays between two that do not starts the count again; and
// with every platform of its albums paused, the phone waits and says so.
func TestPlatformCountResetsWhenItPlays(t *testing.T) {
	h := newIssueHarness(t, []models.MediaItem{
		longItem("sp1", models.PlatformSpotify),
		fastItem("sp2", models.PlatformSpotify),
		longItem("sp3", models.PlatformSpotify),
	})
	dev := h.flakyPhone("ip1", func(album string) bool { return album == "sp2" })
	if err := h.engine.StartDeviceWorker("ip1"); err != nil {
		t.Fatalf("start: %v", err)
	}

	// sp1 silent, sp2 plays, sp3 silent: when sp1 opens again, one failure.
	waitFor(t, "sp1 opened again", func() bool { return opensOf(dev.fakeDevice, "sp1") > 1+maxReopens })
	if hasTelemetry(h.store, "PLATFORM_BLOCKED") {
		t.Fatalf("paused although an album played between the two silent ones")
	}
	if iss, ok := spotifyIssue(h, "ip1"); !ok || iss.Fails != 1 || iss.Level != 0 {
		t.Fatalf("after sp3: %+v (found %v), want 1 failure", iss, ok)
	}

	// sp1 silent again: two in a row. Spotify is all this phone has.
	waitFor(t, "Spotify paused", func() bool { return hasTelemetry(h.store, "PLATFORM_BLOCKED") })
	waitFor(t, "waiting for a platform", func() bool { return hasTelemetry(h.store, "PLATFORMS_ALL_BLOCKED") })
	waitFor(t, "state says what it waits for", func() bool {
		return strings.Contains(deviceRow(h, "ip1").CurrentState, "chờ sửa tài khoản")
	})
	opens := dev.count(models.ActionOpenURL)
	time.Sleep(60 * testUnit)
	h.engine.StopDeviceWorker("ip1")
	if n := dev.count(models.ActionOpenURL); n != opens {
		t.Fatalf("albums opened while every platform was paused (%d → %d)", opens, n)
	}
	if n := countTelemetry(h, "PLATFORMS_ALL_BLOCKED"); n != 1 {
		t.Fatalf("PLATFORMS_ALL_BLOCKED logged %d times while waiting, want 1", n)
	}
	if l := lastTelemetry(h, "PLATFORMS_ALL_BLOCKED"); !strings.Contains(l, "Spotify") || !strings.Contains(l, "bấm Đã sửa tài khoản") {
		t.Fatalf("PLATFORMS_ALL_BLOCKED: %q", l)
	}
}

// One Apple Music album that cannot play on the phone (seen on an iPhone 8
// Plus on 06/12/2026: a US store album, MPMusicPlayer error 6) opening again
// never pauses Apple Music while the list has other Apple Music albums: the
// same album is counted once, and the repeat is logged with a hint to check
// the album.
func TestSameSilentAlbumDoesNotPausePlatform(t *testing.T) {
	h := newIssueHarness(t, []models.MediaItem{
		longItem("ambad", models.PlatformAppleMusic),
		fastItem("sp1", models.PlatformSpotify),
		fastItem("am2", models.PlatformAppleMusic),
	})
	dev := h.flakyPhone("ip1", func(album string) bool { return album != "ambad" })
	// ambad failed last time.
	h.store.RecordPlatformSilent("ip1", models.PlatformAppleMusic, "ambad", "x", time.Now())
	if err := h.engine.StartDeviceWorker("ip1"); err != nil {
		t.Fatalf("start: %v", err)
	}

	waitFor(t, "ambad silent again", func() bool { return hasTelemetry(h.store, "ALBUM_SILENT_AGAIN") })
	if l := lastTelemetry(h, "ALBUM_SILENT_AGAIN"); !strings.Contains(l, "Album 'ambad' lại không phát") || !strings.Contains(l, "Apple Music") {
		t.Fatalf("ALBUM_SILENT_AGAIN: %q", l)
	}
	if iss, ok := deviceRow(h, "ip1").IssueFor(models.PlatformAppleMusic); ok && (iss.Fails != 1 || iss.Level != 0) {
		t.Fatalf("Apple Music issue = %+v, want one failure", iss)
	}
	waitFor(t, "am2 played", func() bool { return opensOf(dev.fakeDevice, "am2") >= 1 && hasTelemetry(h.store, "ALBUM_COMPLETED") })
	waitFor(t, "Apple Music cleared", func() bool {
		_, ok := deviceRow(h, "ip1").IssueFor(models.PlatformAppleMusic)
		return !ok
	})
	h.engine.StopDeviceWorker("ip1")
	if hasTelemetry(h.store, "PLATFORM_BLOCKED") {
		t.Fatalf("Apple Music paused for one album that cannot play")
	}
}

// A platform with one album in the list cannot tell a bad album from an
// account that cannot play: that album counts every time it does not play
// (06/12/2026: the only Amazon album opened again and again on a phone
// logged out of Amazon Music).
func TestOnlyAlbumOfPlatformPausesIt(t *testing.T) {
	h := newIssueHarness(t, []models.MediaItem{
		longItem("ambad", models.PlatformAppleMusic),
		fastItem("sp1", models.PlatformSpotify),
	})
	h.flakyPhone("ip1", func(album string) bool { return album != "ambad" })
	if err := h.engine.StartDeviceWorker("ip1"); err != nil {
		t.Fatalf("start: %v", err)
	}

	waitFor(t, "Apple Music paused", func() bool { return hasTelemetry(h.store, "PLATFORM_BLOCKED") })
	h.engine.StopDeviceWorker("ip1")
	if n := countTelemetry(h, "MUSIC_STILL_STOPPED"); n != 2 {
		t.Fatalf("paused after %d silent albums, want 2", n)
	}
	if hasTelemetry(h.store, "ALBUM_SILENT_AGAIN") {
		t.Fatalf("the only Apple Music album was not counted again")
	}
	iss, ok := deviceRow(h, "ip1").IssueFor(models.PlatformAppleMusic)
	if !ok || !iss.WaitsForFix() || !strings.Contains(iss.Message, "album 'ambad', album Apple Music duy nhất trong danh sách, 2 lần liền mở mà không phát") {
		t.Fatalf("Apple Music issue = %+v (found %v)", iss, ok)
	}
}

// An album whose listening time runs out before the reopens give it up (1–2
// tracks of about 20 s, as on the production list) and that never played
// counts as an album that did not play: on 06/12/2026 a logged-out Amazon
// Music "completed" its album again and again and was never paused.
func TestAlbumEndingUnplayedCountsAsSilent(t *testing.T) {
	short := fastItem("amz1", models.PlatformAmazonMusic)
	short.Rule.MinListenSec, short.Rule.MaxListenSec = 20, 20
	short.Rule.MinTracks, short.Rule.MaxTracks = 1, 1
	h := newIssueHarness(t, []models.MediaItem{
		short,
		fastItem("am1", models.PlatformAppleMusic),
	})
	dev := h.flakyPhone("ip1", func(album string) bool { return !strings.HasPrefix(album, "amz") })
	if err := h.engine.StartDeviceWorker("ip1"); err != nil {
		t.Fatalf("start: %v", err)
	}

	waitFor(t, "Amazon paused", func() bool { return hasTelemetry(h.store, "PLATFORM_BLOCKED") })
	amazon := opensOf(dev.fakeDevice, "amz1")
	waitFor(t, "2 more Apple Music albums", func() bool { return opensOf(dev.fakeDevice, "am1") >= 3 })
	h.engine.StopDeviceWorker("ip1")

	if n := countTelemetry(h, "ALBUM_NOT_PLAYED"); n != 2 {
		t.Fatalf("ALBUM_NOT_PLAYED logged %d times, want 2", n)
	}
	if l := lastTelemetry(h, "ALBUM_NOT_PLAYED"); !strings.Contains(l, "Hết giờ nghe album 'amz1'") || !strings.Contains(l, "Amazon Music") {
		t.Fatalf("ALBUM_NOT_PLAYED: %q", l)
	}
	for _, l := range h.store.ListTelemetry(0) {
		if l.Action == "ALBUM_COMPLETED" && strings.Contains(l.Message, "amz1") {
			t.Fatalf("an album that never played was logged as completed: %q", l.Message)
		}
	}
	if !hasTelemetry(h.store, "ALBUM_COMPLETED") {
		t.Fatalf("Apple Music albums that played were not completed")
	}
	if n := opensOf(dev.fakeDevice, "amz1"); n != amazon {
		t.Fatalf("Amazon album opened while paused: %d opens, want %d", n, amazon)
	}
	iss, ok := deviceRow(h, "ip1").IssueFor(models.PlatformAmazonMusic)
	if !ok || !iss.WaitsForFix() || !strings.Contains(iss.Message, "album Amazon Music duy nhất trong danh sách") {
		t.Fatalf("Amazon issue = %+v (found %v)", iss, ok)
	}
}

// NO_ACK is the phone's Shortcuts failing, not the platform's: it never
// counts against the platform.
func TestNoAckDoesNotCountAgainstPlatform(t *testing.T) {
	h := newIssueHarness(t, []models.MediaItem{
		fastItem("sp1", models.PlatformSpotify),
		fastItem("sp2", models.PlatformSpotify),
	})
	dev := h.connect("ip1", "ack,playback", false, true) // never ACKs
	if err := h.engine.StartDeviceWorker("ip1"); err != nil {
		t.Fatalf("start: %v", err)
	}
	waitFor(t, "6 open_url attempts", func() bool { return dev.count(models.ActionOpenURL) >= 6 })
	h.engine.StopDeviceWorker("ip1")
	if !hasTelemetry(h.store, "NO_ACK") {
		t.Fatalf("missing NO_ACK")
	}
	if d := deviceRow(h, "ip1"); len(d.PlatformIssues) != 0 {
		t.Fatalf("NO_ACK counted against the platform: %+v", d.PlatformIssues)
	}
}

// What a phone with every platform paused waits for: the fix, the app, or
// either.
func TestFixWaitText(t *testing.T) {
	now := time.Now()
	catalog := []models.MediaItem{fastItem("sp", models.PlatformSpotify), fastItem("az", models.PlatformAmazonMusic)}
	fix := models.PlatformIssue{Platform: models.PlatformSpotify, Reason: models.IssueSilent, Level: 1, BlockedUntil: models.NoRetry}
	app := models.PlatformIssue{Platform: models.PlatformAmazonMusic, Reason: models.IssueNotInstalled, Level: 1, BlockedUntil: models.NoRetry}
	for _, c := range []struct {
		issues     []models.PlatformIssue
		log, state string
	}{
		{[]models.PlatformIssue{fix}, "bấm Đã sửa tài khoản", "chờ sửa tài khoản"},
		{[]models.PlatformIssue{app}, "cài app nhạc trên iPhone", "chờ cài app nhạc"},
		{[]models.PlatformIssue{fix, app}, "cài app nhạc trên iPhone, hoặc sửa tài khoản", "chờ cài app hoặc sửa tài khoản"},
	} {
		log, state := fixWaitText(&models.Device{PlatformIssues: c.issues}, catalog, now)
		if !strings.Contains(log, c.log) || !strings.Contains(state, c.state) {
			t.Errorf("%v: %q / %q", c.issues, log, state)
		}
	}
}
