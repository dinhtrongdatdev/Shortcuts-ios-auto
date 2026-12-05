package models

import "testing"

func TestLaunchURLAmazon(t *testing.T) {
	for in, want := range map[string]string{
		// Already an app link: only asks the app to play.
		"https://music.amazon.com/albums/B08XYZ123":                "https://music.amazon.com/albums/B08XYZ123?do=play",
		" https://music.amazon.co.uk/albums/B01 ":                  "https://music.amazon.co.uk/albums/B01?do=play",
		"https://music.amazon.com/playlists/B07ABC":                "https://music.amazon.com/playlists/B07ABC?do=play",
		"http://Music.Amazon.de/albums/B01#top":                    "https://music.amazon.de/albums/B01?do=play",
		"https://music.amazon.com/albums/B01?ref=dm_sh_x&do=other": "https://music.amazon.com/albums/B01?do=play&ref=dm_sh_x",
		"https://music.amazon.com/albums/B01?trackAsin=B02":        "https://music.amazon.com/albums/B01?do=play&trackAsin=B02",
		// Web player addresses, which iOS opens in Safari.
		"https://www.amazon.com/music/player/albums/B08XYZ123": "https://music.amazon.com/albums/B08XYZ123?do=play",
		"https://amazon.co.jp/music/player/playlists/B0P":      "https://music.amazon.co.jp/playlists/B0P?do=play",
		"https://www.amazon.de/music/player/albums/B01?ref=x":  "https://music.amazon.de/albums/B01?do=play&ref=x",
	} {
		if got := LaunchURL(PlatformAmazonMusic, in); got != want {
			t.Errorf("LaunchURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLaunchURLLeavesOthersAlone(t *testing.T) {
	for _, c := range []struct {
		platform Platform
		url      string
	}{
		{PlatformAmazonMusic, "https://www.amazon.com/After-Hours-The-Weeknd/dp/B0848Q6BNX"},
		{PlatformAmazonMusic, "https://music.amazon.com/"},
		{PlatformAmazonMusic, "https://www.amazon.com/music/unlimited"},
		{PlatformAmazonMusic, "not a link"},
		{PlatformAppleMusic, "https://music.apple.com/us/album/a/1440857781"},
		{PlatformSpotify, "https://open.spotify.com/album/7fJJK56U9fHixgO0HQkhtI?si=abc"},
		{PlatformYouTube, "https://music.youtube.com/playlist?list=PL1"},
	} {
		if got := LaunchURL(c.platform, c.url); got != c.url {
			t.Errorf("LaunchURL(%s, %q) = %q, want it unchanged", c.platform, c.url, got)
		}
	}
}
