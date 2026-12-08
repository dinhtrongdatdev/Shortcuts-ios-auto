// Package alert tells people outside the dashboard when an iPhone loses its
// connection to the server, or when a music platform is paused on an iPhone
// because it fails there: a Telegram bot posts the message to a group,
// channel or person (Telegram Bot API, sendMessage).
package alert

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"music-orchestrator-be/internal/models"
	"music-orchestrator-be/internal/store"
)

// Kinds of message, kept in Message.Event and the log.
const (
	EventOffline = "device_offline"
	EventOnline  = "device_online"
	// A platform paused on a phone because its albums would not play, and
	// the same platform playing there again.
	EventPlatformPaused = "platform_paused"
	EventPlatformBack   = "platform_back"
	// A proxy that phones use stopped working, or works again; a phone's
	// VPN down past the threshold, or connected again (proxy.go).
	EventProxyDown  = "proxy_down"
	EventProxyBack  = "proxy_back"
	EventTunnelDown = "tunnel_down"
	EventTunnelBack = "tunnel_back"
	EventTest       = "test"
)

// Message is one Telegram message: what happened, to which phones, and the
// ready-to-read Vietnamese text.
type Message struct {
	Event     string
	DeviceIDs []string
	Text      string
}

// Target is the bot that posts and the chat it posts to.
type Target struct {
	BotToken string
	ChatID   string
}

// Ready reports whether there is a bot and a chat to post to.
func (t Target) Ready() bool { return t.BotToken != "" && t.ChatID != "" }

// TargetFromSettings reads the bot and chat saved on the dashboard.
func TargetFromSettings(st models.SystemSettings) Target {
	return Target{BotToken: st.TelegramBotToken, ChatID: st.TelegramChatID}
}

// TestMessage is what the dashboard's "Gửi thử" button sends.
func TestMessage(now time.Time) Message {
	return Message{
		Event: EventTest,
		Text:  fmt.Sprintf("🔔 MusicBridge: tin nhắn thử cảnh báo iPhone, gửi từ Dashboard lúc %s.", now.Format("15:04:05 02/01")),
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

// shortIDLen: longer IDs (iOS vendor IDs are 36 characters) are cut to
// their first 8 characters, which is enough to tell phones apart.
const shortIDLen = 16

func shortID(id string) string {
	if len(id) > shortIDLen {
		return id[:8]
	}
	return id
}

// phoneName is how an alert names a phone: by the name typed on the
// dashboard ("Tên hiển thị trên dashboard"), else by the iPhone's own name.
func phoneName(d *models.Device) string {
	if name := d.Label(); name != "" {
		return name
	}
	return "iPhone"
}

// phoneRef follows the name, to find the phone and to tell apart phones
// given the same name: the iPhone's own name when another name was typed,
// and the ID. A phone without a dashboard name says so, as a nudge.
func phoneRef(d *models.Device) string {
	id := shortID(d.ID)
	own := strings.TrimSpace(d.Name)
	switch {
	case d.DisplayName == "":
		return fmt.Sprintf("(chưa đặt tên trên dashboard, ID %s)", id)
	case own != "" && own != d.DisplayName:
		return fmt.Sprintf("(iPhone \"%s\", ID %s)", own, id)
	default:
		return fmt.Sprintf("(ID %s)", id)
	}
}

// byName sorts the phones of a grouped message by their name, numbers by
// value ("Máy 2" before "Máy 10"), so a long list is easy to scan.
func byName(a, b *models.Device) int {
	if c := naturalCompare(strings.ToLower(phoneName(a)), strings.ToLower(phoneName(b))); c != 0 {
		return c
	}
	return strings.Compare(a.ID, b.ID)
}

// naturalCompare compares strings with runs of digits compared as numbers.
func naturalCompare(a, b string) int {
	for a != "" && b != "" {
		da, db := digitsPrefix(a), digitsPrefix(b)
		if da != "" && db != "" {
			na, nb := strings.TrimLeft(da, "0"), strings.TrimLeft(db, "0")
			if len(na) != len(nb) {
				return compareInt(len(na), len(nb))
			}
			if c := strings.Compare(na, nb); c != 0 {
				return c
			}
			a, b = a[len(da):], b[len(db):]
			continue
		}
		ra, rb := []rune(a)[0], []rune(b)[0]
		if ra != rb {
			return compareInt(int(ra), int(rb))
		}
		a, b = a[len(string(ra)):], b[len(string(rb)):]
	}
	return compareInt(len(a), len(b))
}

func digitsPrefix(s string) string {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	return s[:i]
}

func compareInt(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

const timeFmt = "15:04:05 02/01"

// maxTextLen keeps a message under Telegram's 4096-character limit.
const maxTextLen = 3800

// recovery is a phone back online after an outage that was reported.
type recovery struct {
	dev   *models.Device
	since time.Time
}

// offlineMessages reports phones that stayed offline past the threshold.
// One phone gets the full sentence; several found in the same check share
// one message (or a few, if the list is long), so a site-wide outage does
// not flood the group nor hit Telegram's limit of about 20 messages a minute
// per group.
func offlineMessages(devs []*models.Device, now time.Time) []Message {
	if len(devs) == 0 {
		return nil
	}
	if len(devs) == 1 {
		d := devs[0]
		// No IP: behind the reverse proxy the server only sees the proxy's.
		text := fmt.Sprintf("⚠️ %s mất kết nối với server từ %s (đã %s).",
			phoneName(d), d.OfflineSince.Format(timeFmt), HumanDuration(now.Sub(d.OfflineSince)))
		text += "\nKiểm tra Wi-Fi/4G của máy và app MusicBridge.\n" + phoneRef(d)
		return []Message{{Event: EventOffline, DeviceIDs: []string{d.ID}, Text: text}}
	}
	devs = slices.Clone(devs)
	slices.SortFunc(devs, byName)
	lines := make([]line, len(devs))
	for i, d := range devs {
		lines[i] = line{id: d.ID, text: fmt.Sprintf("• %s từ %s (đã %s) %s",
			phoneName(d), d.OfflineSince.Format(timeFmt), HumanDuration(now.Sub(d.OfflineSince)), phoneRef(d))}
	}
	return grouped(EventOffline, lines,
		fmt.Sprintf("⚠️ %d iPhone mất kết nối với server", len(devs)),
		"Kiểm tra Wi-Fi/4G của các máy và app MusicBridge.")
}

// onlineMessages reports phones back online, grouped like offlineMessages.
func onlineMessages(recs []recovery, now time.Time) []Message {
	if len(recs) == 0 {
		return nil
	}
	if len(recs) == 1 {
		r := recs[0]
		return []Message{{Event: EventOnline, DeviceIDs: []string{r.dev.ID},
			Text: fmt.Sprintf("✅ %s đã kết nối lại lúc %s, sau %s mất kết nối.\n%s",
				phoneName(r.dev), now.Format(timeFmt), HumanDuration(now.Sub(r.since)), phoneRef(r.dev))}}
	}
	recs = slices.Clone(recs)
	slices.SortFunc(recs, func(a, b recovery) int { return byName(a.dev, b.dev) })
	lines := make([]line, len(recs))
	for i, r := range recs {
		lines[i] = line{id: r.dev.ID,
			text: fmt.Sprintf("• %s sau %s mất kết nối %s", phoneName(r.dev), HumanDuration(now.Sub(r.since)), phoneRef(r.dev))}
	}
	return grouped(EventOnline, lines,
		fmt.Sprintf("✅ %d iPhone đã kết nối lại lúc %s", len(recs), now.Format(timeFmt)), "")
}

type line struct {
	id   string
	text string
}

// grouped puts one line per phone under a header, splitting into several
// messages ("phần 1/2") when the text would be too long for Telegram.
func grouped(event string, lines []line, header, footer string) []Message {
	var parts [][]line
	var cur []line
	size := len(header) + len(footer) + 40
	for _, l := range lines {
		if len(cur) > 0 && size+len(l.text)+1 > maxTextLen {
			parts = append(parts, cur)
			cur, size = nil, len(header)+len(footer)+40
		}
		cur = append(cur, l)
		size += len(l.text) + 1
	}
	parts = append(parts, cur)

	out := make([]Message, len(parts))
	for i, part := range parts {
		var b strings.Builder
		b.WriteString(header)
		if len(parts) > 1 {
			fmt.Fprintf(&b, " (phần %d/%d)", i+1, len(parts))
		}
		b.WriteString(":")
		var ids []string
		for _, l := range part {
			b.WriteString("\n" + l.text)
			if !slices.Contains(ids, l.id) { // two platforms of one phone
				ids = append(ids, l.id)
			}
		}
		if footer != "" {
			b.WriteString("\n" + footer)
		}
		out[i] = Message{Event: event, DeviceIDs: ids, Text: b.String()}
	}
	return out
}

// Monitor watches device connections and sends the alerts.
type Monitor struct {
	store *store.Store
	send  func(ctx context.Context, t Target, msg Message) error
	// retryAfter is the wait before the one retry of a failed send; a
	// "Too Many Requests" from Telegram waits what Telegram asks, up to
	// maxRetryWait.
	retryAfter   time.Duration
	maxRetryWait time.Duration

	// Only drops after this moment are reported: a phone that was already
	// gone before the server (re)started is not reported again.
	startedAt time.Time

	mu sync.Mutex
	// Devices reported offline, with the drop time, until they come back.
	alerted map[string]time.Time
	// Platforms paused on a phone that were reported (or already paused
	// when the server started), by platformKey, until they play again.
	platforms map[string]platformAlert
	// Dead proxies with phones that were reported (or already dead when
	// the server started), by proxy ID, until they work again.
	proxies map[string]proxyOutage
	// Phones whose VPN outage was reported, with its start, until the VPN
	// is connected again.
	tunnels map[string]time.Time

	// Messages go out one at a time, in order, so a group never sees
	// "back online" after the next "offline" for the same phone.
	queue   chan job
	pending sync.WaitGroup
}

type job struct {
	target Target
	msg    Message
}

func NewMonitor(st *store.Store, tg Telegram) *Monitor {
	m := &Monitor{
		store:        st,
		send:         func(ctx context.Context, t Target, msg Message) error { return tg.Send(ctx, t, msg.Text) },
		retryAfter:   5 * time.Second,
		maxRetryWait: time.Minute,
		startedAt:    time.Now(),
		alerted:      make(map[string]time.Time),
		platforms:    make(map[string]platformAlert),
		proxies:      make(map[string]proxyOutage),
		tunnels:      make(map[string]time.Time),
		queue:        make(chan job, 100),
	}
	// Likewise proxies already dead: only their recovery is reported.
	for _, p := range st.AssignedProxies() {
		if p.Status == models.ProxyStatusDead {
			m.proxies[p.ID] = proxyOutage{name: p.Name, since: p.LastCheckedAt}
		}
	}
	// Pauses saved from before the start were reported by the server that
	// was running then: not again. That they end is still reported.
	for _, d := range st.ListDevices() {
		for _, iss := range d.PlatformIssues {
			if iss.Level > 0 {
				m.platforms[platformKey(d.ID, iss.Platform)] = platformAlert{deviceID: d.ID, platform: iss.Platform, since: iss.Since, level: iss.Level, forApp: iss.WaitsForApp()}
			}
		}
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
	target := TargetFromSettings(st)
	enabled := st.AlertEnabled && target.Ready()

	m.mu.Lock()
	defer m.mu.Unlock()
	var ups []recovery
	var downs []*models.Device
	present := make(map[string]bool)
	devs := m.store.ListDevices()
	for _, d := range devs {
		present[d.ID] = true
		// The outage we reported is over: the phone is back, or it came
		// back and dropped again between two checks (a newer drop time).
		if since, was := m.alerted[d.ID]; was && (d.Online || !d.OfflineSince.Equal(since)) {
			delete(m.alerted, d.ID)
			if enabled && st.AlertOnRecovery {
				ups = append(ups, recovery{dev: d, since: since})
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
			downs = append(downs, d)
		}
	}
	// Forget devices deleted from the dashboard.
	for id := range m.alerted {
		if !present[id] {
			delete(m.alerted, id)
		}
	}
	// Recoveries first: a phone that came back and dropped again between
	// two checks is reported back before it is reported gone again.
	for _, msg := range onlineMessages(ups, now) {
		m.enqueue(ctx, target, msg)
	}
	for _, msg := range offlineMessages(downs, now) {
		m.enqueue(ctx, target, msg)
	}
	back, paused := m.checkPlatforms(devs, enabled, st.AlertOnRecovery)
	for _, msg := range platformBackMessages(back, now) {
		m.enqueue(ctx, target, msg)
	}
	for _, msg := range platformPausedMessages(paused, now) {
		m.enqueue(ctx, target, msg)
	}
	proxyBack, proxyDown := m.checkProxies(devs, enabled, st.AlertOnRecovery, now)
	tunnelBack, tunnelDown := m.checkTunnels(devs, enabled, st.AlertOnRecovery, threshold, now)
	for _, msgs := range [][]Message{
		proxyBackMessages(proxyBack, now), tunnelBackMessages(tunnelBack, now),
		proxyDownMessages(proxyDown, now), tunnelDownMessages(tunnelDown, now),
	} {
		for _, msg := range msgs {
			m.enqueue(ctx, target, msg)
		}
	}
}

// platformAlert is a platform pause on a phone known to the monitor; since
// is the issue's first failure, which tells it from a later pause.
type platformAlert struct {
	deviceID string
	platform models.Platform
	since    time.Time
	// level is the issue's Level when last reported: a higher one is a
	// pause again after "Đã sửa tài khoản", reported again.
	level int
	// forApp: the pause waited for the platform's app to be installed.
	forApp bool
}

func platformKey(deviceID string, p models.Platform) string { return deviceID + "|" + string(p) }

// platformEvent is a platform paused on a phone, or playing there again.
type platformEvent struct {
	dev   *models.Device
	iss   models.PlatformIssue // paused: the issue now
	since time.Time            // back: when the failures began
	p     models.Platform
	// back: the pause waited for the app, so the app is installed now.
	forApp bool
}

// checkPlatforms compares the paused platforms (PlatformIssue.Level > 0)
// with the ones known, and returns those that play again and those newly
// paused. A pause that ends and a new one that begins between two checks
// (another first-failure time) gives both. Called with m.mu held.
func (m *Monitor) checkPlatforms(devs []*models.Device, enabled, onRecovery bool) (back, paused []platformEvent) {
	byID := make(map[string]*models.Device, len(devs))
	pausedNow := make(map[string]platformEvent)
	for _, d := range devs {
		byID[d.ID] = d
		for _, iss := range d.PlatformIssues {
			if iss.Level > 0 {
				pausedNow[platformKey(d.ID, iss.Platform)] = platformEvent{dev: d, iss: iss, p: iss.Platform}
			}
		}
	}
	for key, a := range m.platforms {
		d, ok := byID[a.deviceID]
		if !ok { // phone deleted from the dashboard
			delete(m.platforms, key)
			continue
		}
		if now, still := pausedNow[key]; still && now.iss.Since.Equal(a.since) {
			// A pause for silent albums can turn into one waiting for the
			// app (the iPhone said so later): same pause, other ending.
			a.forApp = now.iss.WaitsForApp()
			// Paused again after "Đã sửa tài khoản": the fix did not work,
			// the operator hears so.
			if now.iss.Level > a.level && !a.forApp && enabled {
				paused = append(paused, now)
			}
			a.level = now.iss.Level
			m.platforms[key] = a
			continue
		}
		// Only an album that plays ends a pause ("Đã sửa tài khoản" keeps
		// it until the retry plays), so this is the platform playing again.
		delete(m.platforms, key)
		if enabled && onRecovery {
			back = append(back, platformEvent{dev: d, p: a.platform, since: a.since, forApp: a.forApp})
		}
	}
	if enabled {
		for key, e := range pausedNow {
			if _, known := m.platforms[key]; known {
				continue
			}
			m.platforms[key] = platformAlert{deviceID: e.dev.ID, platform: e.p, since: e.iss.Since, level: e.iss.Level, forApp: e.iss.WaitsForApp()}
			paused = append(paused, e)
		}
	}
	byPhone := func(a, b platformEvent) int {
		if c := byName(a.dev, b.dev); c != 0 {
			return c
		}
		return slices.Index(models.AllPlatforms, a.p) - slices.Index(models.AllPlatforms, b.p)
	}
	slices.SortFunc(back, byPhone)
	slices.SortFunc(paused, byPhone)
	return back, paused
}

// retryWhen says when a paused platform is tried again.
func retryWhen(iss models.PlatformIssue, now time.Time) string {
	if iss.WaitsForApp() {
		return "tới khi iPhone báo đã cài app"
	}
	if iss.WaitsForFix() {
		return "chờ bấm Đã sửa tài khoản"
	}
	if !now.Before(iss.BlockedUntil) {
		return "đang thử lại ở album kế tiếp"
	}
	return "tự thử lại lúc " + iss.BlockedUntil.Format("15:04 02/01")
}

func reasonText(iss models.PlatformIssue) string {
	return strings.TrimSuffix(strings.TrimSpace(iss.Message), ".")
}

const (
	platformFixHint = "Có thể tài khoản đã bị thoát. Máy vẫn phát các nền tảng khác; server không tự thử lại. Đăng nhập lại app nhạc trên iPhone (hoặc kiểm tra mạng, mở app nhạc), rồi bấm \"Đã sửa tài khoản\" ở mục iPhone cần kiểm tra tài khoản trên dashboard."
	appMissingHint  = "Máy vẫn phát các nền tảng khác và không mở link của nền tảng thiếu app. Cài app trên iPhone rồi mở MusicBridgeApp: server tự gỡ."
)

// fixHint is the advice for the pauses in evs: install the app when every
// one waits for its app, else the general one.
func fixHint(evs []platformEvent) string {
	for _, e := range evs {
		if !e.iss.WaitsForApp() {
			return platformFixHint
		}
	}
	return appMissingHint
}

// platformPausedMessages reports platforms newly paused on phones; several
// found in one check share one message, like offlineMessages.
func platformPausedMessages(evs []platformEvent, now time.Time) []Message {
	if len(evs) == 0 {
		return nil
	}
	if len(evs) == 1 {
		e := evs[0]
		text := fmt.Sprintf("⚠️ %s: tạm ngưng %s, %s.\nLý do: %s.\n%s\n%s",
			phoneName(e.dev), models.PlatformLabel(e.p), retryWhen(e.iss, now), reasonText(e.iss), fixHint(evs), phoneRef(e.dev))
		return []Message{{Event: EventPlatformPaused, DeviceIDs: []string{e.dev.ID}, Text: text}}
	}
	lines := make([]line, len(evs))
	for i, e := range evs {
		lines[i] = line{id: e.dev.ID, text: fmt.Sprintf("• %s – %s: %s; %s %s",
			phoneName(e.dev), models.PlatformLabel(e.p), reasonText(e.iss), retryWhen(e.iss, now), phoneRef(e.dev))}
	}
	return grouped(EventPlatformPaused, lines,
		fmt.Sprintf("⚠️ Tạm ngưng %d nền tảng lỗi trên iPhone", len(evs)), fixHint(evs))
}

// platformBackMessages reports paused platforms that play again.
func platformBackMessages(evs []platformEvent, now time.Time) []Message {
	if len(evs) == 0 {
		return nil
	}
	if len(evs) == 1 {
		e := evs[0]
		format := "✅ %s: %s phát lại được lúc %s (lỗi từ %s).\n%s"
		if e.forApp {
			format = "✅ %s: đã cài app %s, máy mở lại album của nó từ %s (thiếu app từ %s).\n%s"
		}
		return []Message{{Event: EventPlatformBack, DeviceIDs: []string{e.dev.ID},
			Text: fmt.Sprintf(format, phoneName(e.dev), models.PlatformLabel(e.p), now.Format(timeFmt), e.since.Format(timeFmt), phoneRef(e.dev))}}
	}
	lines := make([]line, len(evs))
	for i, e := range evs {
		was := "lỗi"
		if e.forApp {
			was = "đã cài app; thiếu app"
		}
		lines[i] = line{id: e.dev.ID, text: fmt.Sprintf("• %s – %s (%s từ %s) %s",
			phoneName(e.dev), models.PlatformLabel(e.p), was, e.since.Format(timeFmt), phoneRef(e.dev))}
	}
	return grouped(EventPlatformBack, lines,
		fmt.Sprintf("✅ %d nền tảng phát lại được lúc %s", len(evs), now.Format(timeFmt)), "")
}

// enqueue queues one message; the worker delivers queued messages in order.
// It never blocks the caller: when the queue is full the message is dropped
// and the drop is logged.
func (m *Monitor) enqueue(_ context.Context, t Target, msg Message) {
	m.pending.Add(1)
	select {
	case m.queue <- job{target: t, msg: msg}:
	default:
		m.pending.Done()
		m.log(msg, "ALERT_FAILED", "WARN", "Hàng đợi cảnh báo đầy, bỏ qua tin: "+msg.Text)
	}
}

func (m *Monitor) worker() {
	for j := range m.queue {
		m.deliver(j)
		m.pending.Done()
	}
}

// deliver sends one message with one retry, and logs the outcome.
func (m *Monitor) deliver(j job) {
	ctx := context.Background()
	err := m.send(ctx, j.target, j.msg)
	if err != nil {
		wait := m.retryAfter
		var se *SendError
		if errors.As(err, &se) && se.RetryAfter > 0 {
			wait = min(se.RetryAfter, m.maxRetryWait)
		}
		if wait > 0 {
			time.Sleep(wait)
			err = m.send(ctx, j.target, j.msg)
		}
	}
	if err != nil {
		m.log(j.msg, "ALERT_FAILED", "WARN", fmt.Sprintf("Không gửi được cảnh báo Telegram (%s): %s", j.msg.Event, Explain(err)))
		return
	}
	m.log(j.msg, "ALERT_SENT", "OK", "Đã gửi cảnh báo Telegram: "+j.msg.Text)
}

// log writes one line; a message about one phone is filed under it.
func (m *Monitor) log(msg Message, action, status, text string) {
	deviceID := ""
	if len(msg.DeviceIDs) == 1 {
		deviceID = msg.DeviceIDs[0]
	}
	m.store.AddTelemetry(models.TelemetryLog{
		ID:       fmt.Sprintf("alert_%d", time.Now().UnixNano()),
		DeviceID: deviceID,
		Action:   action,
		Status:   status,
		Message:  text,
	})
}

// wait blocks until every queued message has been handled (tests).
func (m *Monitor) wait() { m.pending.Wait() }
