package models

import (
	"slices"
	"time"
)

// A platform that keeps failing on one phone (account logged out, network,
// music app stuck) is paused on that phone for a while, so the phone plays
// its other platforms instead of reopening albums that cannot play. The
// operator's own switches (DisabledPlatforms) are left alone: an error is a
// separate, temporary layer on top of them.

// PlatformBlockAfter different albums in a row of one platform that open but
// never play pause that platform on the phone. The same album failing again
// is not counted: one album that cannot play (not sold in the account's
// country, taken down) says little about the platform.
const PlatformBlockAfter = 2

// The first pause lasts PlatformRetryBaseSec; each pause that follows a
// failed retry lasts twice as long, up to PlatformRetryMaxSec (seconds).
const (
	PlatformRetryBaseSec = 30 * 60
	PlatformRetryMaxSec  = 6 * 60 * 60
)

// Why a platform failed on a phone (PlatformIssue.Reason).
const (
	// The server opened albums of the platform that never played. The app
	// cannot see inside Spotify, Amazon or YouTube Music, so the cause may
	// be a logged-out account, the network or the music app.
	IssueSilent = "silent"
)

// PlatformIssue is a platform failing on one phone: counted from the first
// album that would not play, paused (Level > 0) after PlatformBlockAfter of
// them, and removed once an album of it plays (or "Thử lại ngay").
type PlatformIssue struct {
	Platform Platform `json:"platform"`
	Reason   string   `json:"reason"`
	// Message says why, for the dashboard and Telegram.
	Message string `json:"message"`
	// Fails counts the different albums in a row that would not play since
	// the last pause.
	Fails int `json:"fails"`
	// LastAlbum is the catalog ID of the last album of the platform that
	// would not play. That album failing again is not counted.
	LastAlbum string `json:"last_album,omitempty"`
	// Level counts the pauses in a row: 0 while only counting, 1 after the
	// first pause, 2 after a retry that failed too, and so on.
	Level int `json:"level"`
	// Since is the first failure of this run.
	Since time.Time `json:"since"`
	// BlockedUntil: no album of the platform opens on the phone before it.
	// After it the platform is tried again; the next album of it clears the
	// issue if it plays, else pauses the platform again for longer.
	BlockedUntil time.Time `json:"blocked_until"`
}

// PlatformRetrySec is how long pause number level lasts, in seconds:
// 30 min, 1 h, 2 h, 4 h, then 6 h.
func PlatformRetrySec(level int) int {
	sec := PlatformRetryBaseSec
	for i := 1; i < level && sec < PlatformRetryMaxSec; i++ {
		sec *= 2
	}
	return min(sec, PlatformRetryMaxSec)
}

// IssueFor returns the phone's issue for platform p, if any.
func (d *Device) IssueFor(p Platform) (PlatformIssue, bool) {
	i := slices.IndexFunc(d.PlatformIssues, func(iss PlatformIssue) bool { return iss.Platform == p })
	if i < 0 {
		return PlatformIssue{}, false
	}
	return d.PlatformIssues[i], true
}

// PlatformBlocked reports whether p is paused for errors on the phone at now.
func (d *Device) PlatformBlocked(p Platform, now time.Time) bool {
	iss, ok := d.IssueFor(p)
	return ok && iss.Level > 0 && now.Before(iss.BlockedUntil)
}

// PlatformUsable reports whether albums of p may open on the phone at now:
// turned on on the dashboard and not paused for errors.
func (d *Device) PlatformUsable(p Platform, now time.Time) bool {
	return d.PlatformOn(p) && !d.PlatformBlocked(p, now)
}

// RepeatSilentAlbum reports whether album (a catalog ID) is the album of p
// that last failed to play on the phone: failing again, it is not counted.
func RepeatSilentAlbum(issues []PlatformIssue, p Platform, album string) bool {
	i := slices.IndexFunc(issues, func(x PlatformIssue) bool { return x.Platform == p })
	return i >= 0 && album != "" && issues[i].LastAlbum == album
}

// RecordPlatformSilent counts album (a catalog ID, "" if unknown) of p that
// opened but never played. It pauses p after PlatformBlockAfter different
// albums in a row, or at once when the album was the retry after a pause;
// the album that failed last time failing again changes nothing
// (RepeatSilentAlbum). It returns the new issue list (a new slice: copies
// of the device handed out keep theirs), p's issue, and whether p was
// paused just now; msg becomes the issue's message then.
func RecordPlatformSilent(issues []PlatformIssue, p Platform, album, msg string, now time.Time, retry func(level int) time.Duration) ([]PlatformIssue, PlatformIssue, bool) {
	iss, i := PlatformIssue{Platform: p, Reason: IssueSilent, Since: now}, -1
	if j := slices.IndexFunc(issues, func(x PlatformIssue) bool { return x.Platform == p }); j >= 0 {
		iss, i = issues[j], j
	}
	if RepeatSilentAlbum(issues, p, album) {
		return issues, iss, false
	}
	iss.Fails++
	iss.LastAlbum = album
	retried := iss.Level > 0 && !now.Before(iss.BlockedUntil)
	blocked := iss.Fails >= PlatformBlockAfter || retried
	if blocked {
		iss.Level++
		iss.Fails = 0
		iss.Reason = IssueSilent
		iss.Message = msg
		iss.BlockedUntil = now.Add(retry(iss.Level))
	}
	out := slices.Clone(issues)
	if i >= 0 {
		out[i] = iss
	} else {
		out = append(out, iss)
	}
	return out, iss, blocked
}

// RemovePlatformIssue drops p's issue. It returns the new list (a new
// slice, nil when empty) and the issue removed, if there was one.
func RemovePlatformIssue(issues []PlatformIssue, p Platform) ([]PlatformIssue, PlatformIssue, bool) {
	i := slices.IndexFunc(issues, func(x PlatformIssue) bool { return x.Platform == p })
	if i < 0 {
		return issues, PlatformIssue{}, false
	}
	removed := issues[i]
	out := slices.Delete(slices.Clone(issues), i, i+1)
	if len(out) == 0 {
		out = nil
	}
	return out, removed, true
}

// RetryPlatformNow ends p's pause at now ("Thử lại ngay" on the dashboard):
// the next album of p is the retry. The issue stays until an album of p
// plays, and a retry that does not play pauses p again, for longer. It
// returns the new list (a new slice), p's issue, and false when p is not
// paused (no issue, or only counting).
func RetryPlatformNow(issues []PlatformIssue, p Platform, now time.Time) ([]PlatformIssue, PlatformIssue, bool) {
	i := slices.IndexFunc(issues, func(x PlatformIssue) bool { return x.Platform == p })
	if i < 0 || issues[i].Level == 0 {
		return issues, PlatformIssue{}, false
	}
	out := slices.Clone(issues)
	if out[i].BlockedUntil.After(now) {
		out[i].BlockedUntil = now
	}
	return out, out[i], true
}
