package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"music-orchestrator-be/internal/models"
)

var (
	ErrPanelKeyNotFound  = errors.New("ProxyPanel key not found")
	ErrPanelKeyNameTaken = errors.New("ProxyPanel key name already used")
)

// PanelKeyInUseError refuses to delete a ProxyPanel key while phones use
// its proxies: deleting the key deletes them.
type PanelKeyInUseError struct {
	Proxies, Devices int
}

func (e *PanelKeyInUseError) Error() string {
	return fmt.Sprintf("%d máy đang dùng %d proxy của key này", e.Devices, e.Proxies)
}

// MaxPanelKeyName is the longest name a ProxyPanel key can have.
const MaxPanelKeyName = 40

// SaveProxyPanelKey adds a ProxyPanel key, or returns the saved one with
// the same API key (renamed to name, if one is given). An empty name gets
// "Key N". Saved at once.
func (s *Store) SaveProxyPanelKey(name, apiKey string) (models.ProxyPanelKey, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	keys := slices.Clone(s.data.Settings.ProxyPanelKeys)
	idx := slices.IndexFunc(keys, func(k models.ProxyPanelKey) bool { return k.APIKey == apiKey })
	selfID := ""
	if idx >= 0 {
		selfID = keys[idx].ID
	}
	name, err := s.panelKeyNameLocked(name, selfID)
	if err != nil {
		return models.ProxyPanelKey{}, err
	}
	if idx >= 0 {
		if name != "" {
			keys[idx].Name = name
		}
	} else {
		if name == "" {
			name = s.defaultPanelKeyNameLocked()
		}
		keys = append(keys, models.ProxyPanelKey{ID: s.newPanelKeyIDLocked(), Name: name, APIKey: apiKey})
		idx = len(keys) - 1
	}
	s.data.Settings.ProxyPanelKeys = keys
	return keys[idx], s.saveLocked()
}

// UpdateProxyPanelKey renames a ProxyPanel key and/or replaces its API key
// (when ProxyPanel gave the account a new one); an empty value keeps the
// saved one. Saved at once.
func (s *Store) UpdateProxyPanelKey(id, name, apiKey string) (models.ProxyPanelKey, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	keys := slices.Clone(s.data.Settings.ProxyPanelKeys)
	idx := slices.IndexFunc(keys, func(k models.ProxyPanelKey) bool { return k.ID == id })
	if idx < 0 {
		return models.ProxyPanelKey{}, ErrPanelKeyNotFound
	}
	name, err := s.panelKeyNameLocked(name, id)
	if err != nil {
		return models.ProxyPanelKey{}, err
	}
	if name != "" {
		keys[idx].Name = name
	}
	if apiKey != "" {
		keys[idx].APIKey = apiKey
	}
	s.data.Settings.ProxyPanelKeys = keys
	return keys[idx], s.saveLocked()
}

// DeleteProxyPanelKey removes a ProxyPanel key and the proxies imported
// with it, and reports how many proxies went. Refused (PanelKeyInUseError)
// while a phone uses one of them.
func (s *Store) DeleteProxyPanelKey(id string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	keys := s.data.Settings.ProxyPanelKeys
	idx := slices.IndexFunc(keys, func(k models.ProxyPanelKey) bool { return k.ID == id })
	if idx < 0 {
		return 0, ErrPanelKeyNotFound
	}
	users := s.proxyUsersLocked()
	var inUse PanelKeyInUseError
	for _, p := range s.data.Proxies {
		if p.PanelKeyID == id && len(users[p.ID]) > 0 {
			inUse.Proxies++
			inUse.Devices += len(users[p.ID])
		}
	}
	if inUse.Proxies > 0 {
		return 0, &inUse
	}
	before := len(s.data.Proxies)
	s.data.Proxies = slices.DeleteFunc(s.data.Proxies, func(p models.ProxyEndpoint) bool { return p.PanelKeyID == id })
	s.data.Settings.ProxyPanelKeys = slices.Delete(slices.Clone(keys), idx, idx+1)
	return before - len(s.data.Proxies), s.saveLocked()
}

// panelKeyNameLocked trims the name and checks it is free (selfID: the key
// being renamed). "" stays "".
func (s *Store) panelKeyNameLocked(name, selfID string) (string, error) {
	name = strings.Join(strings.Fields(name), " ")
	if utf8.RuneCountInString(name) > MaxPanelKeyName {
		name = string([]rune(name)[:MaxPanelKeyName])
	}
	for _, k := range s.data.Settings.ProxyPanelKeys {
		if name != "" && k.ID != selfID && strings.EqualFold(k.Name, name) {
			return "", ErrPanelKeyNameTaken
		}
	}
	return name, nil
}

func (s *Store) defaultPanelKeyNameLocked() string {
	for n := len(s.data.Settings.ProxyPanelKeys) + 1; ; n++ {
		name := fmt.Sprintf("Key %d", n)
		if _, err := s.panelKeyNameLocked(name, ""); err == nil {
			return name
		}
	}
}

func (s *Store) newPanelKeyIDLocked() string {
	id := fmt.Sprintf("ppk_%d", time.Now().UnixNano())
	for _, ok := s.data.Settings.PanelKey(id); ok; _, ok = s.data.Settings.PanelKey(id) {
		id += "x"
	}
	return id
}

// migrateProxyPanelKeysLocked turns the one ProxyPanel key of older
// versions into the first of ProxyPanelKeys, and puts the ProxyPanel
// proxies imported with it (no PanelKeyID) under the first key.
func (s *Store) migrateProxyPanelKeysLocked() {
	st := &s.data.Settings
	if k := strings.TrimSpace(st.ProxyPanelAPIKey); k != "" {
		if !slices.ContainsFunc(st.ProxyPanelKeys, func(p models.ProxyPanelKey) bool { return p.APIKey == k }) {
			st.ProxyPanelKeys = append(slices.Clone(st.ProxyPanelKeys), models.ProxyPanelKey{
				ID: s.newPanelKeyIDLocked(), Name: s.defaultPanelKeyNameLocked(), APIKey: k,
			})
		}
		st.ProxyPanelAPIKey = ""
	}
	if len(st.ProxyPanelKeys) == 0 {
		return
	}
	for i := range s.data.Proxies {
		if p := &s.data.Proxies[i]; p.ProxyPanelID != "" && p.PanelKeyID == "" {
			p.PanelKeyID = st.ProxyPanelKeys[0].ID
		}
	}
}

// proxyList is how proxies are saved in state.json: with their passwords,
// which ProxyEndpoint leaves out of what the dashboard gets.
type proxyList []models.ProxyEndpoint

type savedProxy struct {
	models.ProxyEndpoint
	Password string `json:"password,omitempty"`
}

func (l proxyList) MarshalJSON() ([]byte, error) {
	out := make([]savedProxy, len(l))
	for i, p := range l {
		out[i] = savedProxy{ProxyEndpoint: p, Password: p.Password}
	}
	return json.Marshal(out)
}

func (l *proxyList) UnmarshalJSON(raw []byte) error {
	var in []savedProxy
	if err := json.Unmarshal(raw, &in); err != nil {
		return err
	}
	if in == nil {
		*l = nil
		return nil
	}
	out := make(proxyList, len(in))
	for i, p := range in {
		out[i] = p.ProxyEndpoint
		out[i].Password = p.Password
	}
	*l = out
	return nil
}
