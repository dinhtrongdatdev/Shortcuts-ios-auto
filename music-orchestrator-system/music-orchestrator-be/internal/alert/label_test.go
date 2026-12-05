package alert

import (
	"strings"
	"testing"
	"time"

	"music-orchestrator-be/internal/models"
)

// Alerts name the phone the way the dashboard does, with the iPhone's own
// name beside a typed one so it can still be found on the phone.
func TestAlertUsesDisplayName(t *testing.T) {
	now := time.Now()
	d := &models.Device{ID: "abcdef123456", Name: "iPhone", OfflineSince: now.Add(-2 * time.Minute)}
	if got := deviceLabel(d); got != `"iPhone" (ID abcdef12)` {
		t.Fatalf("no display name: %s", got)
	}

	d.DisplayName = "Máy 01"
	if got := deviceLabel(d); got != `"Máy 01" (iPhone "iPhone", ID abcdef12)` {
		t.Fatalf("with display name: %s", got)
	}
	p := offlinePayload(d, now)
	if p.DeviceName != "iPhone" || p.DisplayName != "Máy 01" || !strings.Contains(p.Text, `"Máy 01"`) {
		t.Fatalf("offline payload: %+v", p)
	}

	d.Name = "Máy 01" // same name typed: not repeated
	if got := deviceLabel(d); got != `"Máy 01" (ID abcdef12)` {
		t.Fatalf("same names: %s", got)
	}
	if got := deviceLabel(&models.Device{ID: "abc"}); got != "(ID abc)" {
		t.Fatalf("unnamed: %s", got)
	}
}
