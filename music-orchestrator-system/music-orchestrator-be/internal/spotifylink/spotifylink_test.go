package spotifylink

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestRef(t *testing.T) {
	cases := []struct {
		url, kind, id string
		ok            bool
	}{
		{"https://open.spotify.com/album/4aawyAB9vmqN3uQ7FjRGTy", "album", "4aawyAB9vmqN3uQ7FjRGTy", true},
		{"https://open.spotify.com/album/4aawyAB9vmqN3uQ7FjRGTy?si=abc123", "album", "4aawyAB9vmqN3uQ7FjRGTy", true},
		{" https://open.spotify.com/intl-vi/album/4aawyAB9vmqN3uQ7FjRGTy/ ", "album", "4aawyAB9vmqN3uQ7FjRGTy", true},
		{"https://open.spotify.com/playlist/37i9dQZEVXbMDoHDwVN2tF", "playlist", "37i9dQZEVXbMDoHDwVN2tF", true},
		{"https://open.spotify.com/user/someone/playlist/37i9dQZEVXbMDoHDwVN2tF", "playlist", "37i9dQZEVXbMDoHDwVN2tF", true},
		{"http://play.spotify.com/album/4aawyAB9vmqN3uQ7FjRGTy", "album", "4aawyAB9vmqN3uQ7FjRGTy", true},
		{"https://open.spotify.com/track/11dFghVXANMlKmJXsNCbNl", "", "", false},
		{"https://open.spotify.com/artist/0TnOYISbd1XYRBk9myaseg", "", "", false},
		{"https://open.spotify.com/album/", "", "", false},
		{"https://spotify.link/AbCdEf", "", "", false},
		{"spotify:album:4aawyAB9vmqN3uQ7FjRGTy", "", "", false},
		{"https://example.com/album/4aawyAB9vmqN3uQ7FjRGTy", "", "", false},
	}
	for _, c := range cases {
		kind, id, ok := Ref(c.url)
		if kind != c.kind || id != c.id || ok != c.ok {
			t.Errorf("Ref(%q) = %q, %q, %v; want %q, %q, %v", c.url, kind, id, ok, c.kind, c.id, c.ok)
		}
	}
}

// The exact form tested on the iPhone.
func TestPlayLink(t *testing.T) {
	got := PlayLink("album", "4aawyAB9vmqN3uQ7FjRGTy", "6OmhkSOpvYBokMKQxpIGx2")
	want := "https://open.spotify.com/track/6OmhkSOpvYBokMKQxpIGx2?context=spotify%3Aalbum%3A4aawyAB9vmqN3uQ7FjRGTy"
	if got != want {
		t.Fatalf("PlayLink = %q, want %q", got, want)
	}
}

type track struct {
	URI        string `json:"uri"`
	IsPlayable *bool  `json:"isPlayable,omitempty"`
}

// embedPage is an embed page of the shape Spotify serves: the Next.js data
// with props.pageProps.state.data.entity.
func embedPage(entityURI string, tracks []track) string {
	data := map[string]any{"props": map[string]any{"pageProps": map[string]any{
		"state": map[string]any{"data": map[string]any{"entity": map[string]any{
			"type": "album", "uri": entityURI, "trackList": tracks,
		}}},
	}}}
	raw, _ := json.Marshal(data)
	return `<!DOCTYPE html><html><head><script src="/x.js" defer=""></script></head><body><div id="__next"></div>` +
		`<script id="__NEXT_DATA__" type="application/json">` + string(raw) + `</script></body></html>`
}

func TestFirstTrack(t *testing.T) {
	no := false
	page := embedPage("spotify:playlist:P1", []track{
		{URI: "spotify:episode:E1"},
		{URI: "spotify:track:Gone1", IsPlayable: &no},
		{URI: "spotify:track:First2"},
		{URI: "spotify:track:Third3"},
	})
	got, err := FirstTrack([]byte(page), "playlist", "P1")
	if err != nil || got != "First2" {
		t.Fatalf("FirstTrack = %q, %v; want First2", got, err)
	}

	bad := map[string]string{
		"no data":      `<html><body>nothing</body></html>`,
		"not found":    `<script id="__NEXT_DATA__" type="application/json">{"props":{"pageProps":{"status":404,"title":"Page not found"}}}</script>`,
		"other entity": embedPage("spotify:album:OTHER", []track{{URI: "spotify:track:X1"}}),
		"no tracks":    embedPage("spotify:playlist:P1", nil),
		"broken json":  `<script id="__NEXT_DATA__" type="application/json">{"props":</script>`,
	}
	for name, p := range bad {
		if id, err := FirstTrack([]byte(p), "playlist", "P1"); err == nil {
			t.Errorf("%s: FirstTrack = %q, want an error", name, id)
		}
	}
}

func TestResolverLooksUpOnceAndFallsBack(t *testing.T) {
	var hits, status atomic.Int32
	status.Store(http.StatusOK)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if code := int(status.Load()); code != http.StatusOK {
			w.WriteHeader(code)
			return
		}
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/") // embed/<kind>/<id>
		if len(parts) != 3 || parts[0] != "embed" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(embedPage("spotify:"+parts[1]+":"+parts[2], []track{{URI: "spotify:track:T1"}, {URI: "spotify:track:T2"}})))
	}))
	defer srv.Close()
	r := &Resolver{Client: srv.Client(), EmbedURL: srv.URL + "/embed"}
	ctx := context.Background()

	want := "https://open.spotify.com/track/T1?context=spotify%3Aalbum%3AA1"
	for i := 0; i < 2; i++ {
		link, err := r.Link(ctx, "https://open.spotify.com/album/A1?si=x")
		if err != nil || link != want {
			t.Fatalf("Link = %q, %v; want %q", link, err, want)
		}
	}
	if n := hits.Load(); n != 1 {
		t.Fatalf("embed page fetched %d times, want 1 (remembered)", n)
	}

	// Not an album or playlist: nothing to look up.
	if link, err := r.Link(ctx, "https://open.spotify.com/track/T9"); link != "" || err != nil {
		t.Fatalf("track link: Link = %q, %v; want nothing", link, err)
	}
	if n := hits.Load(); n != 1 {
		t.Fatalf("a track link fetched the embed page")
	}

	// Spotify fails: an error, remembered for a while.
	status.Store(http.StatusServiceUnavailable)
	for i := 0; i < 2; i++ {
		if link, err := r.Link(ctx, "https://open.spotify.com/playlist/P2"); err == nil || link != "" {
			t.Fatalf("failing Spotify: Link = %q, %v; want an error", link, err)
		}
	}
	if n := hits.Load(); n != 2 {
		t.Fatalf("embed page fetched %d times, want 2 (the failure remembered)", n)
	}
}

// A lookup cut short by a stopped worker is not remembered as a failure.
func TestResolverForgetsCancelledLookup(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte(embedPage("spotify:album:A1", []track{{URI: "spotify:track:T1"}})))
	}))
	defer srv.Close()
	r := &Resolver{Client: srv.Client(), EmbedURL: srv.URL + "/embed"}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := r.Link(ctx, "https://open.spotify.com/album/A1"); err == nil {
		t.Fatalf("cancelled lookup returned no error")
	}
	link, err := r.Link(context.Background(), "https://open.spotify.com/album/A1")
	if err != nil || link == "" {
		t.Fatalf("after a cancelled lookup: Link = %q, %v; want the play link", link, err)
	}
}
