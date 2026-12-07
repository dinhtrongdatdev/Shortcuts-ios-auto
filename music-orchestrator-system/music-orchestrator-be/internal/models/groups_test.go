package models

import (
	"maps"
	"math/rand"
	"strings"
	"testing"
)

var share631 = map[Platform]int{PlatformAppleMusic: 60, PlatformAmazonMusic: 30, PlatformSpotify: 10}

// anySwap: every phone can play every platform.
var anySwap = map[Platform]bool{PlatformAppleMusic: true, PlatformAmazonMusic: true, PlatformSpotify: true}

func allCaps(n int) map[Platform]int {
	return map[Platform]int{PlatformAppleMusic: n, PlatformAmazonMusic: n, PlatformSpotify: n}
}

// oneGroup is the slots of a group "g" with one album of each of plats.
func oneGroup(shares map[Platform]int, plats ...Platform) []SlotWeight {
	albums := map[Platform]int{}
	for _, p := range plats {
		albums[p] = 1
	}
	return GroupSlots(AlbumGroup{ID: "g", Shares: shares}, albums)
}

// planOne is PlanSlots for one group, by platform.
func planOne(shares map[Platform]int, mode string, n int, caps map[Platform]int, plats ...Platform) map[Platform]int {
	out := map[Platform]int{}
	for s, v := range PlanSlots(oneGroup(shares, plats...), n, caps, mode, nil) {
		out[s.Platform] = v
	}
	return out
}

var threePlats = []Platform{PlatformAppleMusic, PlatformAmazonMusic, PlatformSpotify}

func sl(p Platform) Slot { return Slot{Group: "g", Platform: p} }

// choose is ChooseSlot in one group "g", by platform, with no limit on any
// platform.
func choose(last Platform, cand []Platform, targets, others map[Platform]int, swaps map[Platform]bool, mode string, rng *rand.Rand) (Platform, bool) {
	c := SlotChoice{Targets: map[Slot]int{}, Others: map[Slot]int{}, Swaps: map[Slot]bool{}, Mode: mode}
	if last != "" {
		c.Last = sl(last)
	}
	for _, p := range cand {
		c.Cand = append(c.Cand, sl(p))
	}
	for p, v := range targets {
		c.Targets[sl(p)] = v
	}
	for p, v := range others {
		c.Others[sl(p)] = v
	}
	for p, v := range swaps {
		c.Swaps[sl(p)] = v
	}
	s, ok := ChooseSlot(c, rng)
	return s.Platform, ok
}

func TestValidateShares(t *testing.T) {
	ok := []map[Platform]int{
		nil,
		{},
		{PlatformAppleMusic: 0, PlatformSpotify: 0},
		share631,
		{PlatformYouTube: 100},
	}
	for _, s := range ok {
		if err := ValidateShares(s); err != nil {
			t.Errorf("ValidateShares(%v) = %v, want nil", s, err)
		}
	}
	bad := map[string]map[Platform]int{
		"Tổng % phải bằng 100 (đang là 90)": {PlatformAppleMusic: 60, PlatformSpotify: 30},
		"từ 0 tới 100":                      {PlatformAppleMusic: 120, PlatformSpotify: -20},
		"Không có nền tảng":                 {"tidal": 100},
	}
	for want, s := range bad {
		if err := ValidateShares(s); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("ValidateShares(%v) = %v, want an error with %q", s, err, want)
		}
	}
}

func TestCleanShares(t *testing.T) {
	if got := CleanShares(map[Platform]int{PlatformAppleMusic: 0, PlatformSpotify: 0}); got != nil {
		t.Fatalf("all 0 must save no shares, got %v", got)
	}
	got := CleanShares(map[Platform]int{PlatformAppleMusic: 70, PlatformSpotify: 30, PlatformYouTube: 0})
	if !maps.Equal(got, map[Platform]int{PlatformAppleMusic: 70, PlatformSpotify: 30}) {
		t.Fatalf("got %v", got)
	}
}

func TestCleanGroupName(t *testing.T) {
	if got, err := CleanGroupName("  Nhóm\tA  "); err != nil || got != "Nhóm A" {
		t.Fatalf("got %q, %v", got, err)
	}
	if _, err := CleanGroupName("   "); err == nil {
		t.Fatal("an empty name must be refused")
	}
	if _, err := CleanGroupName(strings.Repeat("x", MaxGroupNameLen+1)); err == nil {
		t.Fatal("a long name must be refused")
	}
}

func TestPlanSlotsRounding(t *testing.T) {
	cases := []struct {
		n                    int
		apple, amazon, spoty int
	}{
		{10, 6, 3, 1},
		{3, 2, 1, 0}, // 1.8 / 0.9 / 0.3: the largest remainders win
		{1, 1, 0, 0},
		{0, 0, 0, 0},
		{7, 4, 2, 1}, // 4.2 / 2.1 / 0.7
	}
	for _, c := range cases {
		got := planOne(share631, ShortageShare, c.n, allCaps(c.n), threePlats...)
		if got[PlatformAppleMusic] != c.apple || got[PlatformAmazonMusic] != c.amazon || got[PlatformSpotify] != c.spoty {
			t.Errorf("%d phones: got %v, want %d/%d/%d", c.n, got, c.apple, c.amazon, c.spoty)
		}
	}
}

func TestPlanSlotsShortage(t *testing.T) {
	// Ten phones, only five of them can still play Apple Music.
	caps := allCaps(10)
	caps[PlatformAppleMusic] = 5

	share := planOne(share631, ShortageShare, 10, caps, threePlats...)
	want := map[Platform]int{PlatformAppleMusic: 5, PlatformAmazonMusic: 4, PlatformSpotify: 1}
	if !maps.Equal(share, want) {
		t.Fatalf("share: got %v, want %v", share, want)
	}

	wait := planOne(share631, ShortageWait, 10, caps, threePlats...)
	want = map[Platform]int{PlatformAppleMusic: 5, PlatformAmazonMusic: 3, PlatformSpotify: 1}
	if !maps.Equal(wait, want) {
		t.Fatalf("wait: got %v, want %v (one phone waits)", wait, want)
	}
}

func TestPlanSlotsFallsBackToSlotsWithoutShare(t *testing.T) {
	// 100% Apple, but only 2 of 4 phones can play it; the group also has
	// YouTube albums (no share): the other two play YouTube.
	caps := map[Platform]int{PlatformAppleMusic: 2, PlatformYouTube: 4}
	got := planOne(map[Platform]int{PlatformAppleMusic: 100}, ShortageShare, 4, caps, PlatformAppleMusic, PlatformYouTube)
	if got[PlatformAppleMusic] != 2 || got[PlatformYouTube] != 2 {
		t.Fatalf("got %v", got)
	}
	got = planOne(map[Platform]int{PlatformAppleMusic: 100}, ShortageWait, 4, caps, PlatformAppleMusic, PlatformYouTube)
	if got[PlatformAppleMusic] != 2 || got[PlatformYouTube] != 0 {
		t.Fatalf("wait must not use slots without a share: %v", got)
	}
}

// A share for a platform the group has no album of: share gives its phones
// to the group's other slots, wait leaves them waiting.
func TestPlanSlotsShareWithoutAlbums(t *testing.T) {
	slots := GroupSlots(AlbumGroup{ID: "g", Shares: map[Platform]int{PlatformAppleMusic: 50, PlatformSpotify: 50}},
		map[Platform]int{PlatformAppleMusic: 2})
	caps := map[Platform]int{PlatformAppleMusic: 4, PlatformSpotify: 4}
	got := PlanSlots(slots, 4, caps, ShortageShare, nil)
	if got[sl(PlatformAppleMusic)] != 4 || got[sl(PlatformSpotify)] != 0 {
		t.Fatalf("share: %v", got)
	}
	got = PlanSlots(slots, 4, caps, ShortageWait, nil)
	if got[sl(PlatformAppleMusic)] != 2 || got[sl(PlatformSpotify)] != 0 {
		t.Fatalf("wait: %v", got)
	}
}

func TestPlanSlotsSumsToPhonesWhenTheyCanPlay(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	all := []Platform{PlatformAppleMusic, PlatformAmazonMusic, PlatformSpotify, PlatformYouTube}
	for i := 0; i < 500; i++ {
		n := rng.Intn(30)
		caps := map[Platform]int{}
		capTotal := 0
		for _, p := range AllPlatforms {
			caps[p] = rng.Intn(n + 1)
			capTotal += caps[p]
		}
		if capTotal < n {
			continue
		}
		got := planOne(share631, ShortageShare, n, caps, all...)
		byPlatform := map[Platform]int{}
		sum := 0
		for _, p := range AllPlatforms {
			byPlatform[p] = got[p]
			sum += got[p]
		}
		for _, p := range AllPlatforms {
			if byPlatform[p] > caps[p] {
				t.Fatalf("n=%d caps=%v: %s over its cap: %v", n, caps, p, got)
			}
		}
		if sum != n {
			t.Fatalf("n=%d caps=%v: targets add up to %d: %v", n, caps, sum, got)
		}
	}
}

// Drawn at random, the seats left after the floors go to each slot in
// proportion on average, even slots below one phone.
func TestPlanSlotsRandomSeatsOnAverage(t *testing.T) {
	rng := rand.New(rand.NewSource(9))
	slots := oneGroup(share631, threePlats...)
	sum := map[Platform]int{}
	const draws = 20000
	for i := 0; i < draws; i++ {
		got := PlanSlots(slots, 3, allCaps(3), ShortageShare, rng)
		total := 0
		for s, v := range got {
			sum[s.Platform] += v
			total += v
		}
		if total != 3 {
			t.Fatalf("draw %d: %v adds up to %d", i, got, total)
		}
	}
	// 3 phones at 60/30/10: 1.8, 0.9 and 0.3 phones on average.
	for p, want := range map[Platform]float64{PlatformAppleMusic: 1.8, PlatformAmazonMusic: 0.9, PlatformSpotify: 0.3} {
		if got := float64(sum[p]) / draws; got < want-0.03 || got > want+0.03 {
			t.Errorf("%s: %.3f phones on average, want %.1f", p, got, want)
		}
	}
}

// Groups get phones by their number of albums, then by their shares.
func TestPlanSlotsTwoGroups(t *testing.T) {
	a := GroupSlots(AlbumGroup{ID: "A", Shares: map[Platform]int{PlatformAppleMusic: 60, PlatformSpotify: 40}},
		map[Platform]int{PlatformAppleMusic: 6, PlatformSpotify: 4})
	b := GroupSlots(AlbumGroup{ID: "B"}, map[Platform]int{PlatformSpotify: 5})
	slots := append(a, b...)
	if len(slots) != 3 || slots[0].Weight != 600 || slots[1].Weight != 400 || slots[2].Weight != 500 {
		t.Fatalf("weights: %+v", slots)
	}
	aApple, aSpot, bSpot := Slot{"A", PlatformAppleMusic}, Slot{"A", PlatformSpotify}, Slot{"B", PlatformSpotify}
	caps := map[Platform]int{PlatformAppleMusic: 15, PlatformSpotify: 15}
	got := PlanSlots(slots, 15, caps, ShortageShare, nil)
	if got[aApple] != 6 || got[aSpot] != 4 || got[bSpot] != 5 {
		t.Fatalf("15 phones: %v, want 6/4/5", got)
	}
	// Only 4 phones can still play Apple Music.
	caps[PlatformAppleMusic] = 4
	got = PlanSlots(slots, 15, caps, ShortageShare, nil)
	if got[aApple] != 4 || got[aSpot] != 5 || got[bSpot] != 6 {
		t.Fatalf("share: %v, want 4/5/6", got)
	}
	got = PlanSlots(slots, 15, caps, ShortageWait, nil)
	if got[aApple] != 4 || got[aSpot] != 4 || got[bSpot] != 5 {
		t.Fatalf("wait: %v, want 4/4/5 (two phones wait)", got)
	}
	// Spotify is shared by both groups: their Spotify slots together stay
	// within the phones that can play it.
	caps = map[Platform]int{PlatformAppleMusic: 15, PlatformSpotify: 6}
	got = PlanSlots(slots, 15, caps, ShortageWait, nil)
	if got[aSpot]+got[bSpot] != 6 {
		t.Fatalf("Spotify slots %v over the 6 phones that can play it", got)
	}
}

func TestChoosePlatform(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	cand := []Platform{PlatformAppleMusic, PlatformAmazonMusic, PlatformSpotify}
	targets := map[Platform]int{PlatformAppleMusic: 6, PlatformAmazonMusic: 3, PlatformSpotify: 1}

	// Balanced: the phone that just played Apple moves elsewhere.
	others := map[Platform]int{PlatformAppleMusic: 5, PlatformAmazonMusic: 3, PlatformSpotify: 1}
	for i := 0; i < 50; i++ {
		p, ok := choose(PlatformAppleMusic, cand, targets, others, anySwap, ShortageShare, rng)
		if !ok || p == PlatformAppleMusic {
			t.Fatalf("balanced: got %q %v, want a move off Apple", p, ok)
		}
	}

	// One phone too many on Amazon, one short on Apple: a phone leaving
	// Amazon goes to Apple.
	others = map[Platform]int{PlatformAppleMusic: 5, PlatformAmazonMusic: 3, PlatformSpotify: 1}
	if p, ok := choose(PlatformAmazonMusic, cand, targets, others, anySwap, ShortageShare, rng); !ok || p != PlatformAppleMusic {
		t.Fatalf("short of Apple: got %q %v", p, ok)
	}

	// Only the platform it was on is short: it stays.
	others = map[Platform]int{PlatformAppleMusic: 5, PlatformAmazonMusic: 4, PlatformSpotify: 1}
	if p, ok := choose(PlatformAppleMusic, cand, targets, others, anySwap, ShortageShare, rng); !ok || p != PlatformAppleMusic {
		t.Fatalf("only Apple short: got %q %v", p, ok)
	}

	// A new phone (no last album) goes where a phone is missing.
	others = map[Platform]int{PlatformAppleMusic: 6, PlatformAmazonMusic: 2, PlatformSpotify: 1}
	if p, ok := choose("", cand, targets, others, anySwap, ShortageShare, rng); !ok || p != PlatformAmazonMusic {
		t.Fatalf("new phone: got %q %v", p, ok)
	}

	// It cannot play the platform that is short: share takes the least
	// over, wait waits.
	others = map[Platform]int{PlatformAppleMusic: 6, PlatformAmazonMusic: 3, PlatformSpotify: 0}
	onlyAppleAmazon := []Platform{PlatformAppleMusic, PlatformAmazonMusic}
	if p, ok := choose("", onlyAppleAmazon, targets, others, anySwap, ShortageShare, rng); !ok || p == PlatformSpotify {
		t.Fatalf("share: got %q %v", p, ok)
	}
	if p, ok := choose("", onlyAppleAmazon, targets, others, anySwap, ShortageWait, rng); ok {
		t.Fatalf("wait: got %q, want to wait", p)
	}

	if _, ok := choose("", nil, targets, others, anySwap, ShortageShare, rng); ok {
		t.Fatal("no platform to play: must wait")
	}

	// Balanced, but no phone on another platform can play Apple Music: the
	// phone on it stays, or Apple Music would be short for a whole album.
	others = map[Platform]int{PlatformAppleMusic: 5, PlatformAmazonMusic: 3, PlatformSpotify: 1}
	if p, ok := choose(PlatformAppleMusic, cand, targets, others, map[Platform]bool{}, ShortageShare, rng); !ok || p != PlatformAppleMusic {
		t.Fatalf("no swap partner: got %q %v, want to stay on Apple", p, ok)
	}

	// Every place taken and the phone on no album: no room for it. It
	// waits with ShortageWait instead of taking a place as if rotating.
	full := map[Platform]int{PlatformAppleMusic: 6, PlatformAmazonMusic: 3, PlatformSpotify: 1}
	if p, ok := choose("", cand, targets, full, anySwap, ShortageWait, rng); ok {
		t.Fatalf("all full, wait: got %q", p)
	}
	if _, ok := choose("", cand, targets, full, anySwap, ShortageShare, rng); !ok {
		t.Fatal("all full, share: must still play")
	}
}

// A phone that can play a platform few phones can play fills it first.
func TestChooseSlotFillsScarcePlatformFirst(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	// Three phones at 50/50; only this one can play Apple Music.
	c := SlotChoice{
		Cand:    []Slot{sl(PlatformAppleMusic), sl(PlatformSpotify)},
		Targets: map[Slot]int{sl(PlatformAppleMusic): 1, sl(PlatformSpotify): 1},
		Others:  map[Slot]int{},
		Slack:   map[Platform]int{PlatformAppleMusic: 0},
		Mode:    ShortageWait,
	}
	for i := 0; i < 50; i++ {
		if s, ok := ChooseSlot(c, rng); !ok || s.Platform != PlatformAppleMusic {
			t.Fatalf("got %v %v, want Apple Music", s, ok)
		}
	}
	// Coming off Apple Music with both slots short, it goes back to it.
	c.Last = sl(PlatformAppleMusic)
	if s, ok := ChooseSlot(c, rng); !ok || s.Platform != PlatformAppleMusic {
		t.Fatalf("from Apple: got %v %v", s, ok)
	}
}

// Phones finishing albums one after another across two groups: each slot
// stays within one phone of its target, and phones move between groups.
func TestChooseSlotRotatesWithinOne(t *testing.T) {
	rng := rand.New(rand.NewSource(3))
	slots := append(
		GroupSlots(AlbumGroup{ID: "A", Shares: map[Platform]int{PlatformAppleMusic: 60, PlatformSpotify: 40}},
			map[Platform]int{PlatformAppleMusic: 6, PlatformSpotify: 4}),
		GroupSlots(AlbumGroup{ID: "B"}, map[Platform]int{PlatformSpotify: 3, PlatformAmazonMusic: 2})...)
	targets := PlanSlots(slots, 15, map[Platform]int{PlatformAppleMusic: 15, PlatformSpotify: 15, PlatformAmazonMusic: 15}, ShortageShare, nil)
	var cand []Slot
	for _, s := range slots {
		cand = append(cand, s.Slot)
	}
	swaps := map[Slot]bool{}
	for _, s := range cand {
		swaps[s] = true
	}
	on := make([]Slot, 15)
	held := map[Slot]int{}
	for i := range on {
		s, ok := ChooseSlot(SlotChoice{Cand: cand, Targets: targets, Others: maps.Clone(held), Swaps: swaps, Mode: ShortageShare}, rng)
		if !ok {
			t.Fatal("start: no slot")
		}
		on[i] = s
		held[s]++
	}
	if !maps.Equal(held, targets) {
		t.Fatalf("start: %v, want %v", held, targets)
	}
	groupMoves := 0
	for round := 0; round < 2000; round++ {
		i := rng.Intn(len(on))
		last := on[i]
		held[last]--
		s, ok := ChooseSlot(SlotChoice{Last: last, Cand: cand, Targets: targets, Others: held, Swaps: swaps, Mode: ShortageShare}, rng)
		if !ok {
			t.Fatal("no slot")
		}
		if s.Group != last.Group {
			groupMoves++
		}
		on[i] = s
		held[s]++
		for _, c := range cand {
			if d := held[c] - targets[c]; d > 1 || d < -1 {
				t.Fatalf("round %d: %v has %d phones for a target of %d (%v)", round, c, held[c], targets[c], held)
			}
		}
	}
	if groupMoves < 300 {
		t.Fatalf("only %d moves between groups in 2000 albums", groupMoves)
	}
}
