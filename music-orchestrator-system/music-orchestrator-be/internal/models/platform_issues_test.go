package models

import (
	"testing"
	"time"
)

func TestPlatformRetrySec(t *testing.T) {
	for level, want := range map[int]int{1: 1800, 2: 3600, 3: 7200, 4: 14400, 5: 21600, 6: 21600, 20: 21600} {
		if got := PlatformRetrySec(level); got != want {
			t.Errorf("PlatformRetrySec(%d) = %d, want %d", level, got, want)
		}
	}
}

func TestRecordPlatformSilent(t *testing.T) {
	now := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	retry := func(level int) time.Duration { return time.Duration(PlatformRetrySec(level)) * time.Second }
	other := PlatformIssue{Platform: PlatformAmazonMusic, Fails: 1, Since: now}
	start := []PlatformIssue{other}

	issues, iss, blocked := RecordPlatformSilent(start, PlatformSpotify, "sp1", "lý do 1", now, retry)
	if blocked || iss.Fails != 1 || iss.Level != 0 || !iss.Since.Equal(now) || iss.Message != "" {
		t.Fatalf("first failure: %+v blocked=%v", iss, blocked)
	}
	if len(start) != 1 || len(issues) != 2 {
		t.Fatalf("lists: start %d, new %d (the caller's slice must not change)", len(start), len(issues))
	}

	t1 := now.Add(3 * time.Minute)
	before := issues
	issues, iss, blocked = RecordPlatformSilent(issues, PlatformSpotify, "sp2", "lý do 2", t1, retry)
	if !blocked || iss.Level != 1 || iss.Fails != 0 || iss.Message != "lý do 2" || iss.Reason != IssueSilent ||
		!iss.Since.Equal(now) || !iss.BlockedUntil.Equal(t1.Add(30*time.Minute)) {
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
	if d.PlatformUsable(PlatformSpotify, iss.BlockedUntil.Add(-time.Second)) || !d.PlatformUsable(PlatformSpotify, iss.BlockedUntil) {
		t.Fatalf("the pause must end exactly at BlockedUntil")
	}
	off := &Device{PlatformIssues: issues, DisabledPlatforms: []Platform{PlatformAmazonMusic}}
	if off.PlatformUsable(PlatformAmazonMusic, t1) {
		t.Fatalf("a platform turned off is never usable")
	}

	// The retry after the pause fails: paused again at once, twice as long.
	t2 := iss.BlockedUntil.Add(time.Minute)
	issues, iss, blocked = RecordPlatformSilent(issues, PlatformSpotify, "sp3", "lý do 3", t2, retry)
	if !blocked || iss.Level != 2 || !iss.BlockedUntil.Equal(t2.Add(time.Hour)) {
		t.Fatalf("failed retry: %+v blocked=%v", iss, blocked)
	}

	// "Thử lại ngay": the pause ends now, the issue stays, and a retry that
	// does not play pauses again with the next step.
	t3 := t2.Add(5 * time.Minute)
	retried, iss, ok := RetryPlatformNow(issues, PlatformSpotify, t3)
	if !ok || iss.Level != 2 || !iss.BlockedUntil.Equal(t3) || issues[1].BlockedUntil.Equal(t3) {
		t.Fatalf("retry now: %+v ok=%v (old list changed: %v)", iss, ok, issues[1].BlockedUntil.Equal(t3))
	}
	if d := (&Device{PlatformIssues: retried}); !d.PlatformUsable(PlatformSpotify, t3) {
		t.Fatalf("Spotify still paused after Thử lại ngay")
	}
	if _, iss, blocked = RecordPlatformSilent(retried, PlatformSpotify, "sp4", "x", t3, retry); !blocked || iss.Level != 3 {
		t.Fatalf("failed manual retry: %+v blocked=%v", iss, blocked)
	}
	if _, _, ok := RetryPlatformNow(issues, PlatformAmazonMusic, t3); ok {
		t.Fatalf("Amazon is only counting, not paused: nothing to retry")
	}
	if _, _, ok := RetryPlatformNow(issues, PlatformYouTube, t3); ok {
		t.Fatalf("YouTube has no issue")
	}

	issues, removed, had := RemovePlatformIssue(retried, PlatformSpotify)
	if !had || removed.Level != 2 || len(issues) != 1 || issues[0].Platform != PlatformAmazonMusic || len(retried) != 2 {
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
	retry := func(int) time.Duration { return 30 * time.Minute }

	issues, iss, blocked := RecordPlatformSilent(nil, PlatformAppleMusic, "mm", "x", now, retry)
	if blocked || iss.Fails != 1 || iss.LastAlbum != "mm" {
		t.Fatalf("first failure: %+v blocked=%v", iss, blocked)
	}
	if !RepeatSilentAlbum(issues, PlatformAppleMusic, "mm") || RepeatSilentAlbum(issues, PlatformAppleMusic, "th") ||
		RepeatSilentAlbum(issues, PlatformSpotify, "mm") || RepeatSilentAlbum(issues, PlatformAppleMusic, "") {
		t.Fatalf("RepeatSilentAlbum wrong")
	}
	again, iss, blocked := RecordPlatformSilent(issues, PlatformAppleMusic, "mm", "x", now.Add(3*time.Minute), retry)
	if blocked || iss.Fails != 1 || len(again) != 1 || again[0] != issues[0] {
		t.Fatalf("the same album again was counted: %+v blocked=%v", iss, blocked)
	}

	// A different album: paused.
	issues, iss, blocked = RecordPlatformSilent(again, PlatformAppleMusic, "th", "x", now.Add(5*time.Minute), retry)
	if !blocked || iss.Level != 1 || iss.LastAlbum != "th" {
		t.Fatalf("second album: %+v blocked=%v", iss, blocked)
	}
	// The retry opens the album that failed last: not counted, still
	// retrying; then a different one fails: paused again.
	t2 := iss.BlockedUntil.Add(time.Minute)
	issues, iss, blocked = RecordPlatformSilent(issues, PlatformAppleMusic, "th", "x", t2, retry)
	if blocked || iss.Level != 1 || !(&Device{PlatformIssues: issues}).PlatformUsable(PlatformAppleMusic, t2) {
		t.Fatalf("retry with the same album: %+v blocked=%v", iss, blocked)
	}
	if _, iss, blocked = RecordPlatformSilent(issues, PlatformAppleMusic, "mm", "x", t2, retry); !blocked || iss.Level != 2 {
		t.Fatalf("retry with another album: %+v blocked=%v", iss, blocked)
	}

	// An album without an ID always counts.
	issues, _, _ = RecordPlatformSilent(nil, PlatformSpotify, "", "x", now, retry)
	if _, _, blocked = RecordPlatformSilent(issues, PlatformSpotify, "", "x", now, retry); !blocked {
		t.Fatalf("two albums without an ID did not pause")
	}
}
