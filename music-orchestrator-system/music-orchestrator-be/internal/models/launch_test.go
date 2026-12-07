package models

import "testing"

func TestLaunchURLAmazon(t *testing.T) {
	for in, want := range map[string]string{
		// The app's universal links, which the app opens but ignores.
		"https://music.amazon.com/albums/B08XYZ123":                "amznmp3://albums/B08XYZ123?do=play",
		" https://music.amazon.co.uk/albums/B01 ":                  "amznmp3://albums/B01?do=play",
		"https://music.amazon.com/playlists/B07ABC":                "amznmp3://playlists/B07ABC?do=play",
		"http://Music.Amazon.de/albums/B01/#top":                   "amznmp3://albums/B01?do=play",
		"https://music.amazon.com/albums/B01?ref=dm_sh_x&do=other": "amznmp3://albums/B01?do=play&ref=dm_sh_x",
		"https://music.amazon.com/albums/B01?trackAsin=B02":        "amznmp3://albums/B01?do=play&trackAsin=B02",
		// Web player addresses, which iOS opens in Safari.
		"https://www.amazon.com/music/player/albums/B08XYZ123": "amznmp3://albums/B08XYZ123?do=play",
		"https://amazon.co.jp/music/player/playlists/B0P":      "amznmp3://playlists/B0P?do=play",
		"https://www.amazon.de/music/player/albums/B01?ref=x":  "amznmp3://albums/B01?do=play&ref=x",
	} {
		if got := LaunchURL(PlatformAmazonMusic, in); got != want {
			t.Errorf("LaunchURL(%q) = %q, want %q", in, got, want)
		}
		if !PlaysOnOpen(PlatformAmazonMusic, in) {
			t.Errorf("PlaysOnOpen(%q) = false, want true", in)
		}
	}
}

func TestLaunchURLYouTube(t *testing.T) {
	for in, want := range map[string]string{
		// Playlist pages become the player, from the first track.
		"https://music.youtube.com/playlist?list=OLAK5uy_abc":                 "https://music.youtube.com/watch?list=OLAK5uy_abc",
		" https://music.youtube.com/playlist?list=PL1&si=xyz ":                "https://music.youtube.com/watch?list=PL1&si=xyz",
		"https://music.youtube.com/playlist/?list=PL1#top":                    "https://music.youtube.com/watch?list=PL1",
		"https://www.youtube.com/playlist?list=PL1&feature=share":             "https://www.youtube.com/watch?list=PL1&feature=share",
		"https://m.youtube.com/playlist?list=PL1":                             "https://m.youtube.com/watch?list=PL1",
		"http://YouTube.com/playlist?list=PL1":                                "http://YouTube.com/watch?list=PL1",
		"https://music.youtube.com/playlist?list=RDCLAK5uy_kmPRjHDECIcuVwnKs": "https://music.youtube.com/watch?list=RDCLAK5uy_kmPRjHDECIcuVwnKs",
	} {
		if got := LaunchURL(PlatformYouTube, in); got != want {
			t.Errorf("LaunchURL(%q) = %q, want %q", in, got, want)
		}
		// Play stays as a fallback in case the link leaves the player paused.
		if PlaysOnOpen(PlatformYouTube, in) {
			t.Errorf("PlaysOnOpen(%q) = true, want false", in)
		}
	}
	for _, in := range []string{
		"https://music.youtube.com/watch?v=abc&list=PL1", // starts where the link says
		"https://www.youtube.com/watch?v=abc123",
		"https://youtu.be/dQw4w9WgXcQ?list=PL1",
		"https://music.youtube.com/playlist",         // no list
		"https://music.youtube.com/playlist?list=",   // empty list
		"https://music.youtube.com/browse/MPREb_abc", // album page: no playlist id in it
		"https://notyoutube.com/playlist?list=PL1",
		"https://youtube.com.evil.example/playlist?list=PL1",
		"youtube://playlist?list=PL1",
	} {
		if got := LaunchURL(PlatformYouTube, in); got != in {
			t.Errorf("LaunchURL(%q) = %q, want it unchanged", in, got)
		}
	}
}

func TestLaunchURLLeavesOthersAlone(t *testing.T) {
	for _, c := range []struct {
		platform Platform
		url      string
		plays    bool
	}{
		{PlatformAmazonMusic, "https://www.amazon.com/After-Hours-The-Weeknd/dp/B0848Q6BNX", false},
		{PlatformAmazonMusic, "https://music.amazon.com/", false},
		{PlatformAmazonMusic, "https://music.amazon.com/albums", false},
		{PlatformAmazonMusic, "https://www.amazon.com/music/unlimited", false},
		{PlatformAmazonMusic, "amznmp3://albums/B01?do=play", false},
		{PlatformAmazonMusic, "not a link", false},
		{PlatformAppleMusic, "https://music.apple.com/us/album/a/1440857781", true},
		{PlatformSpotify, "https://open.spotify.com/album/7fJJK56U9fHixgO0HQkhtI?si=abc", false},
		{PlatformYouTube, "https://music.youtube.com/watch?v=abc&list=PL1", false},
		{PlatformSpotify, "https://music.youtube.com/playlist?list=PL1", false},
		{PlatformSpotify, "https://music.amazon.com/albums/B01", false},
	} {
		if got := LaunchURL(c.platform, c.url); got != c.url {
			t.Errorf("LaunchURL(%s, %q) = %q, want it unchanged", c.platform, c.url, got)
		}
		if got := PlaysOnOpen(c.platform, c.url); got != c.plays {
			t.Errorf("PlaysOnOpen(%s, %q) = %v, want %v", c.platform, c.url, got, c.plays)
		}
	}
}
