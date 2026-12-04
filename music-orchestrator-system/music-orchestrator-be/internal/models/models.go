package models

import "time"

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
	DeviceAPIToken string `json:"device_api_token"`
	QuietStartHour int    `json:"quiet_start_hour"`
	QuietEndHour   int    `json:"quiet_end_hour"`
	DefaultPollSec int    `json:"default_poll_sec"`
	// VoiceControlSleep makes the iPhone say "Wake up" before and "Go to sleep"
	// after the assistive phrase, so Voice Control stops listening (and ducking
	// the music) once Play has been tapped.
	VoiceControlSleep bool `json:"voice_control_sleep"`
	// RandomAlbumOrder makes each device start at a random album and pick a
	// random next album (never the one it just finished), preferring albums
	// no other running device is on, so iPhones do not play in lockstep.
	RandomAlbumOrder bool `json:"random_album_order"`
	// AutoStartDevices starts a device's worker as soon as it connects,
	// without pressing Start on the dashboard.
	AutoStartDevices bool `json:"auto_start_devices"`
	// Network alerts: POST to AlertWebhookURL (e.g. an n8n workflow that
	// forwards to a Zalo group) when a device stays disconnected longer than
	// AlertOfflineAfterSec, and optionally again when it comes back.
	AlertEnabled         bool   `json:"alert_enabled"`
	AlertWebhookURL      string `json:"alert_webhook_url"`
	AlertOfflineAfterSec int    `json:"alert_offline_after_sec"`
	AlertOnRecovery      bool   `json:"alert_on_recovery"`
	// Sent as the X-Webhook-Secret header; the n8n workflow drops calls
	// without it.
	AlertWebhookSecret string `json:"alert_webhook_secret"`
	// Zalo group (thread) the n8n workflow posts to, sent as zalo_group_id.
	AlertZaloGroupID string `json:"alert_zalo_group_id"`
}

// DefaultAlertOfflineAfterSec applies when AlertOfflineAfterSec is unset.
const DefaultAlertOfflineAfterSec = 90

// Default values applied by PlaybackRule.Normalize.
const (
	DefaultMinListenSec      = 45
	DefaultMaxListenSec      = 80
	DefaultPauseMinSec       = 10
	DefaultPauseMaxSec       = 25
	DefaultTracksPerAlbum    = 5
	DefaultSwitchDelayMinSec = 8
	DefaultSwitchDelayMaxSec = 25
	DefaultFullListenProb    = 0.15
	DefaultFullListenMinSec  = 150
	DefaultFullListenMaxSec  = 240
	DefaultAssistivePhrase   = "Tap Play"
	DefaultAssistiveDelaySec = 4.5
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
	// Random rest between the end of this album and opening the next one.
	SwitchDelayMinSec int `json:"switch_delay_min_sec" xml:"switch_delay_min,attr"`
	SwitchDelayMaxSec int `json:"switch_delay_max_sec" xml:"switch_delay_max,attr"`
	// Chance that a track is listened "in full" (FullListenMinSec..MaxSec)
	// instead of the short MinListenSec..MaxListenSec window. nil = default.
	FullListenProb   *float64 `json:"full_listen_prob,omitempty" xml:"full_listen_prob,attr,omitempty"`
	FullListenMinSec int      `json:"full_listen_min_sec" xml:"full_min,attr"`
	FullListenMaxSec int      `json:"full_listen_max_sec" xml:"full_max,attr"`
	// Voice Control "Tap Play" after opening the album. nil = platform default.
	AssistivePlay     *bool   `json:"assistive_play,omitempty" xml:"assistive,attr,omitempty"`
	AssistivePhrase   string  `json:"assistive_phrase,omitempty" xml:"assistive_phrase,attr,omitempty"`
	AssistiveDelaySec float64 `json:"assistive_delay_sec,omitempty" xml:"assistive_delay,attr,omitempty"`
}

// DefaultAssistivePlay reports whether a platform usually needs a tap on
// Play after its album URL is opened.
func DefaultAssistivePlay(p Platform) bool {
	switch p {
	case PlatformAppleMusic, PlatformAmazonMusic, PlatformSpotify:
		return true
	default:
		return false
	}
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

	if r.AssistivePlay == nil {
		v := DefaultAssistivePlay(p)
		r.AssistivePlay = &v
	}
	if r.AssistivePhrase == "" {
		r.AssistivePhrase = DefaultAssistivePhrase
	}
	if r.AssistiveDelaySec <= 0 {
		r.AssistiveDelaySec = DefaultAssistiveDelaySec
	}
}

type MediaItem struct {
	ID       string       `json:"id" xml:"id,attr"`
	Platform Platform     `json:"platform" xml:"platform"`
	Title    string       `json:"title" xml:"title"`
	AlbumURL string       `json:"album_url" xml:"url"`
	Rule     PlaybackRule `json:"rule" xml:"rule"`
}

type XMLCatalog struct {
	Items []MediaItem `xml:"item"`
}

type CommandPayload struct {
	TaskID               string     `json:"task_id"`
	Action               ActionType `json:"action"`
	Platform             Platform   `json:"platform,omitempty"`
	URL                  string     `json:"url,omitempty"`
	TriggerAssistivePlay bool       `json:"trigger_assistive_play,omitempty"`
	AssistivePhrase      string     `json:"assistive_phrase,omitempty"`
	AssistiveDelaySec    float64    `json:"assistive_delay_sec,omitempty"`
	VoiceControlSleep    bool       `json:"voice_control_sleep,omitempty"`
	NextPollSec          int        `json:"next_poll_sec"`
	Timestamp            int64      `json:"timestamp"`
}

type Device struct {
	ID               string    `json:"id"`
	Name             string    `json:"name"`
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
	// Real execution feedback from the iPhone (app v4+).
	LastAckAction      string    `json:"last_ack_action"`
	LastAckAt          time.Time `json:"last_ack_at"`
	LastShortcutPollAt time.Time `json:"last_shortcut_poll_at"`
	// When the WebSocket last dropped; zero while connected.
	OfflineSince time.Time `json:"offline_since"`
	// Last time connections were seen replacing each other under this ID.
	DuplicateSuspectedAt time.Time `json:"duplicate_suspected_at"`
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
