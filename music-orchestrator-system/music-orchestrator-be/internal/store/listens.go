package store

import (
	"maps"
	"time"

	"music-orchestrator-be/internal/models"
)

// ListenStats counts the tracks phones listened to through on one day
// (server time): each track that played its full listening time (at least
// the rule's shortest, 45 s by default) counts once, so a track counts as a
// listen the way the platforms count one (30 s). Kept in state.json; a new
// day starts from zero.
type ListenStats struct {
	Day        string                  `json:"day"`
	Total      int                     `json:"total"`
	ByPlatform map[models.Platform]int `json:"by_platform"`
}

func dayOf(t time.Time) string { return t.Format("2006-01-02") }

// AddListen counts one track listened to on platform p at now.
func (s *Store) AddListen(p models.Platform, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	day := dayOf(now)
	if s.data.Listens.Day != day {
		s.data.Listens = ListenStats{Day: day}
	}
	if s.data.Listens.ByPlatform == nil {
		s.data.Listens.ByPlatform = make(map[models.Platform]int)
	}
	s.data.Listens.Total++
	s.data.Listens.ByPlatform[p]++
	s.markDirtyLocked()
}

// ListensOn returns the listens of the day of now (zero on a new day).
func (s *Store) ListensOn(now time.Time) ListenStats {
	s.mu.RLock()
	defer s.mu.RUnlock()
	day := dayOf(now)
	if s.data.Listens.Day != day {
		return ListenStats{Day: day, ByPlatform: map[models.Platform]int{}}
	}
	out := s.data.Listens
	out.ByPlatform = maps.Clone(out.ByPlatform)
	if out.ByPlatform == nil {
		out.ByPlatform = map[models.Platform]int{}
	}
	return out
}
