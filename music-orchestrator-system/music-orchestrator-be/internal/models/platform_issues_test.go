package models

import (
	"testing"
	"time"
)

func TestRecordPlatformSilent(t *testing.T) {
	now := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	other := PlatformIssue{Platform: PlatformAmazonMusic, Fails: 1, Since: now}
	start := []PlatformIssue{other}

	issues, iss, blocked := RecordPlatformSilent(start, PlatformSpotify, "sp1", "lý do 1", now)
	if blocked || iss.Fails != 1 || iss.Level != 0 || !iss.Since.Equal(now) || iss.Message != "" || iss.WaitsForFix() {
		t.Fatalf("first failure: %+v blocked=%v", iss, blocked)
	}
	if len(start) != 1 || len(issues) != 2 {
		t.Fatalf("lists: start %d, new %d (the caller's slice must not change)", len(start), len(issues))
	}

	t1 := now.Add(3 * time.Minute)
	before := issues
	issues, iss, blocked = RecordPlatformSilent(issues, PlatformSpotify, "sp2", "lý do 2", t1)
	if !blocked || iss.Level != 1 || iss.Fails != 0 || iss.Message != "lý do 2" || iss.Reason != IssueSilent ||
		!iss.Since.Equal(now) || !iss.BlockedUntil.Equal(NoRetry) || !iss.WaitsForFix() || iss.WaitsForApp() {
		t.Fatalf("second failure: %+v blocked=%v", iss, blocked)
	}
	if before[1].Level != 0 {
		t.Fatalf("the earlier list was changed in place")
	}
	d := &Device{PlatformIssues: issues}
	if !d.PlatformBlocked(PlatformSpotify, t1) || d.PlatformUsable(PlatformSpotify, t1) || !d.PlatformOn(PlatformSpotify) {
		t.Fatalf("Spotify should be paused, its switch on")
	}
	if d.PlatformBlocked(PlatformAmazonMusic, t1) || !d.PlatformUsable(PlatformAmazonMusic, t1) {
		t.Fatalf("one failure does not pause Amazon")
	}
	// No timer ends it.
	if d.PlatformUsable(PlatformSpotify, t1.AddDate(50, 0, 0)) {
		t.Fatalf("the pause ended by itself")
	}
	off := &Device{PlatformIssues: issues, DisabledPlatforms: []Platform{PlatformAmazonMusic}}
	if off.PlatformUsable(PlatformAmazonMusic, t1) {
		t.Fatalf("a platform turned off is never usable")
	}

	// "Đã sửa tài khoản": the pause ends now, the issue stays, and a retry
	// that does not play pauses again, with no end either.
	t3 := t1.Add(5 * time.Hour)
	retried, iss, ok := RetryPlatformNow(issues, PlatformSpotify, t3)
	if !ok || iss.Level != 1 || !iss.BlockedUntil.Equal(t3) || iss.WaitsForFix() || issues[1].BlockedUntil.Equal(t3) {
		t.Fatalf("fixed: %+v ok=%v (old list changed: %v)", iss, ok, issues[1].BlockedUntil.Equal(t3))
	}
	if d := (&Device{PlatformIssues: retried}); !d.PlatformUsable(PlatformSpotify, t3) {
		t.Fatalf("Spotify still paused after Đã sửa tài khoản")
	}
	if _, iss, blocked = RecordPlatformSilent(retried, PlatformSpotify, "sp4", "x", t3); !blocked || iss.Level != 2 || !iss.WaitsForFix() {
		t.Fatalf("failed retry after the fix: %+v blocked=%v", iss, blocked)
	}
	if _, _, ok := RetryPlatformNow(issues, PlatformAmazonMusic, t3); ok {
		t.Fatalf("Amazon is only counting, not paused: nothing to retry")
	}
	if _, _, ok := RetryPlatformNow(issues, PlatformYouTube, t3); ok {
		t.Fatalf("YouTube has no issue")
	}

	// A pause saved before pauses stopped ending on a timer still ends on
	// it, and is not one waiting for the fix.
	legacy := PlatformIssue{Platform: PlatformSpotify, Reason: IssueSilent, Level: 1, BlockedUntil: t1.Add(30 * time.Minute)}
	if legacy.WaitsForFix() || !(&Device{PlatformIssues: []PlatformIssue{legacy}}).PlatformUsable(PlatformSpotify, t1.Add(31*time.Minute)) {
		t.Fatalf("timed pause from before: %+v", legacy)
	}

	issues, removed, had := RemovePlatformIssue(retried, PlatformSpotify)
	if !had || removed.Level != 1 || len(issues) != 1 || issues[0].Platform != PlatformAmazonMusic || len(retried) != 2 {
		t.Fatalf("remove: %+v had=%v left=%+v", removed, had, issues)
	}
	issues, _, _ = RemovePlatformIssue(issues, PlatformAmazonMusic)
	if issues != nil {
		t.Fatalf("an empty list must be nil (omitted from JSON), got %#v", issues)
	}
	if _, _, had := RemovePlatformIssue(nil, PlatformSpotify); had {
		t.Fatalf("removed from an empty list")
	}
}

// One album that cannot play (not sold in the account's country, taken
// down) failing again and again never pauses its platform: only different
// albums count, and the retry after a pause needs a different album too.
func TestSameSilentAlbumCountsOnce(t *testing.T) {
	now := time.Date(2026, 12, 6, 19, 52, 0, 0, time.UTC)

	issues, iss, blocked := RecordPlatformSilent(nil, PlatformAppleMusic, "mm", "x", now)
	if blocked || iss.Fails != 1 || iss.LastAlbum != "mm" {
		t.Fatalf("first failure: %+v blocked=%v", iss, blocked)
	}
	if !RepeatSilentAlbum(issues, PlatformAppleMusic, "mm") || RepeatSilentAlbum(issues, PlatformAppleMusic, "th") ||
		RepeatSilentAlbum(issues, PlatformSpotify, "mm") || RepeatSilentAlbum(issues, PlatformAppleMusic, "") {
		t.Fatalf("RepeatSilentAlbum wrong")
	}
	again, iss, blocked := RecordPlatformSilent(issues, PlatformAppleMusic, "mm", "x", now.Add(3*time.Minute))
	if blocked || iss.Fails != 1 || len(again) != 1 || again[0] != issues[0] {
		t.Fatalf("the same album again was counted: %+v blocked=%v", iss, blocked)
	}

	// A different album: paused.
	issues, iss, blocked = RecordPlatformSilent(again, PlatformAppleMusic, "th", "x", now.Add(5*time.Minute))
	if !blocked || iss.Level != 1 || iss.LastAlbum != "th" {
		t.Fatalf("second album: %+v blocked=%v", iss, blocked)
	}
	// The retry after "Đã sửa tài khoản" opens the album that failed last:
	// not counted, still retrying; then a different one fails: paused again.
	t2 := now.Add(time.Hour)
	issues, _, _ = RetryPlatformNow(issues, PlatformAppleMusic, t2)
	issues, iss, blocked = RecordPlatformSilent(issues, PlatformAppleMusic, "th", "x", t2)
	if blocked || iss.Level != 1 || !(&Device{PlatformIssues: issues}).PlatformUsable(PlatformAppleMusic, t2) {
		t.Fatalf("retry with the same album: %+v blocked=%v", iss, blocked)
	}
	if _, iss, blocked = RecordPlatformSilent(issues, PlatformAppleMusic, "mm", "x", t2); !blocked || iss.Level != 2 {
		t.Fatalf("retry with another album: %+v blocked=%v", iss, blocked)
	}

	// An album without an ID always counts.
	issues, _, _ = RecordPlatformSilent(nil, PlatformSpotify, "", "x", now)
	if _, _, blocked = RecordPlatformSilent(issues, PlatformSpotify, "", "x", now); !blocked {
		t.Fatalf("two albums without an ID did not pause")
	}
}

// An app the iPhone says is missing pauses its platform at once and with
// no retry time; counting silent albums and "Đã sửa tài khoản" leave that
// pause alone, and only the app being installed ends it.
func TestMarkAppMissing(t *testing.T) {
	now := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	start := []PlatformIssue{{Platform: PlatformAppleMusic, Fails: 1, Since: now}}

	issues, iss, news := MarkAppMissing(start, PlatformSpotify, "chưa cài app Spotify", now)
	if !news || !iss.WaitsForApp() || iss.Level != 1 || iss.Fails != 0 || !iss.BlockedUntil.Equal(NoRetry) ||
		!iss.Since.Equal(now) || iss.Message != "chưa cài app Spotify" {
		t.Fatalf("missing app: %+v news=%v", iss, news)
	}
	if len(start) != 1 || len(issues) != 2 {
		t.Fatalf("lists: start %d, new %d (the caller's slice must not change)", len(start), len(issues))
	}
	d := &Device{PlatformIssues: issues}
	far := now.AddDate(50, 0, 0)
	if d.PlatformUsable(PlatformSpotify, far) || !d.PlatformOn(PlatformSpotify) {
		t.Fatalf("Spotify must stay paused with no end, its switch on")
	}

	// Said again on every reconnect: nothing new.
	later := now.Add(time.Hour)
	if again, iss2, news := MarkAppMissing(issues, PlatformSpotify, "x", later); news || !iss2.Since.Equal(now) || &again[0] != &issues[0] {
		t.Fatalf("repeat report: %+v news=%v", iss2, news)
	}
	if _, iss2, paused := RecordPlatformSilent(issues, PlatformSpotify, "sp1", "x", later); paused || !iss2.WaitsForApp() {
		t.Fatalf("a silent album changed the missing-app pause: %+v paused=%v", iss2, paused)
	}
	if _, _, ok := RetryPlatformNow(issues, PlatformSpotify, later); ok {
		t.Fatalf("Đã sửa tài khoản ended a missing-app pause")
	}

	// A platform already paused for silent albums keeps its level and start.
	silent := []PlatformIssue{{Platform: PlatformAmazonMusic, Reason: IssueSilent, Level: 2, Since: now,
		BlockedUntil: now.Add(time.Hour)}}
	_, iss, news = MarkAppMissing(silent, PlatformAmazonMusic, "chưa cài app Amazon Music", later)
	if !news || iss.Level != 2 || !iss.Since.Equal(now) || !iss.WaitsForApp() || !iss.BlockedUntil.Equal(NoRetry) {
		t.Fatalf("paused platform found missing: %+v", iss)
	}

	// Installed: only the missing-app pause ends.
	out, removed, had := MarkAppInstalled(issues, PlatformSpotify)
	if !had || removed.Platform != PlatformSpotify || len(out) != 1 || out[0].Platform != PlatformAppleMusic || len(issues) != 2 {
		t.Fatalf("installed: out %+v removed %+v had %v", out, removed, had)
	}
	if out, _, had := MarkAppInstalled(silent, PlatformAmazonMusic); had || len(out) != 1 {
		t.Fatalf("an app report ended a pause for silent albums")
	}
	if _, _, had := MarkAppInstalled(issues, PlatformYouTube); had {
		t.Fatalf("YouTube has no issue")
	}
}
