package store

import (
	"errors"
	"fmt"
	"time"

	"music-orchestrator-be/internal/models"
)

var (
	ErrProxyNotFound = errors.New("proxy not found")
	ErrProxyDead     = errors.New("proxy is dead, cannot assign")
)

func (s *Store) UpsertProxies(items []models.ProxyEndpoint) (added, updated int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	existing := make(map[string]int, len(s.data.Proxies))
	for i, p := range s.data.Proxies {
		existing[p.ID] = i
	}
	for _, item := range items {
		if idx, ok := existing[item.ID]; ok {
			old := s.data.Proxies[idx]
			item.AssignedDeviceID = old.AssignedDeviceID
			if item.Status == "" {
				item.Status = old.Status
			}
			s.data.Proxies[idx] = item
			updated++
		} else {
			if item.Status == "" {
				item.Status = models.ProxyStatusUnknown
			}
			s.data.Proxies = append(s.data.Proxies, item)
			added++
		}
	}
	_ = s.saveLocked()
	return added, updated
}

func (s *Store) ListProxies() []models.ProxyEndpoint {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]models.ProxyEndpoint, len(s.data.Proxies))
	copy(out, s.data.Proxies)
	return out
}

func (s *Store) GetProxy(id string) (models.ProxyEndpoint, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, p := range s.data.Proxies {
		if p.ID == id {
			return p, true
		}
	}
	return models.ProxyEndpoint{}, false
}

func (s *Store) DeleteProxy(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	found := false
	filtered := make([]models.ProxyEndpoint, 0, len(s.data.Proxies))
	var assignedDevice string
	for _, p := range s.data.Proxies {
		if p.ID == id {
			found = true
			assignedDevice = p.AssignedDeviceID
			continue
		}
		filtered = append(filtered, p)
	}
	if !found {
		return ErrProxyNotFound
	}
	s.data.Proxies = filtered
	if assignedDevice != "" {
		if dev, ok := s.data.Devices[assignedDevice]; ok {
			dev.ProxyID = ""
			dev.ProxyStatus = models.DeviceProxyNone
			dev.ProxyExitIP = ""
		}
	}
	return s.saveLocked()
}

func (s *Store) AssignDeviceProxy(deviceID, proxyID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	dev, ok := s.data.Devices[deviceID]
	if !ok {
		return fmt.Errorf("device %s not found", deviceID)
	}
	if proxyID == "" {
		// Unassign.
		if dev.ProxyID != "" {
			for i, p := range s.data.Proxies {
				if p.ID == dev.ProxyID {
					s.data.Proxies[i].AssignedDeviceID = ""
					break
				}
			}
		}
		dev.ProxyID = ""
		dev.ProxyStatus = models.DeviceProxyNone
		dev.ProxyExitIP = ""
		dev.TunnelState = ""
		dev.TunnelExitIP = ""
		return s.saveLocked()
	}
	proxyIdx := -1
	for i, p := range s.data.Proxies {
		if p.ID == proxyID {
			proxyIdx = i
			break
		}
	}
	if proxyIdx < 0 {
		return ErrProxyNotFound
	}
	proxy := &s.data.Proxies[proxyIdx]
	if proxy.Status == models.ProxyStatusDead {
		return ErrProxyDead
	}
	// Clear previous assignment of this proxy.
	if proxy.AssignedDeviceID != "" && proxy.AssignedDeviceID != deviceID {
		if oldDev, ok := s.data.Devices[proxy.AssignedDeviceID]; ok {
			oldDev.ProxyID = ""
			oldDev.ProxyStatus = models.DeviceProxyNone
			oldDev.ProxyExitIP = ""
		}
	}
	// Clear device's previous proxy.
	if dev.ProxyID != "" && dev.ProxyID != proxyID {
		for i, p := range s.data.Proxies {
			if p.ID == dev.ProxyID {
				s.data.Proxies[i].AssignedDeviceID = ""
				break
			}
		}
	}
	proxy.AssignedDeviceID = deviceID
	dev.ProxyID = proxyID
	dev.ProxyStatus = proxy.Status
	dev.ProxyExitIP = proxy.ExitIP
	return s.saveLocked()
}

func (s *Store) UpdateProxyHealth(id, status, exitIP, errMsg string, latencyMs int, checkedAt time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, p := range s.data.Proxies {
		if p.ID == id {
			s.data.Proxies[i].Status = status
			s.data.Proxies[i].ExitIP = exitIP
			s.data.Proxies[i].LastError = errMsg
			s.data.Proxies[i].LatencyMs = latencyMs
			s.data.Proxies[i].LastCheckedAt = checkedAt
			// Update the device's proxy status too.
			if p.AssignedDeviceID != "" {
				if dev, ok := s.data.Devices[p.AssignedDeviceID]; ok {
					dev.ProxyStatus = status
					dev.ProxyExitIP = exitIP
				}
			}
			s.markDirtyLocked()
			return
		}
	}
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
			return &models.ProxyConfig{
				Enabled:  true,
				Host:     p.Host,
				Port:     p.Port,
				Username: p.Username,
				Password: p.Password,
				ExitIP:   p.ExitIP,
			}
		}
	}
	return nil
}

// AssignedProxies returns proxies currently assigned to any device.
func (s *Store) AssignedProxies() []models.ProxyEndpoint {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []models.ProxyEndpoint
	for _, p := range s.data.Proxies {
		if p.AssignedDeviceID != "" {
			out = append(out, p)
		}
	}
	return out
}
