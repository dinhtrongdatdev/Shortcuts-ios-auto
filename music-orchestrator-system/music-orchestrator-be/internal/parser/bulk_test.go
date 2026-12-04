package parser_test

import (
	"fmt"
	"strings"
	"testing"

	"music-orchestrator-be/internal/models"
	"music-orchestrator-be/internal/parser"
)

func intp(v int) *int           { return &v }
func floatp(v float64) *float64 { return &v }
func boolp(v bool) *bool        { return &v }

func TestBulkRawURLsWithPreset(t *testing.T) {
	links := map[models.Platform]string{
		models.PlatformAppleMusic:  "https://music.apple.com/us/album/midnight-memories-deluxe/710688867",
		models.PlatformAmazonMusic: "https://music.amazon.com/albums/B08XYZ%03d",
		models.PlatformSpotify:     "https://open.spotify.com/album/7fJJK56U9fHixgO0HQk%03d",
		models.PlatformYouTube:     "https://music.youtube.com/playlist?list=PLabc%03d",
	}
	order := []models.Platform{models.PlatformAppleMusic, models.PlatformAmazonMusic, models.PlatformSpotify, models.PlatformYouTube}

	var b strings.Builder
	want := map[models.Platform]int{}
	for i := 0; i < 100; i++ {
		p := order[i%4]
		link := links[p]
		if strings.Contains(link, "%03d") {
			link = fmt.Sprintf(link, i)
		}
		b.WriteString(link + "\n")
		want[p]++
	}
	// Garbage that must be rejected, plus lines that are simply ignored.
	b.WriteString("không phải link\nftp://example.com/album\nhttps://soundcloud.com/someone/sets/mix\nhttps://\n\n# comment\n")

	preset := &models.RulePreset{
		MinListenSec: intp(30), MaxListenSec: intp(60),
		MinTracks: intp(2), MaxTracks: intp(3),
		SwitchDelayMinSec: intp(5), SwitchDelayMaxSec: intp(9),
		FullListenProb: floatp(0),
		AssistivePlay:  boolp(false),
	}
	items, skipped, err := parser.ParseCatalogWithPreset("txt", []byte(b.String()), preset)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(items) != 100 {
		t.Fatalf("got %d items, want 100", len(items))
	}
	if skipped != 4 {
		t.Fatalf("skipped = %d, want 4 (text, ftp, unknown host, empty host)", skipped)
	}

	got := map[models.Platform]int{}
	for _, it := range items {
		got[it.Platform]++
		r := it.Rule
		if r.MinListenSec != 30 || r.MaxListenSec != 60 || r.MinTracks != 2 || r.MaxTracks != 3 ||
			r.SwitchDelayMinSec != 5 || r.SwitchDelayMaxSec != 9 {
			t.Fatalf("%s: preset ranges not applied: %+v", it.AlbumURL, r)
		}
		if *r.FullListenProb != 0 || *r.AssistivePlay {
			t.Fatalf("%s: explicit 0/false from preset lost: full=%v voice=%v", it.AlbumURL, *r.FullListenProb, *r.AssistivePlay)
		}
		if it.Title == "" || it.ID == "" {
			t.Fatalf("missing title or id: %+v", it)
		}
	}
	for p, n := range want {
		if got[p] != n {
			t.Fatalf("platform %s: got %d, want %d", p, got[p], n)
		}
	}
}

func TestPresetOnlyFillsWhatLinesLeaveOut(t *testing.T) {
	txt := []byte(`apple_music|https://music.apple.com/us/album/a/1|A|40|70|5|10-20|0.5|on
|https://open.spotify.com/album/xyz|B
https://www.youtube.com/watch?v=abc123`)
	preset := &models.RulePreset{
		MinListenSec: intp(90), MaxListenSec: intp(120),
		MinTracks: intp(7), MaxTracks: intp(9),
		SwitchDelayMinSec: intp(30), SwitchDelayMaxSec: intp(40),
		FullListenProb: floatp(0.9),
		AssistivePlay:  boolp(false),
	}
	items, skipped, err := parser.ParseCatalogWithPreset("txt", txt, preset)
	if err != nil || len(items) != 3 || skipped != 0 {
		t.Fatalf("parse: %v, %d items, %d skipped", err, len(items), skipped)
	}

	a := items[0].Rule
	if a.MinListenSec != 40 || a.MaxListenSec != 70 || a.MinTracks != 4 || a.MaxTracks != 6 ||
		a.SwitchDelayMinSec != 10 || *a.FullListenProb != 0.5 || !*a.AssistivePlay {
		t.Fatalf("line A's own values must win over the preset: %+v", a)
	}

	b := items[1]
	if b.Platform != models.PlatformSpotify {
		t.Fatalf("empty platform column should be detected, got %q", b.Platform)
	}
	if b.Rule.MinTracks != 7 || b.Rule.MaxListenSec != 120 || *b.Rule.AssistivePlay {
		t.Fatalf("line B left these out, so the preset should fill them: %+v", b.Rule)
	}

	c := items[2]
	if c.Platform != models.PlatformYouTube || c.Title != "YouTube abc123" {
		t.Fatalf("watch link: platform %q title %q", c.Platform, c.Title)
	}
}

func TestTitlesFromLinks(t *testing.T) {
	cases := map[string]string{
		"https://music.apple.com/us/album/midnight-memories-deluxe/710688867": "Midnight Memories Deluxe",
		"https://music.apple.com/vn/album/thriller/269572838":                 "Thriller",
		"https://music.amazon.com/albums/B08XYZ123":                           "Amazon Music B08XYZ123",
		"https://open.spotify.com/album/7fJJK56U9fHixgO0HQkhtI":               "Spotify 7fJJK56U9fHixgO0HQkhtI",
		"https://music.youtube.com/playlist?list=PL123":                       "YouTube PL123",
		"https://youtu.be/dQw4w9WgXcQ":                                        "YouTube dQw4w9WgXcQ",
		"https://youtu.be/abcdefghijk":                                        "YouTube abcdefghijk",
		"https://open.spotify.com/album/AbcdefghijklmnopqrstuV":               "Spotify AbcdefghijklmnopqrstuV",
		"https://www.amazon.com/After-Hours-The-Weeknd/dp/B0848Q6BNX":         "After Hours The Weeknd",
	}
	var b strings.Builder
	for link := range cases {
		b.WriteString(link + "\n")
	}
	items, _, err := parser.ParseCatalogWithPreset("txt", []byte(b.String()), nil)
	if err != nil || len(items) != len(cases) {
		t.Fatalf("parse: %v (%d items)", err, len(items))
	}
	for _, it := range items {
		if want := cases[it.AlbumURL]; it.Title != want {
			t.Errorf("%s: title %q, want %q", it.AlbumURL, it.Title, want)
		}
	}
}

func TestDetectPlatformFromURL(t *testing.T) {
	cases := []struct {
		link string
		want models.Platform
		ok   bool
	}{
		{"https://music.apple.com/us/album/x/1", models.PlatformAppleMusic, true},
		{"https://itunes.apple.com/us/album/x/1", models.PlatformAppleMusic, true},
		{"https://music.amazon.co.uk/albums/B01", models.PlatformAmazonMusic, true},
		{"https://www.amazon.de/music/player/albums/B01", models.PlatformAmazonMusic, true},
		{"https://open.spotify.com/album/abc", models.PlatformSpotify, true},
		{"https://www.youtube.com/watch?v=1", models.PlatformYouTube, true},
		{"https://m.youtube.com/playlist?list=1", models.PlatformYouTube, true},
		{"https://youtu.be/1", models.PlatformYouTube, true},
		{"https://notamazon.com/albums/B01", "", false},
		{"https://example.com/spotify.com", "", false},
		{"music.apple.com/us/album/x/1", "", false},
		{"ftp://music.apple.com/x", "", false},
	}
	for _, c := range cases {
		got, ok := models.DetectPlatformFromURL(c.link)
		if got != c.want || ok != c.ok {
			t.Errorf("%s: got (%q, %v), want (%q, %v)", c.link, got, ok, c.want, c.ok)
		}
	}
}

func TestPresetValidate(t *testing.T) {
	bad := []*models.RulePreset{
		{MinListenSec: intp(80), MaxListenSec: intp(45)},
		{MinTracks: intp(0)},
		{SwitchDelayMinSec: intp(0), SwitchDelayMaxSec: intp(0)},
		{FullListenProb: floatp(1.5)},
	}
	for i, p := range bad {
		if p.Validate() == nil {
			t.Errorf("case %d should be rejected: %+v", i, p)
		}
	}
	good := &models.RulePreset{MinListenSec: intp(45), MaxListenSec: intp(45), FullListenProb: floatp(0)}
	if err := good.Validate(); err != nil {
		t.Errorf("valid preset rejected: %v", err)
	}
}
