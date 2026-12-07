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

func TestPlanTargetsRounding(t *testing.T) {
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
		got := PlanTargets(share631, ShortageShare, c.n, allCaps(c.n))
		if got[PlatformAppleMusic] != c.apple || got[PlatformAmazonMusic] != c.amazon || got[PlatformSpotify] != c.spoty {
			t.Errorf("%d phones: got %v, want %d/%d/%d", c.n, got, c.apple, c.amazon, c.spoty)
		}
	}
}

func TestPlanTargetsShortage(t *testing.T) {
	// Ten phones, only five of them can still play Apple Music.
	caps := allCaps(10)
	caps[PlatformAppleMusic] = 5

	share := PlanTargets(share631, ShortageShare, 10, caps)
	want := map[Platform]int{PlatformAppleMusic: 5, PlatformAmazonMusic: 4, PlatformSpotify: 1, PlatformYouTube: 0}
	if !maps.Equal(share, want) {
		t.Fatalf("share: got %v, want %v", share, want)
	}

	wait := PlanTargets(share631, ShortageWait, 10, caps)
	want = map[Platform]int{PlatformAppleMusic: 5, PlatformAmazonMusic: 3, PlatformSpotify: 1, PlatformYouTube: 0}
	if !maps.Equal(wait, want) {
		t.Fatalf("wait: got %v, want %v (one phone waits)", wait, want)
	}
}

func TestPlanTargetsFallsBackToPlatformsWithoutShare(t *testing.T) {
	// 100% Apple, but only 2 of 4 phones can play it; the group also has
	// YouTube albums (no share): the other two play YouTube.
	caps := map[Platform]int{PlatformAppleMusic: 2, PlatformYouTube: 4}
	got := PlanTargets(map[Platform]int{PlatformAppleMusic: 100}, ShortageShare, 4, caps)
	if got[PlatformAppleMusic] != 2 || got[PlatformYouTube] != 2 {
		t.Fatalf("got %v", got)
	}
	got = PlanTargets(map[Platform]int{PlatformAppleMusic: 100}, ShortageWait, 4, caps)
	if got[PlatformAppleMusic] != 2 || got[PlatformYouTube] != 0 {
		t.Fatalf("wait must not use platforms without a share: %v", got)
	}
}

func TestPlanTargetsSumsToPhonesWhenTheyCanPlay(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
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
		got := PlanTargets(share631, ShortageShare, n, caps)
		sum := 0
		for _, p := range AllPlatforms {
			if got[p] > caps[p] {
				t.Fatalf("n=%d caps=%v: %s over its cap: %v", n, caps, p, got)
			}
			sum += got[p]
		}
		if sum != n {
			t.Fatalf("n=%d caps=%v: targets add up to %d: %v", n, caps, sum, got)
		}
	}
}

// choose is ChoosePlatform with no limit on any platform (every phone can
// play every platform).
func choose(last Platform, cand []Platform, targets, others map[Platform]int, swaps map[Platform]bool, mode string, rng *rand.Rand) (Platform, bool) {
	return ChoosePlatform(ShareChoice{Last: last, Cand: cand, Targets: targets, Others: others, Swaps: swaps, Mode: mode}, rng)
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
func TestChoosePlatformFillsScarcePlatformFirst(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	// Three phones at 50/50; only this one can play Apple Music.
	c := ShareChoice{
		Cand:    []Platform{PlatformAppleMusic, PlatformSpotify},
		Targets: map[Platform]int{PlatformAppleMusic: 1, PlatformSpotify: 1},
		Others:  map[Platform]int{},
		Caps:    map[Platform]int{PlatformAppleMusic: 1, PlatformSpotify: 3},
		Phones:  3,
		Mode:    ShortageWait,
	}
	for i := 0; i < 50; i++ {
		if p, ok := ChoosePlatform(c, rng); !ok || p != PlatformAppleMusic {
			t.Fatalf("got %q %v, want Apple Music", p, ok)
		}
	}
	// Coming off Apple Music with both platforms short, it goes back to it.
	c.Last = PlatformAppleMusic
	if p, ok := ChoosePlatform(c, rng); !ok || p != PlatformAppleMusic {
		t.Fatalf("from Apple: got %q %v", p, ok)
	}
}

// Phones finishing albums one after another, each choosing again: the count
// on each platform stays within one phone of its target, and phones do move
// between platforms.
func TestChoosePlatformRotatesWithinOne(t *testing.T) {
	rng := rand.New(rand.NewSource(3))
	targets := PlanTargets(share631, ShortageShare, 10, allCaps(10))
	cand := []Platform{PlatformAppleMusic, PlatformAmazonMusic, PlatformSpotify}
	on := make([]Platform, 10)
	held := map[Platform]int{}
	for i := range on {
		others := maps.Clone(held)
		p, ok := choose("", cand, targets, others, anySwap, ShortageShare, rng)
		if !ok {
			t.Fatal("start: no platform")
		}
		on[i] = p
		held[p]++
	}
	if !maps.Equal(held, map[Platform]int{PlatformAppleMusic: 6, PlatformAmazonMusic: 3, PlatformSpotify: 1}) {
		t.Fatalf("start: %v", held)
	}
	moves := 0
	for round := 0; round < 2000; round++ {
		i := rng.Intn(len(on))
		last := on[i]
		held[last]--
		p, ok := choose(last, cand, targets, held, anySwap, ShortageShare, rng)
		if !ok {
			t.Fatal("no platform")
		}
		if p != last {
			moves++
		}
		on[i] = p
		held[p]++
		for _, q := range cand {
			if d := held[q] - targets[q]; d > 1 || d < -1 {
				t.Fatalf("round %d: %s has %d phones for a target of %d (%v)", round, q, held[q], targets[q], held)
			}
		}
	}
	if moves < 500 {
		t.Fatalf("only %d moves in 2000 albums: phones do not rotate", moves)
	}
}
