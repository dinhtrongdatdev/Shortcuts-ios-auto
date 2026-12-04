package alert

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"music-orchestrator-be/internal/config"
	"music-orchestrator-be/internal/models"
	"music-orchestrator-be/internal/store"
)

type recorder struct {
	mu   sync.Mutex
	sent []Payload
	fail int // fail this many calls first
}

func (r *recorder) post(_ context.Context, _ Target, p Payload) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.fail > 0 {
		r.fail--
		return errors.New("boom")
	}
	r.sent = append(r.sent, p)
	return nil
}

func (r *recorder) events() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, p := range r.sent {
		out = append(out, p.Event+":"+p.DeviceID)
	}
	return out
}

func setup(t *testing.T) (*store.Store, *Monitor, *recorder) {
	t.Helper()
	st, err := store.New(&config.Config{
		DefaultDeviceTok: "tok", DefaultAdminUser: "admin", DefaultAdminPass: "admin123",
		DataFile: filepath.Join(t.TempDir(), "state.json"),
	})
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	st.UpdateSettings(func(s *models.SystemSettings) {
		s.AlertEnabled, s.AlertWebhookURL, s.AlertOfflineAfterSec, s.AlertOnRecovery = true, "https://n8n.example/webhook/x", 60, true
	})
	rec := &recorder{}
	m := NewMonitor(st)
	m.post = rec.post
	m.retryAfter = time.Millisecond
	return st, m, rec
}

func TestMonitorOfflineThenRecovery(t *testing.T) {
	st, m, rec := setup(t)
	ctx := context.Background()
	st.UpsertDevice("ip1", "iPhone Tuấn", "iOS-18", "192.168.1.23:51234")
	st.SetDeviceOnline("ip1", true)
	m.check(ctx, time.Now())

	st.SetDeviceOnline("ip1", false)
	dev, _ := st.GetDevice("ip1")
	dropped := dev.OfflineSince

	m.check(ctx, dropped.Add(30*time.Second)) // under the 60s threshold
	m.wait()
	if len(rec.events()) != 0 {
		t.Fatalf("alerted before the threshold: %v", rec.events())
	}

	m.check(ctx, dropped.Add(95*time.Second))
	m.check(ctx, dropped.Add(200*time.Second)) // still offline: no repeat
	m.wait()
	if got := rec.events(); len(got) != 1 || got[0] != "device_offline:ip1" {
		t.Fatalf("want one offline alert, got %v", got)
	}
	p := rec.sent[0]
	if p.RemoteIP != "192.168.1.23" || p.OfflineSeconds != 95 ||
		!strings.Contains(p.Text, "iPhone Tuấn") || !strings.Contains(p.Text, "1 phút 35 giây") {
		t.Fatalf("offline payload: %+v", p)
	}

	st.SetDeviceOnline("ip1", true)
	m.check(ctx, time.Now())
	m.wait()
	if got := rec.events(); len(got) != 2 || got[1] != "device_online:ip1" {
		t.Fatalf("want a recovery alert, got %v", got)
	}
	if !strings.Contains(rec.sent[1].Text, "đã kết nối lại") {
		t.Fatalf("recovery text: %q", rec.sent[1].Text)
	}
}

func TestMonitorQuietCases(t *testing.T) {
	st, _, rec := setup(t)
	ctx := context.Background()

	// A phone that dropped before the server (re)started is not reported.
	st.UpsertDevice("old", "iPhone cũ", "iOS", "")
	st.SetDeviceOnline("old", false)
	dev, _ := st.GetDevice("old")
	time.Sleep(2 * time.Millisecond) // Windows clocks are coarse
	m := NewMonitor(st)              // starts after that drop
	m.post = rec.post
	m.check(ctx, dev.OfflineSince.Add(time.Hour))

	// Alerts turned off: nothing is sent either.
	st.UpsertDevice("ip2", "", "iOS", "")
	st.SetDeviceOnline("ip2", true)
	m.check(ctx, time.Now())
	st.UpdateSettings(func(s *models.SystemSettings) { s.AlertEnabled = false })
	st.SetDeviceOnline("ip2", false)
	dev, _ = st.GetDevice("ip2")
	m.check(ctx, dev.OfflineSince.Add(time.Hour))
	m.wait()
	if got := rec.events(); len(got) != 0 {
		t.Fatalf("expected no alerts, got %v", got)
	}
}

// A phone online for only a few seconds, between two checks, is still
// reported when it drops (this was missed in the first end-to-end run).
func TestMonitorBriefConnection(t *testing.T) {
	st, m, rec := setup(t)
	ctx := context.Background()
	st.UpsertDevice("ip1", "", "iOS", "")
	st.SetDeviceOnline("ip1", true)
	st.SetDeviceOnline("ip1", false) // no check ran while it was online
	dev, _ := st.GetDevice("ip1")
	m.check(ctx, dev.OfflineSince.Add(61*time.Second))
	m.wait()
	if got := rec.events(); len(got) != 1 || got[0] != "device_offline:ip1" {
		t.Fatalf("brief connection not reported: %v", got)
	}
}

// After an alert, the phone comes back and drops again between two checks:
// report the recovery of the first outage, then the second outage.
func TestMonitorFlapBetweenChecks(t *testing.T) {
	st, m, rec := setup(t)
	ctx := context.Background()
	st.UpsertDevice("ip1", "", "iOS", "")
	st.SetDeviceOnline("ip1", true)
	st.SetDeviceOnline("ip1", false)
	first, _ := st.GetDevice("ip1")
	m.check(ctx, first.OfflineSince.Add(61*time.Second))

	time.Sleep(2 * time.Millisecond) // the second drop gets a later time
	st.SetDeviceOnline("ip1", true)
	st.SetDeviceOnline("ip1", false)
	second, _ := st.GetDevice("ip1")
	m.check(ctx, second.OfflineSince.Add(time.Second))
	m.check(ctx, second.OfflineSince.Add(61*time.Second))
	m.wait()
	want := []string{"device_offline:ip1", "device_online:ip1", "device_offline:ip1"}
	if got := rec.events(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestMonitorRetriesAndLogs(t *testing.T) {
	st, m, rec := setup(t)
	ctx := context.Background()
	rec.fail = 1 // first try fails, the retry succeeds
	st.UpsertDevice("ip1", "", "iOS", "")
	st.SetDeviceOnline("ip1", true)
	m.check(ctx, time.Now())
	st.SetDeviceOnline("ip1", false)
	dev, _ := st.GetDevice("ip1")
	m.check(ctx, dev.OfflineSince.Add(2*time.Minute))
	m.wait()
	if len(rec.events()) != 1 {
		t.Fatalf("retry should have delivered the alert: %v", rec.events())
	}
	found := false
	for _, l := range st.ListTelemetry(0) {
		if l.Action == "ALERT_SENT" && l.DeviceID == "ip1" {
			found = true
		}
	}
	if !found {
		t.Fatalf("ALERT_SENT not logged")
	}
}

func TestPostSendsJSONAndReportsErrors(t *testing.T) {
	var got Payload
	var gotSecret string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotSecret = r.Header.Get("X-Webhook-Secret")
		if r.URL.Path == "/fail" {
			http.Error(w, "workflow not active", http.StatusNotFound)
			return
		}
		if ct := r.Header.Get("Content-Type"); ct != "application/json" {
			t.Errorf("content-type %q", ct)
		}
		_ = json.NewDecoder(r.Body).Decode(&got)
	}))
	defer srv.Close()

	if err := Post(context.Background(), Target{URL: srv.URL + "/ok", Secret: "s3cret", GroupID: "123456"}, TestPayload(time.Now())); err != nil {
		t.Fatalf("post: %v", err)
	}
	if got.Event != EventTest || !strings.Contains(got.Text, "tin nhắn thử") || got.ZaloGroupID != "123456" {
		t.Fatalf("received %+v", got)
	}
	if gotSecret != "s3cret" {
		t.Fatalf("X-Webhook-Secret header = %q", gotSecret)
	}
	err := Post(context.Background(), Target{URL: srv.URL + "/fail"}, TestPayload(time.Now()))
	if err == nil || !strings.Contains(err.Error(), "404") || !strings.Contains(err.Error(), "workflow not active") {
		t.Fatalf("want a 404 error with the body, got %v", err)
	}
}

func TestHumanDuration(t *testing.T) {
	cases := map[time.Duration]string{
		45 * time.Second:            "45 giây",
		95 * time.Second:            "1 phút 35 giây",
		3 * time.Minute:             "3 phút",
		2*time.Hour + 5*time.Minute: "2 giờ 5 phút",
		time.Hour + 20*time.Second:  "1 giờ",
	}
	for d, want := range cases {
		if got := HumanDuration(d); got != want {
			t.Errorf("%v: got %q, want %q", d, got, want)
		}
	}
}
