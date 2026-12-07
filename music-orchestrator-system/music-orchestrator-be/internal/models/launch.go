package models

import (
	"net/url"
	"strings"
)

// LaunchURL is the link handed to the iPhone to open an album. Most links
// go out unchanged; Amazon Music album and playlist links become the app's
// own amznmp3:// link, which opens the album in the app and plays it.
//
// Tested on an iPhone (Amazon Music 26.43, iOS 16), opened by the runner
// shortcut's Open URLs:
//
//   - https://music.amazon.<tld>/... opens the app (its universal link) but
//     the app ignores the address: it shows its home page and plays nothing.
//     www.amazon.<tld>/music/player/... opens Safari.
//   - amznmp3://albums/<ASIN>?do=play opens the album and plays it, both
//     when the app runs and when it was closed (it holds the link until it
//     has started).
//
// The first amznmp3:// link on each phone asks "Allow MusicBridgeRunner to
// open Amazon Music?": someone must tap Allow once, or the runner waits on
// that question.
//
// Other Amazon links (product pages such as /dp/<ASIN>) are left alone: the
// ASIN there need not be the Amazon Music album.
//
// Every link form tried, how the app handles amznmp3:// and how to test
// again on an iPhone: music-orchestrator-system/docs/AMAZON_MUSIC.md. Keep it
// current when this changes.
//
// YouTube playlist pages (<host>/playlist?list=<id>) become the player
// link <host>/watch?list=<id>, which starts the playlist at its first
// track. The page link only shows the playlist, and the Play pressed after
// it resumed whatever the app had queued before: the last album, often
// mid-song. Play is still pressed after the new link (PlaysOnOpen stays
// false) in case it leaves the player paused; the queue is then the
// playlist from its first track, so Play starts it there. Watch links
// (watch?v=...) and youtu.be links already name what plays and go out
// unchanged. See music-orchestrator-system/docs/YOUTUBE.md.
func LaunchURL(platform Platform, rawURL string) string {
	switch platform {
	case PlatformAmazonMusic:
		if link, ok := amazonAppLink(rawURL); ok {
			return link
		}
	case PlatformYouTube:
		if link, ok := youtubePlayLink(rawURL); ok {
			return link
		}
	}
	return rawURL
}

// youtubePlayLink turns <host>/playlist?list=<id> on youtube.com or any
// of its subdomains (music., www., m.) into <host>/watch?list=<id>. The
// host is kept, so the same app opens it (music.youtube.com: YouTube
// Music); so are the other parameters. The #fragment is dropped.
func youtubePlayLink(rawURL string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return "", false
	}
	host := strings.ToLower(u.Hostname())
	if host != "youtube.com" && !strings.HasSuffix(host, ".youtube.com") {
		return "", false
	}
	if strings.TrimRight(u.Path, "/") != "/playlist" || u.Query().Get("list") == "" {
		return "", false
	}
	u.Path, u.RawPath, u.Fragment, u.RawFragment = "/watch", "", "", ""
	return u.String(), true
}

// PlaysOnOpen reports whether opening the album's link starts the music by
// itself, so the server need not press Play: Apple Music albums (the iPhone
// app plays them) and Amazon Music links that LaunchURL turns into app links.
//
// Pressing Play after them is worse than useless: the iPhone's Play/Pause
// goes to the app that played last, which after a switch from Apple Music is
// Apple Music, not the album just opened.
//
// Spotify albums play only from a link that has to be looked up (package
// spotifylink); the engine does that and does not ask here.
func PlaysOnOpen(platform Platform, rawURL string) bool {
	switch platform {
	case PlatformAppleMusic:
		return true
	case PlatformAmazonMusic:
		_, ok := amazonAppLink(rawURL)
		return ok
	}
	return false
}

// amazonAppLink turns music.amazon.<tld>/<kind>/<id> or the web player's
// www.amazon.<tld>/music/player/<kind>/<id> into amznmp3://<kind>/<id>
// with do=play added to the query. The app uses the account's own store,
// so the country in the address is dropped.
func amazonAppLink(rawURL string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", false
	}
	host := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	path := u.EscapedPath()
	switch {
	case strings.HasPrefix(host, "music.amazon."):
	case strings.HasPrefix(host, "amazon.") && strings.HasPrefix(path, "/music/player/"):
		path = strings.TrimPrefix(path, "/music/player")
	default:
		return "", false
	}
	path = strings.Trim(path, "/")
	if !strings.Contains(path, "/") {
		return "", false // no <kind>/<id>: the home page or a section
	}
	q := u.Query()
	q.Set("do", "play")
	return "amznmp3://" + path + "?" + q.Encode(), true
}
