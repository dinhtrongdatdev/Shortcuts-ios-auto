package store

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"music-orchestrator-be/internal/models"
)

var (
	ErrProxyNotFound = errors.New("proxy not found")
	ErrProxyDead     = errors.New("proxy is dead, cannot assign")
)

// A proxy can serve any number of devices. Each device's ProxyID is the one
// record of which proxy it uses; ProxyEndpoint.AssignedDeviceIDs is worked
// out from it whenever proxies are handed out.

// UpsertProxies adds proxies, or updates the ones already in the list: the
// same ID, or the same host, port and username (so a proxy pasted by hand
// and the same one imported from ProxyPanel are one proxy). An updated
// proxy keeps its ID, which phones refer to, and its health while its
// endpoint and password stay the same.
func (s *Store) UpsertProxies(items []models.ProxyEndpoint) (added, updated int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, item := range items {
		item.AssignedDeviceIDs = nil
		item.Rotating, item.RotateWaitSec = false, 0
		idx := s.matchProxyLocked(item)
		if idx < 0 {
			if item.Status == "" {
				item.Status = models.ProxyStatusUnknown
			}
			s.data.Proxies = append(s.data.Proxies, item)
			added++
			continue
		}
		old := s.data.Proxies[idx]
		item.ID = old.ID
		if item.ProxyPanelID == "" {
			item.ProxyPanelID, item.Place, item.PanelKeyID = old.ProxyPanelID, old.Place, old.PanelKeyID
		}
		// A name typed for it (or its ProxyPanel label) beats the
		// host:port a pasted line gets.
		if item.Name == "" || item.Name == fmt.Sprintf("%s:%d", item.Host, item.Port) && old.Name != "" {
			item.Name = old.Name
		}
		item.LastRotatedAt = old.LastRotatedAt
		if old.Password == item.Password {
			item.Status, item.ExitIP, item.LatencyMs = old.Status, old.ExitIP, old.LatencyMs
			item.LastCheckedAt, item.LastError = old.LastCheckedAt, old.LastError
		} else {
			item.Status, item.ExitIP, item.LastError = models.ProxyStatusUnknown, "", ""
			s.syncDeviceHealthLocked(item)
		}
		s.data.Proxies[idx] = item
		updated++
	}
	_ = s.saveLocked()
	return added, updated
}

// matchProxyLocked finds the proxy item is in the list as: the same ID, or
// the same host, port and username. -1 if none.
func (s *Store) matchProxyLocked(item models.ProxyEndpoint) int {
	if idx := s.proxyIndexLocked(item.ID); idx >= 0 {
		return idx
	}
	for i, p := range s.data.Proxies {
		if strings.EqualFold(p.Host, item.Host) && p.Port == item.Port && p.Username == item.Username {
			return i
		}
	}
	return -1
}

// syncDeviceHealthLocked shows the proxy's health on every device using it.
func (s *Store) syncDeviceHealthLocked(p models.ProxyEndpoint) {
	for _, dev := range s.data.Devices {
		if dev.ProxyID == p.ID {
			dev.ProxyStatus = p.Status
			dev.ProxyExitIP = p.ExitIP
		}
	}
}

// proxyUsersLocked maps each proxy ID to the IDs of the devices using it,
// sorted.
func (s *Store) proxyUsersLocked() map[string][]string {
	users := make(map[string][]string)
	for id, dev := range s.data.Devices {
		if dev.ProxyID != "" {
			users[dev.ProxyID] = append(users[dev.ProxyID], id)
		}
	}
	for _, ids := range users {
		slices.Sort(ids)
	}
	return users
}

func (s *Store) ListProxies() []models.ProxyEndpoint {
	s.mu.RLock()
	defer s.mu.RUnlock()
	users := s.proxyUsersLocked()
	out := make([]models.ProxyEndpoint, len(s.data.Proxies))
	for i, p := range s.data.Proxies {
		p.AssignedDeviceIDs = users[p.ID]
		out[i] = p
	}
	return out
}

func (s *Store) GetProxy(id string) (models.ProxyEndpoint, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, p := range s.data.Proxies {
		if p.ID == id {
			p.AssignedDeviceIDs = s.proxyUsersLocked()[id]
			return p, true
		}
	}
	return models.ProxyEndpoint{}, false
}

// clearDeviceProxyLocked takes the device off its proxy.
func clearDeviceProxyLocked(dev *models.Device) {
	dev.ProxyID = ""
	dev.ProxyStatus = models.DeviceProxyNone
	dev.ProxyExitIP = ""
	dev.TunnelState = ""
	dev.TunnelExitIP = ""
}

// setDeviceProxyLocked puts the device on the proxy. A device that moves
// from another proxy starts again with no tunnel state: its app reports the
// new tunnel's.
func setDeviceProxyLocked(dev *models.Device, p models.ProxyEndpoint) {
	if dev.ProxyID != p.ID {
		dev.TunnelState = ""
		dev.TunnelExitIP = ""
	}
	dev.ProxyID = p.ID
	dev.ProxyStatus = p.Status
	dev.ProxyExitIP = p.ExitIP
}

func (s *Store) proxyIndexLocked(id string) int {
	for i, p := range s.data.Proxies {
		if p.ID == id {
			return i
		}
	}
	return -1
}

// DeleteProxy removes the proxy and takes every device off it. It returns
// those devices, sorted, so their apps can be told to stop the tunnel.
func (s *Store) DeleteProxy(id string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := s.proxyIndexLocked(id)
	if idx < 0 {
		return nil, ErrProxyNotFound
	}
	released := s.proxyUsersLocked()[id]
	for _, devID := range released {
		clearDeviceProxyLocked(s.data.Devices[devID])
	}
	s.data.Proxies = slices.Delete(s.data.Proxies, idx, idx+1)
	return released, s.saveLocked()
}

// AssignDeviceProxy puts one device on a proxy, or takes it off with an
// empty proxyID. Other devices on the same proxy keep it.
func (s *Store) AssignDeviceProxy(deviceID, proxyID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	dev, ok := s.data.Devices[deviceID]
	if !ok {
		return fmt.Errorf("device %s not found", deviceID)
	}
	if proxyID == "" {
		clearDeviceProxyLocked(dev)
		return s.saveLocked()
	}
	idx := s.proxyIndexLocked(proxyID)
	if idx < 0 {
		return ErrProxyNotFound
	}
	proxy := s.data.Proxies[idx]
	if proxy.Status == models.ProxyStatusDead {
		return ErrProxyDead
	}
	setDeviceProxyLocked(dev, proxy)
	return s.saveLocked()
}

// SetProxyDevices makes deviceIDs the exact set of devices on the proxy:
// they move onto it (from no proxy or another one), and devices on it that
// are not listed come off it. It returns the devices that moved onto it and
// those that came off, sorted; devices already on it are in neither, so
// their tunnels are left alone. Nothing changes if a device is unknown, or
// if the proxy is dead and any device would move onto it.
func (s *Store) SetProxyDevices(proxyID string, deviceIDs []string) (assigned, released []string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := s.proxyIndexLocked(proxyID)
	if idx < 0 {
		return nil, nil, ErrProxyNotFound
	}
	proxy := s.data.Proxies[idx]
	want := make(map[string]bool, len(deviceIDs))
	for _, id := range deviceIDs {
		dev, ok := s.data.Devices[id]
		if !ok {
			return nil, nil, fmt.Errorf("device %s not found", id)
		}
		if dev.ProxyID != proxyID {
			assigned = append(assigned, id)
		}
		want[id] = true
	}
	if len(assigned) > 0 && proxy.Status == models.ProxyStatusDead {
		return nil, nil, ErrProxyDead
	}
	slices.Sort(assigned)
	assigned = slices.Compact(assigned)
	for _, id := range s.proxyUsersLocked()[proxyID] {
		if !want[id] {
			clearDeviceProxyLocked(s.data.Devices[id])
			released = append(released, id)
		}
	}
	for _, id := range assigned {
		setDeviceProxyLocked(s.data.Devices[id], proxy)
	}
	return assigned, released, s.saveLocked()
}

func (s *Store) UpdateProxyHealth(id, status, exitIP, errMsg string, latencyMs int, checkedAt time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := s.proxyIndexLocked(id)
	if idx < 0 {
		return
	}
	p := &s.data.Proxies[idx]
	p.Status = status
	p.ExitIP = exitIP
	p.LastError = errMsg
	p.LatencyMs = latencyMs
	p.LastCheckedAt = checkedAt
	// Every device on the proxy shows its health too.
	s.syncDeviceHealthLocked(*p)
	s.markDirtyLocked()
}

// UpdateProxyConnection saves new connection details for the proxy (read
// again from ProxyPanel) and reports whether they changed. Its ID, phones
// and health stay.
func (s *Store) UpdateProxyConnection(id, host string, port int, username, password string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := s.proxyIndexLocked(id)
	if idx < 0 {
		return false
	}
	p := &s.data.Proxies[idx]
	if p.Host == host && p.Port == port && p.Username == username && p.Password == password {
		return false
	}
	p.Host, p.Port, p.Username, p.Password = host, port, username, password
	_ = s.saveLocked()
	return true
}

// ProxyRotated records that the proxy got a new IP (newIP; "" when it is
// not known yet). The proxy is live, and the phones on it go out through
// the new IP: their tunnels stay up, so what they reported last is stale.
func (s *Store) ProxyRotated(id, newIP string, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := s.proxyIndexLocked(id)
	if idx < 0 {
		return
	}
	p := &s.data.Proxies[idx]
	p.Status = models.ProxyStatusLive
	p.ExitIP = newIP
	p.LastError = ""
	p.LastCheckedAt = at
	p.LastRotatedAt = at
	s.syncDeviceHealthLocked(*p)
	for _, dev := range s.data.Devices {
		if dev.ProxyID == id && dev.TunnelState == models.TunnelConnected {
			dev.TunnelExitIP = newIP
		}
	}
	_ = s.saveLocked()
}

func (s *Store) SetDeviceTunnelStatus(deviceID, state, exitIP string, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if dev, ok := s.data.Devices[deviceID]; ok {
		dev.TunnelState = state
		dev.TunnelExitIP = exitIP
		dev.TunnelStateAt = at
		s.markDirtyLocked()
	}
}

// ProxyConfigForDevice returns the proxy config to push to a device, or nil
// if no live proxy is assigned.
func (s *Store) ProxyConfigForDevice(deviceID string) *models.ProxyConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	dev, ok := s.data.Devices[deviceID]
	if !ok || dev.ProxyID == "" {
		return nil
	}
	for _, p := range s.data.Proxies {
		if p.ID == dev.ProxyID && p.Status == models.ProxyStatusLive {
			cfg := &models.ProxyConfig{
				Enabled:  true,
				Host:     p.Host,
				Port:     p.Port,
				Username: p.Username,
				Password: p.Password,
				ExitIP:   p.ExitIP,
			}
			if !p.LastRotatedAt.IsZero() {
				cfg.RotatedAt = p.LastRotatedAt.Unix()
			}
			return cfg
		}
	}
	return nil
}

// AssignedProxies returns the proxies at least one device uses, each with
// its devices.
func (s *Store) AssignedProxies() []models.ProxyEndpoint {
	s.mu.RLock()
	defer s.mu.RUnlock()
	users := s.proxyUsersLocked()
	var out []models.ProxyEndpoint
	for _, p := range s.data.Proxies {
		if ids := users[p.ID]; len(ids) > 0 {
			p.AssignedDeviceIDs = ids
			out = append(out, p)
		}
	}
	return out
}
