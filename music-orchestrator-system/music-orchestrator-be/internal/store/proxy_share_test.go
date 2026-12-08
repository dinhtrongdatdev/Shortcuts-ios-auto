package store_test

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	"music-orchestrator-be/internal/config"
	"music-orchestrator-be/internal/models"
	"music-orchestrator-be/internal/store"
)

func newProxyStore(t *testing.T) *store.Store {
	t.Helper()
	cfg := &config.Config{DefaultDeviceTok: "tok", DefaultAdminUser: "admin", DefaultAdminPass: "admin123",
		DataFile: filepath.Join(t.TempDir(), "state.json")}
	st, err := store.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	for _, id := range []string{"a", "b", "c"} {
		st.UpsertDevice(id, "iPhone "+id, "iOS 17", "")
	}
	st.UpsertProxies([]models.ProxyEndpoint{
		{ID: "p1", Name: "p1", Host: "10.0.0.1", Port: 1080, Status: models.ProxyStatusLive},
		{ID: "p2", Name: "p2", Host: "10.0.0.2", Port: 1080, Status: models.ProxyStatusLive},
	})
	return st
}

func proxyUsers(t *testing.T, st *store.Store, id string) []string {
	t.Helper()
	p, ok := st.GetProxy(id)
	if !ok {
		t.Fatalf("proxy %s missing", id)
	}
	return p.AssignedDeviceIDs
}

// One proxy serves several phones; putting a phone on it leaves the others.
func TestProxyServesManyDevices(t *testing.T) {
	st := newProxyStore(t)
	if err := st.AssignDeviceProxy("a", "p1"); err != nil {
		t.Fatal(err)
	}
	if err := st.AssignDeviceProxy("b", "p1"); err != nil {
		t.Fatal(err)
	}
	if got := proxyUsers(t, st, "p1"); !slices.Equal(got, []string{"a", "b"}) {
		t.Fatalf("p1 users = %v, want [a b]", got)
	}
	if got := len(st.AssignedProxies()); got != 1 {
		t.Fatalf("AssignedProxies = %d proxies, want 1", got)
	}
	// Both phones show the proxy's health.
	st.UpdateProxyHealth("p1", models.ProxyStatusLive, "1.2.3.4", "", 50, time.Now())
	for _, id := range []string{"a", "b"} {
		dev, _ := st.GetDevice(id)
		if dev.ProxyExitIP != "1.2.3.4" {
			t.Fatalf("device %s exit IP = %q, want 1.2.3.4", id, dev.ProxyExitIP)
		}
	}
}

// SetProxyDevices sets the exact list: new phones move on (even from another
// proxy), phones left out come off, and phones already on it are untouched.
func TestSetProxyDevices(t *testing.T) {
	st := newProxyStore(t)
	_ = st.AssignDeviceProxy("a", "p1")
	_ = st.AssignDeviceProxy("c", "p2")
	st.SetDeviceTunnelStatus("a", "connected", "1.2.3.4", time.Now())

	assigned, released, err := st.SetProxyDevices("p1", []string{"a", "c", "c"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(assigned, []string{"c"}) || len(released) != 0 {
		t.Fatalf("assigned=%v released=%v, want [c] []", assigned, released)
	}
	if got := proxyUsers(t, st, "p1"); !slices.Equal(got, []string{"a", "c"}) {
		t.Fatalf("p1 users = %v, want [a c]", got)
	}
	if got := proxyUsers(t, st, "p2"); len(got) != 0 {
		t.Fatalf("p2 users = %v, want none", got)
	}
	if dev, _ := st.GetDevice("a"); dev.TunnelState != "connected" {
		t.Fatalf("device a lost its tunnel state: %+v", dev)
	}

	assigned, released, err = st.SetProxyDevices("p1", []string{"c"})
	if err != nil {
		t.Fatal(err)
	}
	if len(assigned) != 0 || !slices.Equal(released, []string{"a"}) {
		t.Fatalf("assigned=%v released=%v, want [] [a]", assigned, released)
	}
	if dev, _ := st.GetDevice("a"); dev.ProxyID != "" || dev.TunnelState != "" {
		t.Fatalf("device a still on a proxy: %+v", dev)
	}

	if _, _, err := st.SetProxyDevices("p1", []string{"c", "nope"}); err == nil {
		t.Fatal("unknown device accepted")
	}
	if got := proxyUsers(t, st, "p1"); !slices.Equal(got, []string{"c"}) {
		t.Fatalf("failed call changed p1 users to %v", got)
	}
}

func TestSetProxyDevicesDeadProxy(t *testing.T) {
	st := newProxyStore(t)
	_ = st.AssignDeviceProxy("a", "p1")
	st.UpdateProxyHealth("p1", models.ProxyStatusDead, "", "timeout", 0, time.Now())

	if _, _, err := st.SetProxyDevices("p1", []string{"a", "b"}); err != store.ErrProxyDead {
		t.Fatalf("err = %v, want ErrProxyDead", err)
	}
	// Taking phones off a dead proxy still works.
	_, released, err := st.SetProxyDevices("p1", nil)
	if err != nil || !slices.Equal(released, []string{"a"}) {
		t.Fatalf("released=%v err=%v, want [a] nil", released, err)
	}
}

func TestDeleteProxyReleasesAllDevices(t *testing.T) {
	st := newProxyStore(t)
	_ = st.AssignDeviceProxy("a", "p1")
	_ = st.AssignDeviceProxy("b", "p1")

	released, err := st.DeleteProxy("p1")
	if err != nil || !slices.Equal(released, []string{"a", "b"}) {
		t.Fatalf("released=%v err=%v, want [a b] nil", released, err)
	}
	for _, id := range []string{"a", "b"} {
		if dev, _ := st.GetDevice(id); dev.ProxyID != "" {
			t.Fatalf("device %s still on proxy %s", id, dev.ProxyID)
		}
	}
	if _, err := st.DeleteProxy("p1"); err != store.ErrProxyNotFound {
		t.Fatalf("second delete err = %v, want ErrProxyNotFound", err)
	}
}
