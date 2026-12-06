package models

import (
	"slices"
	"testing"
)

func TestApplyPlatformChange(t *testing.T) {
	off, err := ApplyPlatformChange(nil, map[Platform]bool{PlatformYouTube: false, PlatformSpotify: false})
	if err != nil || !slices.Equal(off, []Platform{PlatformSpotify, PlatformYouTube}) {
		t.Fatalf("turn off two: %v %v", off, err)
	}
	// Platforms left out keep their setting; turning one back on.
	off, err = ApplyPlatformChange(off, map[Platform]bool{PlatformSpotify: true})
	if err != nil || !slices.Equal(off, []Platform{PlatformYouTube}) {
		t.Fatalf("turn Spotify on again: %v %v", off, err)
	}
	if off, err = ApplyPlatformChange(off, map[Platform]bool{PlatformYouTube: true}); err != nil || off != nil {
		t.Fatalf("all on must be nil (left out of the JSON): %v %v", off, err)
	}

	three := []Platform{PlatformSpotify, PlatformAmazonMusic, PlatformYouTube}
	if _, err := ApplyPlatformChange(three, map[Platform]bool{PlatformAppleMusic: false}); err == nil {
		t.Fatal("turning off the last platform must be refused")
	}
	if _, err := ApplyPlatformChange(nil, map[Platform]bool{"tidal": false}); err == nil {
		t.Fatal("an unknown platform must be refused")
	}

	d := &Device{DisabledPlatforms: []Platform{PlatformSpotify}}
	if d.PlatformOn(PlatformSpotify) || !d.PlatformOn(PlatformAppleMusic) || !(&Device{}).PlatformOn(PlatformYouTube) {
		t.Fatal("PlatformOn")
	}
}
