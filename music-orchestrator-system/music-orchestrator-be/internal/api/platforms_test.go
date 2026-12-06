package api

import (
	"net/http"
	"strings"
	"testing"

	"music-orchestrator-be/internal/models"
)

func TestUpdateDevicePlatforms(t *testing.T) {
	h, st := newCatalogHandler(t)
	st.UpsertDevice("ip1", "iPhone", "iOS 17", "")
	st.SetDeviceDisplayName("ip1", "Máy 01")

	code, out := putDevice(t, h, "ip1", `{"platforms":{"spotify":false,"youtube":false}}`)
	off, _ := out["disabled_platforms"].([]any)
	if code != http.StatusOK || len(off) != 2 || off[0] != "spotify" || off[1] != "youtube" {
		t.Fatalf("turn off: %d %v", code, out)
	}
	if out["display_name"] != "Máy 01" {
		t.Fatalf("a platform change must keep the name: %v", out)
	}
	var logged string
	for _, l := range st.ListTelemetry(0) {
		if l.Action == "PLATFORMS_CHANGED" && l.DeviceID == "ip1" {
			logged = l.Message
		}
	}
	if !strings.Contains(logged, "Apple Music, Amazon Music") || !strings.Contains(logged, "Đã tắt: Spotify, YouTube") {
		t.Fatalf("log entry: %q", logged)
	}

	// A rename keeps the platforms.
	if code, out := putDevice(t, h, "ip1", `{"display_name":"Máy 02"}`); code != http.StatusOK || len(out["disabled_platforms"].([]any)) != 2 {
		t.Fatalf("rename: %d %v", code, out)
	}

	for body, want := range map[string]int{
		`{"platforms":{"apple_music":false,"amazon_music":false}}`: http.StatusBadRequest, // none left on
		`{"platforms":{"tidal":false}}`:                            http.StatusBadRequest,
		`{"platforms":{}}`:                                         http.StatusBadRequest,
		`{"platforms":{"spotify":"off"}}`:                          http.StatusBadRequest,
	} {
		if code, out := putDevice(t, h, "ip1", body); code != want {
			t.Errorf("PUT %s -> %d %v, want %d", body, code, out, want)
		}
	}
	if dev, _ := st.GetDevice("ip1"); len(dev.DisabledPlatforms) != 2 || dev.DisplayName != "Máy 02" {
		t.Fatalf("a refused change saved something: %+v", dev)
	}
	// A refused platform change saves no name either.
	if code, _ := putDevice(t, h, "ip1", `{"display_name":"X","platforms":{"apple_music":false,"amazon_music":false}}`); code != http.StatusBadRequest {
		t.Fatalf("refused change -> %d", code)
	}
	if dev, _ := st.GetDevice("ip1"); dev.DisplayName != "Máy 02" {
		t.Fatalf("name saved by a refused request: %q", dev.DisplayName)
	}

	if code, _ := putDevice(t, h, "gone", `{"platforms":{"spotify":false}}`); code != http.StatusNotFound {
		t.Fatalf("unknown phone -> %d, want 404", code)
	}

	// Back on: the field leaves the JSON.
	code, out = putDevice(t, h, "ip1", `{"platforms":{"spotify":true,"youtube":true}}`)
	if _, has := out["disabled_platforms"]; code != http.StatusOK || has {
		t.Fatalf("all on: %d %v", code, out)
	}
	if dev, _ := st.GetDevice("ip1"); !dev.PlatformOn(models.PlatformSpotify) {
		t.Fatal("Spotify still off")
	}
}
