// Package alert tells people outside the dashboard when an iPhone loses its
// connection to the server, by POSTing JSON to a webhook (for example an n8n
// workflow that forwards the text to a Zalo group).
package alert

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"music-orchestrator-be/internal/models"
	"music-orchestrator-be/internal/store"
)

// Event names sent in Payload.Event.
const (
	EventOffline = "device_offline"
	EventOnline  = "device_online"
	EventTest    = "test"
)

// Payload is the JSON body POSTed to the webhook. Text is a ready-to-send
// Vietnamese message, so the receiving workflow can forward it as is.
type Payload struct {
	Event          string `json:"event"`
	DeviceID       string `json:"device_id,omitempty"`
	DeviceName     string `json:"device_name,omitempty"`  // the iPhone's own name
	DisplayName    string `json:"display_name,omitempty"` // typed on the dashboard
	RemoteIP       string `json:"remote_ip,omitempty"`
	OfflineSince   string `json:"offline_since,omitempty"`
	OfflineSeconds int    `json:"offline_seconds,omitempty"`
	Text           string `json:"text"`
	Time           string `json:"time"`
	// Zalo group to post to; the n8n workflow passes it on as threadId.
	ZaloGroupID string `json:"zalo_group_id,omitempty"`
}

// Target says where and how to deliver: the webhook, the shared secret sent
// as X-Webhook-Secret (checked by the n8n workflow) and the Zalo group.
type Target struct {
	URL     string
	Secret  string
	GroupID string
}

// TargetFromSettings reads the delivery target saved on the dashboard.
func TargetFromSettings(st models.SystemSettings) Target {
	return Target{URL: st.AlertWebhookURL, Secret: st.AlertWebhookSecret, GroupID: st.AlertZaloGroupID}
}

var httpClient = &http.Client{Timeout: 10 * time.Second}

// Post sends one payload. Any non-2xx answer is an error.
func Post(ctx context.Context, t Target, p Payload) error {
	p.ZaloGroupID = t.GroupID
	body, err := json.Marshal(p)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.URL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "MusicBridge-Alert/1")
	if t.Secret != "" {
		req.Header.Set("X-Webhook-Secret", t.Secret)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 200))
		return fmt.Errorf("webhook trả về HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(snippet)))
	}
	return nil
}

// TestPayload is what the dashboard's "Gửi thử" button sends.
func TestPayload(now time.Time) Payload {
	return Payload{
		Event: EventTest,
		Text:  fmt.Sprintf("🔔 MusicBridge: tin nhắn thử cảnh báo mạng iPhone, gửi từ Dashboard lúc %s.", now.Format("15:04:05 02/01")),
		Time:  now.Format(time.RFC3339),
	}
}

// HumanDuration renders a duration the way the alert texts say it.
func HumanDuration(d time.Duration) string {
	d = d.Round(time.Second)
	h, m, s := int(d.Hours()), int(d.Minutes())%60, int(d.Seconds())%60
	switch {
	case h > 0 && m > 0:
		return fmt.Sprintf("%d giờ %d phút", h, m)
	case h > 0:
		return fmt.Sprintf("%d giờ", h)
	case m > 0 && s > 0:
		return fmt.Sprintf("%d phút %d giây", m, s)
	case m > 0:
		return fmt.Sprintf("%d phút", m)
	default:
		return fmt.Sprintf("%d giây", s)
	}
}

func hostOnly(remote string) string {
	if host, _, err := net.SplitHostPort(remote); err == nil {
		return host
	}
	return remote
}

// deviceLabel names a phone the way people recognise it: by the name typed
// on the dashboard, with the iPhone's own name beside it when they differ.
// Since iOS 16 the iPhone's name is often just "iPhone", so the start of
// the ID is always added.
func deviceLabel(d *models.Device) string {
	id := d.ID
	if len(id) > 8 {
		id = id[:8]
	}
	own := strings.TrimSpace(d.Name)
	label := d.Label()
	switch {
	case label == "":
		return fmt.Sprintf("(ID %s)", id)
	case label != own && own != "":
		return fmt.Sprintf("\"%s\" (iPhone \"%s\", ID %s)", label, own, id)
	default:
		return fmt.Sprintf("\"%s\" (ID %s)", label, id)
	}
}

func offlinePayload(d *models.Device, now time.Time) Payload {
	down := now.Sub(d.OfflineSince)
	ip := hostOnly(d.RemoteIP)
	text := fmt.Sprintf("⚠️ MusicBridge: iPhone %s mất kết nối với server từ %s (đã %s).",
		deviceLabel(d), d.OfflineSince.Format("15:04:05 02/01"), HumanDuration(down))
	if ip != "" {
		text += " IP cuối: " + ip + "."
	}
	text += " Kiểm tra Wi-Fi/4G của máy và app MusicBridge."
	return Payload{
		Event:          EventOffline,
		DeviceID:       d.ID,
		DeviceName:     d.Name,
		DisplayName:    d.DisplayName,
		RemoteIP:       ip,
		OfflineSince:   d.OfflineSince.Format(time.RFC3339),
		OfflineSeconds: int(down.Round(time.Second).Seconds()),
		Text:           text,
		Time:           now.Format(time.RFC3339),
	}
}

func onlinePayload(d *models.Device, since, now time.Time) Payload {
	down := now.Sub(since)
	return Payload{
		Event:          EventOnline,
		DeviceID:       d.ID,
		DeviceName:     d.Name,
		DisplayName:    d.DisplayName,
		RemoteIP:       hostOnly(d.RemoteIP),
		OfflineSince:   since.Format(time.RFC3339),
		OfflineSeconds: int(down.Round(time.Second).Seconds()),
		Text: fmt.Sprintf("✅ MusicBridge: iPhone %s đã kết nối lại lúc %s, sau %s mất kết nối.",
			deviceLabel(d), now.Format("15:04:05 02/01"), HumanDuration(down)),
		Time: now.Format(time.RFC3339),
	}
}

// Monitor watches device connections and sends the alerts.
type Monitor struct {
	store *store.Store
	post  func(ctx context.Context, t Target, p Payload) error
	// retryAfter is the wait before the one retry of a failed send.
	retryAfter time.Duration

	// Only drops after this moment are reported: a phone that was already
	// gone before the server (re)started is not reported again.
	startedAt time.Time

	mu sync.Mutex
	// Devices reported offline, with the drop time, until they come back.
	alerted map[string]time.Time

	// Messages go out one at a time, in order, so a group never sees
	// "back online" after the next "offline" for the same phone.
	queue   chan job
	pending sync.WaitGroup
}

type job struct {
	target   Target
	deviceID string
	payload  Payload
}

func NewMonitor(st *store.Store) *Monitor {
	m := &Monitor{
		store:      st,
		post:       Post,
		retryAfter: 5 * time.Second,
		startedAt:  time.Now(),
		alerted:    make(map[string]time.Time),
		queue:      make(chan job, 100),
	}
	go m.worker()
	return m
}

// Run checks every 10 seconds until ctx ends.
func (m *Monitor) Run(ctx context.Context) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			m.check(ctx, now)
		}
	}
}

func (m *Monitor) check(ctx context.Context, now time.Time) {
	st := m.store.GetSettings()
	threshold := time.Duration(st.AlertOfflineAfterSec) * time.Second
	if threshold <= 0 {
		threshold = models.DefaultAlertOfflineAfterSec * time.Second
	}
	enabled := st.AlertEnabled && st.AlertWebhookURL != ""
	target := TargetFromSettings(st)

	m.mu.Lock()
	defer m.mu.Unlock()
	present := make(map[string]bool)
	for _, d := range m.store.ListDevices() {
		present[d.ID] = true
		// The outage we reported is over: the phone is back, or it came
		// back and dropped again between two checks (a newer drop time).
		if since, was := m.alerted[d.ID]; was && (d.Online || !d.OfflineSince.Equal(since)) {
			delete(m.alerted, d.ID)
			if enabled && st.AlertOnRecovery {
				m.send(ctx, target, d.ID, onlinePayload(d, since, now))
			}
		}
		// The drop time decides, not whether a check happened to see the
		// phone online: a phone online for only a few seconds still counts.
		// "Not before" rather than "after": on Windows two time.Now() calls
		// can return the same instant.
		if d.Online || !enabled || d.OfflineSince.IsZero() || d.OfflineSince.Before(m.startedAt) {
			continue
		}
		if _, done := m.alerted[d.ID]; done {
			continue
		}
		if now.Sub(d.OfflineSince) >= threshold {
			m.alerted[d.ID] = d.OfflineSince
			m.send(ctx, target, d.ID, offlinePayload(d, now))
		}
	}
	// Forget devices deleted from the dashboard.
	for id := range m.alerted {
		if !present[id] {
			delete(m.alerted, id)
		}
	}
}

// send queues one message; the worker delivers queued messages in order.
// It never blocks the caller: when the queue is full the message is dropped
// and the drop is logged.
func (m *Monitor) send(_ context.Context, t Target, deviceID string, p Payload) {
	m.pending.Add(1)
	select {
	case m.queue <- job{target: t, deviceID: deviceID, payload: p}:
	default:
		m.pending.Done()
		m.log(deviceID, "ALERT_FAILED", "WARN", "Hàng đợi cảnh báo đầy, bỏ qua tin: "+p.Text)
	}
}

func (m *Monitor) worker() {
	for j := range m.queue {
		m.deliver(j)
		m.pending.Done()
	}
}

// deliver posts one message with one retry, and logs the outcome.
func (m *Monitor) deliver(j job) {
	ctx := context.Background()
	err := m.post(ctx, j.target, j.payload)
	if err != nil && m.retryAfter > 0 {
		time.Sleep(m.retryAfter)
		err = m.post(ctx, j.target, j.payload)
	}
	if err != nil {
		m.log(j.deviceID, "ALERT_FAILED", "WARN", fmt.Sprintf("Không gửi được cảnh báo (%s): %v", j.payload.Event, err))
		return
	}
	m.log(j.deviceID, "ALERT_SENT", "OK", "Đã gửi cảnh báo: "+j.payload.Text)
}

func (m *Monitor) log(deviceID, action, status, msg string) {
	m.store.AddTelemetry(models.TelemetryLog{
		ID:       fmt.Sprintf("alert_%d", time.Now().UnixNano()),
		DeviceID: deviceID,
		Action:   action,
		Status:   status,
		Message:  msg,
	})
}

// wait blocks until every queued message has been handled (tests).
func (m *Monitor) wait() { m.pending.Wait() }
