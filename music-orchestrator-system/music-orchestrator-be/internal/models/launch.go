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
func LaunchURL(platform Platform, rawURL string) string {
	if platform != PlatformAmazonMusic {
		return rawURL
	}
	if link, ok := amazonAppLink(rawURL); ok {
		return link
	}
	return rawURL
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
