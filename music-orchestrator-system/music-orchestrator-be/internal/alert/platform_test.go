package alert

import (
	"context"
	"strings"
	"testing"
	"time"

	"music-orchestrator-be/internal/models"
	"music-orchestrator-be/internal/store"
)

// pause makes platform p paused on the phone: two albums that never played.
func pause(st *store.Store, id string, p models.Platform, msg string) models.PlatformIssue {
	now := time.Now()
	st.RecordPlatformSilent(id, p, "a1", msg, now)
	iss, _ := st.RecordPlatformSilent(id, p, "a2", msg, now)
	return iss
}

func TestPlatformPausedThenPlaysAgain(t *testing.T) {
	st, m, rec := setup(t)
	ctx := context.Background()
	st.UpsertDevice("ip1", "iPhone", "iOS-18", "")
	st.SetDeviceDisplayName("ip1", "Máy 01")

	// One album that did not play is not news.
	st.RecordPlatformSilent("ip1", models.PlatformSpotify, "a1", "x", time.Now())
	m.check(ctx, time.Now())
	m.wait()
	if len(rec.events()) != 0 {
		t.Fatalf("alerted on a count of one: %v", rec.events())
	}

	st.RecordPlatformSilent("ip1", models.PlatformSpotify, "a2", "2 album khác nhau liền mở mà không phát (có thể tài khoản Spotify bị đăng xuất).", time.Now())
	m.check(ctx, time.Now())
	m.check(ctx, time.Now().Add(time.Minute)) // still paused: no repeat
	m.wait()
	if got := rec.events(); len(got) != 1 || got[0] != "platform_paused:ip1" {
		t.Fatalf("want one pause alert, got %v", got)
	}
	text := rec.sent[0].Text
	for _, want := range []string{"⚠️ Máy 01: tạm ngưng Spotify, chờ bấm Đã sửa tài khoản.",
		"Lý do: 2 album khác nhau liền mở mà không phát (có thể tài khoản Spotify bị đăng xuất).",
		"Có thể tài khoản đã bị thoát", "server không tự thử lại", "\"Đã sửa tài khoản\" ở mục iPhone cần kiểm tra tài khoản", "ID ip1)"} {
		if !strings.Contains(text, want) {
			t.Fatalf("pause text lacks %q: %q", want, text)
		}
	}
	if strings.Contains(text, "..") {
		t.Fatalf("double full stop: %q", text)
	}

	// "Đã sửa tài khoản" but the album tried does not play either: the
	// fix did not work, said again; a check while retrying says nothing.
	st.RetryPlatformNow("ip1", models.PlatformSpotify, time.Now())
	m.check(ctx, time.Now())
	st.RecordPlatformSilent("ip1", models.PlatformSpotify, "a3", "album thử sau khi bấm Đã sửa tài khoản vẫn không phát", time.Now())
	m.check(ctx, time.Now())
	m.check(ctx, time.Now().Add(time.Minute))
	m.wait()
	if got := rec.events(); len(got) != 2 || got[1] != "platform_paused:ip1" {
		t.Fatalf("want a second pause alert after the failed fix, got %v", got)
	}
	if !strings.Contains(rec.sent[1].Text, "album thử sau khi bấm Đã sửa tài khoản vẫn không phát") {
		t.Fatalf("second pause text: %q", rec.sent[1].Text)
	}

	st.RetryPlatformNow("ip1", models.PlatformSpotify, time.Now())
	st.PlatformPlayed("ip1", models.PlatformSpotify)
	m.check(ctx, time.Now())
	m.wait()
	if got := rec.events(); len(got) != 3 || got[2] != "platform_back:ip1" {
		t.Fatalf("want a plays-again alert, got %v", got)
	}
	if !strings.Contains(rec.sent[2].Text, "✅ Máy 01: Spotify phát lại được") {
		t.Fatalf("plays-again text: %q", rec.sent[2].Text)
	}

	// Paused again later: a new run, a new alert. Without "báo thêm khi
	// kết nối lại" its end is not reported.
	pause(st, "ip1", models.PlatformSpotify, "x")
	m.check(ctx, time.Now())
	st.UpdateSettings(func(s *models.SystemSettings) { s.AlertOnRecovery = false })
	st.PlatformPlayed("ip1", models.PlatformSpotify)
	m.check(ctx, time.Now())
	m.wait()
	if got := rec.events(); len(got) != 4 || got[3] != "platform_paused:ip1" {
		t.Fatalf("want a new pause alert and no plays-again, got %v", got)
	}
}

// Platforms paused in one check share one message, one line each, sorted
// by phone name; one phone with two platforms is one phone.
func TestPlatformPausesGrouped(t *testing.T) {
	st, m, rec := setup(t)
	ctx := context.Background()
	for id, name := range map[string]string{"ip1": "Máy 10", "ip2": "Máy 2"} {
		st.UpsertDevice(id, "iPhone", "iOS-18", "")
		st.SetDeviceDisplayName(id, name)
	}
	pause(st, "ip1", models.PlatformSpotify, "a")
	pause(st, "ip1", models.PlatformAmazonMusic, "b")
	pause(st, "ip2", models.PlatformSpotify, "c")
	m.check(ctx, time.Now())
	m.wait()
	if got := rec.events(); len(got) != 1 || !sameIDs(rec.sent[0].DeviceIDs, []string{"ip1", "ip2"}) || len(rec.sent[0].DeviceIDs) != 2 {
		t.Fatalf("want one grouped pause message, got %v", got)
	}
	text := rec.sent[0].Text
	if !strings.Contains(text, "Tạm ngưng 3 nền tảng lỗi") || strings.Count(text, "\n• ") != 3 {
		t.Fatalf("grouped text: %q", text)
	}
	i2, i10s, i10a := strings.Index(text, "Máy 2 – Spotify"), strings.Index(text, "Máy 10 – Spotify"), strings.Index(text, "Máy 10 – Amazon Music")
	if i2 < 0 || i10s < 0 || i10a < 0 || !(i2 < i10s && i10s < i10a) {
		t.Fatalf("lines out of order: %q", text)
	}

	st.PlatformPlayed("ip1", models.PlatformSpotify)
	st.PlatformPlayed("ip2", models.PlatformSpotify)
	m.check(ctx, time.Now())
	m.wait()
	if got := rec.events(); len(got) != 2 || !strings.Contains(rec.sent[1].Text, "✅ 2 nền tảng phát lại được") {
		t.Fatalf("grouped plays-again: %v %q", got, rec.sent[len(rec.sent)-1].Text)
	}
}

// A pause from before the server started was reported by the server running
// then: not again. That it ends is. A phone deleted is forgotten quietly.
// With alerts off nothing is sent.
func TestPlatformPauseFromBeforeStart(t *testing.T) {
	st, _, rec := setup(t)
	ctx := context.Background()
	st.UpsertDevice("ip1", "iPhone", "iOS-18", "")
	st.UpsertDevice("ip2", "iPhone", "iOS-18", "")
	pause(st, "ip1", models.PlatformSpotify, "x")
	pause(st, "ip2", models.PlatformSpotify, "x")

	m := NewMonitor(st, Telegram{}) // the server starts now
	m.send = rec.send
	m.check(ctx, time.Now())
	m.wait()
	if len(rec.events()) != 0 {
		t.Fatalf("a pause from before the start was reported: %v", rec.events())
	}
	st.DeleteDevice("ip2")
	st.PlatformPlayed("ip1", models.PlatformSpotify)
	m.check(ctx, time.Now())
	m.wait()
	if got := rec.events(); len(got) != 1 || got[0] != "platform_back:ip1" {
		t.Fatalf("want only ip1 playing again, got %v", got)
	}

	st.UpdateSettings(func(s *models.SystemSettings) { s.AlertEnabled = false })
	pause(st, "ip1", models.PlatformAmazonMusic, "x")
	m.check(ctx, time.Now())
	m.wait()
	if got := rec.events(); len(got) != 1 {
		t.Fatalf("alerts off, still sent: %v", got)
	}
}

// A platform paused because the iPhone lacks its app says to install the
// app, not to press "Đã sửa tài khoản", and its end says the app was
// installed.
func TestPlatformPausedForMissingApp(t *testing.T) {
	st, m, rec := setup(t)
	ctx := context.Background()
	st.UpsertDevice("ip1", "iPhone", "iOS-18", "")
	st.SetDeviceDisplayName("ip1", "Máy 01")
	st.PlatformAppMissing("ip1", models.PlatformSpotify, "iPhone báo chưa cài app Spotify (mở link sẽ ra trình duyệt, không phát)", time.Now())
	m.check(ctx, time.Now())
	m.check(ctx, time.Now().Add(time.Hour)) // still missing: no repeat
	m.wait()
	if got := rec.events(); len(got) != 1 || got[0] != "platform_paused:ip1" {
		t.Fatalf("want one pause alert, got %v", got)
	}
	text := rec.sent[0].Text
	for _, want := range []string{"⚠️ Máy 01: tạm ngưng Spotify, tới khi iPhone báo đã cài app.",
		"Lý do: iPhone báo chưa cài app Spotify", "Cài app trên iPhone rồi mở MusicBridgeApp"} {
		if !strings.Contains(text, want) {
			t.Fatalf("pause text lacks %q: %q", want, text)
		}
	}
	if strings.Contains(text, "Đã sửa tài khoản") || strings.Contains(text, "9999") {
		t.Fatalf("pause text for a missing app: %q", text)
	}

	// With a pause for silent albums in the same check, the general advice.
	pause(st, "ip1", models.PlatformAmazonMusic, "x")
	st.UpsertDevice("ip2", "iPhone", "iOS-18", "")
	st.PlatformAppMissing("ip2", models.PlatformSpotify, "chưa cài app Spotify", time.Now())
	m.check(ctx, time.Now())
	m.wait()
	if got := rec.events(); len(got) != 2 || !strings.Contains(rec.sent[1].Text, "Đã sửa tài khoản") ||
		!strings.Contains(rec.sent[1].Text, "tới khi iPhone báo đã cài app") {
		t.Fatalf("mixed pauses: %v %q", got, rec.sent[len(rec.sent)-1].Text)
	}

	st.PlatformAppInstalled("ip1", models.PlatformSpotify)
	m.check(ctx, time.Now())
	m.wait()
	if got := rec.events(); len(got) != 3 || got[2] != "platform_back:ip1" ||
		!strings.Contains(rec.sent[2].Text, "✅ Máy 01: đã cài app Spotify, máy mở lại album của nó") {
		t.Fatalf("installed: %v %q", got, rec.sent[len(rec.sent)-1].Text)
	}
}
