package models

import (
	"strings"
	"testing"
)

func TestCleanDisplayName(t *testing.T) {
	for in, want := range map[string]string{
		"  Máy 01  ":            "Máy 01",
		"Máy\t01\n- Kệ  A":      "Máy 01 - Kệ A",
		"   ":                   "",
		"":                      "",
		"iPhone\u0000 của Tuấn": "iPhone của Tuấn",
	} {
		got, err := CleanDisplayName(in)
		if err != nil || got != want {
			t.Errorf("CleanDisplayName(%q) = %q, %v; want %q", in, got, err, want)
		}
	}

	// The limit counts characters, not bytes: 60 Vietnamese letters fit.
	if _, err := CleanDisplayName(strings.Repeat("ạ", MaxDisplayNameLen)); err != nil {
		t.Errorf("%d characters refused: %v", MaxDisplayNameLen, err)
	}
	if _, err := CleanDisplayName(strings.Repeat("ạ", MaxDisplayNameLen+1)); err == nil {
		t.Errorf("%d characters accepted", MaxDisplayNameLen+1)
	}
}

func TestDeviceLabel(t *testing.T) {
	d := Device{ID: "abc", Name: " iPhone "}
	if got := d.Label(); got != "iPhone" {
		t.Fatalf("no display name: Label() = %q, want the iPhone's name", got)
	}
	d.DisplayName = "Máy 01"
	if got := d.Label(); got != "Máy 01" {
		t.Fatalf("Label() = %q, want the display name", got)
	}
	if got := (&Device{ID: "abc"}).Label(); got != "" {
		t.Fatalf("unnamed phone: Label() = %q, want \"\"", got)
	}
}
