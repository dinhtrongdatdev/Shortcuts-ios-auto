package models

import (
	"fmt"
	"strings"
	"time"
	"unicode"
)

type Platform string

const (
	PlatformAppleMusic  Platform = "apple_music"
	PlatformAmazonMusic Platform = "amazon_music"
	PlatformSpotify     Platform = "spotify"
	PlatformYouTube     Platform = "youtube"
)

type ActionType string

const (
	ActionOpenURL   ActionType = "open_url"
	ActionPlayPause ActionType = "play_pause"
	ActionNext      ActionType = "next"
	ActionWait      ActionType = "wait"
	ActionStop      ActionType = "stop"
	// Play and pause only change anything when the music is in the other
	// state: the iOS app (caps "playback") knows whether music is playing and
	// presses Play/Pause only when needed. Older apps get play_pause instead.
	ActionPlay  ActionType = "play"
	ActionPause ActionType = "pause"
)

// Playback states reported by the iOS app.
const (
	PlaybackPlaying = "playing"
	PlaybackPaused  = "paused"
)

type AdminUser struct {
	Username          string    `json:"username"`
	PasswordHash      string    `json:"password_hash"`
	MustChangePass    bool      `json:"must_change_pass"`
	PasswordUpdatedAt time.Time `json:"password_updated_at"`
}

type Session struct {
	Token     string    `json:"token"`
	Username  string    `json:"username"`
	ExpiresAt time.Time `json:"expires_at"`
}

type SystemSettings struct {
	// Fixed by DEVICE_API_TOKEN; never sent to the dashboard.
	DeviceAPIToken string `json:"device_api_token,omitempty"`
	DefaultPollSec int    `json:"default_poll_sec"`
	// RandomAlbumOrder makes each device start at a random album and pick a
	// random next album (never the one it just finished), preferring albums
	// no other running device is on, so iPhones do not play in lockstep.
	// Always on in the server (PinAlwaysOn); off only in tests.
	RandomAlbumOrder bool `json:"random_album_order"`
	// AutoStartDevices turns a phone never switched On or Off on the
	// dashboard On as soon as it connects. Always on in the server
	// (PinAlwaysOn); off only in tests.
	AutoStartDevices bool `json:"auto_start_devices"`
	// Network alerts: a Telegram bot posts to TelegramChatID when a device
	// stays disconnected longer than AlertOfflineAfterSec, and optionally
	// again when it comes back.
	AlertEnabled         bool `json:"alert_enabled"`
	AlertOfflineAfterSec int  `json:"alert_offline_after_sec"`
	AlertOnRecovery      bool `json:"alert_on_recovery"`
	// Token of the bot from @BotFather. Kept in state.json; never sent to
	// the dashboard, which only learns whether one is saved.
	TelegramBotToken string `json:"telegram_bot_token,omitempty"`
	// Group, channel or person the bot posts to: a numeric ID (groups are
	// negative, supergroups start with -100) or a public @channelname.
	TelegramChatID string `json:"telegram_chat_id"`
	// ShortageMode says what phones do when a place (a group's platform)
	// cannot get the phones its share asks for: ShortageShare (default) or
	// ShortageWait. One setting for every group.
	ShortageMode string `json:"shortage_mode"`
	// ActiveGroupID is only read from state files of the version where one
	// group played at a time: that group is switched on, the others off.
	ActiveGroupID string `json:"active_group_id,omitempty"`
	// ProxyPanelKeys are the ProxyPanel accounts (proxypanel.io) proxies
	// come from: each key imports its account's proxies and gives them new
	// IPs (ProxyEndpoint.PanelKeyID). Kept in state.json; the keys
	// themselves are never sent to the dashboard.
	ProxyPanelKeys []ProxyPanelKey `json:"proxypanel_keys,omitempty"`
	// ProxyPanelAPIKey is only read from state files of the version with
	// one ProxyPanel key: it becomes the first of ProxyPanelKeys.
	ProxyPanelAPIKey string `json:"proxypanel_api_key,omitempty"`
	// ProxyRotateOff turns off the rule that a phone never opens an album
	// again from an IP it already played that album from (the proxy gets a
	// new IP first). The rule is on by default; it needs ProxyPanel.
	ProxyRotateOff bool `json:"proxy_rotate_off,omitempty"`
	// ProxyDefaultUser and ProxyDefaultPass are the login of a ProxyPanel
	// proxy when the API gives none, as the macOS app's "User mặc định" and
	// "Pass mặc định". The user is the API's, else the list's, else this,
	// else the proxy ID. A proxy with no password uses ProxyDefaultPass
	// (empty: the app's built-in one), which is set on ProxyPanel too. The
	// password is never sent to the dashboard.
	ProxyDefaultUser string `json:"proxy_default_user,omitempty"`
	ProxyDefaultPass string `json:"proxy_default_pass,omitempty"`
}

// ProxyRotateOn reports whether proxies get a new IP before a phone opens
// an album again from an IP it already played it from.
func (s SystemSettings) ProxyRotateOn() bool {
	return !s.ProxyRotateOff && len(s.ProxyPanelKeys) > 0
}

// ProxyPanelKey is one ProxyPanel account: its API key, and the name its
// proxies are grouped under on the dashboard.
type ProxyPanelKey struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	APIKey string `json:"api_key,omitempty"`
}

// PanelKey returns the ProxyPanel key with that ID.
func (s SystemSettings) PanelKey(id string) (ProxyPanelKey, bool) {
	for _, k := range s.ProxyPanelKeys {
		if k.ID == id && id != "" {
			return k, true
		}
	}
	return ProxyPanelKey{}, false
}

// TelegramReady reports whether alerts have a bot and a chat to post to.
func (s SystemSettings) TelegramReady() bool {
	return s.TelegramBotToken != "" && s.TelegramChatID != ""
}

// DefaultAlertOfflineAfterSec applies when AlertOfflineAfterSec is unset.
const DefaultAlertOfflineAfterSec = 90

// Default values applied by PlaybackRule.Normalize.
const (
	DefaultMinListenSec   = 45
	DefaultMaxListenSec   = 80
	DefaultPauseMinSec    = 10
	DefaultPauseMaxSec    = 25
	DefaultTracksPerAlbum = 5
	// A new album with no track count plays this share of its tracks
	// (DefaultTracksPerAlbum-1..+1 while its total is unknown).
	DefaultTracksPct         = 100
	DefaultSwitchDelayMinSec = 8
	DefaultSwitchDelayMaxSec = 25
	DefaultFullListenProb    = 0.15
	DefaultFullListenMinSec  = 150
	DefaultFullListenMaxSec  = 240
)

type PlaybackRule struct {
	MinListenSec     int     `json:"min_listen_sec" xml:"min_sec,attr"`
	MaxListenSec     int     `json:"max_listen_sec" xml:"max_sec,attr"`
	PauseProbability float64 `json:"pause_probability" xml:"pause_prob,attr"`
	PauseMinSec      int     `json:"pause_min_sec" xml:"pause_min,attr"`
	PauseMaxSec      int     `json:"pause_max_sec" xml:"pause_max,attr"`
	// TracksPerAlbum is the v3 fixed track count. When MinTracks/MaxTracks are
	// not given, the range becomes TracksPerAlbum-1 .. TracksPerAlbum+1.
	TracksPerAlbum int `json:"tracks_per_album" xml:"tracks,attr"`
	MinTracks      int `json:"min_tracks" xml:"min_tracks,attr"`
	MaxTracks      int `json:"max_tracks" xml:"max_tracks,attr"`
	// Track count as a share of the album (1–100%). When TracksPctMax is set
	// and the album's TotalTracks is known, the scheduler plays a random
	// TracksPctMin..TracksPctMax percent of the album; 100 plays every track.
	// With the total unknown it falls back to MinTracks..MaxTracks.
	TracksPctMin int `json:"tracks_pct_min" xml:"tracks_pct_min,attr,omitempty"`
	TracksPctMax int `json:"tracks_pct_max" xml:"tracks_pct_max,attr,omitempty"`
	// Random rest between the end of this album and opening the next one.
	SwitchDelayMinSec int `json:"switch_delay_min_sec" xml:"switch_delay_min,attr"`
	SwitchDelayMaxSec int `json:"switch_delay_max_sec" xml:"switch_delay_max,attr"`
	// Chance that a track is listened "in full" (FullListenMinSec..MaxSec)
	// instead of the short MinListenSec..MaxListenSec window. nil = default.
	FullListenProb   *float64 `json:"full_listen_prob,omitempty" xml:"full_listen_prob,attr,omitempty"`
	FullListenMinSec int      `json:"full_listen_min_sec" xml:"full_min,attr"`
	FullListenMaxSec int      `json:"full_listen_max_sec" xml:"full_max,attr"`
}

// Normalize fills unset fields with defaults and repairs inverted ranges.
// It is idempotent, so it is safe to run on rules stored by older versions.
func (r *PlaybackRule) Normalize(p Platform) {
	if r.MinListenSec <= 0 {
		r.MinListenSec = DefaultMinListenSec
	}
	if r.MaxListenSec < r.MinListenSec {
		r.MaxListenSec = max(DefaultMaxListenSec, r.MinListenSec)
	}
	if r.PauseProbability < 0 || r.PauseProbability > 1 {
		r.PauseProbability = 0.25
	}
	if r.PauseMinSec <= 0 {
		r.PauseMinSec = DefaultPauseMinSec
	}
	if r.PauseMaxSec < r.PauseMinSec {
		r.PauseMaxSec = max(DefaultPauseMaxSec, r.PauseMinSec)
	}

	// No track count at all: the default share of the album. A stored rule
	// always has MinTracks, so this never changes a saved count.
	if r.TracksPerAlbum <= 0 && r.MinTracks <= 0 && r.MaxTracks <= 0 && r.TracksPctMax <= 0 {
		r.TracksPctMin, r.TracksPctMax = DefaultTracksPct, DefaultTracksPct
	}
	if r.TracksPerAlbum <= 0 {
		r.TracksPerAlbum = DefaultTracksPerAlbum
	}
	if r.MinTracks <= 0 && r.MaxTracks <= 0 {
		r.MinTracks = max(1, r.TracksPerAlbum-1)
		r.MaxTracks = r.TracksPerAlbum + 1
	}
	if r.MinTracks <= 0 {
		r.MinTracks = 1
	}
	if r.MaxTracks < r.MinTracks {
		r.MaxTracks = r.MinTracks
	}

	if r.TracksPctMax <= 0 {
		r.TracksPctMin, r.TracksPctMax = 0, 0
	} else {
		r.TracksPctMax = min(r.TracksPctMax, 100)
		if r.TracksPctMin <= 0 || r.TracksPctMin > r.TracksPctMax {
			r.TracksPctMin = r.TracksPctMax
		}
	}

	if r.SwitchDelayMinSec <= 0 && r.SwitchDelayMaxSec <= 0 {
		r.SwitchDelayMinSec = DefaultSwitchDelayMinSec
		r.SwitchDelayMaxSec = DefaultSwitchDelayMaxSec
	}
	if r.SwitchDelayMinSec < 0 {
		r.SwitchDelayMinSec = 0
	}
	if r.SwitchDelayMaxSec < r.SwitchDelayMinSec {
		r.SwitchDelayMaxSec = r.SwitchDelayMinSec
	}

	if r.FullListenProb == nil || *r.FullListenProb < 0 || *r.FullListenProb > 1 {
		v := DefaultFullListenProb
		r.FullListenProb = &v
	}
	if r.FullListenMinSec <= 0 {
		r.FullListenMinSec = DefaultFullListenMinSec
	}
	if r.FullListenMaxSec < r.FullListenMinSec {
		r.FullListenMaxSec = max(DefaultFullListenMaxSec, r.FullListenMinSec)
	}
}

// UsesPercent reports whether the track count is a share of the album.
func (r PlaybackRule) UsesPercent() bool { return r.TracksPctMax > 0 }

// TrackRange is how many tracks to play from an album of total tracks
// (0 = unknown). In percent mode with a known total it is that share of the
// album, rounded, at least 1. Otherwise it is MinTracks..MaxTracks, cut to
// the album's length when that is known. Call it on a normalized rule.
func (r PlaybackRule) TrackRange(total int) (lo, hi int) {
	if r.UsesPercent() && total > 0 {
		pct := func(p int) int { return max(1, (total*p+50)/100) }
		return pct(r.TracksPctMin), pct(r.TracksPctMax)
	}
	lo, hi = r.MinTracks, r.MaxTracks
	if total > 0 {
		lo, hi = min(lo, total), min(hi, total)
	}
	return lo, hi
}

type MediaItem struct {
	ID       string       `json:"id" xml:"id,attr"`
	Platform Platform     `json:"platform" xml:"platform"`
	Title    string       `json:"title" xml:"title"`
	AlbumURL string       `json:"album_url" xml:"url"`
	Rule     PlaybackRule `json:"rule" xml:"rule"`
	// TotalTracks is how many tracks the album has (0 = unknown). Filled from
	// Apple for Apple Music albums, or entered on the dashboard. Needed for a
	// track count in percent.
	TotalTracks int `json:"total_tracks" xml:"total_tracks,omitempty"`
	// GroupID is the AlbumGroup the album belongs to. The import sets it
	// from the group chosen on the dashboard; a file cannot set it.
	GroupID string `json:"group_id,omitempty" xml:"-"`
}

// AlbumKey names the album across list edits: its link (TXT imports give
// the same album a new ID), or its ID when it has no link.
func (m MediaItem) AlbumKey() string {
	if u := strings.TrimSpace(m.AlbumURL); u != "" {
		return u
	}
	return m.ID
}

// MaxTotalTracks bounds the album length an admin can enter.
const MaxTotalTracks = 1000

type XMLCatalog struct {
	Items []MediaItem `xml:"item"`
}

type CommandPayload struct {
	TaskID      string       `json:"task_id"`
	Action      ActionType   `json:"action"`
	Platform    Platform     `json:"platform,omitempty"`
	URL         string       `json:"url,omitempty"`
	NextPollSec int          `json:"next_poll_sec"`
	Timestamp   int64        `json:"timestamp"`
	Proxy       *ProxyConfig `json:"proxy,omitempty"`
}

// ClientCaps is what the connected iOS app says it can do, from the "caps"
// list it sends when it connects.
type ClientCaps struct {
	// Ack: it reports when Shortcuts picks up a command (app v4+).
	Ack bool
	// Playback: it reports whether music is playing (app v4.2+).
	Playback bool
	// Identify: it shows the identify ping on screen (app v4.5+).
	Identify bool
	// Proxy: it can receive and apply SOCKS5 proxy config (app v4.7+).
	Proxy bool
}

// The identify ping: the dashboard asks one phone (or every online phone) to
// show its name full screen, so the operator can tell which physical iPhone
// it is. It travels as its own message type, never as a CommandPayload, so
// it never reaches the Shortcuts queue; apps before v4.5 cannot decode it
// and drop it.
const (
	IdentifyType = "identify"
	// How long the phone shows the alert unless someone taps "Đã thấy".
	IdentifyDurationSec = 60
	// Device.IdentifyState values. "sent" is set by the server; the phone
	// reports the other three.
	IdentifySent    = "sent"
	IdentifyShown   = "shown"
	IdentifySeen    = "seen"
	IdentifyExpired = "expired"
)

// IdentifyPayload is the identify ping sent down the socket.
type IdentifyPayload struct {
	Type        string `json:"type"`
	PingID      string `json:"ping_id"`
	Label       string `json:"label"`
	DurationSec int    `json:"duration_sec"`
	Timestamp   int64  `json:"timestamp"`
}

// IdentifyLabel is the name an identify ping shows on the phone.
func IdentifyLabel(d *Device) string {
	if l := d.Label(); l != "" {
		return l
	}
	return "Chưa đặt tên"
}

type Device struct {
	ID string `json:"id"`
	// Name is the iPhone's own name, as its app reports it on each connect.
	Name string `json:"name"`
	// DisplayName is the name typed on the dashboard; "" shows Name. The
	// app never changes it.
	DisplayName      string    `json:"display_name,omitempty"`
	OSVersion        string    `json:"os_version"`
	RemoteIP         string    `json:"remote_ip"`
	Online           bool      `json:"online"`
	WorkerRunning    bool      `json:"worker_running"`
	CurrentAlbumIdx  int       `json:"current_album_idx"`
	CurrentTrackNum  int       `json:"current_track_num"`
	CurrentTracks    int       `json:"current_tracks"`
	CurrentState     string    `json:"current_state"`
	CurrentTitle     string    `json:"current_title"`
	ConsecutiveFails int       `json:"consecutive_fails"`
	LastSeen         time.Time `json:"last_seen"`
	// Reported by the iOS app when it connects (app v4+).
	ClientVersion string `json:"client_version"`
	SupportsAck   bool   `json:"supports_ack"`
	// Whether music is playing on the iPhone, as the iOS app reports it
	// (app v4.2+, caps "playback"): PlaybackPlaying, PlaybackPaused, or ""
	// while not reported yet.
	SupportsPlayback bool      `json:"supports_playback"`
	PlaybackState    string    `json:"playback_state"`
	PlaybackStateAt  time.Time `json:"playback_state_at"`
	// Whether the app shows the identify ping (app v4.5+, caps "identify").
	SupportsIdentify bool `json:"supports_identify"`
	// The last identify ping: its id, IdentifySent until the phone reports
	// IdentifyShown, IdentifySeen or IdentifyExpired, and when that was.
	// Cleared when the server starts.
	IdentifyPingID string    `json:"identify_ping_id,omitempty"`
	IdentifyState  string    `json:"identify_state,omitempty"`
	IdentifyAt     time.Time `json:"identify_at"`
	// Real execution feedback from the iPhone (app v4+).
	LastAckAction      string    `json:"last_ack_action"`
	LastAckAt          time.Time `json:"last_ack_at"`
	LastShortcutPollAt time.Time `json:"last_shortcut_poll_at"`
	// When the WebSocket last dropped; zero while connected.
	OfflineSince time.Time `json:"offline_since"`
	// Last time connections were seen replacing each other under this ID.
	DuplicateSuspectedAt time.Time `json:"duplicate_suspected_at"`
	// The dashboard's On/Off switch. On (set by any start) keeps the phone
	// playing across drops, reconnects and server restarts, and an offline
	// phone starts when it connects. Off is StoppedByUser.
	Enabled bool `json:"enabled"`
	// Set by Off / Stop All on the dashboard and cleared by On: while set,
	// auto-start on connect leaves this phone stopped.
	StoppedByUser bool `json:"stopped_by_user"`
	// A Stop that found the phone offline; it is sent when the phone
	// reconnects.
	StopUndelivered bool `json:"stop_undelivered"`
	// Platform of the last album opened on this phone: switching to another
	// platform pauses that app's music first.
	LastPlatform Platform `json:"last_platform,omitempty"`
	// A pause (or Play/Pause toggle that paused) pressed on the dashboard;
	// zero after Play. The engine does not reopen an album the user paused.
	ManualPauseAt time.Time `json:"manual_pause_at"`
	// DisabledPlatforms are the music platforms turned off for this phone
	// on the dashboard (its app is not installed, say): the engine opens no
	// album of them on it. Kept as the ones turned off, so phones saved
	// before this setting start with every platform on. See PlatformOn.
	DisabledPlatforms []Platform `json:"disabled_platforms,omitempty"`
	// PlatformIssues are the platforms failing on this phone: counted, or
	// paused for a while (see platform_issues.go). Kept across restarts;
	// replaced as a whole on each change, like DisabledPlatforms.
	PlatformIssues []PlatformIssue `json:"platform_issues,omitempty"`
	// SOCKS5 proxy assigned to this device.
	ProxyID     string `json:"proxy_id,omitempty"`
	ProxyStatus string `json:"proxy_status,omitempty"`
	ProxyExitIP string `json:"proxy_exit_ip,omitempty"`
	// Tunnel state reported by the iOS app.
	TunnelState   string    `json:"tunnel_state,omitempty"`
	TunnelExitIP  string    `json:"tunnel_exit_ip,omitempty"`
	TunnelStateAt time.Time `json:"tunnel_state_at"`
}

// PinAlwaysOn turns on the settings the dashboard no longer offers: every
// phone plays the albums in its own random order, and a newly connected
// phone starts playing. The server pins them at start, and the settings
// API ignores them.
func (s *SystemSettings) PinAlwaysOn() {
	s.RandomAlbumOrder = true
	s.AutoStartDevices = true
}

// MaxDisplayNameLen bounds, in characters, the name typed for a phone.
const MaxDisplayNameLen = 60

// CleanDisplayName tidies a name typed for a phone: control characters
// (a pasted tab or line break) become spaces, runs of spaces become one and
// the ends are trimmed. "" means "show the iPhone's own name".
func CleanDisplayName(s string) (string, error) {
	s = strings.Join(strings.FieldsFunc(s, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}), " ")
	if n := len([]rune(s)); n > MaxDisplayNameLen {
		return "", fmt.Errorf("Tên hiển thị dài %d ký tự, tối đa %d", n, MaxDisplayNameLen)
	}
	return s, nil
}

// Label is the name to show for the phone: the one typed on the dashboard,
// else the iPhone's own name, else "".
func (d *Device) Label() string {
	if d.DisplayName != "" {
		return d.DisplayName
	}
	return strings.TrimSpace(d.Name)
}

type TelemetryLog struct {
	ID        string    `json:"id"`
	DeviceID  string    `json:"device_id"`
	TaskID    string    `json:"task_id"`
	Platform  Platform  `json:"platform"`
	Action    string    `json:"action"`
	Status    string    `json:"status"`
	Message   string    `json:"message"`
	CreatedAt time.Time `json:"created_at"`
}
