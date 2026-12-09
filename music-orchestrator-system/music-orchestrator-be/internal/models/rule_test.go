package models

import (
	"strings"
	"testing"
)

func pf(v float64) *float64 { return &v }

func TestTrackRangePercentOfAlbum(t *testing.T) {
	r := PlaybackRule{TracksPctMin: 100, TracksPctMax: 100}
	r.Normalize(PlatformAppleMusic)
	if lo, hi := r.TrackRange(12); lo != 12 || hi != 12 {
		t.Fatalf("100%% of 12 = %d..%d, want 12..12", lo, hi)
	}

	r = PlaybackRule{TracksPctMin: 50, TracksPctMax: 80}
	r.Normalize(PlatformAppleMusic)
	// 50% of 13 = 6.5 -> 7, 80% of 13 = 10.4 -> 10
	if lo, hi := r.TrackRange(13); lo != 7 || hi != 10 {
		t.Fatalf("50-80%% of 13 = %d..%d, want 7..10", lo, hi)
	}
	// A small share of a short album still plays one track.
	if lo, hi := r.TrackRange(1); lo != 1 || hi != 1 {
		t.Fatalf("50-80%% of 1 = %d..%d, want 1..1", lo, hi)
	}
	// Total unknown: the count range (default 4-6) is the fallback.
	if lo, hi := r.TrackRange(0); lo != 4 || hi != 6 {
		t.Fatalf("percent with unknown total = %d..%d, want the 4..6 fallback", lo, hi)
	}
}

func TestTrackRangeCountIsCutToAlbumLength(t *testing.T) {
	r := PlaybackRule{MinTracks: 4, MaxTracks: 6}
	r.Normalize(PlatformSpotify)
	if lo, hi := r.TrackRange(5); lo != 4 || hi != 5 {
		t.Fatalf("4-6 tracks of a 5-track album = %d..%d, want 4..5", lo, hi)
	}
	if lo, hi := r.TrackRange(0); lo != 4 || hi != 6 {
		t.Fatalf("unknown total = %d..%d, want 4..6", lo, hi)
	}
}

func TestNormalizePercent(t *testing.T) {
	for _, tc := range []struct{ inMin, inMax, wantMin, wantMax int }{
		{0, 0, 0, 0},       // count mode
		{0, 100, 100, 100}, // only max given
		{90, 150, 90, 100}, // capped at 100
		{80, 50, 50, 50},   // swapped ends
		{30, -1, 0, 0},     // no max: count mode
	} {
		r := PlaybackRule{MinTracks: 4, MaxTracks: 6, TracksPctMin: tc.inMin, TracksPctMax: tc.inMax}
		r.Normalize(PlatformAppleMusic)
		if r.TracksPctMin != tc.wantMin || r.TracksPctMax != tc.wantMax {
			t.Fatalf("%d-%d normalized to %d-%d, want %d-%d", tc.inMin, tc.inMax,
				r.TracksPctMin, r.TracksPctMax, tc.wantMin, tc.wantMax)
		}
	}
}

// An album added with no track count plays the whole album (4-6 tracks
// while its total is unknown); a saved count is never turned into it.
func TestNormalizeDefaultsToWholeAlbum(t *testing.T) {
	r := PlaybackRule{}
	r.Normalize(PlatformAppleMusic)
	if r.TracksPctMin != 100 || r.TracksPctMax != 100 {
		t.Fatalf("default = %d-%d%%, want 100-100%%", r.TracksPctMin, r.TracksPctMax)
	}
	if lo, hi := r.TrackRange(11); lo != 11 || hi != 11 {
		t.Fatalf("default on 11 tracks = %d..%d, want 11..11", lo, hi)
	}
	if lo, hi := r.TrackRange(0); lo != 4 || hi != 6 {
		t.Fatalf("default with unknown total = %d..%d, want 4..6", lo, hi)
	}

	saved := PlaybackRule{MinTracks: 4, MaxTracks: 6, TracksPerAlbum: 6}
	saved.Normalize(PlatformAppleMusic)
	if saved.UsesPercent() {
		t.Fatalf("a saved 4-6 count became %d-%d%%", saved.TracksPctMin, saved.TracksPctMax)
	}
	single := PlaybackRule{TracksPerAlbum: 5} // TXT line "…|5|…"
	single.Normalize(PlatformAppleMusic)
	if single.UsesPercent() || single.MinTracks != 4 || single.MaxTracks != 6 {
		t.Fatalf("a TXT count of 5 became %+v", single)
	}
}

func validRule() PlaybackRule {
	r := PlaybackRule{}
	r.Normalize(PlatformAppleMusic)
	return r
}

func TestValidateRule(t *testing.T) {
	if err := ValidateRule(validRule()); err != nil {
		t.Fatalf("default rule refused: %v", err)
	}
	pct := validRule()
	pct.TracksPctMin, pct.TracksPctMax = 100, 100
	pct.MinTracks, pct.MaxTracks = 0, 0 // fallback is not checked in percent mode
	if err := ValidateRule(pct); err != nil {
		t.Fatalf("100%% refused: %v", err)
	}

	for name, tc := range map[string]struct {
		edit func(r *PlaybackRule)
		want string
	}{
		"listen swapped":  {func(r *PlaybackRule) { r.MinListenSec, r.MaxListenSec = 90, 30 }, "Thời gian nghe ngắn"},
		"zero tracks":     {func(r *PlaybackRule) { r.TracksPctMin, r.TracksPctMax, r.MinTracks = 0, 0, 0 }, "Số bài mỗi album"},
		"percent over":    {func(r *PlaybackRule) { r.TracksPctMin, r.TracksPctMax = 50, 120 }, "không được quá 100"},
		"percent swapped": {func(r *PlaybackRule) { r.TracksPctMin, r.TracksPctMax = 90, 40 }, "(%)"},
		"switch zero":     {func(r *PlaybackRule) { r.SwitchDelayMinSec = 0 }, "Nghỉ chuyển album"},
		"full prob":       {func(r *PlaybackRule) { r.FullListenProb = pf(1.5) }, "nghe trọn"},
		"no full prob":    {func(r *PlaybackRule) { r.FullListenProb = nil }, "nghe trọn"},
		"pause prob":      {func(r *PlaybackRule) { r.PauseProbability = -0.1 }, "tạm dừng"},
		"pause swapped":   {func(r *PlaybackRule) { r.PauseMinSec, r.PauseMaxSec = 30, 10 }, "Thời gian tạm dừng"},
	} {
		r := validRule()
		tc.edit(&r)
		err := ValidateRule(r)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: got %v, want an error about %q", name, err, tc.want)
		}
	}
}

func TestPresetPercent(t *testing.T) {
	min100, max100 := 100, 100
	p := &RulePreset{TracksPctMin: &min100, TracksPctMax: &max100}
	if err := p.Validate(); err != nil {
		t.Fatalf("100%% preset refused: %v", err)
	}
	over := 101
	if err := (&RulePreset{TracksPctMax: &over}).Validate(); err == nil {
		t.Fatalf("101%% preset accepted")
	}

	r := PlaybackRule{}
	r.ApplyPreset(p)
	r.Normalize(PlatformAppleMusic)
	if !r.UsesPercent() || r.TracksPctMin != 100 {
		t.Fatalf("preset percent not applied: %+v", r)
	}

	// A line that set its own track count keeps it.
	r = PlaybackRule{MinTracks: 2, MaxTracks: 3}
	r.ApplyPreset(p)
	if r.UsesPercent() {
		t.Fatalf("preset percent replaced the line's own track count: %+v", r)
	}
}
