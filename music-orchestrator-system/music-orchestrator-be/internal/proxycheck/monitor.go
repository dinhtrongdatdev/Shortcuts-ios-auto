package proxycheck

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"

	"music-orchestrator-be/internal/models"
	"music-orchestrator-be/internal/store"
)

type Monitor struct {
	store    *store.Store
	checkURL string
	interval time.Duration
	// consecutive failures per proxy ID before marking dead.
	failures map[string]int
}

func NewMonitor(st *store.Store, checkURL string) *Monitor {
	if checkURL == "" {
		checkURL = DefaultCheckURL
	}
	return &Monitor{
		store:    st,
		checkURL: checkURL,
		interval: 60 * time.Second,
		failures: make(map[string]int),
	}
}

// AlertFunc is told when an assigned proxy goes dead (status PROXY_DEAD)
// or works again (PROXY_LIVE): once per change, not on every check.
type AlertFunc func(proxyName, deviceLabel, status, message string)

func (m *Monitor) Run(ctx context.Context, alertFn AlertFunc) {
	ticker := time.NewTicker(m.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.checkAssigned(ctx, alertFn)
		}
	}
}

func (m *Monitor) checkAssigned(ctx context.Context, alertFn AlertFunc) {
	assigned := m.store.AssignedProxies()
	for _, p := range assigned {
		if ctx.Err() != nil {
			return
		}
		result := Check(ctx, p.Host, p.Port, p.Username, p.Password, m.checkURL)
		now := time.Now()
		// The status before this check: a change is reported once (the
		// proxy may also have been marked dead by a phone's worker).
		wasDead := p.Status == models.ProxyStatusDead
		if result.Status == models.ProxyStatusLive {
			m.failures[p.ID] = 0
			m.store.UpdateProxyHealth(p.ID, result.Status, result.ExitIP, "", result.LatencyMs, now)
			if wasDead && alertFn != nil {
				deviceLabel := m.deviceLabels(p.AssignedDeviceIDs)
				alertFn(p.Name, deviceLabel, "PROXY_LIVE",
					fmt.Sprintf("Proxy '%s' (%s:%d) hoạt động lại (IP %s, %dms): các máy dùng nó chạy tiếp (%s).", p.Name, p.Host, p.Port, result.ExitIP, result.LatencyMs, deviceLabel))
			}
			continue
		}
		m.failures[p.ID]++
		log.Printf("[ProxyCheck] %s (%s:%d) failed (%d consecutive): %s", p.Name, p.Host, p.Port, m.failures[p.ID], result.Error)
		if m.failures[p.ID] < 2 {
			continue
		}
		m.store.UpdateProxyHealth(p.ID, models.ProxyStatusDead, "", result.Error, result.LatencyMs, now)
		if !wasDead && alertFn != nil {
			deviceLabel := m.deviceLabels(p.AssignedDeviceIDs)
			alertFn(p.Name, deviceLabel, "PROXY_DEAD",
				fmt.Sprintf("Proxy '%s' (%s:%d) không kết nối được (%s): các máy dùng nó tạm dừng (%s).", p.Name, p.Host, p.Port, result.Error, deviceLabel))
		}
	}
}

// deviceLabels names the devices on a proxy for an alert: "Máy 01, Máy 02".
func (m *Monitor) deviceLabels(ids []string) string {
	labels := make([]string, 0, len(ids))
	for _, id := range ids {
		if dev, ok := m.store.GetDevice(id); ok {
			labels = append(labels, dev.Label())
		} else {
			labels = append(labels, id)
		}
	}
	return strings.Join(labels, ", ")
}

// CheckAll checks every proxy, not just assigned ones.
func (m *Monitor) CheckAll(ctx context.Context) {
	for _, p := range m.store.ListProxies() {
		if ctx.Err() != nil {
			return
		}
		result := Check(ctx, p.Host, p.Port, p.Username, p.Password, m.checkURL)
		m.store.UpdateProxyHealth(p.ID, result.Status, result.ExitIP, result.Error, result.LatencyMs, time.Now())
	}
}

// CheckOne runs a single synchronous check.
func CheckOne(ctx context.Context, p models.ProxyEndpoint, checkURL string) Result {
	return Check(ctx, p.Host, p.Port, p.Username, p.Password, checkURL)
}
