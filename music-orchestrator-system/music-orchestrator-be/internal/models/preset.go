package models

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// RulePreset is one set of random ranges applied to a whole import batch.
// Every field is a pointer: nil means "leave as is", so an explicit 0 (for
// example FullListenProb = 0, never listen in full) can still be set.
type RulePreset struct {
	MinListenSec      *int     `json:"min_listen_sec,omitempty"`
	MaxListenSec      *int     `json:"max_listen_sec,omitempty"`
	MinTracks         *int     `json:"min_tracks,omitempty"`
	MaxTracks         *int     `json:"max_tracks,omitempty"`
	TracksPctMin      *int     `json:"tracks_pct_min,omitempty"`
	TracksPctMax      *int     `json:"tracks_pct_max,omitempty"`
	SwitchDelayMinSec *int     `json:"switch_delay_min_sec,omitempty"`
	SwitchDelayMaxSec *int     `json:"switch_delay_max_sec,omitempty"`
	FullListenProb    *float64 `json:"full_listen_prob,omitempty"`
}

// checkRange rejects a range with an end below minAllowed or above
// maxAllowed (0 = no upper bound), or with its ends swapped. nil ends are
// not checked. Messages are shown to the admin as is.
func checkRange(name string, lo, hi *int, minAllowed, maxAllowed int) error {
	for _, end := range []struct {
		label string
		v     *int
	}{{"nhỏ nhất", lo}, {"lớn nhất", hi}} {
		if end.v == nil {
			continue
		}
		if *end.v < minAllowed {
			return fmt.Errorf("%s: giá trị %s phải từ %d trở lên", name, end.label, minAllowed)
		}
		if maxAllowed > 0 && *end.v > maxAllowed {
			return fmt.Errorf("%s: giá trị %s không được quá %d", name, end.label, maxAllowed)
		}
	}
	if lo != nil && hi != nil && *lo > *hi {
		return fmt.Errorf("%s: giá trị nhỏ nhất (%d) lớn hơn giá trị lớn nhất (%d)", name, *lo, *hi)
	}
	return nil
}

func checkProb(name string, p *float64) error {
	if p != nil && (*p < 0 || *p > 1) {
		return fmt.Errorf("%s phải nằm trong khoảng 0–1 (0–100%%)", name)
	}
	return nil
}

// Validate rejects ranges the scheduler cannot use. Messages are shown to
// the admin as is.
func (p *RulePreset) Validate() error {
	if p == nil {
		return nil
	}
	if err := checkRange("Thời gian nghe ngắn", p.MinListenSec, p.MaxListenSec, 1, 0); err != nil {
		return err
	}
	if err := checkRange("Số bài mỗi album", p.MinTracks, p.MaxTracks, 1, 0); err != nil {
		return err
	}
	if err := checkRange("Số bài mỗi album (%)", p.TracksPctMin, p.TracksPctMax, 1, 100); err != nil {
		return err
	}
	// 0-0 would be read back as "unset" and replaced by the 8-25s default.
	if err := checkRange("Nghỉ chuyển album", p.SwitchDelayMinSec, p.SwitchDelayMaxSec, 1, 0); err != nil {
		return err
	}
	return checkProb("Xác suất nghe trọn", p.FullListenProb)
}

// ValidateRule checks a whole rule edited on the dashboard before it is
// saved, with the same limits as the import preset. In percent mode the
// MinTracks..MaxTracks range is only a fallback and is not checked.
func ValidateRule(r PlaybackRule) error {
	if err := checkRange("Thời gian nghe ngắn", &r.MinListenSec, &r.MaxListenSec, 1, 0); err != nil {
		return err
	}
	if r.UsesPercent() {
		if err := checkRange("Số bài mỗi album (%)", &r.TracksPctMin, &r.TracksPctMax, 1, 100); err != nil {
			return err
		}
	} else if err := checkRange("Số bài mỗi album", &r.MinTracks, &r.MaxTracks, 1, MaxTotalTracks); err != nil {
		return err
	}
	if err := checkRange("Nghỉ chuyển album", &r.SwitchDelayMinSec, &r.SwitchDelayMaxSec, 1, 0); err != nil {
		return err
	}
	if r.FullListenProb == nil {
		return errors.New("Thiếu xác suất nghe trọn")
	}
	if err := checkProb("Xác suất nghe trọn", r.FullListenProb); err != nil {
		return err
	}
	if err := checkRange("Thời gian nghe trọn", &r.FullListenMinSec, &r.FullListenMaxSec, 1, 0); err != nil {
		return err
	}
	if err := checkProb("Xác suất tạm dừng", &r.PauseProbability); err != nil {
		return err
	}
	return checkRange("Thời gian tạm dừng", &r.PauseMinSec, &r.PauseMaxSec, 1, 0)
}

// ApplyPreset fills the parts of a rule that the import line did not set.
// Ranges are handled as pairs: if a line set either end of a range, its
// range is kept whole. Run it before Normalize, which then fills whatever
// is still unset with the built-in defaults.
func (r *PlaybackRule) ApplyPreset(p *RulePreset) {
	if p == nil {
		return
	}
	if r.MinListenSec <= 0 && r.MaxListenSec <= 0 {
		if p.MinListenSec != nil {
			r.MinListenSec = *p.MinListenSec
		}
		if p.MaxListenSec != nil {
			r.MaxListenSec = *p.MaxListenSec
		}
	}
	// A single TXT track count ("5") is stored in TracksPerAlbum; a percent
	// ("100%") in TracksPctMin/Max.
	if r.TracksPerAlbum <= 0 && r.MinTracks <= 0 && r.MaxTracks <= 0 && r.TracksPctMax <= 0 {
		if p.MinTracks != nil {
			r.MinTracks = *p.MinTracks
		}
		if p.MaxTracks != nil {
			r.MaxTracks = *p.MaxTracks
			r.TracksPerAlbum = *p.MaxTracks
		}
		if p.TracksPctMin != nil {
			r.TracksPctMin = *p.TracksPctMin
		}
		if p.TracksPctMax != nil {
			r.TracksPctMax = *p.TracksPctMax
		}
	}
	if r.SwitchDelayMinSec <= 0 && r.SwitchDelayMaxSec <= 0 {
		if p.SwitchDelayMinSec != nil {
			r.SwitchDelayMinSec = *p.SwitchDelayMinSec
		}
		if p.SwitchDelayMaxSec != nil {
			r.SwitchDelayMaxSec = *p.SwitchDelayMaxSec
		}
	}
	if r.FullListenProb == nil && p.FullListenProb != nil {
		v := *p.FullListenProb
		r.FullListenProb = &v
	}
}

// DetectPlatformFromURL recognises album and playlist links from the
// supported services by host name. Only http(s) links are accepted.
func DetectPlatformFromURL(rawURL string) (Platform, bool) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return "", false
	}
	host := strings.ToLower(u.Hostname())
	hasLabel := func(label string) bool {
		for _, part := range strings.Split(host, ".") {
			if part == label {
				return true
			}
		}
		return false
	}
	switch {
	case host == "music.apple.com" || host == "itunes.apple.com":
		return PlatformAppleMusic, true
	case hasLabel("amazon"):
		// music.amazon.com, amazon.co.uk/music/..., www.amazon.de, ...
		return PlatformAmazonMusic, true
	case host == "spotify.com" || strings.HasSuffix(host, ".spotify.com"):
		return PlatformSpotify, true
	case host == "youtu.be" || host == "youtube.com" || strings.HasSuffix(host, ".youtube.com"):
		return PlatformYouTube, true
	}
	return "", false
}

// shareParams are query keys that only say who shared a link or how (the
// Spotify app adds a new ?si= to every share), not which album it is.
var shareParams = map[string]bool{
	"si": true, "uo": true, "ls": true, "app": true, "at": true, "ct": true,
	"feature": true, "ref": true, "ref_": true, "fbclid": true, "igshid": true,
}

// AlbumKey is how album links are compared to spot an album already in the
// list: case-insensitive scheme and host, no "www.", no trailing slash, no
// #fragment and no share/tracking parameters. Parameters that pick the
// content (YouTube ?list=, Apple ?i=) are kept.
func AlbumKey(rawURL string) string {
	raw := strings.TrimSpace(rawURL)
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return strings.ToLower(raw)
	}
	q := u.Query()
	for k := range q {
		lk := strings.ToLower(k)
		if shareParams[lk] || strings.HasPrefix(lk, "utm_") {
			q.Del(k)
		}
	}
	host := strings.TrimPrefix(strings.ToLower(u.Host), "www.")
	key := host + strings.TrimRight(u.EscapedPath(), "/")
	if enc := q.Encode(); enc != "" {
		key += "?" + enc
	}
	return key
}

// PlatformLabel is the human name of a platform, for generated titles.
func PlatformLabel(p Platform) string {
	switch p {
	case PlatformAppleMusic:
		return "Apple Music"
	case PlatformAmazonMusic:
		return "Amazon Music"
	case PlatformSpotify:
		return "Spotify"
	case PlatformYouTube:
		return "YouTube"
	default:
		return string(p)
	}
}
