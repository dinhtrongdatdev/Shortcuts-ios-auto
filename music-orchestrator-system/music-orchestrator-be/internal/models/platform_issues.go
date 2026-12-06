package models

import (
	"slices"
	"time"
)

// A platform that keeps failing on one phone (account logged out, network,
// music app stuck, app not installed) is paused on that phone, so the phone
// plays its other platforms instead of reopening albums that cannot play.
// No timer ends the pause: the operator fixes the phone and presses "Đã sửa
// tài khoản" on the dashboard, or the iPhone says the missing app is
// installed. The operator's own switches (DisabledPlatforms) are left
// alone: an error is a separate layer on top of them.

// PlatformBlockAfter different albums in a row of one platform that open but
// never play pause that platform on the phone. The same album failing again
// is not counted: one album that cannot play (not sold in the account's
// country, taken down) says little about the platform. The platform's only
// album in the list is the exception: the engine counts it every time.
const PlatformBlockAfter = 2

// Why a platform failed on a phone (PlatformIssue.Reason).
const (
	// The server opened albums of the platform that never played. The app
	// cannot see inside Spotify, Amazon or YouTube Music, so the cause may
	// be a logged-out account, the network or the music app; the dashboard
	// lists it as an account to check. Paused until "Đã sửa tài khoản".
	IssueSilent = "silent"
	// The iPhone says the platform's app is not installed (app v4.6+): iOS
	// would open its links in Safari, where the album never plays. Paused
	// with no retry until the iPhone says the app is there.
	IssueNotInstalled = "not_installed"
)

// PlatformStatusType is the message an iPhone (app v4.6+) sends for each
// music app it checks: {"type":"platform_status","platform":"spotify",
// "state":"ok"} or {..., "state":"error","reason":"not_installed"}.
const PlatformStatusType = "platform_status"

// NoRetry is BlockedUntil for a pause that no timer ends: only "Đã sửa tài
// khoản" on the dashboard (RetryPlatformNow), or the iPhone saying the app
// is installed (MarkAppInstalled), does. Pauses saved before 06/12/2026 may
// still end on a timer.
var NoRetry = time.Date(9999, 12, 31, 0, 0, 0, 0, time.UTC)

// PlatformIssue is a platform failing on one phone: counted from the first
// album that would not play, paused (Level > 0) after PlatformBlockAfter of
// them, and removed once an album of it plays after "Đã sửa tài khoản".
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
	// first pause, 2 after "Đã sửa tài khoản" when the album tried then
	// did not play either, and so on.
	Level int `json:"level"`
	// Since is the first failure of this run.
	Since time.Time `json:"since"`
	// BlockedUntil: no album of the platform opens on the phone before it.
	// NoRetry while paused; set to the press of "Đã sửa tài khoản", after
	// which the next album of the platform clears the issue if it plays,
	// else pauses the platform again.
	BlockedUntil time.Time `json:"blocked_until"`
}

// WaitsForApp reports whether the pause lasts until the iPhone says the
// platform's app is installed: "Đã sửa tài khoản" does not end it.
func (iss PlatformIssue) WaitsForApp() bool { return iss.Reason == IssueNotInstalled }

// WaitsForFix reports whether p is paused for albums that did not play
// (most likely a logged-out account) until the operator presses "Đã sửa
// tài khoản".
func (iss PlatformIssue) WaitsForFix() bool {
	return iss.Reason == IssueSilent && iss.Level > 0 && !iss.BlockedUntil.Before(NoRetry)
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

// RecordPlatformSilent counts album (a catalog ID; "" for an album that
// counts even when it failed last time: unknown, or p's only album in the
// list) of p that opened but never played. It pauses p, with no end (NoRetry), after
// PlatformBlockAfter different albums in a row, or at once when the album
// was the retry after "Đã sửa tài khoản"; the album that failed last time
// failing again changes nothing (RepeatSilentAlbum). It returns the new
// issue list (a new slice: copies of the device handed out keep theirs),
// p's issue, and whether p was paused just now; msg becomes the issue's
// message then.
func RecordPlatformSilent(issues []PlatformIssue, p Platform, album, msg string, now time.Time) ([]PlatformIssue, PlatformIssue, bool) {
	iss, i := PlatformIssue{Platform: p, Reason: IssueSilent, Since: now}, -1
	if j := slices.IndexFunc(issues, func(x PlatformIssue) bool { return x.Platform == p }); j >= 0 {
		iss, i = issues[j], j
	}
	if RepeatSilentAlbum(issues, p, album) || iss.WaitsForApp() {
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
		iss.BlockedUntil = NoRetry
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

// RetryPlatformNow ends p's pause at now ("Đã sửa tài khoản" on the
// dashboard): the next album of p is the retry. The issue stays until an
// album of p plays, and a retry that does not play pauses p again. It
// returns the new list (a new slice), p's issue, and false when p is not
// paused (no issue, or only counting) or waits for its app, which no retry
// brings back.
func RetryPlatformNow(issues []PlatformIssue, p Platform, now time.Time) ([]PlatformIssue, PlatformIssue, bool) {
	i := slices.IndexFunc(issues, func(x PlatformIssue) bool { return x.Platform == p })
	if i < 0 || issues[i].Level == 0 || issues[i].WaitsForApp() {
		return issues, PlatformIssue{}, false
	}
	out := slices.Clone(issues)
	if out[i].BlockedUntil.After(now) {
		out[i].BlockedUntil = now
	}
	return out, out[i], true
}

// MarkAppMissing pauses p because the iPhone says its app is not installed:
// no album of p opens until MarkAppInstalled. msg says why. It returns the
// new list (a new slice), p's issue, and whether this is news (p was not
// already waiting for its app). A pause already running keeps its Since,
// so the alert monitor does not report it twice.
func MarkAppMissing(issues []PlatformIssue, p Platform, msg string, now time.Time) ([]PlatformIssue, PlatformIssue, bool) {
	iss, i := PlatformIssue{Platform: p, Since: now}, -1
	if j := slices.IndexFunc(issues, func(x PlatformIssue) bool { return x.Platform == p }); j >= 0 {
		iss, i = issues[j], j
		if iss.WaitsForApp() {
			return issues, iss, false
		}
		if iss.Level == 0 {
			iss.Since = now
		}
	}
	iss.Reason = IssueNotInstalled
	iss.Message = msg
	iss.Fails = 0
	iss.Level = max(iss.Level, 1)
	iss.BlockedUntil = NoRetry
	out := slices.Clone(issues)
	if i >= 0 {
		out[i] = iss
	} else {
		out = append(out, iss)
	}
	return out, iss, true
}

// MarkAppInstalled ends a pause of p that waited for its app (the iPhone
// says it is installed now). Other issues of p stay: one from albums that
// did not play ends only when an album of p plays. It returns the new list
// (a new slice, nil when empty), the issue removed, and whether there was
// one.
func MarkAppInstalled(issues []PlatformIssue, p Platform) ([]PlatformIssue, PlatformIssue, bool) {
	if iss, ok := (&Device{PlatformIssues: issues}).IssueFor(p); !ok || !iss.WaitsForApp() {
		return issues, PlatformIssue{}, false
	}
	return RemovePlatformIssue(issues, p)
}
