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

// Albums are kept in named groups. One group is the one playing: every
// phone plays albums of it. A group may split the playing phones across
// platforms by percent (Shares): with 60% Apple Music and 40% Spotify, six
// phones out of ten play Apple Music albums at any time and four play
// Spotify. Phones rotate: at the end of an album a phone may move to
// another platform, as long as the number of phones on each platform stays
// on its share (ChoosePlatform). The iPhone knows nothing of this: it gets
// open_url as before.

// AlbumGroup is a named list of albums (MediaItem.GroupID) and how its
// albums are shared across platforms.
type AlbumGroup struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Shares is the percent of the playing phones each platform gets. Empty
	// or all 0 turns sharing off: phones pick any album of the group, as
	// before groups existed. Otherwise the values add up to 100.
	Shares map[Platform]int `json:"shares,omitempty"`
	// ShortageMode says what phones do when a platform has fewer phones
	// able to play it than its share asks for: ShortageShare (default) or
	// ShortageWait.
	ShortageMode string    `json:"shortage_mode,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
}

// What phones do when a platform cannot get the phones its share asks for
// (accounts logged out, apps missing, platform turned off on phones).
const (
	// ShortageShare gives the phones left over to the other platforms, in
	// proportion to their shares, so every phone plays.
	ShortageShare = "share"
	// ShortageWait keeps every platform at its share of the phones: the
	// phones left over wait until a platform can take them again.
	ShortageWait = "wait"
)

// DefaultGroupName names the group made for albums saved before groups
// existed.
const DefaultGroupName = "Nhóm mặc định"

// MaxGroupNameLen bounds, in characters, a group's name.
const MaxGroupNameLen = 60

// SharesOn reports whether the group splits phones across platforms.
func (g AlbumGroup) SharesOn() bool {
	for _, v := range g.Shares {
		if v > 0 {
			return true
		}
	}
	return false
}

// Mode is the group's shortage mode, ShortageShare unless set to wait.
func (g AlbumGroup) Mode() string {
	if g.ShortageMode == ShortageWait {
		return ShortageWait
	}
	return ShortageShare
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

// PlanTargets says how many of n playing phones each platform gets.
// caps[p] is how many of them can play p (the platform is on and not paused
// on the phone, and the group has albums of it). The shares are split by
// largest remainder (10 phones at 60/30/10 → 6/3/1; 3 phones → 2/1/0), then
// cut to caps. With ShortageShare the phones cut off go to the other
// platforms with a share, in proportion to it, then to platforms without a
// share that have albums; with ShortageWait they are left out and wait.
func PlanTargets(shares map[Platform]int, mode string, n int, caps map[Platform]int) map[Platform]int {
	weights := make([]int, len(AllPlatforms))
	for i, p := range AllPlatforms {
		weights[i] = shares[p]
	}
	base := apportion(n, weights)
	out := make(map[Platform]int, len(AllPlatforms))
	left := n
	for i, p := range AllPlatforms {
		out[p] = min(base[i], max(caps[p], 0))
		left -= out[p]
	}
	if mode == ShortageWait {
		return out
	}
	// Platforms with a share first, in proportion to it; then platforms
	// without one, evenly.
	for _, withShare := range []bool{true, false} {
		for left > 0 {
			w := make([]int, len(AllPlatforms))
			room := 0
			for i, p := range AllPlatforms {
				if (shares[p] > 0) != withShare || out[p] >= caps[p] {
					continue
				}
				w[i] = 1
				if withShare {
					w[i] = shares[p]
				}
				room += caps[p] - out[p]
			}
			if room == 0 {
				break
			}
			give := apportion(min(left, room), w)
			moved := 0
			for i, p := range AllPlatforms {
				add := min(give[i], caps[p]-out[p])
				out[p] += add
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

// ShareChoice is what ChoosePlatform decides from, for one phone whose
// album just ended (or that has none yet).
type ShareChoice struct {
	// Last is the platform of the album it just played ("" for none); Cand
	// the platforms it can play in the group.
	Last Platform
	Cand []Platform
	// Targets is what PlanTargets gave for Phones phones, Caps how many of
	// them can play each platform, and Others how many phones other than
	// this one are on an album of each platform.
	Targets map[Platform]int
	Others  map[Platform]int
	Caps    map[Platform]int
	Phones  int
	// Swaps are the platforms on which some other phone could play Last.
	Swaps map[Platform]bool
	Mode  string
}

// slack is how many phones able to play p are not needed on it. Platforms
// every phone can play (or with Caps unknown) have no limit.
func (c ShareChoice) slack(p Platform) int {
	if c.Caps == nil || c.Caps[p] >= c.Phones {
		return math.MaxInt
	}
	return c.Caps[p] - c.Targets[p]
}

// ChoosePlatform picks the platform of a phone's next album. It reports
// false when the phone should wait (ShortageWait, every platform it can
// play is full).
//
//  1. Balanced (counting this phone on Last, every platform at its target;
//     never for a phone with no last album, which is counted nowhere):
//     move to another platform in Swaps, so phones rotate. That leaves the
//     platform one phone over and Last one short; the next phone there to
//     finish an album moves to Last (step 2), which only a phone able to
//     play Last can do. Without one, rotating would leave Last short for a
//     whole album (a platform few phones can play), so the phone stays.
//  2. Some platforms are short of phones: fill first the one with the
//     least slack (few phones can play it), so a phone that can play a
//     scarce platform does not take a place others could fill. Among those,
//     prefer a platform other than Last (rotation), by how short it is.
//  3. None is short: ShortageShare takes the platform least over its
//     target; ShortageWait waits.
func ChoosePlatform(c ShareChoice, rng *rand.Rand) (Platform, bool) {
	if len(c.Cand) == 0 {
		return "", false
	}
	last := c.Last
	// A phone on no album (new, or waiting) is not counted anywhere: every
	// platform at its target then means there is no room for it, not a
	// chance to rotate.
	balanced := last != ""
	for _, p := range AllPlatforms {
		if !balanced {
			break
		}
		held := c.Others[p]
		if p == last {
			held++
		}
		if held != c.Targets[p] {
			balanced = false
		}
	}
	if balanced {
		var moves []Platform
		for _, p := range c.Cand {
			if p != last && c.Targets[p] > 0 && c.Swaps[p] {
				moves = append(moves, p)
			}
		}
		if len(moves) > 0 {
			return weightedPick(rng, moves, func(p Platform) int { return c.Targets[p] }), true
		}
	}

	var short []Platform
	least := math.MaxInt
	for _, p := range c.Cand {
		if c.Others[p] >= c.Targets[p] {
			continue
		}
		switch sl := c.slack(p); {
		case sl < least:
			short, least = []Platform{p}, sl
		case sl == least:
			short = append(short, p)
		}
	}
	if len(short) > 0 {
		var moves []Platform
		for _, p := range short {
			if p != last {
				moves = append(moves, p)
			}
		}
		if len(moves) == 0 {
			return last, true
		}
		return weightedPick(rng, moves, func(p Platform) int { return c.Targets[p] - c.Others[p] }), true
	}

	if c.Mode == ShortageWait {
		return "", false
	}
	var fewest []Platform
	best := 0
	for _, p := range c.Cand {
		over := c.Others[p] - c.Targets[p]
		switch {
		case len(fewest) == 0 || over < best:
			fewest, best = []Platform{p}, over
		case over == best:
			fewest = append(fewest, p)
		}
	}
	return fewest[randIntn(rng, len(fewest))], true
}

// weightedPick picks one of ps with chance in proportion to weight (all
// equal when every weight is 0).
func weightedPick(rng *rand.Rand, ps []Platform, weight func(Platform) int) Platform {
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
