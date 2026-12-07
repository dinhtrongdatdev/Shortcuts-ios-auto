package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"math/rand"
	"slices"
	"strings"
	"time"

	"music-orchestrator-be/internal/models"
)

// Errors of the group methods that callers answer with their own status.
var ErrGroupNotFound = errors.New("Không có nhóm album này")

// defaultGroupID is the group made for albums saved before groups existed.
const defaultGroupID = "grp_default"

// ensureGroupsLocked makes sure there is a group and every album belongs to
// one, and moves settings of older state files:
//   - no groups (before groups existed): one default group, switched on,
//     holding every album;
//   - one group playing at a time (ActiveGroupID): that group is switched
//     on and the others off, and its shortage mode becomes the setting for
//     every group.
func (s *Store) ensureGroupsLocked() {
	if len(s.data.Groups) == 0 {
		s.data.Groups = []models.AlbumGroup{{
			ID:        defaultGroupID,
			Name:      models.DefaultGroupName,
			Enabled:   true,
			CreatedAt: time.Now(),
		}}
	}
	if id := s.data.Settings.ActiveGroupID; id != "" {
		if i := s.groupIndexLocked(id); i >= 0 {
			for k := range s.data.Groups {
				s.data.Groups[k].Enabled = k == i
			}
			if s.data.Settings.ShortageMode == "" {
				s.data.Settings.ShortageMode = s.data.Groups[i].ShortageMode
			}
		}
		s.data.Settings.ActiveGroupID = ""
	}
	for k := range s.data.Groups {
		s.data.Groups[k].ShortageMode = ""
	}
	s.data.Settings.ShortageMode = models.ShortageModeOf(s.data.Settings.ShortageMode)
	home := s.importGroupLocked()
	for i := range s.data.Catalog {
		if s.groupIndexLocked(s.data.Catalog[i].GroupID) < 0 {
			s.data.Catalog[i].GroupID = home
		}
	}
}

func (s *Store) groupIndexLocked(id string) int {
	if id == "" {
		return -1
	}
	return slices.IndexFunc(s.data.Groups, func(g models.AlbumGroup) bool { return g.ID == id })
}

// groupEnabledLocked reports whether group id exists and is switched on.
func (s *Store) groupEnabledLocked(id string) bool {
	i := s.groupIndexLocked(id)
	return i >= 0 && s.data.Groups[i].Enabled
}

// importGroupLocked is where albums go when no group is named (scripts,
// the simulator): the first group switched on, else the first group, else
// a new default group.
func (s *Store) importGroupLocked() string {
	for _, g := range s.data.Groups {
		if g.Enabled {
			return g.ID
		}
	}
	if len(s.data.Groups) == 0 {
		s.data.Groups = []models.AlbumGroup{{
			ID: defaultGroupID, Name: models.DefaultGroupName, Enabled: true, CreatedAt: time.Now(),
		}}
	}
	return s.data.Groups[0].ID
}

// ImportGroupID is the group albums imported without one go to
// (importGroupLocked).
func (s *Store) ImportGroupID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	before := len(s.data.Groups)
	id := s.importGroupLocked()
	if len(s.data.Groups) != before {
		_ = s.saveLocked()
	}
	return id
}

// randomPickLocked reports whether albums are picked at random, by slot
// (always in the server: RandomAlbumOrder is pinned on). Off only in
// tests, which then go down the list in order.
func (s *Store) randomPickLocked() bool {
	return s.data.Settings.RandomAlbumOrder
}

// pickRNGLocked is the rng to pick the next album with, or nil to go down
// the list in order.
func (s *Store) pickRNGLocked(rng *rand.Rand) *rand.Rand {
	if s.data.Settings.RandomAlbumOrder && rng != nil {
		return rng
	}
	return nil
}

func cloneGroup(g models.AlbumGroup) models.AlbumGroup {
	g.Shares = maps.Clone(g.Shares)
	return g
}

// --- Group methods ---

// ListGroups returns the groups in the order they were made.
func (s *Store) ListGroups() []models.AlbumGroup {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]models.AlbumGroup, len(s.data.Groups))
	for i, g := range s.data.Groups {
		out[i] = cloneGroup(g)
	}
	return out
}

// GetGroup returns one group.
func (s *Store) GetGroup(id string) (models.AlbumGroup, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	i := s.groupIndexLocked(id)
	if i < 0 {
		return models.AlbumGroup{}, false
	}
	return cloneGroup(s.data.Groups[i]), true
}

// EnabledCatalog returns the albums of the groups switched on, in list
// order: the albums phones play.
func (s *Store) EnabledCatalog() []models.MediaItem {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []models.MediaItem
	for _, it := range s.data.Catalog {
		if s.groupEnabledLocked(it.GroupID) {
			out = append(out, it)
		}
	}
	return out
}

// GroupEnabled reports whether a group exists and is switched on.
func (s *Store) GroupEnabled(id string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.groupEnabledLocked(id)
}

// AnyGroupEnabled reports whether at least one group is switched on.
func (s *Store) AnyGroupEnabled() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, g := range s.data.Groups {
		if g.Enabled {
			return true
		}
	}
	return false
}

// checkGroupNameLocked cleans a group name and refuses one already used by
// another group (case ignored).
func (s *Store) checkGroupNameLocked(name, self string) (string, error) {
	name, err := models.CleanGroupName(name)
	if err != nil {
		return "", err
	}
	for _, g := range s.data.Groups {
		if g.ID != self && strings.EqualFold(g.Name, name) {
			return "", fmt.Errorf("Đã có nhóm tên %q", g.Name)
		}
	}
	return name, nil
}

// CreateGroup adds an empty group, switched on, with no shares. Saved at
// once.
func (s *Store) CreateGroup(name string) (models.AlbumGroup, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	name, err := s.checkGroupNameLocked(name, "")
	if err != nil {
		return models.AlbumGroup{}, err
	}
	now := time.Now()
	id := fmt.Sprintf("grp_%d", now.UnixNano())
	for s.groupIndexLocked(id) >= 0 {
		id += "x"
	}
	// On at once: every group plays; an empty one takes no phone until it
	// has albums.
	g := models.AlbumGroup{ID: id, Name: name, Enabled: true, CreatedAt: now}
	s.data.Groups = append(s.data.Groups, g)
	_ = s.saveLocked()
	return g, nil
}

// RenameGroup changes a group's name. Saved at once.
func (s *Store) RenameGroup(id, name string) (models.AlbumGroup, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.groupIndexLocked(id)
	if i < 0 {
		return models.AlbumGroup{}, ErrGroupNotFound
	}
	name, err := s.checkGroupNameLocked(name, id)
	if err != nil {
		return models.AlbumGroup{}, err
	}
	s.data.Groups[i].Name = name
	_ = s.saveLocked()
	return cloneGroup(s.data.Groups[i]), nil
}

// SetGroupShares sets how a group splits its phones across platforms (all
// 0 turns it off: by album count). Phones follow from their next album.
// Saved at once.
func (s *Store) SetGroupShares(id string, shares map[models.Platform]int) (models.AlbumGroup, error) {
	if err := models.ValidateShares(shares); err != nil {
		return models.AlbumGroup{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.groupIndexLocked(id)
	if i < 0 {
		return models.AlbumGroup{}, ErrGroupNotFound
	}
	s.data.Groups[i].Shares = models.CleanShares(shares)
	_ = s.saveLocked()
	return cloneGroup(s.data.Groups[i]), nil
}

// SetGroupEnabled switches a group on or off and reports whether that
// changed anything. A group switched off ends the albums of it playing
// (the engine checks while it listens); one switched on takes phones from
// their next album. Saved at once.
func (s *Store) SetGroupEnabled(id string, on bool) (models.AlbumGroup, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.groupIndexLocked(id)
	if i < 0 {
		return models.AlbumGroup{}, false, ErrGroupNotFound
	}
	changed := s.data.Groups[i].Enabled != on
	s.data.Groups[i].Enabled = on
	_ = s.saveLocked()
	return cloneGroup(s.data.Groups[i]), changed, nil
}

// SetShortageMode sets what phones do when a place cannot get its share,
// for every group, and reports whether it changed. Saved at once.
func (s *Store) SetShortageMode(mode string) (bool, error) {
	if !models.ValidShortageMode(mode) {
		return false, fmt.Errorf("Chế độ khi thiếu máy phải là %q hoặc %q", models.ShortageShare, models.ShortageWait)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := s.data.Settings.ShortageMode != mode
	s.data.Settings.ShortageMode = mode
	_ = s.saveLocked()
	return changed, nil
}

// DeleteGroup removes a group and its albums, and returns how many albums
// went with it. Phones on an album of it move as when an album is deleted.
// Saved at once.
func (s *Store) DeleteGroup(id string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.groupIndexLocked(id)
	if i < 0 {
		return 0, ErrGroupNotFound
	}
	kept := make([]models.MediaItem, 0, len(s.data.Catalog))
	for _, it := range s.data.Catalog {
		if it.GroupID != id {
			kept = append(kept, it)
		}
	}
	removed := len(s.data.Catalog) - len(kept)
	// Only phones on an album of the deleted group lose their place; the
	// engine places them again.
	s.setCatalogKeepingPointersLocked(kept)
	s.data.Groups = slices.Delete(s.data.Groups, i, i+1)
	_ = s.saveLocked()
	return removed, nil
}

// --- Slots ---

// shareState is what the split of phones across slots (a group switched
// on, one of its platforms) is computed from: the phones running and the
// platforms each one can play.
type shareState struct {
	// slots of the groups switched on, in group then AllPlatforms order.
	slots []models.SlotWeight
	// phones is how many running phones (plus self) can play at least one
	// slot; caps how many of them can play each platform.
	phones int
	caps   map[models.Platform]int
	// held is how many of those phones, other than self, are on (or about
	// to open) an album of each slot; waiting how many are on none
	// (waiting for a share, or on an album of a group switched off).
	held    map[models.Slot]int
	waiting int
	// canPlay[q][p]: some phone other than self on an album of slot q can
	// play platform p, so it could take a place self leaves on p.
	canPlay map[models.Slot]map[models.Platform]bool
	// usable are the slots self can play.
	usable  []models.Slot
	targets map[models.Slot]int
	// Why running phones cannot play a platform with albums: turned off on
	// the dashboard, its app not installed, or paused because its albums
	// did not play.
	off, notInstalled, silent map[models.Platform]int
}

// shareStateLocked builds the split for self's next choice. With an rng the
// seats left after rounding are drawn at random (models.PlanSlots); the
// dashboard passes nil.
func (s *Store) shareStateLocked(self string, rng *rand.Rand) shareState {
	now := time.Now()
	st := shareState{
		caps:         make(map[models.Platform]int),
		held:         make(map[models.Slot]int),
		canPlay:      make(map[models.Slot]map[models.Platform]bool),
		off:          make(map[models.Platform]int),
		notInstalled: make(map[models.Platform]int),
		silent:       make(map[models.Platform]int),
	}
	albums := make(map[string]map[models.Platform]int)
	for _, it := range s.data.Catalog {
		if !s.groupEnabledLocked(it.GroupID) {
			continue
		}
		if albums[it.GroupID] == nil {
			albums[it.GroupID] = make(map[models.Platform]int)
		}
		albums[it.GroupID][it.Platform]++
	}
	withAlbums := make(map[models.Platform]bool)
	for _, g := range s.data.Groups {
		if !g.Enabled {
			continue
		}
		for _, sw := range models.GroupSlots(g, albums[g.ID]) {
			st.slots = append(st.slots, sw)
			if sw.Albums > 0 {
				withAlbums[sw.Platform] = true
			}
		}
	}
	// In a fixed order: the result must not depend on map order.
	ids := make([]string, 0, len(s.data.Devices))
	for id := range s.data.Devices {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		d := s.data.Devices[id]
		if id != self && !d.WorkerRunning {
			continue
		}
		var usable []models.Platform
		for _, p := range models.AllPlatforms {
			if !withAlbums[p] {
				continue
			}
			if d.PlatformUsable(p, now) {
				usable = append(usable, p)
				continue
			}
			switch iss, has := d.IssueFor(p); {
			case !d.PlatformOn(p):
				st.off[p]++
			case has && iss.WaitsForApp():
				st.notInstalled[p]++
			default:
				st.silent[p]++
			}
		}
		if len(usable) == 0 {
			continue
		}
		st.phones++
		for _, p := range usable {
			st.caps[p]++
		}
		if id == self {
			for _, sw := range st.slots {
				if sw.Albums > 0 && slices.Contains(usable, sw.Platform) {
					st.usable = append(st.usable, sw.Slot)
				}
			}
			continue
		}
		idx := d.CurrentAlbumIdx
		if idx >= 0 && idx < len(s.data.Catalog) && s.groupEnabledLocked(s.data.Catalog[idx].GroupID) &&
			slices.Contains(usable, s.data.Catalog[idx].Platform) {
			q := models.Slot{Group: s.data.Catalog[idx].GroupID, Platform: s.data.Catalog[idx].Platform}
			st.held[q]++
			if st.canPlay[q] == nil {
				st.canPlay[q] = make(map[models.Platform]bool)
			}
			for _, p := range usable {
				st.canPlay[q][p] = true
			}
		} else {
			st.waiting++
		}
	}
	st.targets = models.PlanSlots(st.slots, st.phones, st.caps, s.data.Settings.ShortageMode, rng)
	return st
}

// slack is, per platform that not every phone can play, how many of the
// phones able to play it are not needed on it.
func (st shareState) slack() map[models.Platform]int {
	out := make(map[models.Platform]int)
	for _, p := range models.AllPlatforms {
		if st.caps[p] >= st.phones {
			continue
		}
		need := 0
		for _, sw := range st.slots {
			if sw.Platform == p {
				need += st.targets[sw.Slot]
			}
		}
		out[p] = st.caps[p] - need
	}
	return out
}

// chooseSlotLocked chooses the slot of a phone's next album
// (models.ChooseSlot). exclude is the album it just finished, whose slot it
// may leave for another. A slot whose only album is that one is left out
// when the phone can play another slot, so the same album does not play
// twice in a row. It reports false when the phone has to wait for a share.
func (s *Store) chooseSlotLocked(deviceID string, exclude int, rng *rand.Rand) (models.Slot, bool) {
	st := s.shareStateLocked(deviceID, rng)
	var last models.Slot
	if exclude >= 0 && exclude < len(s.data.Catalog) {
		if it := s.data.Catalog[exclude]; s.groupEnabledLocked(it.GroupID) {
			last = models.Slot{Group: it.GroupID, Platform: it.Platform}
		}
	}
	swaps := make(map[models.Slot]bool)
	for q, can := range st.canPlay {
		swaps[q] = last != (models.Slot{}) && can[last.Platform]
	}
	choice := models.SlotChoice{
		Last:    last,
		Cand:    st.usable,
		Targets: st.targets,
		Others:  st.held,
		Slack:   st.slack(),
		Swaps:   swaps,
		Mode:    s.data.Settings.ShortageMode,
	}
	if last != (models.Slot{}) && len(st.usable) > 1 && st.albumsOf(last) <= 1 {
		others := choice
		others.Cand = slices.DeleteFunc(slices.Clone(st.usable), func(q models.Slot) bool { return q == last })
		if slot, ok := models.ChooseSlot(others, rng); ok {
			return slot, true
		}
	}
	return models.ChooseSlot(choice, rng)
}

// albumsOf is how many albums slot q has.
func (st shareState) albumsOf(q models.Slot) int {
	for _, sw := range st.slots {
		if sw.Slot == q {
			return sw.Albums
		}
	}
	return 0
}

// SlotAllocation is one platform of a group in Allocation.
type SlotAllocation struct {
	Platform models.Platform `json:"platform"`
	// Share is the percent set for the platform in the group (0 with no
	// shares); Albums how many albums of it the group has.
	Share  int `json:"share"`
	Albums int `json:"albums"`
	// Target is how many phones should play it now, Playing how many are on
	// (or about to open) an album of it.
	Target  int `json:"target"`
	Playing int `json:"playing"`
}

// GroupAllocation is one group switched on in Allocation.
type GroupAllocation struct {
	GroupID  string `json:"group_id"`
	Name     string `json:"name"`
	Albums   int    `json:"albums"`
	SharesOn bool   `json:"shares_on"`
	// PhoneShare is the percent of the phones the group gets by its number
	// of albums, before any platform runs short.
	PhoneShare float64          `json:"phone_share"`
	Target     int              `json:"target"`
	Playing    int              `json:"playing"`
	Platforms  []SlotAllocation `json:"platforms"`
}

// PlatformAllocation is one platform, over every group, in Allocation.
type PlatformAllocation struct {
	Platform models.Platform `json:"platform"`
	Target   int             `json:"target"`
	Playing  int             `json:"playing"`
	// Able is how many running phones can play it; the others: turned off
	// on the dashboard, app not installed, or paused because its albums did
	// not play (account).
	Able         int `json:"able"`
	Off          int `json:"off"`
	NotInstalled int `json:"not_installed"`
	AccountIssue int `json:"account_issue"`
}

// Allocation is how the running phones are split across the groups
// switched on and their platforms right now, for the dashboard.
type Allocation struct {
	Mode string `json:"shortage_mode"`
	// Phones is how many running phones can play an album of a group
	// switched on; Waiting how many of them are on no such album (waiting
	// for a share, or leaving a group just switched off).
	Phones    int                  `json:"phones"`
	Waiting   int                  `json:"waiting"`
	Groups    []GroupAllocation    `json:"groups"`
	Platforms []PlatformAllocation `json:"platforms"`
}

// AllocationStatus reports the split of the running phones across the
// groups switched on and their platforms.
func (s *Store) AllocationStatus() Allocation {
	s.mu.RLock()
	defer s.mu.RUnlock()
	st := s.shareStateLocked("", nil)
	out := Allocation{
		Mode:    models.ShortageModeOf(s.data.Settings.ShortageMode),
		Phones:  st.phones,
		Waiting: st.waiting,
	}
	totalWeight := 0
	for _, sw := range st.slots {
		totalWeight += sw.Weight
	}
	byPlatform := make(map[models.Platform]*PlatformAllocation)
	for _, g := range s.data.Groups {
		if !g.Enabled {
			continue
		}
		ga := GroupAllocation{GroupID: g.ID, Name: g.Name, SharesOn: g.SharesOn()}
		weight := 0
		for _, sw := range st.slots {
			if sw.Group != g.ID {
				continue
			}
			weight += sw.Weight
			ga.Albums += sw.Albums
			line := SlotAllocation{
				Platform: sw.Platform,
				Share:    g.Shares[sw.Platform],
				Albums:   sw.Albums,
				Target:   st.targets[sw.Slot],
				Playing:  st.held[sw.Slot],
			}
			ga.Target += line.Target
			ga.Playing += line.Playing
			ga.Platforms = append(ga.Platforms, line)
			pa := byPlatform[sw.Platform]
			if pa == nil {
				pa = &PlatformAllocation{Platform: sw.Platform}
				byPlatform[sw.Platform] = pa
			}
			pa.Target += line.Target
			pa.Playing += line.Playing
		}
		if totalWeight > 0 {
			ga.PhoneShare = math.Round(float64(weight)*1000/float64(totalWeight)) / 10
		}
		out.Groups = append(out.Groups, ga)
	}
	for _, p := range models.AllPlatforms {
		pa := byPlatform[p]
		if pa == nil {
			continue
		}
		pa.Able = st.caps[p]
		pa.Off = st.off[p]
		pa.NotInstalled = st.notInstalled[p]
		pa.AccountIssue = st.silent[p]
		out.Platforms = append(out.Platforms, *pa)
	}
	return out
}

// GroupRuleFor is the playback rule most albums of platform p in group id
// use, else the one most albums of the group use. ok is false when the
// group has no album. New albums added to the group take it, so a rhythm
// set for the group or one of its platforms carries over to them.
func (s *Store) GroupRuleFor(id string, p models.Platform) (rule models.PlaybackRule, ok bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	pick := func(match func(it models.MediaItem) bool) (models.PlaybackRule, bool) {
		counts := map[string]int{}
		rules := map[string]models.PlaybackRule{}
		best, bestN := "", 0
		for _, it := range s.data.Catalog {
			if it.GroupID != id || !match(it) {
				continue
			}
			b, _ := json.Marshal(it.Rule)
			k := string(b)
			counts[k]++
			rules[k] = it.Rule
			if counts[k] > bestN {
				best, bestN = k, counts[k]
			}
		}
		if bestN == 0 {
			return models.PlaybackRule{}, false
		}
		r := rules[best]
		if r.FullListenProb != nil {
			v := *r.FullListenProb
			r.FullListenProb = &v
		}
		return r, true
	}
	if r, ok := pick(func(it models.MediaItem) bool { return it.Platform == p }); ok {
		return r, true
	}
	return pick(func(models.MediaItem) bool { return true })
}
