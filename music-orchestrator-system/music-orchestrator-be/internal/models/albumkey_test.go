package models

import "testing"

func TestAlbumKeySameAlbum(t *testing.T) {
	for _, pair := range [][2]string{
		{"https://open.spotify.com/album/7fJJK56U9fHixgO0HQkhtI?si=abc123", "https://open.spotify.com/album/7fJJK56U9fHixgO0HQkhtI?si=zzz999"},
		{"https://open.spotify.com/album/7fJJK56U9fHixgO0HQkhtI", " https://Open.Spotify.com/album/7fJJK56U9fHixgO0HQkhtI/ "},
		{"https://music.apple.com/us/album/a/1440857781", "https://music.apple.com/us/album/a/1440857781?uo=4&ls=1"},
		{"https://music.youtube.com/playlist?list=PL1", "https://music.youtube.com/playlist?list=PL1&feature=share&utm_source=x"},
		{"https://www.amazon.com/music/player/albums/B08XYZ123", "https://amazon.com/music/player/albums/B08XYZ123#top"},
	} {
		if a, b := AlbumKey(pair[0]), AlbumKey(pair[1]); a != b {
			t.Fatalf("same album, different keys:\n%s -> %s\n%s -> %s", pair[0], a, pair[1], b)
		}
	}
}

func TestAlbumKeyDifferentAlbums(t *testing.T) {
	for _, pair := range [][2]string{
		{"https://music.youtube.com/playlist?list=PL1", "https://music.youtube.com/playlist?list=PL2"},
		{"https://music.apple.com/us/album/a/1", "https://music.apple.com/us/album/a/2"},
		{"https://music.apple.com/us/album/a/1", "https://music.apple.com/us/album/a/1?i=5"},
		{"https://open.spotify.com/album/AbC", "https://open.spotify.com/album/abc"}, // ids are case-sensitive
	} {
		if AlbumKey(pair[0]) == AlbumKey(pair[1]) {
			t.Fatalf("different albums share a key: %s and %s", pair[0], pair[1])
		}
	}
}
