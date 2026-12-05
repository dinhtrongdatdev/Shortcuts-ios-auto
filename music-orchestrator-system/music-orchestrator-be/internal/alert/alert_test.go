package alert

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"music-orchestrator-be/internal/config"
	"music-orchestrator-be/internal/models"
	"music-orchestrator-be/internal/store"
)

const testToken = "123456789:AAHdqTcvCH1vGWJxfSeofSAs0K5PALDsaw"

type recorder struct {
	mu   sync.Mutex
	sent []Message
	at   []time.Time
	// errs are returned, in order, before sends start to succeed.
	errs []error
}

func (r *recorder) send(_ context.Context, _ Target, msg Message) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.errs) > 0 {
		err := r.errs[0]
		r.errs = r.errs[1:]
		r.at = append(r.at, time.Now())
		return err
	}
	r.sent = append(r.sent, msg)
	r.at = append(r.at, time.Now())
	return nil
}

// events lists what was sent as "event:id,id".
func (r *recorder) events() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, m := range r.sent {
		out = append(out, m.Event+":"+strings.Join(m.DeviceIDs, ","))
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
		s.AlertEnabled, s.AlertOfflineAfterSec, s.AlertOnRecovery = true, 60, true
		s.TelegramBotToken, s.TelegramChatID = testToken, "-1001234567890"
	})
	rec := &recorder{}
	m := NewMonitor(st, Telegram{})
	m.send = rec.send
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
	text := rec.sent[0].Text
	for _, want := range []string{"⚠️", "iPhone Tuấn", "1 phút 35 giây"} {
		if !strings.Contains(text, want) {
			t.Fatalf("offline text lacks %q: %q", want, text)
		}
	}
	// Behind the reverse proxy the server only sees the proxy's address.
	if strings.Contains(text, "IP") || strings.Contains(text, "192.168.1.23") {
		t.Fatalf("offline text shows an IP: %q", text)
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
	m := NewMonitor(st, Telegram{})  // starts after that drop
	m.send = rec.send
	m.check(ctx, dev.OfflineSince.Add(time.Hour))

	// Alerts turned off: nothing is sent either.
	st.UpsertDevice("ip2", "", "iOS", "")
	st.SetDeviceOnline("ip2", true)
	m.check(ctx, time.Now())
	st.UpdateSettings(func(s *models.SystemSettings) { s.AlertEnabled = false })
	st.SetDeviceOnline("ip2", false)
	dev, _ = st.GetDevice("ip2")
	m.check(ctx, dev.OfflineSince.Add(time.Hour))

	// On, but no chat to post to (an old setup that used Zalo): nothing.
	st.UpdateSettings(func(s *models.SystemSettings) { s.AlertEnabled, s.TelegramChatID = true, "" })
	m.check(ctx, dev.OfflineSince.Add(2*time.Hour))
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
	if got := rec.events(); strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("got %v, want %v", got, want)
	}
}

// Phones that drop together (the shop's Wi-Fi went down) share one message,
// and so do their recoveries.
func TestMonitorGroupsPhonesDroppedTogether(t *testing.T) {
	st, m, rec := setup(t)
	ctx := context.Background()
	ids := []string{"ip1", "ip2", "ip3"}
	for _, id := range ids {
		st.UpsertDevice(id, "iPhone", "iOS", "10.0.0.5:4000")
		st.SetDeviceOnline(id, true)
	}
	m.check(ctx, time.Now())
	for _, id := range ids {
		st.SetDeviceOnline(id, false)
	}
	m.check(ctx, time.Now().Add(2*time.Minute))
	m.wait()
	if got := rec.events(); len(got) != 1 || !strings.HasPrefix(got[0], "device_offline:") || !sameIDs(rec.sent[0].DeviceIDs, ids) {
		t.Fatalf("want one grouped offline message, got %v", got)
	}
	text := rec.sent[0].Text
	if !strings.Contains(text, "3 iPhone mất kết nối") || strings.Count(text, "\n• ") != 3 {
		t.Fatalf("grouped text: %q", text)
	}

	for _, id := range ids {
		st.SetDeviceOnline(id, true)
	}
	m.check(ctx, time.Now().Add(3*time.Minute))
	m.wait()
	if got := rec.events(); len(got) != 2 || !strings.HasPrefix(got[1], "device_online:") || !sameIDs(rec.sent[1].DeviceIDs, ids) {
		t.Fatalf("want one grouped recovery message, got %v", got)
	}
	if !strings.Contains(rec.sent[1].Text, "3 iPhone đã kết nối lại") {
		t.Fatalf("grouped recovery text: %q", rec.sent[1].Text)
	}
}

func sameIDs(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	seen := map[string]bool{}
	for _, id := range got {
		seen[id] = true
	}
	for _, id := range want {
		if !seen[id] {
			return false
		}
	}
	return true
}

// A list too long for one Telegram message is split, every phone once.
func TestGroupedMessagesStayUnderTelegramLimit(t *testing.T) {
	now := time.Now()
	var devs []*models.Device
	for i := 0; i < 200; i++ {
		devs = append(devs, &models.Device{
			ID: fmt.Sprintf("%08d-aaaa-bbbb-cccc-dddddddddddd", i), Name: "iPhone",
			DisplayName: fmt.Sprintf("Máy %03d - Kệ hàng dài dài ở góc cửa hàng", i),
			RemoteIP:    "192.168.100.200:5000", OfflineSince: now.Add(-2 * time.Minute),
		})
	}
	msgs := offlineMessages(devs, now)
	if len(msgs) < 2 {
		t.Fatalf("200 phones fit in %d message(s): the list was not split", len(msgs))
	}
	seen := map[string]int{}
	for i, msg := range msgs {
		if n := len([]rune(msg.Text)); n > 4096 {
			t.Fatalf("message %d has %d characters, over Telegram's 4096", i, n)
		}
		if !strings.Contains(msg.Text, fmt.Sprintf("(phần %d/%d)", i+1, len(msgs))) {
			t.Fatalf("message %d lacks its part number: %.80q", i, msg.Text)
		}
		for _, id := range msg.DeviceIDs {
			seen[id]++
		}
	}
	if len(seen) != 200 {
		t.Fatalf("%d phones reported, want 200", len(seen))
	}
	for id, n := range seen {
		if n != 1 {
			t.Fatalf("phone %s reported %d times", id, n)
		}
	}
}

func TestMonitorRetriesAndLogs(t *testing.T) {
	st, m, rec := setup(t)
	ctx := context.Background()
	rec.errs = []error{errors.New("boom")} // first try fails, the retry succeeds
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

// "Too Many Requests": the retry waits what Telegram asks, not the default.
func TestMonitorWaitsForTelegramRetryAfter(t *testing.T) {
	st, m, rec := setup(t)
	ctx := context.Background()
	rec.errs = []error{&SendError{Code: 429, Description: "Too Many Requests: retry after 1", RetryAfter: 80 * time.Millisecond}}
	st.UpsertDevice("ip1", "", "iOS", "")
	st.SetDeviceOnline("ip1", true)
	m.check(ctx, time.Now())
	st.SetDeviceOnline("ip1", false)
	dev, _ := st.GetDevice("ip1")
	m.check(ctx, dev.OfflineSince.Add(2*time.Minute))
	m.wait()
	if len(rec.sent) != 1 || len(rec.at) != 2 {
		t.Fatalf("want a failed try then a sent message, got %d tries, %d sent", len(rec.at), len(rec.sent))
	}
	if waited := rec.at[1].Sub(rec.at[0]); waited < 80*time.Millisecond {
		t.Fatalf("retried after %v, want at least Telegram's 80ms", waited)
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
