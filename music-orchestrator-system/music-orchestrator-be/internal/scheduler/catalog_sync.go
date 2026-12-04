package scheduler

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"music-orchestrator-be/internal/models"
	"music-orchestrator-be/internal/parser"
	"music-orchestrator-be/internal/store"
)

// CatalogSyncer re-downloads the album list from SyncURL every
// SyncIntervalMin minutes (settings), so a remote list can be edited
// without touching the dashboard.
type CatalogSyncer struct {
	store *store.Store
	fetch func(url, format string, preset *models.RulePreset) ([]models.MediaItem, int, error)
	// minute is the real length of one interval minute; tests shrink it.
	minute     time.Duration
	checkEvery time.Duration

	mu         sync.Mutex
	lastRun    time.Time
	lastConfig string
	failing    bool
}

func NewCatalogSyncer(st *store.Store) *CatalogSyncer {
	return &CatalogSyncer{
		store:      st,
		fetch:      parser.FetchAndParseURLWithPreset,
		minute:     time.Minute,
		checkEvery: 30 * time.Second,
	}
}

// Run checks the schedule until ctx ends.
func (c *CatalogSyncer) Run(ctx context.Context) {
	ticker := time.NewTicker(c.checkEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			c.tick(now)
		}
	}
}

func (c *CatalogSyncer) tick(now time.Time) {
	st := c.store.GetSettings()
	c.mu.Lock()
	defer c.mu.Unlock()
	if st.SyncIntervalMin <= 0 || st.SyncURL == "" {
		c.lastRun = time.Time{}
		c.lastConfig = ""
		return
	}
	// A new URL, format, interval or preset syncs right away.
	config := fmt.Sprintf("%s|%s|%d|%+v", st.SyncURL, st.SyncFormat, st.SyncIntervalMin, presetKey(st.SyncPreset))
	if config != c.lastConfig {
		c.lastConfig = config
		c.lastRun = time.Time{}
	}
	if !c.lastRun.IsZero() && now.Sub(c.lastRun) < time.Duration(st.SyncIntervalMin)*c.minute {
		return
	}
	c.lastRun = now
	c.syncLocked(st)
}

func presetKey(p *models.RulePreset) string {
	if p == nil {
		return "-"
	}
	deref := func(v *int) string {
		if v == nil {
			return "_"
		}
		return fmt.Sprint(*v)
	}
	prob, voice := "_", "_"
	if p.FullListenProb != nil {
		prob = fmt.Sprint(*p.FullListenProb)
	}
	if p.AssistivePlay != nil {
		voice = fmt.Sprint(*p.AssistivePlay)
	}
	return fmt.Sprintf("%s-%s/%s-%s/%s-%s/%s/%s",
		deref(p.MinListenSec), deref(p.MaxListenSec), deref(p.MinTracks), deref(p.MaxTracks),
		deref(p.SwitchDelayMinSec), deref(p.SwitchDelayMaxSec), prob, voice)
}

func (c *CatalogSyncer) logEvent(action, status, msg string) {
	c.store.AddTelemetry(models.TelemetryLog{
		ID:       fmt.Sprintf("sync_%d", time.Now().UnixNano()),
		DeviceID: "server",
		Action:   action,
		Status:   status,
		Message:  msg,
	})
}

// fail logs the first failure of a streak only, so a source that is down for
// hours does not flood the log.
func (c *CatalogSyncer) fail(msg string) {
	if !c.failing {
		c.logEvent("CATALOG_AUTO_SYNC_FAILED", "WARN", msg)
	}
	c.failing = true
}

func (c *CatalogSyncer) syncLocked(st models.SystemSettings) {
	format := st.SyncFormat
	if format == "" {
		format = "txt"
	}
	items, skipped, err := c.fetch(st.SyncURL, format, st.SyncPreset)
	if err != nil {
		reason := strings.TrimRight(err.Error(), ". ")
		c.fail(fmt.Sprintf("Không tải được danh sách từ %s: %s. Giữ nguyên danh sách hiện tại.", st.SyncURL, reason))
		return
	}
	if len(items) == 0 {
		c.fail(fmt.Sprintf("%s không có album hợp lệ nào (bỏ qua %d dòng). Giữ nguyên danh sách hiện tại.", st.SyncURL, skipped))
		return
	}
	if c.failing {
		c.logEvent("CATALOG_AUTO_SYNC_RECOVERED", "OK", fmt.Sprintf("Đã tải lại được danh sách từ %s", st.SyncURL))
		c.failing = false
	}
	if changed, total := c.store.ReplaceCatalogIfChanged(items); changed {
		c.logEvent("CATALOG_AUTO_SYNCED", "OK",
			fmt.Sprintf("Đã đồng bộ %d album từ %s (bỏ qua %d dòng)", total, st.SyncURL, skipped))
	}
}
