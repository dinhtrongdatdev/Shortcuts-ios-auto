package parser

import (
	"bufio"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"music-orchestrator-be/internal/models"
)

func ParseCatalog(format string, raw []byte) ([]models.MediaItem, error) {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "xml":
		return parseXML(raw)
	case "txt":
		return parseTXT(raw)
	case "json":
		return parseJSON(raw)
	default:
		return nil, fmt.Errorf("định dạng không hỗ trợ: %s", format)
	}
}

func FetchAndParseURL(remoteURL, format string) ([]models.MediaItem, error) {
	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Get(remoteURL)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("HTTP status %d từ %s", resp.StatusCode, remoteURL)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 5<<20))
	if err != nil {
		return nil, err
	}
	return ParseCatalog(format, body)
}

func normalizeItem(it *models.MediaItem) {
	it.Platform = models.Platform(strings.ToLower(strings.TrimSpace(string(it.Platform))))
	it.Title = strings.TrimSpace(it.Title)
	it.AlbumURL = strings.TrimSpace(it.AlbumURL)
	it.Rule.Normalize(it.Platform)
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
		normalizeItem(&cat.Items[i])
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
		normalizeItem(&items[i])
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

// parseTXT expects lines formatted as:
//
//	platform|album_url|title|min_sec|max_sec|tracks|switch_delay|full_prob|assistive
//
// Only platform and album_url are required. tracks and switch_delay take
// "N" or "MIN-MAX"; a single tracks number N means N-1..N+1 (write "N-N"
// for exactly N). full_prob is 0..1; assistive is on/off/auto.
func parseTXT(raw []byte) ([]models.MediaItem, error) {
	var items []models.MediaItem
	scanner := bufio.NewScanner(strings.NewReader(string(raw)))
	idx := 0
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.Split(line, "|")
		if len(parts) < 2 {
			continue
		}
		col := func(i int) string {
			if i < len(parts) {
				return strings.TrimSpace(parts[i])
			}
			return ""
		}
		item := models.MediaItem{
			ID:       fmt.Sprintf("txt_%d_%d", time.Now().UnixNano(), idx),
			Platform: models.Platform(col(0)),
			AlbumURL: col(1),
			Title:    col(2),
		}
		if item.Title == "" {
			item.Title = fmt.Sprintf("Album #%d", idx+1)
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
		normalizeItem(&item)
		items = append(items, item)
		idx++
	}
	return items, scanner.Err()
}
