package alert

import (
	"strings"
	"testing"
	"time"

	"music-orchestrator-be/internal/models"
)

// Alerts name the phone by the name typed on the dashboard ("Tên hiển thị
// trên dashboard"), first; the iPhone's own name and the ID follow, to find
// it on the phone.
func TestAlertUsesDashboardName(t *testing.T) {
	now := time.Now()
	uuid := "3F2A9C1B-0000-4000-8000-123456789ABC"
	d := &models.Device{ID: uuid, Name: "iPhone", DisplayName: "Máy 01",
		RemoteIP: "192.168.1.23:5000", OfflineSince: now.Add(-95 * time.Second)}

	msgs := offlineMessages([]*models.Device{d}, now)
	if len(msgs) != 1 || msgs[0].DeviceIDs[0] != uuid {
		t.Fatalf("offline messages: %+v", msgs)
	}
	text := msgs[0].Text
	if !strings.HasPrefix(text, "⚠️ Máy 01 mất kết nối với server từ ") {
		t.Fatalf("the alert must start with the dashboard name: %q", text)
	}
	for _, want := range []string{"(đã 1 phút 35 giây)", "IP cuối: 192.168.1.23", `(iPhone "iPhone", ID 3F2A9C1B)`} {
		if !strings.Contains(text, want) {
			t.Fatalf("offline text lacks %q: %q", want, text)
		}
	}

	up := onlineMessages([]recovery{{dev: d, since: now.Add(-6 * time.Minute)}}, now)
	if len(up) != 1 || !strings.HasPrefix(up[0].Text, "✅ Máy 01 đã kết nối lại lúc ") ||
		!strings.Contains(up[0].Text, "sau 6 phút mất kết nối") {
		t.Fatalf("recovery text: %+v", up)
	}

	// Same name typed as the iPhone's: not repeated.
	d.Name = "Máy 01"
	if got := phoneRef(d); got != "(ID 3F2A9C1B)" {
		t.Fatalf("same names: %s", got)
	}
}

// A phone without a dashboard name is called by the iPhone's own name, and
// the alert says it has no dashboard name yet.
func TestAlertForUnnamedPhone(t *testing.T) {
	d := &models.Device{ID: "sim-flaky-001", Name: "iPhone của Tuấn"}
	if got := phoneName(d); got != "iPhone của Tuấn" {
		t.Fatalf("name: %s", got)
	}
	// A short ID (set by hand, or the simulator's) is shown whole.
	if got := phoneRef(d); got != "(chưa đặt tên trên dashboard, ID sim-flaky-001)" {
		t.Fatalf("ref: %s", got)
	}
	if got := phoneName(&models.Device{ID: "x"}); got != "iPhone" {
		t.Fatalf("no name at all: %s", got)
	}
}

// Phones in one grouped message are listed by name, numbers by value.
func TestGroupedListSortedByName(t *testing.T) {
	now := time.Now()
	var devs []*models.Device
	for _, name := range []string{"Máy 10", "máy 2", "Kho", "Máy 1"} {
		devs = append(devs, &models.Device{ID: "id-" + name, DisplayName: name, OfflineSince: now.Add(-time.Minute)})
	}
	text := offlineMessages(devs, now)[0].Text
	var order []string
	for _, l := range strings.Split(text, "\n") {
		if name, ok := strings.CutPrefix(l, "• "); ok {
			order = append(order, name[:strings.Index(name, " từ ")])
		}
	}
	if want := "Kho|Máy 1|máy 2|Máy 10"; strings.Join(order, "|") != want {
		t.Fatalf("order %v, want %s", order, want)
	}
	if !strings.HasPrefix(text, "⚠️ 4 iPhone mất kết nối với server:") {
		t.Fatalf("header: %q", text)
	}
}
