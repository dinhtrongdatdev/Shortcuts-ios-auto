package parser

import (
	"bufio"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"

	"music-orchestrator-be/internal/models"
)

// ParseCatalog parses a catalog without a preset (v4 signature).
func ParseCatalog(format string, raw []byte) ([]models.MediaItem, error) {
	items, _, err := ParseCatalogWithPreset(format, raw, nil)
	return items, err
}

// ParseCatalogWithPreset parses a catalog, fills what each entry did not set
// from preset, applies the built-in defaults, and drops entries without a
// usable link. It returns how many non-empty entries were dropped.
func ParseCatalogWithPreset(format string, raw []byte, preset *models.RulePreset) ([]models.MediaItem, int, error) {
	var (
		items   []models.MediaItem
		skipped int
		err     error
	)
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "xml":
		items, err = parseXML(raw)
	case "txt", "":
		items, skipped, err = parseTXT(raw)
	case "json":
		items, err = parseJSON(raw)
	default:
		return nil, 0, fmt.Errorf("định dạng không hỗ trợ: %s", format)
	}
	if err != nil {
		return nil, 0, err
	}
	out := make([]models.MediaItem, 0, len(items))
	for i := range items {
		if finalizeItem(&items[i], preset) {
			out = append(out, items[i])
		} else {
			skipped++
		}
	}
	return out, skipped, nil
}

func FetchAndParseURL(remoteURL, format string) ([]models.MediaItem, error) {
	items, _, err := FetchAndParseURLWithPreset(remoteURL, format, nil)
	return items, err
}

func FetchAndParseURLWithPreset(remoteURL, format string, preset *models.RulePreset) ([]models.MediaItem, int, error) {
	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Get(remoteURL)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, 0, fmt.Errorf("HTTP status %d từ %s", resp.StatusCode, remoteURL)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 5<<20))
	if err != nil {
		return nil, 0, err
	}
	return ParseCatalogWithPreset(format, body, preset)
}

// finalizeItem cleans one parsed entry. It reports false when the entry has
// no valid http(s) link or no platform could be told from it.
func finalizeItem(it *models.MediaItem, preset *models.RulePreset) bool {
	it.Platform = models.Platform(strings.ToLower(strings.TrimSpace(string(it.Platform))))
	it.Title = strings.TrimSpace(it.Title)
	it.AlbumURL = strings.TrimSpace(it.AlbumURL)

	u, err := url.Parse(it.AlbumURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return false
	}
	if it.Platform == "" {
		p, ok := models.DetectPlatformFromURL(it.AlbumURL)
		if !ok {
			return false
		}
		it.Platform = p
	}
	if it.Title == "" {
		it.Title = titleFromURL(u, it.Platform)
	}
	it.Rule.ApplyPreset(preset)
	it.Rule.Normalize(it.Platform)
	return true
}

// Path words that never make a good title.
var genericPathWords = map[string]bool{
	"album": true, "albums": true, "playlist": true, "playlists": true,
	"track": true, "tracks": true, "artist": true, "music": true,
	"watch": true, "browse": true, "dp": true, "listen": true,
}

// titleFromURL makes a readable title from the link: the last slug-like path
// segment ("midnight-memories-deluxe" -> "Midnight Memories Deluxe"), or
// else the platform name plus the album/playlist id.
func titleFromURL(u *url.URL, p models.Platform) string {
	segments := strings.Split(strings.Trim(u.EscapedPath(), "/"), "/")
	// YouTube and Spotify paths hold only ids (an all-letter video id must
	// not become a title); Apple Music and Amazon links can carry the name.
	hasNames := p != models.PlatformYouTube && p != models.PlatformSpotify
	for i := len(segments) - 1; hasNames && i >= 0; i-- {
		seg, err := url.PathUnescape(segments[i])
		if err != nil || seg == "" || genericPathWords[strings.ToLower(seg)] {
			continue
		}
		if looksLikeSlug(seg) {
			return humanize(seg)
		}
	}
	id := ""
	for _, key := range []string{"list", "v"} {
		if v := u.Query().Get(key); v != "" {
			id = v
			break
		}
	}
	if id == "" {
		for i := len(segments) - 1; i >= 0; i-- {
			if segments[i] != "" && !genericPathWords[strings.ToLower(segments[i])] {
				id = segments[i]
				break
			}
		}
	}
	if len(id) > 24 {
		id = id[:24]
	}
	if id == "" {
		return models.PlatformLabel(p)
	}
	return models.PlatformLabel(p) + " " + id
}

// looksLikeSlug accepts "words-joined-by-dashes" and plain words of three or
// more letters, but not ids such as "710688867" or "B08XYZ123".
func looksLikeSlug(s string) bool {
	hasLetter, allLetters := false, true
	for _, r := range s {
		switch {
		case unicode.IsLetter(r):
			hasLetter = true
		case r == '-' || r == '_':
			allLetters = false
		default:
			allLetters = false
			if !unicode.IsDigit(r) {
				return false
			}
		}
	}
	if !hasLetter {
		return false
	}
	if strings.ContainsAny(s, "-_") {
		return true
	}
	return allLetters && len([]rune(s)) >= 3
}

func humanize(slug string) string {
	words := strings.FieldsFunc(slug, func(r rune) bool { return r == '-' || r == '_' })
	for i, w := range words {
		r := []rune(w)
		r[0] = unicode.ToUpper(r[0])
		words[i] = string(r)
	}
	return strings.Join(words, " ")
}

func parseXML(raw []byte) ([]models.MediaItem, error) {
	var cat models.XMLCatalog
	if err := xml.Unmarshal(raw, &cat); err != nil {
		return nil, err
	}
	for i := range cat.Items {
		if cat.Items[i].ID == "" {
			cat.Items[i].ID = fmt.Sprintf("xml_%d_%d", time.Now().UnixNano(), i)
		}
	}
	return cat.Items, nil
}

func parseJSON(raw []byte) ([]models.MediaItem, error) {
	var items []models.MediaItem
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, err
	}
	for i := range items {
		if items[i].ID == "" {
			items[i].ID = fmt.Sprintf("json_%d_%d", time.Now().UnixNano(), i)
		}
	}
	return items, nil
}

// parseRange reads "N" or "MIN-MAX". single reports whether only one number
// was given.
func parseRange(s string) (lo, hi int, single, ok bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, 0, false, false
	}
	if a, b, found := strings.Cut(s, "-"); found {
		lo, err1 := strconv.Atoi(strings.TrimSpace(a))
		hi, err2 := strconv.Atoi(strings.TrimSpace(b))
		if err1 != nil || err2 != nil {
			return 0, 0, false, false
		}
		if hi < lo {
			lo, hi = hi, lo
		}
		return lo, hi, false, true
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0, 0, false, false
	}
	return n, n, true, true
}

// parseAssistive reads on/off/auto. nil means "use the platform default".
func parseAssistive(s string) *bool {
	var v bool
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "1", "on", "true", "yes", "bat", "bật":
		v = true
	case "0", "off", "false", "no", "tat", "tắt":
		v = false
	default:
		return nil
	}
	return &v
}

// parseTXT reads one album per line, in either form:
//
//	https://music.apple.com/...                (just the link)
//	platform|album_url|title|min_sec|max_sec|tracks|switch_delay|full_prob|assistive
//
// A bare link gets its platform from the host name and a title from its
// path. In the long form only platform and album_url are required (an empty
// platform is also detected from the link). tracks and switch_delay take
// "N" or "MIN-MAX"; a single tracks number N means N-1..N+1 (write "N-N"
// for exactly N). full_prob is 0..1; assistive is on/off/auto.
//
// Entries are returned without defaults; ParseCatalogWithPreset finishes
// them. skipped counts non-empty lines that are not an entry at all.
func parseTXT(raw []byte) ([]models.MediaItem, int, error) {
	var items []models.MediaItem
	skipped := 0
	scanner := bufio.NewScanner(strings.NewReader(string(raw)))
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	idx := 0
	for scanner.Scan() {
		line := strings.TrimSpace(strings.TrimPrefix(scanner.Text(), "\ufeff"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		id := fmt.Sprintf("txt_%d_%d", time.Now().UnixNano(), idx)

		if !strings.Contains(line, "|") {
			lower := strings.ToLower(line)
			if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
				skipped++
				continue
			}
			items = append(items, models.MediaItem{ID: id, AlbumURL: line})
			idx++
			continue
		}

		parts := strings.Split(line, "|")
		col := func(i int) string {
			if i < len(parts) {
				return strings.TrimSpace(parts[i])
			}
			return ""
		}
		item := models.MediaItem{
			ID:       id,
			Platform: models.Platform(col(0)),
			AlbumURL: col(1),
			Title:    col(2),
		}
		item.Rule.MinListenSec, _ = strconv.Atoi(col(3))
		item.Rule.MaxListenSec, _ = strconv.Atoi(col(4))
		if lo, hi, single, ok := parseRange(col(5)); ok {
			if single {
				item.Rule.TracksPerAlbum = lo
			} else {
				item.Rule.MinTracks, item.Rule.MaxTracks = lo, hi
				item.Rule.TracksPerAlbum = hi
			}
		}
		if lo, hi, _, ok := parseRange(col(6)); ok {
			item.Rule.SwitchDelayMinSec, item.Rule.SwitchDelayMaxSec = lo, hi
		}
		if v := col(7); v != "" {
			if f, err := strconv.ParseFloat(v, 64); err == nil {
				item.Rule.FullListenProb = &f
			}
		}
		item.Rule.AssistivePlay = parseAssistive(col(8))
		items = append(items, item)
		idx++
	}
	return items, skipped, scanner.Err()
}
