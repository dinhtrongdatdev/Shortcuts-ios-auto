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
	SwitchDelayMinSec *int     `json:"switch_delay_min_sec,omitempty"`
	SwitchDelayMaxSec *int     `json:"switch_delay_max_sec,omitempty"`
	FullListenProb    *float64 `json:"full_listen_prob,omitempty"`
	AssistivePlay     *bool    `json:"assistive_play,omitempty"`
}

// Validate rejects ranges the scheduler cannot use. Messages are shown to
// the admin as is.
func (p *RulePreset) Validate() error {
	if p == nil {
		return nil
	}
	checkRange := func(name string, lo, hi *int, minAllowed int) error {
		if lo != nil && *lo < minAllowed {
			return fmt.Errorf("%s: giá trị nhỏ nhất phải từ %d trở lên", name, minAllowed)
		}
		if hi != nil && *hi < minAllowed {
			return fmt.Errorf("%s: giá trị lớn nhất phải từ %d trở lên", name, minAllowed)
		}
		if lo != nil && hi != nil && *lo > *hi {
			return fmt.Errorf("%s: giá trị nhỏ nhất (%d) lớn hơn giá trị lớn nhất (%d)", name, *lo, *hi)
		}
		return nil
	}
	if err := checkRange("Thời gian nghe ngắn", p.MinListenSec, p.MaxListenSec, 1); err != nil {
		return err
	}
	if err := checkRange("Số bài mỗi album", p.MinTracks, p.MaxTracks, 1); err != nil {
		return err
	}
	// 0-0 would be read back as "unset" and replaced by the 8-25s default.
	if err := checkRange("Nghỉ chuyển album", p.SwitchDelayMinSec, p.SwitchDelayMaxSec, 1); err != nil {
		return err
	}
	if p.FullListenProb != nil && (*p.FullListenProb < 0 || *p.FullListenProb > 1) {
		return errors.New("Xác suất nghe trọn phải nằm trong khoảng 0–1 (0–100%)")
	}
	return nil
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
	// A single TXT track count ("5") is stored in TracksPerAlbum.
	if r.TracksPerAlbum <= 0 && r.MinTracks <= 0 && r.MaxTracks <= 0 {
		if p.MinTracks != nil {
			r.MinTracks = *p.MinTracks
		}
		if p.MaxTracks != nil {
			r.MaxTracks = *p.MaxTracks
			r.TracksPerAlbum = *p.MaxTracks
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
	if r.AssistivePlay == nil && p.AssistivePlay != nil {
		v := *p.AssistivePlay
		r.AssistivePlay = &v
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
