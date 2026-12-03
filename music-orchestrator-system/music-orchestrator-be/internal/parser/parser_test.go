package parser_test

import (
	"testing"

	"music-orchestrator-be/internal/parser"
)

func TestParseTXTAndXML(t *testing.T) {
	txt := []byte(`
# Comment line
apple_music|https://music.apple.com/us/album/test/123|Test Apple|45|80|4
amazon_music|https://music.amazon.com/albums/B001|Test Amazon
`)
	items, err := parser.ParseCatalog("txt", txt)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("expected 2 items, got %d", len(items))
	}
	if items[1].Rule.TracksPerAlbum != 5 {
		t.Fatalf("expected default tracks_per_album=5, got %d", items[1].Rule.TracksPerAlbum)
	}

	xmlData := []byte(`
<catalog>
  <item id="x1">
    <platform>spotify</platform>
    <title>XML Album</title>
    <url>https://open.spotify.com/album/abc</url>
    <rule min_sec="50" max_sec="70" tracks="3"/>
  </item>
</catalog>
`)
	xmlItems, err := parser.ParseCatalog("xml", xmlData)
	if err != nil || len(xmlItems) != 1 || xmlItems[0].Title != "XML Album" {
		t.Fatalf("xml parse failed: %v", err)
	}
}

func TestParseTXTV4Columns(t *testing.T) {
	txt := []byte(`apple_music|https://music.apple.com/a|A|40|70|3-6|10-30|0.5|off
spotify|https://open.spotify.com/b|B|||4-4||0|
youtube|https://youtube.com/c|C
amazon_music|https://music.amazon.com/d|D|||7`)
	items, err := parser.ParseCatalog("txt", txt)
	if err != nil || len(items) != 4 {
		t.Fatalf("parse: %v (%d items)", err, len(items))
	}

	a := items[0].Rule
	if a.MinTracks != 3 || a.MaxTracks != 6 || a.SwitchDelayMinSec != 10 || a.SwitchDelayMaxSec != 30 {
		t.Fatalf("A ranges wrong: %+v", a)
	}
	if *a.FullListenProb != 0.5 || *a.AssistivePlay {
		t.Fatalf("A full/assistive wrong: full=%v assistive=%v", *a.FullListenProb, *a.AssistivePlay)
	}

	b := items[1].Rule
	if b.MinTracks != 4 || b.MaxTracks != 4 {
		t.Fatalf("B exact track count lost: %d-%d", b.MinTracks, b.MaxTracks)
	}
	if *b.FullListenProb != 0 {
		t.Fatalf("B explicit full_prob 0 should disable full listens, got %v", *b.FullListenProb)
	}
	if !*b.AssistivePlay {
		t.Fatalf("spotify should default to assistive play")
	}

	c := items[2].Rule
	if *c.AssistivePlay {
		t.Fatalf("youtube should default to no assistive play")
	}
	if c.MinTracks != 4 || c.MaxTracks != 6 || c.SwitchDelayMinSec != 8 || c.SwitchDelayMaxSec != 25 {
		t.Fatalf("C defaults wrong: %+v", c)
	}

	d := items[3].Rule
	if d.TracksPerAlbum != 7 || d.MinTracks != 6 || d.MaxTracks != 8 {
		t.Fatalf("D single tracks value should become 6-8, got %d-%d", d.MinTracks, d.MaxTracks)
	}
	if !*d.AssistivePlay {
		t.Fatalf("amazon should default to assistive play")
	}
}

func TestParseXMLV4Attributes(t *testing.T) {
	xmlData := []byte(`<catalog>
  <item id="x1">
    <platform> Apple_Music </platform>
    <title>X</title>
    <url>https://music.apple.com/x</url>
    <rule min_sec="50" max_sec="70" min_tracks="2" max_tracks="9" switch_delay_min="5" switch_delay_max="15"
          full_listen_prob="0" assistive="false" assistive_phrase="Tap Shuffle" assistive_delay="6"/>
  </item>
</catalog>`)
	items, err := parser.ParseCatalog("xml", xmlData)
	if err != nil || len(items) != 1 {
		t.Fatalf("parse: %v", err)
	}
	it := items[0]
	r := it.Rule
	if it.Platform != "apple_music" {
		t.Fatalf("platform not normalized: %q", it.Platform)
	}
	if r.MinTracks != 2 || r.MaxTracks != 9 || r.SwitchDelayMinSec != 5 || r.SwitchDelayMaxSec != 15 {
		t.Fatalf("ranges wrong: %+v", r)
	}
	if r.FullListenProb == nil || *r.FullListenProb != 0 {
		t.Fatalf("explicit full_listen_prob=0 lost")
	}
	if r.AssistivePlay == nil || *r.AssistivePlay || r.AssistivePhrase != "Tap Shuffle" || r.AssistiveDelaySec != 6 {
		t.Fatalf("assistive override lost: %+v", r)
	}
}
