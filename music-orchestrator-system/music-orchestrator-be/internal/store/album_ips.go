package store

import "slices"

// The IPs each phone opened each album from, so that a phone never opens an
// album again from an IP it already played it from (the proxy gets a new
// IP first: see scheduler, Engine.freshIP). Kept per phone, by album key
// (models.MediaItem.AlbumKey), most recent IP last.

// maxIPsPerAlbum bounds the history: mobile IPs come from a large pool, so
// an IP seen long ago is unlikely to come back, and the file stays small.
const maxIPsPerAlbum = 30

// AlbumPlayedFromIP reports whether the phone opened the album from ip
// before.
func (s *Store) AlbumPlayedFromIP(deviceID, albumKey, ip string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return slices.Contains(s.data.AlbumIPs[deviceID][albumKey], ip)
}

// RecordAlbumIP notes that the phone opens the album from ip.
func (s *Store) RecordAlbumIP(deviceID, albumKey, ip string) {
	if deviceID == "" || albumKey == "" || ip == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.data.AlbumIPs == nil {
		s.data.AlbumIPs = make(map[string]map[string][]string)
	}
	albums := s.data.AlbumIPs[deviceID]
	if albums == nil {
		albums = make(map[string][]string)
		s.data.AlbumIPs[deviceID] = albums
	}
	ips := slices.DeleteFunc(albums[albumKey], func(old string) bool { return old == ip })
	ips = append(ips, ip)
	if len(ips) > maxIPsPerAlbum {
		ips = slices.Clone(ips[len(ips)-maxIPsPerAlbum:])
	}
	albums[albumKey] = ips
	s.markDirtyLocked()
}
