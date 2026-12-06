// Package spotifylink turns a Spotify album or playlist link into a link
// that makes the Spotify iPhone app play it, with no Spotify account,
// developer app or Web API.
//
// Tested on an iPhone (Spotify 9.2, iOS 16), opened by the runner
// shortcut's Open URLs:
//
//   - open.spotify.com/album/<id> and /playlist/<id>, spotify://album/<id>
//     and the like open the page and play nothing. spotify://album/<id>/play
//     is refused ("Couldn't Open Link").
//   - open.spotify.com/track/<track>?context=spotify:album:<id> (or
//     spotify:playlist:<id>) opens the album or playlist and plays it from
//     that track: with Spotify running or closed, paused or playing
//     something else, and after Apple Music played. The same link again
//     starts over from that track.
//   - A track that is not in the album or playlist plays alone.
//
// So the link needs a track of the album: the first one, read from the
// public embed page (open.spotify.com/embed/<kind>/<id>, the player that
// websites show), which lists the tracks in order and needs no login.
//
// Every link form tried, the embed page's layout and how to test again on
// an iPhone: music-orchestrator-system/docs/SPOTIFY.md. Keep it current
// when this changes.
package spotifylink

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

// DefaultEmbedURL is where Spotify serves its embed player pages.
const DefaultEmbedURL = "https://open.spotify.com/embed"

// How long a looked-up link is reused. An album's first track does not
// change; a playlist's can (charts change daily), and a first track that
// has left the playlist would play alone. A failed lookup is retried after
// a while, so a Spotify outage does not hold up every album start.
const (
	albumTTL  = 24 * time.Hour
	listTTL   = time.Hour
	failedTTL = 5 * time.Minute
)

// maxPage caps how much of an embed page is read (they are about 10 KB).
const maxPage = 2 << 20

var idRE = regexp.MustCompile(`^[A-Za-z0-9]+$`)

// Ref returns the kind ("album" or "playlist") and id of a Spotify album or
// playlist link: https://open.spotify.com/album/<id>, with or without an
// /intl-xx/ prefix, ?si= or other parameters, and the old
// open.spotify.com/user/<name>/playlist/<id>. Other links (tracks, artists,
// shows, spotify.link short links) report false.
func Ref(rawURL string) (kind, id string, ok bool) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return "", "", false
	}
	host := strings.ToLower(u.Hostname())
	if host != "open.spotify.com" && host != "play.spotify.com" {
		return "", "", false
	}
	segs := strings.Split(strings.Trim(u.Path, "/"), "/")
	for i := 0; i+1 < len(segs); i++ {
		if (segs[i] == "album" || segs[i] == "playlist") && idRE.MatchString(segs[i+1]) {
			return segs[i], segs[i+1], true
		}
	}
	return "", "", false
}

// PlayLink is the link that opens the album or playlist in the Spotify app
// and plays it from the given track, which must be in it.
func PlayLink(kind, id, trackID string) string {
	return "https://open.spotify.com/track/" + trackID + "?context=" + url.QueryEscape("spotify:"+kind+":"+id)
}

var nextDataRE = regexp.MustCompile(`(?s)<script[^>]*\bid="__NEXT_DATA__"[^>]*>(.*?)</script>`)

// FirstTrack returns the id of the first playable track on an embed page of
// the album or playlist kind/id.
func FirstTrack(page []byte, kind, id string) (string, error) {
	m := nextDataRE.FindSubmatch(page)
	if m == nil {
		return "", errors.New("trang nhúng của Spotify không có danh sách bài (Spotify có thể đã đổi trang)")
	}
	var data struct {
		Props struct {
			PageProps struct {
				Status int `json:"status"`
				State  struct {
					Data struct {
						Entity struct {
							URI       string `json:"uri"`
							TrackList []struct {
								URI        string `json:"uri"`
								IsPlayable *bool  `json:"isPlayable"`
							} `json:"trackList"`
						} `json:"entity"`
					} `json:"data"`
				} `json:"state"`
			} `json:"pageProps"`
		} `json:"props"`
	}
	if err := json.Unmarshal(m[1], &data); err != nil {
		return "", fmt.Errorf("không đọc được trang nhúng của Spotify: %w", err)
	}
	props := data.Props.PageProps
	if props.Status == http.StatusNotFound {
		return "", fmt.Errorf("Spotify không tìm thấy %s %s", kind, id)
	}
	entity := props.State.Data.Entity
	if want := "spotify:" + kind + ":" + id; entity.URI != "" && entity.URI != want {
		return "", fmt.Errorf("trang nhúng của Spotify là %s, không phải %s", entity.URI, want)
	}
	for _, t := range entity.TrackList {
		trackID, isTrack := strings.CutPrefix(t.URI, "spotify:track:")
		if !isTrack || !idRE.MatchString(trackID) || (t.IsPlayable != nil && !*t.IsPlayable) {
			continue // podcast episodes, unavailable tracks
		}
		return trackID, nil
	}
	return "", fmt.Errorf("%s %s không có bài nào phát được", kind, id)
}

// Resolver looks up play links and remembers them. Safe for concurrent use.
type Resolver struct {
	Client   *http.Client
	EmbedURL string // DefaultEmbedURL when empty

	mu    sync.Mutex
	cache map[string]cached
}

type cached struct {
	link  string
	err   error
	until time.Time
}

// Link returns the play link of a Spotify album or playlist link, or "" with
// no error for any other link.
func (r *Resolver) Link(ctx context.Context, rawURL string) (string, error) {
	kind, id, ok := Ref(rawURL)
	if !ok {
		return "", nil
	}
	key := kind + ":" + id
	now := time.Now()
	r.mu.Lock()
	if c, hit := r.cache[key]; hit && now.Before(c.until) {
		r.mu.Unlock()
		return c.link, c.err
	}
	r.mu.Unlock()

	link, err := r.lookup(ctx, kind, id)
	if ctx.Err() != nil {
		return "", ctx.Err() // stopped, not Spotify's fault: remember nothing
	}
	ttl := failedTTL
	if err == nil {
		ttl = listTTL
		if kind == "album" {
			ttl = albumTTL
		}
	}
	r.mu.Lock()
	if r.cache == nil {
		r.cache = map[string]cached{}
	}
	r.cache[key] = cached{link: link, err: err, until: time.Now().Add(ttl)}
	r.mu.Unlock()
	return link, err
}

func (r *Resolver) lookup(ctx context.Context, kind, id string) (string, error) {
	base := r.EmbedURL
	if base == "" {
		base = DefaultEmbedURL
	}
	client := r.Client
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(base, "/")+"/"+kind+"/"+id, nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("không tải được trang nhúng của Spotify: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("trang nhúng của Spotify trả về HTTP %d", resp.StatusCode)
	}
	page, err := io.ReadAll(io.LimitReader(resp.Body, maxPage))
	if err != nil {
		return "", fmt.Errorf("không tải được trang nhúng của Spotify: %w", err)
	}
	trackID, err := FirstTrack(page, kind, id)
	if err != nil {
		return "", err
	}
	return PlayLink(kind, id, trackID), nil
}
