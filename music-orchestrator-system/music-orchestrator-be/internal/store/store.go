package store

import (
	"encoding/json"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
	"music-orchestrator-be/internal/config"
	"music-orchestrator-be/internal/models"
)

type PersistentData struct {
	Admin     models.AdminUser            `json:"admin"`
	Sessions  map[string]models.Session   `json:"sessions"`
	Settings  models.SystemSettings       `json:"settings"`
	Devices   map[string]*models.Device   `json:"devices"`
	Catalog   []models.MediaItem          `json:"catalog"`
	Telemetry []models.TelemetryLog       `json:"telemetry"`
}

type Store struct {
	mu       sync.RWMutex
	filePath string
	data     PersistentData
}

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
				QuietStartHour: cfg.QuietStartHour,
				QuietEndHour:   cfg.QuietEndHour,
				DefaultPollSec: cfg.DefaultPollSec,
			},
		},
	}
	if err := s.load(cfg); err != nil {
		return nil, err
	}
	return s, nil
}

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
	if s.data.Settings.DeviceAPIToken == "" {
		s.data.Settings.DeviceAPIToken = cfg.DefaultDeviceTok
	}

	for _, d := range s.data.Devices {
		d.Online = false
		d.WorkerRunning = false
		d.CurrentState = "Idle"
	}
	// Fill v4 rule fields (track range, switch delay, full listen, assistive
	// play) for albums imported by older versions.
	for i := range s.data.Catalog {
		s.data.Catalog[i].Rule.Normalize(s.data.Catalog[i].Platform)
	}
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
	return os.Rename(tmpPath, s.filePath)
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
	_ = s.saveLocked()
	copyDev := *dev
	return &copyDev
}

func (s *Store) SetDeviceOnline(id string, online bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if dev, ok := s.data.Devices[id]; ok {
		dev.Online = online
		dev.LastSeen = time.Now()
		if !online {
			dev.WorkerRunning = false
			dev.CurrentState = "Offline"
		}
		_ = s.saveLocked()
	}
}

func (s *Store) UpdateDeviceProgress(id string, updater func(d *models.Device)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if dev, ok := s.data.Devices[id]; ok {
		updater(dev)
		dev.LastSeen = time.Now()
		_ = s.saveLocked()
	}
}

// SetDeviceClient records what the connected iOS app reports about itself.
func (s *Store) SetDeviceClient(id, version string, supportsAck bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if dev, ok := s.data.Devices[id]; ok {
		dev.ClientVersion = version
		dev.SupportsAck = supportsAck
		_ = s.saveLocked()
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

// SetCatalog replaces or extends the album list. A replace starts every
// device over from the first album of the new list.
func (s *Store) SetCatalog(items []models.MediaItem, replace bool) []models.MediaItem {
	s.mu.Lock()
	defer s.mu.Unlock()
	if replace {
		s.data.Catalog = items
		for _, d := range s.data.Devices {
			d.CurrentAlbumIdx = 0
			d.CurrentTrackNum = 0
			d.CurrentTracks = 0
		}
	} else {
		s.data.Catalog = append(s.data.Catalog, items...)
	}
	_ = s.saveLocked()
	return s.GetCatalogLocked()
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
			if d.CurrentAlbumIdx >= len(filtered) || d.CurrentAlbumIdx < 0 {
				d.CurrentAlbumIdx = 0
			}
		}
	}
	_ = s.saveLocked()
	return s.GetCatalogLocked()
}

// sameCatalog compares two lists by content, ignoring IDs (TXT imports make
// new IDs on every parse).
func sameCatalog(a, b []models.MediaItem) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Platform != b[i].Platform || a[i].AlbumURL != b[i].AlbumURL ||
			a[i].Title != b[i].Title || !reflect.DeepEqual(a[i].Rule, b[i].Rule) {
			return false
		}
	}
	return true
}

// ReplaceCatalogIfChanged is the scheduled-sync form of a replace. It does
// nothing when the fetched list has the same content as the current one.
// Otherwise every album whose link was already listed keeps its ID, and
// each device keeps pointing at the same album if it is still listed, so a
// sync does not cut off the album being played or send devices back to the
// start. It reports whether the list changed, and the new length.
func (s *Store) ReplaceCatalogIfChanged(items []models.MediaItem) (bool, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sameCatalog(s.data.Catalog, items) {
		return false, len(s.data.Catalog)
	}

	oldIDByURL := make(map[string]string, len(s.data.Catalog))
	for _, it := range s.data.Catalog {
		if _, seen := oldIDByURL[it.AlbumURL]; !seen {
			oldIDByURL[it.AlbumURL] = it.ID
		}
	}
	used := make(map[string]bool, len(items))
	newIdxByID := make(map[string]int, len(items))
	for i := range items {
		if id, ok := oldIDByURL[items[i].AlbumURL]; ok && !used[id] {
			items[i].ID = id
		}
		used[items[i].ID] = true
		newIdxByID[items[i].ID] = i
	}

	for _, d := range s.data.Devices {
		pos := 0
		if d.CurrentAlbumIdx >= 0 && d.CurrentAlbumIdx < len(s.data.Catalog) {
			if idx, ok := newIdxByID[s.data.Catalog[d.CurrentAlbumIdx].ID]; ok {
				pos = idx
			}
		}
		d.CurrentAlbumIdx = pos
	}
	s.data.Catalog = items
	_ = s.saveLocked()
	return true, len(items)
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

// pickAlbumLocked chooses a random album index for deviceID. It never
// returns exclude (the album just finished) when another album exists, and
// prefers albums that no other running device is on or about to open, so
// devices started together spread over the list instead of opening the
// same album at the same time.
func (s *Store) pickAlbumLocked(deviceID string, exclude int, rng *rand.Rand) int {
	n := len(s.data.Catalog)
	if n <= 1 {
		return 0
	}
	busy := make(map[int]bool)
	for id, d := range s.data.Devices {
		if id != deviceID && d.WorkerRunning {
			busy[d.CurrentAlbumIdx] = true
		}
	}
	var free, others []int
	for i := 0; i < n; i++ {
		if i == exclude {
			continue
		}
		others = append(others, i)
		if !busy[i] {
			free = append(free, i)
		}
	}
	if len(free) > 0 {
		return free[rng.Intn(len(free))]
	}
	return others[rng.Intn(len(others))]
}

// RandomizeStartAlbum picks a random starting album when RandomAlbumOrder
// is enabled so devices started together do not play in lockstep.
func (s *Store) RandomizeStartAlbum(deviceID string, rng *rand.Rand) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.data.Settings.RandomAlbumOrder || rng == nil {
		return
	}
	dev, ok := s.data.Devices[deviceID]
	if !ok {
		return
	}
	dev.CurrentAlbumIdx = s.pickAlbumLocked(deviceID, -1, rng)
	dev.CurrentTrackNum = 0
	dev.CurrentTracks = 0
	dev.LastSeen = time.Now()
	_ = s.saveLocked()
}

// AdvanceAlbum moves a device past the album it just finished. The position
// is looked up by ID in the current list, so an import or delete that
// happened while the album was playing is not overwritten by a stale index.
// With RandomAlbumOrder on (and an rng), the next album is random and never
// the one just finished; otherwise it is the following album in the list.
func (s *Store) AdvanceAlbum(deviceID, finishedItemID string, rng *rand.Rand) {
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
		_ = s.saveLocked()
		return
	}

	finishedIdx := -1
	for i, it := range s.data.Catalog {
		if it.ID == finishedItemID {
			finishedIdx = i
			break
		}
	}

	switch {
	case s.data.Settings.RandomAlbumOrder && rng != nil:
		dev.CurrentAlbumIdx = s.pickAlbumLocked(deviceID, finishedIdx, rng)
	case finishedIdx >= 0:
		dev.CurrentAlbumIdx = (finishedIdx + 1) % n
	case dev.CurrentAlbumIdx < 0 || dev.CurrentAlbumIdx >= n:
		dev.CurrentAlbumIdx = 0
	}
	_ = s.saveLocked()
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

func (s *Store) AddTelemetry(entry models.TelemetryLog) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if entry.CreatedAt.IsZero() {
		entry.CreatedAt = time.Now()
	}
	s.data.Telemetry = append([]models.TelemetryLog{entry}, s.data.Telemetry...)
	if len(s.data.Telemetry) > 1000 {
		s.data.Telemetry = s.data.Telemetry[:1000]
	}
	_ = s.saveLocked()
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
