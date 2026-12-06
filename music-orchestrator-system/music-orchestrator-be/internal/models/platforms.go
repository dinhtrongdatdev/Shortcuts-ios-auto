package models

import (
	"fmt"
	"slices"
)

// AllPlatforms lists the music platforms, in the order the dashboard shows
// them.
var AllPlatforms = []Platform{PlatformAppleMusic, PlatformSpotify, PlatformAmazonMusic, PlatformYouTube}

// PlatformOn reports whether albums of platform p may play on the phone:
// every platform is on unless turned off on the dashboard.
func (d *Device) PlatformOn(p Platform) bool {
	return !slices.Contains(d.DisabledPlatforms, p)
}

// CheckPlatformChange rejects a change that names an unknown platform.
func CheckPlatformChange(change map[Platform]bool) error {
	for p := range change {
		if !slices.Contains(AllPlatforms, p) {
			return fmt.Errorf("Không có nền tảng %q (chỉ có apple_music, spotify, amazon_music, youtube)", p)
		}
	}
	return nil
}

// ApplyPlatformChange turns the platforms in change on (true) or off
// (false) and returns the platforms then turned off, once each, in
// AllPlatforms order (nil for none). Platforms not in change keep their
// setting. At least one platform must stay on: a phone with none could
// play nothing.
func ApplyPlatformChange(disabled []Platform, change map[Platform]bool) ([]Platform, error) {
	if err := CheckPlatformChange(change); err != nil {
		return nil, err
	}
	var out []Platform
	for _, p := range AllPlatforms {
		on, changed := change[p]
		if !changed {
			on = !slices.Contains(disabled, p)
		}
		if !on {
			out = append(out, p)
		}
	}
	if len(out) == len(AllPlatforms) {
		return nil, fmt.Errorf("Phải bật ít nhất một nền tảng cho máy này")
	}
	return out, nil
}
