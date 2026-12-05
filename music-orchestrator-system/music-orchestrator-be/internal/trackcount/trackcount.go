// Package trackcount finds how many tracks an album has, so a track count
// given in percent ("100% of the album") can be turned into a number. Only
// Apple Music can be asked without an account: its public iTunes Lookup API
// returns trackCount for an album id. Albums of other platforms get their
// total typed on the dashboard.
package trackcount

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"music-orchestrator-be/internal/models"
	"music-orchestrator-be/internal/store"
)

// DefaultAppleLookupURL is Apple's public lookup endpoint.
const DefaultAppleLookupURL = "https://itunes.apple.com/lookup"

// appleBatch is how many album ids go into one lookup request.
const appleBatch = 100

// AppleAlbumRef returns the storefront (country code) and numeric album id of
// an Apple Music album link, such as
// https://music.apple.com/us/album/midnight-memories-deluxe/710688867.
// Playlists, songs and other links are not albums and report false.
func AppleAlbumRef(rawURL string) (country, albumID string, ok bool) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return "", "", false
	}
	host := strings.ToLower(u.Hostname())
	if host != "music.apple.com" && host != "itunes.apple.com" && host != "geo.music.apple.com" {
		return "", "", false
	}
	segs := strings.Split(strings.Trim(u.Path, "/"), "/")
	albumAt := -1
	for i, s := range segs {
		if s == "album" {
			albumAt = i
			break
		}
	}
	if albumAt < 0 || albumAt == len(segs)-1 {
		return "", "", false
	}
	albumID = strings.TrimPrefix(segs[len(segs)-1], "id")
	if _, err := strconv.ParseUint(albumID, 10, 64); err != nil {
		return "", "", false
	}
	country = "us"
	if albumAt > 0 && len(segs[0]) == 2 {
		country = strings.ToLower(segs[0])
	}
	return country, albumID, true
}

// Apple asks the iTunes Lookup API for album track counts.
type Apple struct {
	Client  *http.Client
	BaseURL string
}

// TrackCounts returns the track total of each Apple Music album among items,
// keyed by item ID. Albums Apple does not return (not sold in that
// storefront, or removed) are left out. On a failed request it still returns
// what the other requests found, with the first error.
func (a Apple) TrackCounts(ctx context.Context, items []models.MediaItem) (map[string]int, error) {
	// country -> album id -> catalog item IDs (one album may be listed twice)
	byCountry := map[string]map[string][]string{}
	for _, it := range items {
		country, albumID, ok := AppleAlbumRef(it.AlbumURL)
		if !ok {
			continue
		}
		if byCountry[country] == nil {
			byCountry[country] = map[string][]string{}
		}
		byCountry[country][albumID] = append(byCountry[country][albumID], it.ID)
	}

	out := map[string]int{}
	var firstErr error
	for country, albums := range byCountry {
		ids := make([]string, 0, len(albums))
		for id := range albums {
			ids = append(ids, id)
		}
		for start := 0; start < len(ids); start += appleBatch {
			batch := ids[start:min(start+appleBatch, len(ids))]
			counts, err := a.lookup(ctx, country, batch)
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			for albumID, n := range counts {
				for _, itemID := range albums[albumID] {
					out[itemID] = n
				}
			}
		}
	}
	return out, firstErr
}

func (a Apple) lookup(ctx context.Context, country string, albumIDs []string) (map[string]int, error) {
	base := a.BaseURL
	if base == "" {
		base = DefaultAppleLookupURL
	}
	client := a.Client
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	q := url.Values{}
	q.Set("id", strings.Join(albumIDs, ","))
	q.Set("country", country)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Apple trả về HTTP %d", resp.StatusCode)
	}
	var body struct {
		Results []struct {
			WrapperType  string `json:"wrapperType"`
			CollectionID int64  `json:"collectionId"`
			TrackCount   int    `json:"trackCount"`
		} `json:"results"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, fmt.Errorf("không đọc được kết quả từ Apple: %w", err)
	}
	counts := map[string]int{}
	for _, r := range body.Results {
		if r.WrapperType == "collection" && r.TrackCount > 0 {
			counts[strconv.FormatInt(r.CollectionID, 10)] = r.TrackCount
		}
	}
	return counts, nil
}

// Filler fills in, in the background, the track totals of Apple Music
// albums that do not have one yet. Kick it after the album list changes.
type Filler struct {
	store *store.Store
	apple Apple

	mu      sync.Mutex
	running bool
	again   bool
}

func NewFiller(st *store.Store, apple Apple) *Filler {
	return &Filler{store: st, apple: apple}
}

// Kick starts a fill in the background. A kick during a run makes it run
// once more afterwards instead of in parallel. A nil Filler does nothing.
func (f *Filler) Kick() {
	if f == nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.running {
		f.again = true
		return
	}
	f.running = true
	go f.loop()
}

func (f *Filler) loop() {
	for {
		f.runOnce()
		f.mu.Lock()
		if !f.again {
			f.running = false
			f.mu.Unlock()
			return
		}
		f.again = false
		f.mu.Unlock()
	}
}

// RunOnce looks up the missing totals now and returns how many albums got
// one. Kick runs it in the background.
func (f *Filler) RunOnce() int { return f.runOnce() }

func (f *Filler) runOnce() int {
	var todo []models.MediaItem
	for _, it := range f.store.CatalogMissingTotals(models.PlatformAppleMusic) {
		if _, _, ok := AppleAlbumRef(it.AlbumURL); ok {
			todo = append(todo, it)
		}
	}
	if len(todo) == 0 {
		return 0
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	counts, err := f.apple.TrackCounts(ctx, todo)
	filled := f.store.FillTotalTracks(counts)

	now := time.Now()
	if filled > 0 {
		msg := fmt.Sprintf("Đã lấy tổng số bài từ Apple cho %d album.", filled)
		if missing := len(todo) - len(counts); missing > 0 {
			msg += fmt.Sprintf(" %d album Apple không trả về: nhập tay ở nút Sửa nếu dùng số bài theo %%.", missing)
		}
		f.store.AddTelemetry(models.TelemetryLog{
			ID: fmt.Sprintf("tracks_%d", now.UnixNano()), Action: "TRACK_TOTALS", Status: "OK", Message: msg,
		})
	}
	if err != nil {
		log.Printf("[TrackCount] Apple lookup: %v", err)
		f.store.AddTelemetry(models.TelemetryLog{
			ID: fmt.Sprintf("tracks_err_%d", now.UnixNano()), Action: "TRACK_TOTALS_FAILED", Status: "WARN",
			Message: fmt.Sprintf("Không lấy được tổng số bài từ Apple: %v. Sẽ thử lại khi danh sách album thay đổi hoặc server khởi động lại.", err),
		})
	}
	return filled
}
