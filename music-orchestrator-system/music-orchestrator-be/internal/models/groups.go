package models

import (
	"fmt"
	"math"
	"math/rand"
	"slices"
	"strings"
	"time"
	"unicode"
)

// Albums are kept in named groups, each switched on or off on the
// dashboard. Every group switched on plays at the same time: the running
// phones are split across the places they can play, a place (Slot) being
// the albums of one platform in one group. A group gets phones in
// proportion to its number of albums; inside it, a group may split its
// phones across platforms by percent (Shares). Phones rotate: at the end of
// an album a phone may move to another place, as long as each place keeps
// about its number of phones (ChooseSlot). The iPhone knows nothing of
// this: it gets open_url as before.

// AlbumGroup is a named list of albums (MediaItem.GroupID) and how its
// albums are shared across platforms.
type AlbumGroup struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Enabled groups play; a group switched off plays nothing.
	Enabled bool `json:"enabled"`
	// Shares is the percent of the group's phones each platform gets. Empty
	// or all 0: the group's phones go to its platforms in proportion to its
	// albums of each. Otherwise the values add up to 100.
	Shares map[Platform]int `json:"shares,omitempty"`
	// ShortageMode is only read from state files of the version where one
	// group played at a time: the setting is now SystemSettings.ShortageMode.
	ShortageMode string    `json:"shortage_mode,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
}

// What phones do when a place cannot get the phones its share asks for
// (accounts logged out, apps missing, platform turned off on phones).
const (
	// ShortageShare gives the phones left over to the other places, in
	// proportion to their weight, so every phone plays.
	ShortageShare = "share"
	// ShortageWait keeps every place at its share of the phones: the phones
	// left over wait until a place can take them again.
	ShortageWait = "wait"
)

// ShortageModeOf is m, or ShortageShare when m is not a known mode.
func ShortageModeOf(m string) string {
	if m == ShortageWait {
		return ShortageWait
	}
	return ShortageShare
}

// DefaultGroupName names the group made for albums saved before groups
// existed.
const DefaultGroupName = "Nhóm mặc định"

// MaxGroupNameLen bounds, in characters, a group's name.
const MaxGroupNameLen = 60

// SharesOn reports whether the group sets a percent per platform.
func (g AlbumGroup) SharesOn() bool {
	for _, v := range g.Shares {
		if v > 0 {
			return true
		}
	}
	return false
}

// CleanGroupName tidies a group name like CleanDisplayName and requires one.
func CleanGroupName(s string) (string, error) {
	s = strings.Join(strings.FieldsFunc(s, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}), " ")
	if s == "" {
		return "", fmt.Errorf("Tên nhóm không được để trống")
	}
	if n := len([]rune(s)); n > MaxGroupNameLen {
		return "", fmt.Errorf("Tên nhóm dài %d ký tự, tối đa %d", n, MaxGroupNameLen)
	}
	return s, nil
}

// ValidShortageMode reports whether m is a shortage mode.
func ValidShortageMode(m string) bool {
	return m == ShortageShare || m == ShortageWait
}

// ValidateShares checks a group's shares: known platforms, each 0–100, and
// a total of 100, or all 0 to turn sharing off.
func ValidateShares(shares map[Platform]int) error {
	total := 0
	for p, v := range shares {
		if !slices.Contains(AllPlatforms, p) {
			return fmt.Errorf("Không có nền tảng %q (chỉ có apple_music, spotify, amazon_music, youtube)", p)
		}
		if v < 0 || v > 100 {
			return fmt.Errorf("%% của %s phải từ 0 tới 100 (đang là %d)", PlatformLabel(p), v)
		}
		total += v
	}
	if total != 0 && total != 100 {
		return fmt.Errorf("Tổng %% phải bằng 100 (đang là %d), hoặc để tất cả bằng 0 để tắt chia %%", total)
	}
	return nil
}

// CleanShares drops the platforms at 0, so a group with sharing off saves
// no shares at all. Call it on validated shares.
func CleanShares(shares map[Platform]int) map[Platform]int {
	var out map[Platform]int
	for _, p := range AllPlatforms {
		if v := shares[p]; v > 0 {
			if out == nil {
				out = make(map[Platform]int)
			}
			out[p] = v
		}
	}
	return out
}

// apportion splits total in proportion to weights by largest remainder, so
// the parts add up to total exactly. Ties go to the larger weight, then to
// the earlier index. With every weight 0, nothing is given.
func apportion(total int, weights []int) []int {
	out := make([]int, len(weights))
	sum := 0
	for _, w := range weights {
		sum += max(w, 0)
	}
	if total <= 0 || sum == 0 {
		return out
	}
	given := 0
	rem := make([]int, len(weights))
	for i, w := range weights {
		if w <= 0 {
			continue
		}
		out[i] = total * w / sum
		rem[i] = total * w % sum
		given += out[i]
	}
	order := make([]int, 0, len(weights))
	for i, w := range weights {
		if w > 0 {
			order = append(order, i)
		}
	}
	slices.SortStableFunc(order, func(a, b int) int {
		if rem[a] != rem[b] {
			return rem[b] - rem[a]
		}
		return weights[b] - weights[a]
	})
	for k := 0; given < total; k++ {
		out[order[k%len(order)]]++
		given++
	}
	return out
}

// apportionRand is apportion with the seats left after the floors drawn at
// random instead of by largest remainder: part i gets its extra seat with
// chance remainder/sum exactly (systematic sampling), so over many draws
// every part gets its share on average, even parts below one seat. A nil
// rng is apportion.
func apportionRand(total int, weights []int, rng *rand.Rand) []int {
	if rng == nil {
		return apportion(total, weights)
	}
	out := make([]int, len(weights))
	sum := 0
	for _, w := range weights {
		sum += max(w, 0)
	}
	if total <= 0 || sum == 0 {
		return out
	}
	rem := make([]int, len(weights))
	given := 0
	for i, w := range weights {
		if w <= 0 {
			continue
		}
		out[i] = total * w / sum
		rem[i] = total * w % sum
		given += out[i]
	}
	seats := total - given
	if seats == 0 {
		return out
	}
	// Remainders add up to seats×sum; a point every sum steps from a random
	// start picks seats parts, each at most once (each remainder < sum).
	next := rng.Intn(sum)
	acc := 0
	for i := range weights {
		acc += rem[i]
		for seats > 0 && next < acc {
			out[i]++
			seats--
			next += sum
		}
	}
	return out
}

// Slot is one place a phone can play: the albums of one platform in one
// group.
type Slot struct {
	Group    string
	Platform Platform
}

// SlotWeight is a slot and its share of the phones. Albums is how many
// albums of Platform the group has: a slot without any gets no phone, its
// weight stays unused (or is given to other slots, see PlanSlots).
type SlotWeight struct {
	Slot
	Weight int
	Albums int
}

// GroupSlots lists the slots of a group switched on, given how many albums
// of each platform it has. The group's weight is 100 per album, so groups
// get phones in proportion to their albums. With shares, a platform's slot
// weighs albums × percent; without, albums of that platform × 100. Slots
// come in AllPlatforms order; a platform with neither a share nor albums
// has none.
func GroupSlots(g AlbumGroup, albums map[Platform]int) []SlotWeight {
	total := 0
	for _, n := range albums {
		total += n
	}
	var out []SlotWeight
	for _, p := range AllPlatforms {
		w := albums[p] * 100
		if g.SharesOn() {
			w = total * g.Shares[p]
		}
		if w == 0 && albums[p] == 0 {
			continue
		}
		out = append(out, SlotWeight{Slot: Slot{Group: g.ID, Platform: p}, Weight: w, Albums: albums[p]})
	}
	return out
}

// PlanSlots says how many of n playing phones each slot gets. caps[p] is
// how many of them can play platform p (on and not paused on the phone).
//
//  1. The phones are split by weight, by largest remainder (10 phones at
//     60/30/10 → 6/3/1; 3 phones → 2/1/0). With an rng the seats left after
//     the floors are drawn at random by remainder instead (apportionRand):
//     each phone's choice draws them anew, so slots below one phone (3
//     phones at 60/30/10, small groups) still get played, on average in
//     proportion.
//  2. A slot whose group has no album of its platform gets none.
//  3. The slots of a platform together get at most caps of it: when over,
//     they are cut, in proportion to their weight.
//  4. ShortageWait stops there: the phones cut off wait.
//  5. ShortageShare gives them to the slots with room, by weight; then to
//     slots without weight that have albums (0% in their group); then the
//     rest wait.
func PlanSlots(slots []SlotWeight, n int, caps map[Platform]int, mode string, rng *rand.Rand) map[Slot]int {
	weights := make([]int, len(slots))
	for i, s := range slots {
		weights[i] = s.Weight
	}
	base := apportionRand(n, weights, rng)
	out := make(map[Slot]int, len(slots))
	for i, s := range slots {
		if s.Albums > 0 {
			out[s.Slot] = base[i]
		} else {
			out[s.Slot] = 0
		}
	}
	used := make(map[Platform]int)
	for _, p := range AllPlatforms {
		var idx []int
		sum := 0
		for i, s := range slots {
			if s.Platform == p && s.Albums > 0 {
				idx = append(idx, i)
				sum += out[s.Slot]
			}
		}
		limit := max(caps[p], 0)
		if sum > limit {
			w := make([]int, len(idx))
			for k, i := range idx {
				w[k] = weights[i]
			}
			cut := apportion(limit, w)
			sum = 0
			for k, i := range idx {
				out[slots[i].Slot] = cut[k]
				sum += cut[k]
			}
		}
		used[p] = sum
	}
	if ShortageModeOf(mode) == ShortageWait {
		return out
	}
	left := n
	for _, v := range out {
		left -= v
	}
	// Slots with weight first, in proportion to it; then the others, evenly.
	for _, withWeight := range []bool{true, false} {
		for left > 0 {
			w := make([]int, len(slots))
			room := 0
			counted := map[Platform]bool{}
			for i, s := range slots {
				if s.Albums == 0 || (s.Weight > 0) != withWeight || used[s.Platform] >= caps[s.Platform] {
					continue
				}
				w[i] = 1
				if withWeight {
					w[i] = s.Weight
				}
				if !counted[s.Platform] {
					counted[s.Platform] = true
					room += caps[s.Platform] - used[s.Platform]
				}
			}
			if room == 0 {
				break
			}
			give := apportion(min(left, room), w)
			moved := 0
			for i, s := range slots {
				add := min(give[i], caps[s.Platform]-used[s.Platform])
				if add <= 0 {
					continue
				}
				out[s.Slot] += add
				used[s.Platform] += add
				moved += add
			}
			left -= moved
			if moved == 0 {
				break
			}
		}
	}
	return out
}

// SlotChoice is what ChooseSlot decides from, for one phone whose album
// just ended (or that has none yet).
type SlotChoice struct {
	// Last is the slot of the album it just played (the zero Slot for
	// none); Cand the slots it can play, in a fixed order.
	Last Slot
	Cand []Slot
	// Targets is what PlanSlots gave, and Others how many phones other than
	// this one are on an album of each slot.
	Targets map[Slot]int
	Others  map[Slot]int
	// Slack is, per platform few phones can play, how many of those phones
	// are not needed on it. A platform not listed has no limit.
	Slack map[Platform]int
	// Swaps are the slots on which some other phone could play Last's
	// platform.
	Swaps map[Slot]bool
	Mode  string
}

func (c SlotChoice) slack(s Slot) int {
	if v, ok := c.Slack[s.Platform]; ok {
		return v
	}
	return math.MaxInt
}

// ChooseSlot picks the slot of a phone's next album. It reports false when
// the phone should wait (ShortageWait, every slot it can play is full).
//
//  1. Balanced (counting this phone on Last, every slot at its target;
//     never for a phone with no last album, which is counted nowhere):
//     move to another slot in Swaps, so phones rotate across groups and
//     platforms. That leaves the new slot one phone over and Last one
//     short; the next phone there to finish an album moves to Last (step
//     2), which only a phone able to play Last's platform can do. Without
//     one, rotating would leave Last short for a whole album, so the phone
//     stays.
//  2. Some slots are short of phones: fill first those of the platform
//     with the least slack (few phones can play it), so a phone that can
//     play a scarce platform does not take a place others could fill.
//     Among those, prefer a slot other than Last (rotation), by how short
//     it is.
//  3. None is short: ShortageShare takes the slot least over its target;
//     ShortageWait waits.
func ChooseSlot(c SlotChoice, rng *rand.Rand) (Slot, bool) {
	if len(c.Cand) == 0 {
		return Slot{}, false
	}
	last := c.Last
	hasLast := last != Slot{}
	// A phone on no album (new, or waiting) is not counted anywhere: every
	// slot at its target then means there is no room for it, not a chance
	// to rotate.
	balanced := hasLast
	check := func(s Slot) {
		held := c.Others[s]
		if s == last {
			held++
		}
		if held != c.Targets[s] {
			balanced = false
		}
	}
	if balanced {
		for s := range c.Targets {
			check(s)
		}
		for s := range c.Others {
			check(s)
		}
		check(last)
	}
	if balanced {
		var moves []Slot
		for _, s := range c.Cand {
			if s != last && c.Targets[s] > 0 && c.Swaps[s] {
				moves = append(moves, s)
			}
		}
		if len(moves) > 0 {
			return weightedPick(rng, moves, func(s Slot) int { return c.Targets[s] }), true
		}
	}

	var short []Slot
	least := math.MaxInt
	for _, s := range c.Cand {
		if c.Others[s] >= c.Targets[s] {
			continue
		}
		switch sl := c.slack(s); {
		case sl < least:
			short, least = []Slot{s}, sl
		case sl == least:
			short = append(short, s)
		}
	}
	if len(short) > 0 {
		var moves []Slot
		for _, s := range short {
			if s != last {
				moves = append(moves, s)
			}
		}
		if len(moves) == 0 {
			return last, true
		}
		return weightedPick(rng, moves, func(s Slot) int { return c.Targets[s] - c.Others[s] }), true
	}

	if ShortageModeOf(c.Mode) == ShortageWait {
		return Slot{}, false
	}
	var fewest []Slot
	best := 0
	for _, s := range c.Cand {
		over := c.Others[s] - c.Targets[s]
		switch {
		case len(fewest) == 0 || over < best:
			fewest, best = []Slot{s}, over
		case over == best:
			fewest = append(fewest, s)
		}
	}
	return fewest[randIntn(rng, len(fewest))], true
}

// weightedPick picks one of ps with chance in proportion to weight (all
// equal when every weight is 0).
func weightedPick[T any](rng *rand.Rand, ps []T, weight func(T) int) T {
	total := 0
	for _, p := range ps {
		total += max(weight(p), 0)
	}
	if total == 0 {
		return ps[randIntn(rng, len(ps))]
	}
	r := randIntn(rng, total)
	for _, p := range ps {
		w := max(weight(p), 0)
		if r < w {
			return p
		}
		r -= w
	}
	return ps[len(ps)-1]
}

func randIntn(rng *rand.Rand, n int) int {
	if rng == nil {
		return rand.Intn(n)
	}
	return rng.Intn(n)
}
