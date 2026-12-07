package store_test

import (
	"testing"
	"time"

	"music-orchestrator-be/internal/models"
)

func TestListensCountPerDay(t *testing.T) {
	st := newStore(t)
	day1 := time.Date(2026, 12, 7, 23, 59, 0, 0, time.Local)
	st.AddListen(models.PlatformAppleMusic, day1)
	st.AddListen(models.PlatformAppleMusic, day1)
	st.AddListen(models.PlatformSpotify, day1)
	got := st.ListensOn(day1)
	if got.Total != 3 || got.ByPlatform[models.PlatformAppleMusic] != 2 || got.Day != "2026-12-07" {
		t.Fatalf("day 1: %+v", got)
	}
	day2 := day1.Add(2 * time.Minute)
	if got := st.ListensOn(day2); got.Total != 0 {
		t.Fatalf("a new day must start from zero, got %+v", got)
	}
	st.AddListen(models.PlatformYouTube, day2)
	if got := st.ListensOn(day2); got.Total != 1 || got.ByPlatform[models.PlatformYouTube] != 1 {
		t.Fatalf("day 2: %+v", got)
	}
}
