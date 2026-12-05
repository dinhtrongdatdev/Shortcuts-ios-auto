package parser_test

import (
	"testing"

	"music-orchestrator-be/internal/parser"
)

func TestParseTXTTrackPercent(t *testing.T) {
	txt := []byte(`apple_music|https://music.apple.com/us/album/a/1|A|45|80|100%
apple_music|https://music.apple.com/us/album/b/2|B|45|80|80-100%
apple_music|https://music.apple.com/us/album/c/3|C|45|80|4-6
`)
	items, err := parser.ParseCatalog("txt", txt)
	if err != nil || len(items) != 3 {
		t.Fatalf("parse: %v (%d items)", err, len(items))
	}
	if r := items[0].Rule; r.TracksPctMin != 100 || r.TracksPctMax != 100 {
		t.Fatalf("100%%: got %d-%d", r.TracksPctMin, r.TracksPctMax)
	}
	if r := items[1].Rule; r.TracksPctMin != 80 || r.TracksPctMax != 100 {
		t.Fatalf("80-100%%: got %d-%d", r.TracksPctMin, r.TracksPctMax)
	}
	if r := items[2].Rule; r.UsesPercent() || r.MinTracks != 4 || r.MaxTracks != 6 {
		t.Fatalf("4-6 should stay a count: %+v", r)
	}
}
