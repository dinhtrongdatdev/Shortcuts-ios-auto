package store

import (
	"errors"
	"fmt"
	"maps"
	"math/rand"
	"slices"
	"strings"
	"time"

	"music-orchestrator-be/internal/models"
)

// Errors of the group methods that callers answer with their own status.
var (
	ErrGroupNotFound = errors.New("Không có nhóm album này")
	ErrGroupActive   = errors.New("Không xoá được nhóm đang phát: đặt nhóm khác làm nhóm đang phát trước")
)

// defaultGroupID is the group made for albums saved before groups existed.
const defaultGroupID = "grp_default"

// ensureGroupsLocked makes sure there is a group, that the group playing
// exists, and that every album belongs to a group: a state file from before
// groups gets one default group, with sharing off, holding every album.
func (s *Store) ensureGroupsLocked() {
	if len(s.data.Groups) == 0 {
		s.data.Groups = []models.AlbumGroup{{
			ID:        defaultGroupID,
			Name:      models.DefaultGroupName,
			CreatedAt: time.Now(),
		}}
	}
	if s.groupIndexLocked(s.data.Settings.ActiveGroupID) < 0 {
		s.data.Settings.ActiveGroupID = s.data.Groups[0].ID
	}
	for i := range s.data.Catalog {
		if s.groupIndexLocked(s.data.Catalog[i].GroupID) < 0 {
			s.data.Catalog[i].GroupID = s.data.Settings.ActiveGroupID
		}
	}
}

func (s *Store) groupIndexLocked(id string) int {
	if id == "" {
		return -1
	}
	return slices.IndexFunc(s.data.Groups, func(g models.AlbumGroup) bool { return g.ID == id })
}

func (s *Store) activeGroupLocked() (models.AlbumGroup, bool) {
	i := s.groupIndexLocked(s.data.Settings.ActiveGroupID)
	if i < 0 {
		return models.AlbumGroup{}, false
	}
	return s.data.Groups[i], true
}

// sharesOnLocked reports whether the group playing splits phones across
// platforms.
func (s *Store) sharesOnLocked() bool {
	g, ok := s.activeGroupLocked()
	return ok && g.SharesOn()
}

// randomPickLocked reports whether albums are picked at random (always in
// the server): RandomAlbumOrder, or the group's shares, which pick a random
// album of the platform they choose.
func (s *Store) randomPickLocked() bool {
	return s.data.Settings.RandomAlbumOrder || s.sharesOnLocked()
}

// pickRNGLocked is the rng to pick the next album with, or nil to go down
// the list in order: rng with RandomAlbumOrder, and rng (or the store's)
// whenever the group's shares are on.
func (s *Store) pickRNGLocked(rng *rand.Rand) *rand.Rand {
	if s.sharesOnLocked() {
		if rng != nil {
			return rng
		}
		return s.rng
	}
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

// ActiveGroup returns the group every phone plays albums of.
func (s *Store) ActiveGroup() models.AlbumGroup {
	s.mu.RLock()
	defer s.mu.RUnlock()
	g, _ := s.activeGroupLocked()
	return cloneGroup(g)
}

// ActiveCatalog returns the albums of the group playing, in list order.
func (s *Store) ActiveCatalog() []models.MediaItem {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []models.MediaItem
	for _, it := range s.data.Catalog {
		if it.GroupID == s.data.Settings.ActiveGroupID {
			out = append(out, it)
		}
	}
	return out
}

// InActiveGroup reports whether an album belongs to the group playing.
func (s *Store) InActiveGroup(it models.MediaItem) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return it.GroupID == s.data.Settings.ActiveGroupID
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

// CreateGroup adds an empty group with sharing off. Saved at once.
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
	g := models.AlbumGroup{ID: id, Name: name, CreatedAt: now}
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

// SetGroupShares sets how a group splits the playing phones across
// platforms (all 0 turns it off) and what phones do when a platform cannot
// get its share. A mode of "" keeps the current one. Phones follow the new
// shares from their next album. Saved at once.
func (s *Store) SetGroupShares(id string, shares map[models.Platform]int, mode string) (models.AlbumGroup, error) {
	if err := models.ValidateShares(shares); err != nil {
		return models.AlbumGroup{}, err
	}
	if mode != "" && !models.ValidShortageMode(mode) {
		return models.AlbumGroup{}, fmt.Errorf("Chế độ khi thiếu máy phải là %q hoặc %q", models.ShortageShare, models.ShortageWait)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.groupIndexLocked(id)
	if i < 0 {
		return models.AlbumGroup{}, ErrGroupNotFound
	}
	s.data.Groups[i].Shares = models.CleanShares(shares)
	if mode != "" {
		s.data.Groups[i].ShortageMode = mode
	}
	_ = s.saveLocked()
	return cloneGroup(s.data.Groups[i]), nil
}

// DeleteGroup removes a group and its albums, and returns how many albums
// went with it. The group playing cannot be deleted (so neither can the
// last group). Saved at once.
func (s *Store) DeleteGroup(id string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.groupIndexLocked(id)
	if i < 0 {
		return 0, ErrGroupNotFound
	}
	if id == s.data.Settings.ActiveGroupID {
		return 0, ErrGroupActive
	}
	kept := make([]models.MediaItem, 0, len(s.data.Catalog))
	for _, it := range s.data.Catalog {
		if it.GroupID != id {
			kept = append(kept, it)
		}
	}
	removed := len(s.data.Catalog) - len(kept)
	// Only phones still on an album of the deleted group lose their place;
	// the engine places them again.
	s.setCatalogKeepingPointersLocked(kept)
	s.data.Groups = slices.Delete(s.data.Groups, i, i+1)
	_ = s.saveLocked()
	return removed, nil
}

// ActivateGroup makes a group the one every phone plays. A phone finishes
// the album it is on, then takes its next album from the new group. It
// reports whether the group playing changed. Saved at once.
func (s *Store) ActivateGroup(id string) (models.AlbumGroup, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.groupIndexLocked(id)
	if i < 0 {
		return models.AlbumGroup{}, false, ErrGroupNotFound
	}
	changed := s.data.Settings.ActiveGroupID != id
	s.data.Settings.ActiveGroupID = id
	_ = s.saveLocked()
	return cloneGroup(s.data.Groups[i]), changed, nil
}

// --- Shares ---

// shareState is what the split of phones across a group's platforms is
// computed from: the phones running and the platforms each one can play.
type shareState struct {
	// albums of the group, per platform.
	albums map[models.Platform]int
	// phones is how many running phones (plus self) can play at least one
	// platform the group has albums of; caps how many of them can play each.
	phones int
	caps   map[models.Platform]int
	// held is how many of those phones, other than self, are on (or about
	// to open) an album of each platform of the group; waiting how many are
	// not on one (waiting for a share, or still on another group's album).
	held    map[models.Platform]int
	waiting int
	// canPlay[q][p]: some phone other than self on an album of q can play
	// p, so it could take a place on p left by self (models.ChoosePlatform).
	canPlay map[models.Platform]map[models.Platform]bool
	// usable are the platforms self can play in the group.
	usable  []models.Platform
	targets map[models.Platform]int
	// Why phones cannot play a platform: turned off on the dashboard, its
	// app not installed, or paused because its albums did not play.
	off, notInstalled, silent map[models.Platform]int
}

func (s *Store) shareStateLocked(g models.AlbumGroup, self string) shareState {
	now := time.Now()
	st := shareState{
		albums:       make(map[models.Platform]int),
		caps:         make(map[models.Platform]int),
		held:         make(map[models.Platform]int),
		canPlay:      make(map[models.Platform]map[models.Platform]bool),
		off:          make(map[models.Platform]int),
		notInstalled: make(map[models.Platform]int),
		silent:       make(map[models.Platform]int),
	}
	for _, it := range s.data.Catalog {
		if it.GroupID == g.ID {
			st.albums[it.Platform]++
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
			if st.albums[p] == 0 {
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
			st.usable = usable
			continue
		}
		idx := d.CurrentAlbumIdx
		if idx >= 0 && idx < len(s.data.Catalog) && s.data.Catalog[idx].GroupID == g.ID &&
			slices.Contains(usable, s.data.Catalog[idx].Platform) {
			q := s.data.Catalog[idx].Platform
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
	st.targets = models.PlanTargets(g.Shares, g.Mode(), st.phones, st.caps)
	return st
}

// sharePlatformLocked chooses the platform of a phone's next album in a
// group with shares (models.ChoosePlatform). exclude is the album it just
// finished, whose platform it may leave for another one. It reports false
// when the phone has to wait for a share.
func (s *Store) sharePlatformLocked(deviceID string, g models.AlbumGroup, exclude int, rng *rand.Rand) (models.Platform, bool) {
	st := s.shareStateLocked(g, deviceID)
	var last models.Platform
	if exclude >= 0 && exclude < len(s.data.Catalog) && s.data.Catalog[exclude].GroupID == g.ID {
		last = s.data.Catalog[exclude].Platform
	}
	swaps := make(map[models.Platform]bool)
	for q, can := range st.canPlay {
		swaps[q] = last != "" && can[last]
	}
	return models.ChoosePlatform(models.ShareChoice{
		Last:    last,
		Cand:    st.usable,
		Targets: st.targets,
		Others:  st.held,
		Caps:    st.caps,
		Phones:  st.phones,
		Swaps:   swaps,
		Mode:    g.Mode(),
	}, rng)
}

// PlatformAllocation is one platform's line of Allocation.
type PlatformAllocation struct {
	Platform models.Platform `json:"platform"`
	// Share is the percent set for the platform; Albums how many albums of
	// it the group has.
	Share  int `json:"share"`
	Albums int `json:"albums"`
	// Target is how many phones should play it now, Playing how many are on
	// (or about to open) an album of it, Able how many could play it.
	Target  int `json:"target"`
	Playing int `json:"playing"`
	Able    int `json:"able"`
	// Phones running that cannot play it: turned off on the dashboard, app
	// not installed, or paused because its albums did not play (account).
	Off          int `json:"off"`
	NotInstalled int `json:"not_installed"`
	AccountIssue int `json:"account_issue"`
}

// Allocation is how the group playing splits the running phones across
// platforms right now, for the dashboard.
type Allocation struct {
	GroupID   string `json:"group_id"`
	GroupName string `json:"group_name"`
	SharesOn  bool   `json:"shares_on"`
	Mode      string `json:"shortage_mode"`
	// Phones is how many running phones can play an album of the group;
	// Waiting how many of them are on no album of it (waiting for a share,
	// or finishing an album of the group played before).
	Phones    int                  `json:"phones"`
	Waiting   int                  `json:"waiting"`
	Platforms []PlatformAllocation `json:"platforms"`
}

// AllocationStatus reports the split of the running phones across the
// platforms of the group playing.
func (s *Store) AllocationStatus() Allocation {
	s.mu.RLock()
	defer s.mu.RUnlock()
	g, _ := s.activeGroupLocked()
	st := s.shareStateLocked(g, "")
	out := Allocation{
		GroupID:   g.ID,
		GroupName: g.Name,
		SharesOn:  g.SharesOn(),
		Mode:      g.Mode(),
		Phones:    st.phones,
		Waiting:   st.waiting,
	}
	for _, p := range models.AllPlatforms {
		line := PlatformAllocation{
			Platform:     p,
			Share:        g.Shares[p],
			Albums:       st.albums[p],
			Playing:      st.held[p],
			Able:         st.caps[p],
			Off:          st.off[p],
			NotInstalled: st.notInstalled[p],
			AccountIssue: st.silent[p],
		}
		if g.SharesOn() {
			line.Target = st.targets[p]
		}
		if line.Share == 0 && line.Albums == 0 && line.Playing == 0 {
			continue
		}
		out.Platforms = append(out.Platforms, line)
	}
	return out
}
