package store_test

import (
	"path/filepath"
	"testing"
	"time"

	"music-orchestrator-be/internal/config"
	"music-orchestrator-be/internal/models"
	"music-orchestrator-be/internal/store"
)

// Answers count only for the current ping and never step back; a restart
// forgets the ping, since no phone still shows it.
func TestIdentifyState(t *testing.T) {
	cfg := &config.Config{DefaultDeviceTok: "tok", DefaultAdminUser: "admin", DefaultAdminPass: "admin123",
		DataFile: filepath.Join(t.TempDir(), "state.json")}
	st, err := store.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	st.UpsertDevice("ip1", "iPhone", "iOS 17", "")
	now := time.Now()
	state := func() (string, string) {
		d, _ := st.GetDevice("ip1")
		return d.IdentifyPingID, d.IdentifyState
	}

	for _, step := range []struct {
		ping, state string
		want        bool
	}{
		{"a", models.IdentifyShown, false}, // no ping sent yet
		{"a", models.IdentifySent, true},
		{"a", models.IdentifyShown, true},
		{"b", models.IdentifyShown, false}, // not the current ping
		{"a", "loud", false},
		{"", models.IdentifySent, false},
		{"a", models.IdentifySeen, true},
		{"a", models.IdentifyShown, false}, // late "shown" after "seen"
	} {
		if got := st.SetIdentifyState("ip1", step.ping, step.state, now); got != step.want {
			t.Fatalf("SetIdentifyState(%q, %q) = %v, want %v", step.ping, step.state, got, step.want)
		}
	}
	if ping, s := state(); ping != "a" || s != models.IdentifySeen {
		t.Fatalf("state = %q/%q, want a/seen", ping, s)
	}
	if st.SetIdentifyState("gone", "a", models.IdentifySent, now) {
		t.Fatalf("unknown phone reported recorded")
	}

	st.ClearIdentify("ip1", "b") // not the current ping: nothing changes
	if ping, s := state(); ping != "a" || s != models.IdentifySeen {
		t.Fatalf("clearing another ping changed the state to %q/%q", ping, s)
	}
	st.SetIdentifyState("ip1", "b", models.IdentifySent, now)
	st.ClearIdentify("ip1", "b")
	if ping, s := state(); ping != "" || s != "" {
		t.Fatalf("after clear: %q/%q", ping, s)
	}

	st.SetIdentifyState("ip1", "c", models.IdentifySent, now)
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	again, err := store.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = again.Close() })
	if d, _ := again.GetDevice("ip1"); d.IdentifyPingID != "" || d.IdentifyState != "" || !d.IdentifyAt.IsZero() {
		t.Fatalf("restart kept the ping: %q/%q at %v", d.IdentifyPingID, d.IdentifyState, d.IdentifyAt)
	}
}
