package models

import (
	"net/url"
	"strings"
)

// LaunchURL is the link handed to the iPhone to open an album. Most links
// go out unchanged; Amazon Music links are rewritten so they open the app
// and start playing:
//
//   - Only music.amazon.<tld> is an app link of Amazon Music (its
//     apple-app-site-association claims every path there). The web player
//     address www.amazon.<tld>/music/player/... is not, so iOS opens it in
//     Safari: it becomes music.amazon.<tld>/... with the same path.
//   - "?do=play" is Amazon Music's own deep link for "start playing this"
//     (the web player builds such links for the app). The server still
//     presses Play a few seconds later, and the iPhone app skips that press
//     when music already plays.
//
// Other Amazon links (product pages such as /dp/<ASIN>) are left alone: the
// ASIN there need not be the Amazon Music album.
func LaunchURL(platform Platform, rawURL string) string {
	if platform != PlatformAmazonMusic {
		return rawURL
	}
	raw := strings.TrimSpace(rawURL)
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return rawURL
	}
	host := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	switch {
	case strings.HasPrefix(host, "music.amazon."):
	case strings.HasPrefix(host, "amazon.") && strings.HasPrefix(u.Path, "/music/player/"):
		host = "music." + host
		u.Path = strings.TrimPrefix(u.Path, "/music/player")
		u.RawPath = ""
	default:
		return rawURL
	}
	if strings.Trim(u.Path, "/") == "" {
		return rawURL
	}
	u.Scheme = "https"
	u.Host = host
	u.Fragment = ""
	u.RawFragment = ""
	q := u.Query()
	q.Set("do", "play")
	u.RawQuery = q.Encode()
	return u.String()
}
