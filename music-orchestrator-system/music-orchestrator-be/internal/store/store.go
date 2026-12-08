package store

import (
	"encoding/json"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
	"music-orchestrator-be/internal/config"
	"music-orchestrator-be/internal/models"
)

type PersistentData struct {
	Admin    models.AdminUser          `json:"admin"`
	Sessions map[string]models.Session `json:"sessions"`
	Settings models.SystemSettings     `json:"settings"`
	Devices  map[string]*models.Device `json:"devices"`
	Catalog  []models.MediaItem        `json:"catalog"`
	// Groups the albums of Catalog belong to (MediaItem.GroupID). Every
	// group switched on (Enabled) plays.
	Groups    []models.AlbumGroup   `json:"groups"`
	Telemetry []models.TelemetryLog `json:"telemetry"`
	// Listens counts the tracks listened to today (see ListenStats).
	Listens ListenStats `json:"listens"`
	// SOCKS5 proxy endpoints managed by the admin (saved with their
	// passwords).
	Proxies proxyList `json:"proxies"`
	// AlbumIPs are the IPs each phone opened each album from: deviceID →
	// album key → IPs, most recent last (see album_ips.go).
	AlbumIPs map[string]map[string][]string `json:"album_ips,omitempty"`
}

// Store keeps everything in memory and persists it to one JSON file.
//
// Admin actions (password, sessions, settings, catalog, deleting a device)
// are written at once. Frequent updates (device state, progress, telemetry)
// only mark the store dirty, and a background flusher writes at most once
// per flushEvery: with hundreds of phones, writing the whole file on every
// update reached about 100 writes (tens of MB) per second.
type Store struct {
	mu       sync.RWMutex
	filePath string
	data     PersistentData

	dirty      bool
	flushEvery time.Duration
	stop       chan struct{}
	stopped    chan struct{}
	closeOnce  sync.Once
	// rng picks random albums when the list is replaced (under mu).
	rng *rand.Rand
	// hints are what the iPhone last said about a platform failing
	// (AUTOPLAY_FAILED), by deviceID|platform, for the message written when
	// the platform is paused. Memory only (under mu).
	hints map[string]platformHint
}

type platformHint struct {
	msg string
	at  time.Time
}

// platformHintTTL: an older hint is not about the albums failing now.
const platformHintTTL = 10 * time.Minute

func New(cfg *config.Config) (*Store, error) {
	s := &Store{
		filePath: cfg.DataFile,
		data: PersistentData{
			Sessions:  make(map[string]models.Session),
			Devices:   make(map[string]*models.Device),
			Catalog:   make([]models.MediaItem, 0),
			Telemetry: make([]models.TelemetryLog, 0),
			Settings: models.SystemSettings{
				DeviceAPIToken: cfg.DefaultDeviceTok,
				DefaultPollSec: cfg.DefaultPollSec,
			},
		},
	}
	s.flushEvery = time.Second
	s.stop = make(chan struct{})
	s.stopped = make(chan struct{})
	s.rng = rand.New(rand.NewSource(time.Now().UnixNano()))
	s.hints = make(map[string]platformHint)
	if err := s.load(cfg); err != nil {
		return nil, err
	}
	go s.flushLoop()
	return s, nil
}

func (s *Store) flushLoop() {
	defer close(s.stopped)
	t := time.NewTicker(s.flushEvery)
	defer t.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-t.C:
			_ = s.Flush()
		}
	}
}

// Flush writes pending changes now, if there are any.
func (s *Store) Flush() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.dirty {
		return nil
	}
	return s.saveLocked()
}

// Close stops the background flusher and writes what is pending. Call it
// before the process exits (and in tests, before the data dir is removed).
func (s *Store) Close() error {
	s.closeOnce.Do(func() { close(s.stop) })
	<-s.stopped
	return s.Flush()
}

// markDirtyLocked schedules a write by the flusher.
func (s *Store) markDirtyLocked() { s.dirty = true }

func (s *Store) load(cfg *config.Config) error {
	if _, err := os.Stat(s.filePath); os.IsNotExist(err) {
		hash, err := bcrypt.GenerateFromPassword([]byte(cfg.DefaultAdminPass), bcrypt.DefaultCost)
		if err != nil {
			return err
		}
		s.data.Admin = models.AdminUser{
			Username:          cfg.DefaultAdminUser,
			PasswordHash:      string(hash),
			MustChangePass:    true,
			PasswordUpdatedAt: time.Now(),
		}
		s.ensureGroupsLocked()
		return s.saveLocked()
	}

	raw, err := os.ReadFile(s.filePath)
	if err != nil {
		return err
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &s.data); err != nil {
			return err
		}
	}

	if s.data.Sessions == nil {
		s.data.Sessions = make(map[string]models.Session)
	}
	if s.data.Devices == nil {
		s.data.Devices = make(map[string]*models.Device)
	}
	if s.data.Admin.Username == "" {
		hash, _ := bcrypt.GenerateFromPassword([]byte(cfg.DefaultAdminPass), bcrypt.DefaultCost)
		s.data.Admin = models.AdminUser{
			Username:          cfg.DefaultAdminUser,
			PasswordHash:      string(hash),
			MustChangePass:    true,
			PasswordUpdatedAt: time.Now(),
		}
	}
	// The device token is fixed (internal use): always the configured one,
	// even if an older version saved a rotated token in state.json.
	s.data.Settings.DeviceAPIToken = cfg.DefaultDeviceTok
	// Older versions kept up to 1000 log lines.
	if len(s.data.Telemetry) > MaxTelemetry {
		s.data.Telemetry = s.data.Telemetry[:MaxTelemetry]
	}

	for _, d := range s.data.Devices {
		d.Online = false
		d.WorkerRunning = false
		d.CurrentState = "Idle"
		d.PlaybackState = ""
		// No phone still shows a ping sent before the restart.
		d.IdentifyPingID = ""
		d.IdentifyState = ""
		d.IdentifyAt = time.Time{}
		if d.StoppedByUser {
			// A Stop outlives a server restart.
			d.CurrentState = "Stopped"
		}
	}
	// Fill v4 rule fields (track range, switch delay, full listen) for
	// albums imported by older versions.
	for i := range s.data.Catalog {
		s.data.Catalog[i].Rule.Normalize(s.data.Catalog[i].Platform)
	}
	// Albums saved before groups existed go to a default group.
	s.ensureGroupsLocked()
	s.migrateProxyPanelKeysLocked()
	return s.saveLocked()
}

func (s *Store) saveLocked() error {
	if err := os.MkdirAll(filepath.Dir(s.filePath), 0755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(s.data, "", "  ")
	if err != nil {
		return err
	}
	tmpPath := s.filePath + ".tmp"
	if err := os.WriteFile(tmpPath, raw, 0644); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, s.filePath); err != nil {
		return err
	}
	s.dirty = false
	return nil
}

// --- Admin & Session Methods ---

func (s *Store) GetAdmin() models.AdminUser {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.data.Admin
}

func (s *Store) UpdateAdminPassword(newHash string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.Admin.PasswordHash = newHash
	s.data.Admin.MustChangePass = false
	s.data.Admin.PasswordUpdatedAt = time.Now()
	// Invalidate all previous sessions
	s.data.Sessions = make(map[string]models.Session)
	return s.saveLocked()
}

func (s *Store) CreateSession(sess models.Session) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for k, v := range s.data.Sessions {
		if now.After(v.ExpiresAt) {
			delete(s.data.Sessions, k)
		}
	}
	s.data.Sessions[sess.Token] = sess
	return s.saveLocked()
}

func (s *Store) GetSession(token string) (models.Session, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	sess, ok := s.data.Sessions[token]
	if !ok || time.Now().After(sess.ExpiresAt) {
		return models.Session{}, false
	}
	return sess, true
}

func (s *Store) DeleteSession(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.data.Sessions, token)
	_ = s.saveLocked()
}

// --- Settings Methods ---

func (s *Store) GetSettings() models.SystemSettings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.data.Settings
}

func (s *Store) UpdateSettings(updater func(st *models.SystemSettings)) models.SystemSettings {
	s.mu.Lock()
	defer s.mu.Unlock()
	updater(&s.data.Settings)
	_ = s.saveLocked()
	return s.data.Settings
}

// --- Device Methods ---

func (s *Store) UpsertDevice(id, name, osVersion, remoteIP string) *models.Device {
	s.mu.Lock()
	defer s.mu.Unlock()

	dev, exists := s.data.Devices[id]
	if !exists {
		dev = &models.Device{
			ID:           id,
			Name:         name,
			OSVersion:    osVersion,
			RemoteIP:     remoteIP,
			CurrentState: "Idle",
		}
		s.data.Devices[id] = dev
	} else {
		if name != "" {
			dev.Name = name
		}
		if osVersion != "" {
			dev.OSVersion = osVersion
		}
		if remoteIP != "" {
			dev.RemoteIP = remoteIP
		}
	}
	dev.LastSeen = time.Now()
	s.markDirtyLocked()
	copyDev := *dev
	return &copyDev
}

func (s *Store) SetDeviceOnline(id string, online bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if dev, ok := s.data.Devices[id]; ok {
		now := time.Now()
		if online {
			dev.OfflineSince = time.Time{}
		} else if dev.Online || dev.OfflineSince.IsZero() {
			// Keep the first drop time if it was already offline.
			dev.OfflineSince = now
		}
		dev.Online = online
		dev.LastSeen = now
		// WorkerRunning belongs to the scheduler: a worker survives a short
		// drop (60s), so a drop alone must not show it as stopped.
		if !online {
			dev.CurrentState = "Offline"
		} else if dev.CurrentState == "Offline" {
			// Back online: "Offline" would stay on the dashboard until a
			// worker writes a new state, and forever when none runs.
			switch {
			case dev.WorkerRunning:
				dev.CurrentState = "Đã kết nối lại"
			case dev.StoppedByUser:
				dev.CurrentState = "Stopped"
			default:
				dev.CurrentState = "Idle"
			}
		}
		s.markDirtyLocked()
	}
}

func (s *Store) UpdateDeviceProgress(id string, updater func(d *models.Device)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if dev, ok := s.data.Devices[id]; ok {
		updater(dev)
		dev.LastSeen = time.Now()
		s.markDirtyLocked()
	}
}

// SetDeviceClient records what the connected iOS app reports about itself.
// The playback state starts unknown until this connection reports it.
func (s *Store) SetDeviceClient(id, version string, caps models.ClientCaps) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if dev, ok := s.data.Devices[id]; ok {
		dev.ClientVersion = version
		dev.SupportsAck = caps.Ack
		dev.SupportsPlayback = caps.Playback
		dev.SupportsIdentify = caps.Identify
		dev.PlaybackState = ""
		dev.PlaybackStateAt = time.Time{}
		s.markDirtyLocked()
	}
}

// SetPlaybackState records whether music is playing on the iPhone, as its
// app reports it. Anything but "playing" or "paused" is ignored.
func (s *Store) SetPlaybackState(id, state string, at time.Time) {
	if state != models.PlaybackPlaying && state != models.PlaybackPaused {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if dev, ok := s.data.Devices[id]; ok {
		dev.PlaybackState = state
		dev.PlaybackStateAt = at
		dev.LastSeen = at
		s.markDirtyLocked()
	}
}

// SetDeviceDisplayName saves the name typed for a phone on the dashboard
// ("" goes back to the iPhone's own name) and returns the updated phone.
// The name is saved at once: it is an admin edit, not frequent progress.
func (s *Store) SetDeviceDisplayName(id, name string) (models.Device, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	dev, ok := s.data.Devices[id]
	if !ok {
		return models.Device{}, false
	}
	dev.DisplayName = name
	_ = s.saveLocked()
	return *dev, true
}

// SetDevicePlatforms turns platforms on (true) or off (false) for a phone
// and returns the updated phone. The change is applied to the saved setting
// under the lock, so two switches flipped at once both count, and refused
// when it would leave no platform on. The engine reads the setting before
// each album and while one plays, so an album of a platform just turned off
// ends and the phone moves to another. Saved at once.
func (s *Store) SetDevicePlatforms(id string, change map[models.Platform]bool) (models.Device, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	dev, ok := s.data.Devices[id]
	if !ok {
		return models.Device{}, false, nil
	}
	disabled, err := models.ApplyPlatformChange(dev.DisabledPlatforms, change)
	if err != nil {
		return *dev, true, err
	}
	// A new slice (ApplyPlatformChange builds one): copies of the device
	// handed out earlier keep theirs.
	dev.DisabledPlatforms = disabled
	_ = s.saveLocked()
	return *dev, true, nil
}

// SetIdentifyState records an identify ping. IdentifySent starts a new ping
// (pingID becomes the current one); the states the phone reports count only
// for the current ping, so a late answer to an older ping changes nothing.
// It reports whether the state was recorded. Not saved at once: the fields
// are cleared when the server starts anyway.
func (s *Store) SetIdentifyState(id, pingID, state string, at time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	dev, ok := s.data.Devices[id]
	if !ok || pingID == "" {
		return false
	}
	switch state {
	case models.IdentifySent:
		dev.IdentifyPingID = pingID
	case models.IdentifyShown, models.IdentifySeen, models.IdentifyExpired:
		if pingID != dev.IdentifyPingID {
			return false
		}
		// The phone may send "shown" after "seen" when its outbox is
		// flushed late: never step back from an answer.
		if state == models.IdentifyShown && dev.IdentifyState != models.IdentifySent {
			return false
		}
	default:
		return false
	}
	dev.IdentifyState = state
	dev.IdentifyAt = at
	s.markDirtyLocked()
	return true
}

// ClearIdentify forgets the identify ping pingID, if it is still the
// current one: it could not be sent.
func (s *Store) ClearIdentify(id, pingID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if dev, ok := s.data.Devices[id]; ok && dev.IdentifyPingID == pingID {
		dev.IdentifyPingID = ""
		dev.IdentifyState = ""
		dev.IdentifyAt = time.Time{}
		s.markDirtyLocked()
	}
}

// RecordPlatformSilent counts album (a catalog ID) of platform p that opened
// on the phone but never played, and pauses p there after PlatformBlockAfter
// different albums in a row or a failed retry; the album that failed last
// time failing again is not counted (see models.RecordPlatformSilent). msg is the reason
// kept for the dashboard when p is paused; the pause lasts until "Đã sửa
// tài khoản" (RetryPlatformNow). It returns p's issue and whether p was
// paused just now; a pause is saved at once.
func (s *Store) RecordPlatformSilent(id string, p models.Platform, album, msg string, now time.Time) (models.PlatformIssue, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	dev, ok := s.data.Devices[id]
	if !ok {
		return models.PlatformIssue{}, false
	}
	var iss models.PlatformIssue
	var blocked bool
	dev.PlatformIssues, iss, blocked = models.RecordPlatformSilent(dev.PlatformIssues, p, album, msg, now)
	if blocked {
		_ = s.saveLocked()
	} else {
		s.markDirtyLocked()
	}
	return iss, blocked
}

// PlatformPlayed notes that an album of p plays on the phone: p's issue, if
// any, is over. It returns the issue when p had been paused (Level > 0),
// so the engine can log that p plays again.
func (s *Store) PlatformPlayed(id string, p models.Platform) (models.PlatformIssue, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	dev, ok := s.data.Devices[id]
	if !ok {
		return models.PlatformIssue{}, false
	}
	var removed models.PlatformIssue
	var had bool
	dev.PlatformIssues, removed, had = models.RemovePlatformIssue(dev.PlatformIssues, p)
	if !had {
		return models.PlatformIssue{}, false
	}
	if removed.Level == 0 {
		s.markDirtyLocked()
		return removed, false
	}
	_ = s.saveLocked()
	return removed, true
}

// RetryPlatformNow ends the pause of p on the phone ("Đã sửa tài khoản" on
// the dashboard): its next album is the retry (see models.RetryPlatformNow). It
// returns p's issue, and false when p is not paused there. Saved at once.
func (s *Store) RetryPlatformNow(id string, p models.Platform, now time.Time) (models.PlatformIssue, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	dev, ok := s.data.Devices[id]
	if !ok {
		return models.PlatformIssue{}, false
	}
	var iss models.PlatformIssue
	var paused bool
	dev.PlatformIssues, iss, paused = models.RetryPlatformNow(dev.PlatformIssues, p, now)
	if paused {
		_ = s.saveLocked()
	}
	return iss, paused
}

// PlatformAppMissing pauses p on the phone because the iPhone says p's app
// is not installed (see models.MarkAppMissing). It returns p's issue and
// whether that is news; news is saved at once.
func (s *Store) PlatformAppMissing(id string, p models.Platform, msg string, now time.Time) (models.PlatformIssue, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	dev, ok := s.data.Devices[id]
	if !ok {
		return models.PlatformIssue{}, false
	}
	var iss models.PlatformIssue
	var news bool
	dev.PlatformIssues, iss, news = models.MarkAppMissing(dev.PlatformIssues, p, msg, now)
	if news {
		_ = s.saveLocked()
	}
	return iss, news
}

// PlatformAppInstalled ends a pause of p that waited for its app, now that
// the iPhone says the app is installed (see models.MarkAppInstalled). It
// returns the issue removed, if any; a removal is saved at once.
func (s *Store) PlatformAppInstalled(id string, p models.Platform) (models.PlatformIssue, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	dev, ok := s.data.Devices[id]
	if !ok {
		return models.PlatformIssue{}, false
	}
	var removed models.PlatformIssue
	var had bool
	dev.PlatformIssues, removed, had = models.MarkAppInstalled(dev.PlatformIssues, p)
	if had {
		_ = s.saveLocked()
	}
	return removed, had
}

// NotePlatformHint keeps what the iPhone said about platform p failing
// (AUTOPLAY_FAILED from the app), for the message written if p gets paused.
func (s *Store) NotePlatformHint(id string, p models.Platform, msg string, at time.Time) {
	if msg == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hints[id+"|"+string(p)] = platformHint{msg: msg, at: at}
}

// PlatformHint is the iPhone's last word on platform p failing, if it came
// within platformHintTTL of now; else "".
func (s *Store) PlatformHint(id string, p models.Platform, now time.Time) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	h, ok := s.hints[id+"|"+string(p)]
	if !ok || now.Sub(h.at) > platformHintTTL {
		return ""
	}
	return h.msg
}

// SetManualPause records a pause pressed on the dashboard; a zero time
// (Play pressed) clears it. Unlike UpdateDeviceProgress it leaves LastSeen
// alone: the phone did nothing.
func (s *Store) SetManualPause(id string, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if dev, ok := s.data.Devices[id]; ok {
		dev.ManualPauseAt = at
		s.markDirtyLocked()
	}
}

// TouchShortcutPoll notes that Shortcuts just polled the iPhone's local
// server. It is kept in memory only: heartbeats are too frequent to rewrite
// state.json for each one, and the next save persists the value anyway.
func (s *Store) TouchShortcutPoll(id string, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if dev, ok := s.data.Devices[id]; ok {
		dev.LastShortcutPollAt = at
		dev.LastSeen = at
	}
}

// RecordAck notes that Shortcuts picked up a command. Like TouchShortcutPoll
// it does not save; the telemetry entry written for the ACK persists it.
func (s *Store) RecordAck(id, action string, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if dev, ok := s.data.Devices[id]; ok {
		dev.LastAckAction = action
		dev.LastAckAt = at
		dev.LastShortcutPollAt = at
		dev.LastSeen = at
	}
}

func (s *Store) DeleteDevice(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.data.Devices, id)
	delete(s.data.AlbumIPs, id)
	for _, p := range models.AllPlatforms {
		delete(s.hints, id+"|"+string(p))
	}
	_ = s.saveLocked()
}

func (s *Store) GetDevice(id string) (*models.Device, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	dev, ok := s.data.Devices[id]
	if !ok {
		return nil, false
	}
	copyDev := *dev
	return &copyDev, true
}

func (s *Store) ListDevices() []*models.Device {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*models.Device, 0, len(s.data.Devices))
	for _, d := range s.data.Devices {
		copyDev := *d
		out = append(out, &copyDev)
	}
	return out
}

// --- Catalog Methods ---

// SetCatalog replaces or extends the albums of the first group switched on
// (importGroupLocked). A replace starts every device on it over from the
// first album of the new list.
func (s *Store) SetCatalog(items []models.MediaItem, replace bool) []models.MediaItem {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.setCatalogLocked(s.importGroupLocked(), items, replace)
	return s.GetCatalogLocked()
}

// ImportCatalog is ImportCatalogTo with no group named.
func (s *Store) ImportCatalog(items []models.MediaItem, replace bool) (catalog []models.MediaItem, added, duplicates int) {
	catalog, added, duplicates, _ = s.ImportCatalogTo("", items, replace)
	return catalog, added, duplicates
}

// ImportCatalogTo adds albums from the dashboard to a group ("" for the
// first group switched on, see importGroupLocked), or replaces the group's albums with them. An album whose
// link is already in the group (models.AlbumKey), or earlier in the same
// batch, is skipped instead of added again; the same link may be in other
// groups. On replace only repeats within the batch count, since the group's
// old albums go away. Other groups are left alone. It returns the whole new
// list, how many albums were added and how many were skipped as repeats. An
// append with nothing new leaves the list as it was.
func (s *Store) ImportCatalogTo(groupID string, items []models.MediaItem, replace bool) (catalog []models.MediaItem, added, duplicates int, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if groupID == "" {
		groupID = s.importGroupLocked()
	}
	if s.groupIndexLocked(groupID) < 0 {
		return nil, 0, 0, ErrGroupNotFound
	}
	seen := make(map[string]bool, len(s.data.Catalog)+len(items))
	if !replace {
		for _, it := range s.data.Catalog {
			if it.GroupID == groupID {
				seen[models.AlbumKey(it.AlbumURL)] = true
			}
		}
	}
	fresh := make([]models.MediaItem, 0, len(items))
	for _, it := range items {
		key := models.AlbumKey(it.AlbumURL)
		if seen[key] {
			duplicates++
			continue
		}
		seen[key] = true
		fresh = append(fresh, it)
	}
	if len(fresh) > 0 {
		s.setCatalogLocked(groupID, fresh, replace)
	}
	return s.GetCatalogLocked(), len(fresh), duplicates, nil
}

// setCatalogLocked adds items to group groupID, or replaces the group's
// albums with them; albums of other groups stay.
func (s *Store) setCatalogLocked(groupID string, items []models.MediaItem, replace bool) {
	// An album imported again keeps the track total already known for its
	// link (looked up from Apple or typed on the dashboard).
	knownTotal := make(map[string]int, len(s.data.Catalog))
	for _, it := range s.data.Catalog {
		if it.TotalTracks > 0 {
			knownTotal[it.AlbumURL] = it.TotalTracks
		}
	}
	for i := range items {
		items[i].GroupID = groupID
		if items[i].TotalTracks <= 0 {
			items[i].TotalTracks = knownTotal[items[i].AlbumURL]
		}
	}
	if !replace {
		s.data.Catalog = append(s.data.Catalog, items...)
		_ = s.saveLocked()
		return
	}

	// The album each device is on (or about to open), by link, so the new
	// placement does not hand it the same album again.
	currentURL := make(map[string]string, len(s.data.Devices))
	for id, d := range s.data.Devices {
		if d.CurrentAlbumIdx >= 0 && d.CurrentAlbumIdx < len(s.data.Catalog) {
			currentURL[id] = s.data.Catalog[d.CurrentAlbumIdx].AlbumURL
		}
	}
	kept := make([]models.MediaItem, 0, len(s.data.Catalog)+len(items))
	for _, it := range s.data.Catalog {
		if it.GroupID != groupID {
			kept = append(kept, it)
		}
	}
	// Devices on an album of another group keep it; the others are not
	// placed yet (-1, ignored by pickAlbumLocked).
	moved := s.setCatalogKeepingPointersLocked(append(kept, items...))
	// With random order, give each device its own random album, so a new
	// list does not send every phone to album 1 at the same time.
	random := s.randomPickLocked()
	for _, id := range moved {
		d := s.data.Devices[id]
		if random {
			exclude := s.indexOfLocked(models.MediaItem{AlbumURL: currentURL[id]})
			d.CurrentAlbumIdx = s.pickAlbumLocked(id, exclude, s.rng)
		} else {
			d.CurrentAlbumIdx = s.nextAllowedLocked(d, 0)
		}
	}
	_ = s.saveLocked()
}

// setCatalogKeepingPointersLocked swaps in a new album list and keeps each
// device on the album it was on, by ID. A device whose album is gone is set
// to -1 (not placed) with its track progress cleared; their IDs are
// returned, sorted, so callers place them in a stable order.
func (s *Store) setCatalogKeepingPointersLocked(catalog []models.MediaItem) []string {
	pos := make(map[string]int, len(catalog))
	for i, it := range catalog {
		pos[it.ID] = i
	}
	var moved []string
	for id, d := range s.data.Devices {
		cur := ""
		if d.CurrentAlbumIdx >= 0 && d.CurrentAlbumIdx < len(s.data.Catalog) {
			cur = s.data.Catalog[d.CurrentAlbumIdx].ID
		}
		if i, ok := pos[cur]; ok && cur != "" {
			d.CurrentAlbumIdx = i
			continue
		}
		d.CurrentAlbumIdx = -1
		d.CurrentTrackNum = 0
		d.CurrentTracks = 0
		moved = append(moved, id)
	}
	s.data.Catalog = catalog
	slices.Sort(moved)
	return moved
}

// DeleteCatalogItem removes one album and shifts device pointers so each
// device keeps pointing at the same next album it had before.
func (s *Store) DeleteCatalogItem(id string) []models.MediaItem {
	s.mu.Lock()
	defer s.mu.Unlock()
	removedIdx := -1
	filtered := make([]models.MediaItem, 0, len(s.data.Catalog))
	for i, it := range s.data.Catalog {
		if it.ID == id {
			removedIdx = i
			continue
		}
		filtered = append(filtered, it)
	}
	s.data.Catalog = filtered
	if removedIdx >= 0 {
		for _, d := range s.data.Devices {
			if d.CurrentAlbumIdx > removedIdx {
				d.CurrentAlbumIdx--
			}
			// -1 stays: the device is not placed yet (waiting for a share).
			if d.CurrentAlbumIdx >= len(filtered) {
				d.CurrentAlbumIdx = 0
			}
		}
	}
	_ = s.saveLocked()
	return s.GetCatalogLocked()
}

// UpdateCatalogItem changes one album in place and saves. Workers read an
// album's rule when they open it, so the change applies from its next play.
func (s *Store) UpdateCatalogItem(id string, update func(it *models.MediaItem)) (models.MediaItem, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.data.Catalog {
		if s.data.Catalog[i].ID == id {
			update(&s.data.Catalog[i])
			_ = s.saveLocked()
			return s.data.Catalog[i], true
		}
	}
	return models.MediaItem{}, false
}

// SetAllRules gives every album the same playback rule and saves. Each
// album keeps its own title, link and track total.
func (s *Store) SetAllRules(rule models.PlaybackRule) int {
	return s.SetGroupRules("*", rule)
}

// SetGroupRules is SetAllRules for the albums of one group ("*" for every
// group). It returns how many albums got the rule.
func (s *Store) SetGroupRules(groupID string, rule models.PlaybackRule) int {
	return s.SetGroupPlatformRules(groupID, "", rule)
}

// SetGroupPlatformRules gives the albums of one group ("*" for every group)
// on platform p ("" for every platform) the same playback rule and saves.
// Each album keeps its own track total. It returns how many albums got it.
func (s *Store) SetGroupPlatformRules(groupID string, p models.Platform, rule models.PlaybackRule) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for i := range s.data.Catalog {
		if groupID != "*" && s.data.Catalog[i].GroupID != groupID {
			continue
		}
		if p != "" && s.data.Catalog[i].Platform != p {
			continue
		}
		r := rule
		if rule.FullListenProb != nil {
			v := *rule.FullListenProb
			r.FullListenProb = &v
		}
		s.data.Catalog[i].Rule = r
		n++
	}
	_ = s.saveLocked()
	return n
}

// CatalogMissingTotals lists the albums of platform p whose track total is
// not known yet.
func (s *Store) CatalogMissingTotals(p models.Platform) []models.MediaItem {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []models.MediaItem
	for _, it := range s.data.Catalog {
		if it.Platform == p && it.TotalTracks <= 0 {
			out = append(out, it)
		}
	}
	return out
}

// FillTotalTracks records looked-up track totals by album ID. An album that
// got a total meanwhile (typed on the dashboard) keeps it. It returns how
// many albums were filled.
func (s *Store) FillTotalTracks(totals map[string]int) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	filled := 0
	for i := range s.data.Catalog {
		it := &s.data.Catalog[i]
		if n := totals[it.ID]; n > 0 && it.TotalTracks <= 0 {
			it.TotalTracks = min(n, models.MaxTotalTracks)
			filled++
		}
	}
	if filled > 0 {
		_ = s.saveLocked()
	}
	return filled
}

// indexOfLocked finds an album in the current list by ID, or else by link.
func (s *Store) indexOfLocked(it models.MediaItem) int {
	for i, c := range s.data.Catalog {
		if it.ID != "" && c.ID == it.ID {
			return i
		}
	}
	for i, c := range s.data.Catalog {
		if it.AlbumURL != "" && c.AlbumURL == it.AlbumURL {
			return i
		}
	}
	return -1
}

// PointAtAlbum records, by ID, the album a device is starting. If the list
// changed since the worker read it (the album was removed or moved), the
// device keeps the position the change gave it instead of a stale index.
func (s *Store) PointAtAlbum(deviceID, itemID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	dev, ok := s.data.Devices[deviceID]
	if !ok {
		return
	}
	for i, it := range s.data.Catalog {
		if it.ID == itemID {
			dev.CurrentAlbumIdx = i
			s.markDirtyLocked()
			return
		}
	}
}

// RecordAlbumFailure counts a failed album start or play for a device. On
// the third failure in a row it moves the device to the next album of the
// current list and reports true.
func (s *Store) RecordAlbumFailure(deviceID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	dev, ok := s.data.Devices[deviceID]
	if !ok {
		return false
	}
	dev.ConsecutiveFails++
	dev.LastSeen = time.Now()
	s.markDirtyLocked()
	n := len(s.data.Catalog)
	if dev.ConsecutiveFails < 3 || n == 0 {
		return false
	}
	cur := dev.CurrentAlbumIdx
	if cur < 0 || cur >= n {
		cur = 0
	}
	switch {
	case s.randomPickLocked():
		// Skipping the album must not break the split across slots.
		dev.CurrentAlbumIdx = s.pickAlbumLocked(deviceID, cur, s.rng)
	default:
		dev.CurrentAlbumIdx = (cur + 1) % n
		if next := s.nextAllowedLocked(dev, cur+1); next >= 0 {
			dev.CurrentAlbumIdx = next
		}
	}
	dev.ConsecutiveFails = 0
	dev.CurrentState = "WatchdogSkippedAlbum"
	return true
}

// MarkDuplicateID records that several connections keep replacing each
// other under this device ID (likely two phones sharing one ID).
func (s *Store) MarkDuplicateID(deviceID string, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if dev, ok := s.data.Devices[deviceID]; ok {
		dev.DuplicateSuspectedAt = at
		s.markDirtyLocked()
	}
}

// HasCatalogItem reports whether an album with this ID is still in the list.
func (s *Store) HasCatalogItem(id string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, it := range s.data.Catalog {
		if it.ID == id {
			return true
		}
	}
	return false
}

// pickAlbumLocked chooses a random album index for deviceID, among the
// albums of the groups switched on whose platform the phone may play. It
// first chooses the slot, a group and platform (chooseSlotLocked), and
// picks among that slot's albums, or returns -1 when the phone has to wait
// for a share (ShortageWait). It never returns exclude (the album just
// finished) when another such album exists, and prefers albums that no
// other running device is on or about to open, so devices started together
// spread over the list instead of opening the same album at the same time.
// With no other album to play it returns exclude when the phone may play
// it, else 0 (the engine then waits; see PlaceDevice). A nil rng uses the
// store's.
func (s *Store) pickAlbumLocked(deviceID string, exclude int, rng *rand.Rand) int {
	n := len(s.data.Catalog)
	if n == 0 {
		return 0
	}
	if rng == nil {
		rng = s.rng
	}
	dev := s.data.Devices[deviceID]
	var only models.Slot
	if dev != nil {
		slot, ok := s.chooseSlotLocked(deviceID, exclude, rng)
		if !ok {
			return -1
		}
		only = slot
	}
	fits := func(i int) bool {
		it := s.data.Catalog[i]
		return s.allowedLocked(dev, i) &&
			(only == models.Slot{} || (it.GroupID == only.Group && it.Platform == only.Platform))
	}
	busy := make(map[int]bool)
	for id, d := range s.data.Devices {
		if id != deviceID && d.WorkerRunning {
			busy[d.CurrentAlbumIdx] = true
		}
	}
	var free, others []int
	for i := 0; i < n; i++ {
		if i == exclude || !fits(i) {
			continue
		}
		others = append(others, i)
		if !busy[i] {
			free = append(free, i)
		}
	}
	switch {
	case len(free) > 0:
		return free[rng.Intn(len(free))]
	case len(others) > 0:
		return others[rng.Intn(len(others))]
	case exclude >= 0 && exclude < n && fits(exclude):
		return exclude
	}
	return 0
}

// allowedLocked reports whether album i of the list may play on dev: its
// group is switched on, and its platform is on for the phone and not
// paused for errors. A nil dev (not saved yet) plays any album of a group
// switched on.
func (s *Store) allowedLocked(dev *models.Device, i int) bool {
	it := s.data.Catalog[i]
	if !s.groupEnabledLocked(it.GroupID) {
		return false
	}
	return dev == nil || dev.PlatformUsable(it.Platform, time.Now())
}

// nextAllowedLocked is the first album at or after from (wrapping round the
// list) that may play on dev, or -1 when none may.
func (s *Store) nextAllowedLocked(dev *models.Device, from int) int {
	n := len(s.data.Catalog)
	for k := 0; k < n; k++ {
		i := ((from+k)%n + n) % n
		if s.allowedLocked(dev, i) {
			return i
		}
	}
	return -1
}

// Placement is what PlaceDevice did with a phone.
type Placement int

const (
	// Placed: the phone is on an album it may play.
	Placed Placement = iota
	// NoAlbum: no album of a group switched on may play on the phone (its
	// platforms are off or paused, the groups have no album of them, or no
	// group is switched on).
	NoAlbum
	// WaitForShare: shares are kept exactly (ShortageWait) and every slot
	// the phone can play already has its share of phones.
	// The phone is not placed (CurrentAlbumIdx -1) until one has room.
	WaitForShare
)

// PlaceDevice makes sure a device is on an album it may play: one of a
// group switched on, of a platform turned on for it and not paused. A
// device that is not (not placed yet, its platform just turned off or
// paused, its group just switched off) is moved to a random album, by slot
// (with RandomAlbumOrder and an rng), else to the next one in the list.
func (s *Store) PlaceDevice(deviceID string, rng *rand.Rand) Placement {
	s.mu.Lock()
	defer s.mu.Unlock()
	dev, ok := s.data.Devices[deviceID]
	n := len(s.data.Catalog)
	if !ok || n == 0 {
		return NoAlbum
	}
	cur := dev.CurrentAlbumIdx
	if cur >= 0 && cur < n && s.allowedLocked(dev, cur) {
		return Placed
	}
	if s.nextAllowedLocked(dev, 0) < 0 {
		return NoAlbum
	}
	var next int
	if r := s.pickRNGLocked(rng); r != nil {
		next = s.pickAlbumLocked(deviceID, -1, r)
	} else {
		next = s.nextAllowedLocked(dev, max(cur, 0))
	}
	if next < 0 {
		if dev.CurrentAlbumIdx != -1 {
			dev.CurrentAlbumIdx = -1
			dev.CurrentTrackNum = 0
			dev.CurrentTracks = 0
			s.markDirtyLocked()
		}
		return WaitForShare
	}
	dev.CurrentAlbumIdx = next
	dev.CurrentTrackNum = 0
	dev.CurrentTracks = 0
	s.markDirtyLocked()
	return Placed
}

// MoveToAllowedAlbum is PlaceDevice reporting only whether the device is
// now on an album it may play.
func (s *Store) MoveToAllowedAlbum(deviceID string, rng *rand.Rand) bool {
	return s.PlaceDevice(deviceID, rng) == Placed
}

// RandomizeStartAlbum picks a random starting album, by slot, when
// RandomAlbumOrder is enabled so devices started together do not play in
// lockstep.
func (s *Store) RandomizeStartAlbum(deviceID string, rng *rand.Rand) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.pickRNGLocked(rng)
	if r == nil {
		return
	}
	dev, ok := s.data.Devices[deviceID]
	if !ok {
		return
	}
	dev.CurrentAlbumIdx = s.pickAlbumLocked(deviceID, -1, r)
	dev.CurrentTrackNum = 0
	dev.CurrentTracks = 0
	dev.LastSeen = time.Now()
	s.markDirtyLocked()
}

// AdvanceAlbum moves a device past the album it just finished. The position
// is looked up by ID in the current list, so an import or delete that
// happened while the album was playing is not overwritten by a stale index.
// With RandomAlbumOrder on (and an rng), the next album is random, by
// slot, and never the one just finished; otherwise it is the following
// album in the list.
func (s *Store) AdvanceAlbum(deviceID string, finished models.MediaItem, rng *rand.Rand) {
	s.mu.Lock()
	defer s.mu.Unlock()
	dev, ok := s.data.Devices[deviceID]
	if !ok {
		return
	}
	n := len(s.data.Catalog)
	dev.CurrentTrackNum = 0
	dev.CurrentTracks = 0
	dev.LastSeen = time.Now()
	if n == 0 {
		dev.CurrentAlbumIdx = 0
		s.markDirtyLocked()
		return
	}

	// By ID first; a replaced list (TXT imports make new IDs) may still
	// hold the same album under its link.
	finishedIdx := s.indexOfLocked(finished)

	if r := s.pickRNGLocked(rng); r != nil {
		dev.CurrentAlbumIdx = s.pickAlbumLocked(deviceID, finishedIdx, r)
	} else if finishedIdx >= 0 {
		dev.CurrentAlbumIdx = (finishedIdx + 1) % n
		if next := s.nextAllowedLocked(dev, finishedIdx+1); next >= 0 {
			dev.CurrentAlbumIdx = next
		}
	} else if dev.CurrentAlbumIdx < 0 || dev.CurrentAlbumIdx >= n {
		dev.CurrentAlbumIdx = max(s.nextAllowedLocked(dev, 0), 0)
	}
	s.markDirtyLocked()
}

func (s *Store) GetCatalogLocked() []models.MediaItem {
	out := make([]models.MediaItem, len(s.data.Catalog))
	copy(out, s.data.Catalog)
	return out
}

func (s *Store) GetCatalog() []models.MediaItem {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.GetCatalogLocked()
}

// --- Telemetry Methods ---

// MaxTelemetry is how many log lines are kept, newest first; older lines
// are deleted as new ones arrive.
const MaxTelemetry = 200

func (s *Store) AddTelemetry(entry models.TelemetryLog) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if entry.CreatedAt.IsZero() {
		entry.CreatedAt = time.Now()
	}
	n := len(s.data.Telemetry)
	if n >= MaxTelemetry {
		n = MaxTelemetry - 1
	}
	logs := make([]models.TelemetryLog, 0, n+1)
	logs = append(logs, entry)
	s.data.Telemetry = append(logs, s.data.Telemetry[:n]...)
	s.markDirtyLocked()
}

func (s *Store) ListTelemetry(limit int) []models.TelemetryLog {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if limit <= 0 || limit > len(s.data.Telemetry) {
		limit = len(s.data.Telemetry)
	}
	out := make([]models.TelemetryLog, limit)
	copy(out, s.data.Telemetry[:limit])
	return out
}
