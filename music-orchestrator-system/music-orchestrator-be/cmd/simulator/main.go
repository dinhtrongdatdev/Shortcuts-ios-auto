// Command simulator plays many MusicBridge iPhones against a running backend
// to see how the server behaves under load and when things go wrong.
//
// Each virtual phone copies what the Swift app does:
//   - WebSocketManager: connects to /ws with device_id, app_ver and
//     caps=ack,heartbeat, reconnects with backoff (2s doubling to 30s), and
//     keeps ACKs/telemetry in an outbox while offline.
//   - CommandQueue: "stop" and "open_url" clear what is queued; idle answers
//     use the last next_poll_sec the server sent.
//   - The Shortcuts loop (LocalHttpServer + MusicBridgeRunner): every
//     PollSec seconds it takes the next command, ACKs it over the socket and
//     sends a heartbeat at most every 10s.
//
// Phones are split into profiles (normal, slow, stalled, ackloss, flaky,
// dead, legacy, dup). The admin side logs in, configures the server, imports
// albums, polls the dashboard APIs and changes the catalog mid-run. A fake
// Telegram Bot API receives the alerts: start the server with
// TELEGRAM_API_URL pointing at it (-hook). At the end the run is checked
// against what the server should have done, and the program exits 1 if a
// check fails.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"math/rand"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"music-orchestrator-be/internal/models"
)

type profile string

const (
	pNormal  profile = "normal"  // healthy app and Shortcuts loop
	pSlow    profile = "slow"    // Shortcuts polls late (up to 3x the interval)
	pStalled profile = "stalled" // app connected, Shortcuts never runs
	pAckLoss profile = "ackloss" // Shortcuts runs, but no ACK reaches the server
	pFlaky   profile = "flaky"   // network drops and comes back
	pDead    profile = "dead"    // drops once and never comes back
	pLegacy  profile = "legacy"  // v3 app: no ACK, no heartbeat
	pDup     profile = "dup"     // two phones configured with the same device ID
)

var profileOrder = []profile{pNormal, pSlow, pStalled, pAckLoss, pFlaky, pDead, pLegacy, pDup}

// Share of each profile; dup takes the remainder and is kept even.
var profileShare = map[profile]float64{
	pNormal: 0.65, pSlow: 0.10, pStalled: 0.05, pAckLoss: 0.05,
	pFlaky: 0.06, pDead: 0.03, pLegacy: 0.04,
}

const (
	simBotToken  = "123456789:SIMULATOR-bot-token-for-load-tests"
	simChatID    = "-1009999999999"
	offlineAfter = 30 // seconds, the smallest the server allows
)

// ---------- run-wide state ----------

type runner struct {
	httpBase string
	wsBase   string
	token    string
	start    time.Time
	duration time.Duration
	// hookURL is the fake Telegram Bot API the server must be pointed at.
	hookURL string

	sims []*sim

	alertsMu sync.Mutex
	alerts   []alertSeen

	dashMu      sync.Mutex
	dashLatency []time.Duration
	dashErrors  int
	peakOnline  int
	stateSeen   map[string]map[string]bool // device -> states seen on the dashboard
	telemetry   map[string]models.TelemetryLog

	catalogReplacedAt time.Time
	albumDeletedAt    time.Time
	newCatalogURLs    map[string]bool

	checks []check
}

// alertSeen is one Telegram message the server sent. Phones that drop or
// come back together share a message, one line each.
type alertSeen struct {
	At     time.Time
	Token  string
	ChatID string
	Text   string
}

type check struct {
	Name string
	OK   bool
	Info string
}

func (r *runner) since() time.Duration { return time.Since(r.start).Round(time.Second) }

func (r *runner) logf(format string, args ...any) {
	fmt.Printf("[%5s] %s\n", r.since(), fmt.Sprintf(format, args...))
}

func (r *runner) addCheck(name string, ok bool, format string, args ...any) {
	r.checks = append(r.checks, check{Name: name, OK: ok, Info: fmt.Sprintf(format, args...)})
}

// ---------- one virtual iPhone ----------

type sim struct {
	id   string
	name string
	prof profile
	r    *runner
	rng  *rand.Rand
	// delay before this phone first connects (second phone of a dup pair
	// comes 5s after the first)
	startDelay time.Duration

	wmu  sync.Mutex // one writer at a time on the socket
	conn *websocket.Conn

	qmu     sync.Mutex
	queue   []models.CommandPayload
	pollSec int
	outbox  [][]byte
	recvAt  map[string]time.Time

	online   atomic.Bool
	netDown  atomic.Bool // flaky: network is down, do not reconnect
	killed   atomic.Bool // dead: gone for good
	lastBeat time.Time   // Shortcuts goroutine only

	smu         sync.Mutex
	received    map[models.ActionType]int
	executed    map[models.ActionType]int
	opened      []openedURL
	acksSent    int
	acksDropped int
	ackLatency  []time.Duration
	connects    int
	disconnects int
	dialErrors  int
	kicked      int // closed by the server because another phone took the ID
	outages     []outage
}

type openedURL struct {
	At  time.Time
	URL string
}

type outage struct {
	From, To time.Time
}

func newSim(r *runner, id, name string, p profile, seed int64) *sim {
	return &sim{
		id: id, name: name, prof: p, r: r,
		rng:      rand.New(rand.NewSource(seed)),
		pollSec:  6,
		recvAt:   map[string]time.Time{},
		received: map[models.ActionType]int{},
		executed: map[models.ActionType]int{},
	}
}

func (s *sim) run(ctx context.Context) {
	go s.connectionLoop(ctx)
	switch s.prof {
	case pStalled:
		// Shortcuts never runs: nothing polls, so no heartbeat, no ACK.
	default:
		go s.shortcutsLoop(ctx)
	}
	switch s.prof {
	case pFlaky:
		go s.flakyNetwork(ctx)
	case pDead:
		go s.dieLater(ctx)
	}
}

// connectionLoop is WebSocketManager: dial, wait for the socket to drop,
// reconnect after a backoff (2s, doubling to 30s while dials fail).
func (s *sim) connectionLoop(ctx context.Context) {
	backoff := 2 * time.Second
	for ctx.Err() == nil {
		if s.killed.Load() {
			return
		}
		if s.netDown.Load() {
			sleepCtx(ctx, 500*time.Millisecond)
			continue
		}
		lost, err := s.dial(ctx)
		if err != nil {
			s.smu.Lock()
			s.dialErrors++
			s.smu.Unlock()
			sleepCtx(ctx, backoff)
			backoff = minDur(2*backoff, 30*time.Second)
			continue
		}
		backoff = 2 * time.Second
		select {
		case <-ctx.Done():
			return
		case <-lost:
		}
		if s.killed.Load() {
			return
		}
		sleepCtx(ctx, backoff)
	}
}

func (s *sim) dial(ctx context.Context) (<-chan struct{}, error) {
	q := url.Values{}
	q.Set("device_id", s.id)
	q.Set("name", s.name)
	q.Set("os", "iOS-18.2")
	q.Set("token", s.r.token)
	if s.prof != pLegacy {
		q.Set("app_ver", "4.1")
		q.Set("caps", "ack,heartbeat")
	}
	dialer := websocket.Dialer{HandshakeTimeout: 10 * time.Second}
	conn, _, err := dialer.DialContext(ctx, s.r.wsBase+"/ws?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	lost := make(chan struct{})
	s.wmu.Lock()
	s.conn = conn
	s.wmu.Unlock()
	s.online.Store(true)
	s.smu.Lock()
	s.connects++
	s.smu.Unlock()
	s.flushOutbox()
	go s.readLoop(conn, lost)
	return lost, nil
}

func (s *sim) readLoop(conn *websocket.Conn, lost chan struct{}) {
	defer close(lost)
	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			s.wmu.Lock()
			current := s.conn == conn
			if current {
				s.conn = nil
			}
			s.wmu.Unlock()
			if current {
				s.online.Store(false)
				s.smu.Lock()
				s.disconnects++
				if !s.netDown.Load() && !s.killed.Load() {
					s.kicked++ // the server closed it (e.g. same ID connected elsewhere)
				}
				s.smu.Unlock()
			}
			_ = conn.Close()
			return
		}
		var cmd models.CommandPayload
		if json.Unmarshal(data, &cmd) != nil || cmd.Action == "" {
			continue
		}
		s.enqueue(cmd)
	}
}

// enqueue is CommandQueue.enqueue.
func (s *sim) enqueue(cmd models.CommandPayload) {
	s.qmu.Lock()
	if cmd.NextPollSec >= 2 && cmd.NextPollSec <= 60 {
		s.pollSec = cmd.NextPollSec
	}
	if cmd.Action == models.ActionStop || cmd.Action == models.ActionOpenURL {
		s.queue = s.queue[:0]
	}
	s.queue = append(s.queue, cmd)
	s.recvAt[cmd.TaskID] = time.Now()
	s.qmu.Unlock()
	s.smu.Lock()
	s.received[cmd.Action]++
	s.smu.Unlock()
}

// dequeue is CommandQueue.dequeueOrWait.
func (s *sim) dequeue() (models.CommandPayload, int, time.Time) {
	s.qmu.Lock()
	defer s.qmu.Unlock()
	if len(s.queue) == 0 {
		return models.CommandPayload{Action: models.ActionWait, NextPollSec: s.pollSec}, s.pollSec, time.Time{}
	}
	cmd := s.queue[0]
	s.queue = s.queue[1:]
	at := s.recvAt[cmd.TaskID]
	delete(s.recvAt, cmd.TaskID)
	return cmd, s.pollSec, at
}

// shortcutsLoop is MusicBridgeRunner polling 127.0.0.1:8080/next-action.
func (s *sim) shortcutsLoop(ctx context.Context) {
	for ctx.Err() == nil {
		if s.killed.Load() {
			return
		}
		cmd, pollSec, receivedAt := s.dequeue()
		if s.prof != pLegacy {
			s.heartbeatIfDue()
		}
		if cmd.Action != models.ActionWait {
			s.smu.Lock()
			s.executed[cmd.Action]++
			if !receivedAt.IsZero() {
				s.ackLatency = append(s.ackLatency, time.Since(receivedAt))
			}
			if cmd.Action == models.ActionOpenURL {
				s.opened = append(s.opened, openedURL{At: time.Now(), URL: cmd.URL})
			}
			s.smu.Unlock()
			s.ack(cmd)
		}
		wait := time.Duration(pollSec) * time.Second
		if s.prof == pSlow {
			wait += time.Duration(s.rng.Intn(2*pollSec*1000+1)) * time.Millisecond
		}
		sleepCtx(ctx, wait)
	}
}

func (s *sim) heartbeatIfDue() {
	if !s.online.Load() || time.Since(s.lastBeat) < 10*time.Second {
		return
	}
	s.lastBeat = time.Now()
	s.send(map[string]string{"type": "heartbeat"}, false)
}

func (s *sim) ack(cmd models.CommandPayload) {
	if s.prof == pLegacy {
		return
	}
	if s.prof == pAckLoss {
		s.smu.Lock()
		s.acksDropped++
		s.smu.Unlock()
		return
	}
	s.send(map[string]string{
		"type": "ack", "task_id": cmd.TaskID, "platform": string(cmd.Platform),
		"action": "ACK_" + strings.ToUpper(string(cmd.Action)), "status": "OK",
		"message": "Shortcuts đã lấy lệnh " + string(cmd.Action),
	}, true)
	s.smu.Lock()
	s.acksSent++
	s.smu.Unlock()
}

// send writes now, or keeps the message for after reconnecting (outbox
// of 50, like the app) when keepIfOffline.
func (s *sim) send(v any, keepIfOffline bool) {
	data, _ := json.Marshal(v)
	s.wmu.Lock()
	conn := s.conn
	if conn != nil {
		_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
		err := conn.WriteMessage(websocket.TextMessage, data)
		s.wmu.Unlock()
		if err == nil {
			return
		}
	} else {
		s.wmu.Unlock()
	}
	if keepIfOffline {
		s.qmu.Lock()
		s.outbox = append(s.outbox, data)
		if len(s.outbox) > 50 {
			s.outbox = s.outbox[len(s.outbox)-50:]
		}
		s.qmu.Unlock()
	}
}

func (s *sim) flushOutbox() {
	s.qmu.Lock()
	pending := s.outbox
	s.outbox = nil
	s.qmu.Unlock()
	s.wmu.Lock()
	defer s.wmu.Unlock()
	for _, data := range pending {
		if s.conn != nil {
			_ = s.conn.WriteMessage(websocket.TextMessage, data)
		}
	}
}

// dropNetwork cuts the TCP connection without a close frame, as when a
// phone loses Wi-Fi.
func (s *sim) dropNetwork() {
	s.wmu.Lock()
	if s.conn != nil {
		_ = s.conn.UnderlyingConn().Close()
	}
	s.wmu.Unlock()
}

// flakyNetwork alternates short drops (8-15s, under the alert threshold)
// and long ones (50-60s, over it).
func (s *sim) flakyNetwork(ctx context.Context) {
	sleepCtx(ctx, time.Duration(15+s.rng.Intn(15))*time.Second)
	long := s.rng.Intn(2) == 0
	for ctx.Err() == nil {
		down := time.Duration(8+s.rng.Intn(8)) * time.Second
		if long {
			down = time.Duration(50+s.rng.Intn(11)) * time.Second
		}
		long = !long
		from := time.Now()
		s.netDown.Store(true)
		s.dropNetwork()
		if !sleepCtx(ctx, down) {
			return
		}
		s.netDown.Store(false)
		s.smu.Lock()
		s.outages = append(s.outages, outage{From: from, To: time.Now()})
		s.smu.Unlock()
		sleepCtx(ctx, time.Duration(20+s.rng.Intn(20))*time.Second)
	}
}

func (s *sim) dieLater(ctx context.Context) {
	sleepCtx(ctx, time.Duration(15+s.rng.Intn(10))*time.Second)
	s.killed.Store(true)
	s.netDown.Store(true)
	s.dropNetwork()
}

// ---------- admin / dashboard side ----------

type admin struct {
	base string
	hc   *http.Client
}

func (a *admin) call(method, path string, body any, out any) (int, time.Duration, error) {
	var rd io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, a.base+path, rd)
	if err != nil {
		return 0, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	t0 := time.Now()
	resp, err := a.hc.Do(req)
	took := time.Since(t0)
	if err != nil {
		return 0, took, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if out != nil {
		_ = json.Unmarshal(raw, out)
	}
	if resp.StatusCode >= 300 {
		return resp.StatusCode, took, fmt.Errorf("%s %s: %d %s", method, path, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return resp.StatusCode, took, nil
}

func albumURLs(prefix string, n int) []string {
	var out []string
	for i := 0; i < n; i++ {
		switch i % 4 {
		case 0:
			out = append(out, fmt.Sprintf("https://music.apple.com/vn/album/%s-album-%02d/%d", prefix, i, 1000000+i))
		case 1:
			out = append(out, fmt.Sprintf("https://music.amazon.com/albums/B0%s%04d", strings.ToUpper(prefix[:1]), i))
		case 2:
			out = append(out, fmt.Sprintf("https://open.spotify.com/album/%s%019d", prefix[:1], i))
		default:
			out = append(out, fmt.Sprintf("https://music.youtube.com/playlist?list=PL%s%04d", prefix, i))
		}
	}
	return out
}

// Fast rules so a 4-minute run sees many album cycles.
var fastPreset = map[string]any{
	"min_listen_sec": 1, "max_listen_sec": 2, "min_tracks": 2, "max_tracks": 2,
	"switch_delay_min_sec": 1, "switch_delay_max_sec": 1, "full_listen_prob": 0,
}

func (r *runner) setupServer(a *admin, user, pass string) error {
	if _, _, err := a.call("POST", "/api/v1/auth/login", map[string]string{"username": user, "password": pass}, nil); err != nil {
		return fmt.Errorf("login: %w", err)
	}
	settings := map[string]any{
		"default_poll_sec": 2, "random_album_order": true, "auto_start_devices": true,
		"alert_enabled": true, "alert_offline_after_sec": offlineAfter, "alert_on_recovery": true,
		"telegram_bot_token": simBotToken, "telegram_chat_id": simChatID,
	}
	if _, _, err := a.call("PUT", "/api/v1/admin/settings", settings, nil); err != nil {
		return fmt.Errorf("settings: %w", err)
	}
	// The server sends alerts to TELEGRAM_API_URL, which this run cannot
	// set: check that it points at the fake Bot API before relying on it.
	if _, _, err := a.call("POST", "/api/v1/admin/alert/test", map[string]any{}, nil); err != nil || r.alertCount() == 0 {
		return fmt.Errorf("alerts do not reach the fake Telegram API at %s: start the server with TELEGRAM_API_URL=%s (test send: %v)", r.hookURL, r.hookURL, err)
	}
	r.alertsMu.Lock()
	r.alerts = nil // the test message is not an alert
	r.alertsMu.Unlock()
	raw := strings.Join(albumURLs("seed", 20), "\n")
	var res map[string]any
	if _, _, err := a.call("POST", "/api/v1/admin/catalog/import", map[string]any{
		"format": "txt", "mode": "replace", "raw": raw, "preset": fastPreset,
	}, &res); err != nil {
		return fmt.Errorf("import: %w", err)
	}
	r.logf("server ready: %v albums imported, alerts -> %s", res["imported"], r.hookURL)
	return nil
}

// dashboardLoop behaves like an open dashboard tab (every 5s), and changes
// the catalog mid-run.
func (r *runner) dashboardLoop(ctx context.Context, a *admin) {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	replaced, deleted := false, false
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		var devices []models.Device
		_, took, err := a.call("GET", "/api/v1/admin/devices", nil, &devices)
		var logs []models.TelemetryLog
		_, took2, err2 := a.call("GET", "/api/v1/admin/telemetry", nil, &logs)
		r.dashMu.Lock()
		r.dashLatency = append(r.dashLatency, took, took2)
		if err != nil || err2 != nil {
			r.dashErrors++
		}
		online := 0
		for _, d := range devices {
			if d.Online {
				online++
			}
			if r.stateSeen[d.ID] == nil {
				r.stateSeen[d.ID] = map[string]bool{}
			}
			r.stateSeen[d.ID][stateKind(d.CurrentState)] = true
		}
		if online > r.peakOnline {
			r.peakOnline = online
		}
		for _, l := range logs {
			r.telemetry[l.ID] = l
		}
		r.dashMu.Unlock()
		if r.since() >= 0 && int(r.since().Seconds())%30 < 5 {
			r.logf("dashboard: %d/%d online, devices API %v, telemetry API %v", online, len(devices), took.Round(time.Millisecond), took2.Round(time.Millisecond))
		}

		el := time.Since(r.start)
		if !replaced && el >= 100*time.Second {
			replaced = true
			urls := albumURLs("swap", 15)
			r.newCatalogURLs = map[string]bool{}
			for _, u := range urls {
				r.newCatalogURLs[u] = true
			}
			_, took, err := a.call("POST", "/api/v1/admin/catalog/import", map[string]any{
				"format": "txt", "mode": "replace", "raw": strings.Join(urls, "\n"), "preset": fastPreset,
			}, nil)
			r.catalogReplacedAt = time.Now()
			r.logf("catalog replaced with 15 new albums under load (%v, err=%v)", took.Round(time.Millisecond), err)
		}
		if !deleted && el >= 130*time.Second {
			deleted = true
			var cat []models.MediaItem
			_, _, _ = a.call("GET", "/api/v1/admin/catalog", nil, &cat)
			if len(cat) > 0 {
				_, took, err := a.call("DELETE", "/api/v1/admin/catalog/"+cat[0].ID, nil, nil)
				r.albumDeletedAt = time.Now()
				r.logf("deleted album %q under load (%v, err=%v)", cat[0].Title, took.Round(time.Millisecond), err)
			}
		}
	}
}

func stateKind(s string) string {
	switch {
	case strings.HasPrefix(s, "Playing"), strings.HasPrefix(s, "Resumed"), strings.HasPrefix(s, "Paused"):
		return "playing"
	case strings.HasPrefix(s, "Chờ Shortcuts"):
		return "waiting-shortcuts"
	case strings.HasPrefix(s, "WatchdogSkipped"):
		return "watchdog-skip"
	default:
		return s
	}
}

// ---------- fake Telegram Bot API ----------

func (r *runner) startHook(addr string) (*http.Server, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	r.hookURL = "http://" + ln.Addr().String()
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		// POST /bot<token>/sendMessage {"chat_id": ..., "text": ...}
		token, method, _ := strings.Cut(strings.TrimPrefix(req.URL.Path, "/bot"), "/")
		var body struct {
			ChatID string `json:"chat_id"`
			Text   string `json:"text"`
		}
		_ = json.NewDecoder(req.Body).Decode(&body)
		if method == "sendMessage" {
			r.alertsMu.Lock()
			r.alerts = append(r.alerts, alertSeen{At: time.Now(), Token: token, ChatID: body.ChatID, Text: body.Text})
			r.alertsMu.Unlock()
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":1}}`))
	})}
	go func() { _ = srv.Serve(ln) }()
	return srv, nil
}

func (r *runner) alertCount() int {
	r.alertsMu.Lock()
	defer r.alertsMu.Unlock()
	return len(r.alerts)
}

// ---------- chaos probes ----------

func (r *runner) chaos(ctx context.Context) {
	sleepCtx(ctx, 20*time.Second)
	dialer := websocket.Dialer{HandshakeTimeout: 5 * time.Second}
	q := func(id, token string) string {
		v := url.Values{}
		if id != "" {
			v.Set("device_id", id)
		}
		v.Set("token", token)
		v.Set("app_ver", "4.1")
		v.Set("caps", "ack,heartbeat")
		return r.wsBase + "/ws?" + v.Encode()
	}

	_, resp, err := dialer.Dial(q("chaos-badtoken", "wrong-token"), nil)
	r.addCheck("chaos: wrong token is refused", err != nil && resp != nil && resp.StatusCode == 401,
		"status %v", statusOf(resp))

	_, resp, err = dialer.Dial(q("", r.token), nil)
	r.addCheck("chaos: missing device_id is refused", err != nil && resp != nil && resp.StatusCode == 400,
		"status %v", statusOf(resp))

	// Garbage frames must be ignored, not kill the connection.
	conn, _, err := dialer.Dial(q("chaos-garbage", r.token), nil)
	if err == nil {
		closed := make(chan struct{})
		go func() {
			defer close(closed)
			for {
				if _, _, err := conn.ReadMessage(); err != nil {
					return
				}
			}
		}()
		for _, m := range []string{"not json", `{"type":123}`, `{"type":"ack","task_id":{}}`, `[]`, `{"action":""}`, `{"type":"heartbeat","extra":"` + strings.Repeat("x", 4000) + `"}`} {
			_ = conn.WriteMessage(websocket.TextMessage, []byte(m))
		}
		_ = conn.WriteMessage(websocket.BinaryMessage, []byte{0xff, 0x00, 0xfe})
		select {
		case <-closed:
			r.addCheck("chaos: garbage frames are ignored", false, "server closed the connection")
		case <-time.After(3 * time.Second):
			r.addCheck("chaos: garbage frames are ignored", true, "connection still open after 7 bad frames")
		}
		_ = conn.Close()
	} else {
		r.addCheck("chaos: garbage frames are ignored", false, "dial: %v", err)
	}

	// A frame over the 64 KB read limit must close only that connection.
	conn, _, err = dialer.Dial(q("chaos-oversize", r.token), nil)
	if err == nil {
		_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"telemetry","action":"X","message":"`+strings.Repeat("y", 70*1024)+`"}`))
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		_, _, rerr := conn.ReadMessage()
		_ = conn.Close()
		_, _, herr := (&admin{base: r.httpBase, hc: http.DefaultClient}).call("GET", "/api/v1/health", nil, nil)
		r.addCheck("chaos: 70 KB frame closes that socket only", rerr != nil && herr == nil, "read err=%v, health err=%v", rerr, herr)
	}

	// Reconnect storm: 40 connect/close cycles on one ID, then stay.
	var last *websocket.Conn
	stormErrs := 0
	for i := 0; i < 40; i++ {
		c, _, err := dialer.Dial(q("chaos-storm", r.token), nil)
		if err != nil {
			stormErrs++
			continue
		}
		if i < 39 {
			_ = c.Close()
		} else {
			last = c
		}
	}
	if last != nil {
		go func() {
			for {
				if _, _, err := last.ReadMessage(); err != nil {
					return
				}
			}
		}()
		sleepCtx(ctx, 3*time.Second)
		var devices []models.Device
		_, _, _ = (&admin{base: r.httpBase, hc: r.adminClient()}).call("GET", "/api/v1/admin/devices", nil, &devices)
		online := false
		for _, d := range devices {
			if d.ID == "chaos-storm" {
				online = d.Online
			}
		}
		r.addCheck("chaos: 40 quick reconnects end online", online && stormErrs == 0, "online=%v, dial errors=%d", online, stormErrs)
		_ = last.Close()
	}
	r.logf("chaos probes done")
}

var sharedAdmin *http.Client

func (r *runner) adminClient() *http.Client { return sharedAdmin }

func statusOf(resp *http.Response) any {
	if resp == nil {
		return "no response"
	}
	return resp.StatusCode
}

// ---------- helpers ----------

func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func minDur(a, b time.Duration) time.Duration {
	if a < b {
		return a
	}
	return b
}

func pct(d []time.Duration, p float64) time.Duration {
	if len(d) == 0 {
		return 0
	}
	s := append([]time.Duration(nil), d...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	i := int(math.Ceil(p/100*float64(len(s)))) - 1
	if i < 0 {
		i = 0
	}
	return s[i].Round(time.Millisecond)
}

// ---------- main ----------

func main() {
	server := flag.String("server", "http://127.0.0.1:18300", "backend base URL")
	token := flag.String("token", "dev-token-2026-change-me", "device API token")
	user := flag.String("user", "admin", "admin user")
	pass := flag.String("pass", "admin123", "admin password")
	devices := flag.Int("devices", 200, "number of virtual iPhones")
	duration := flag.Duration("duration", 4*time.Minute, "how long to run")
	hookAddr := flag.String("hook", "127.0.0.1:18399", "listen address of the fake Telegram Bot API; start the server with TELEGRAM_API_URL=http://<this address>")
	report := flag.String("report", "", "write a JSON report here")
	resetOK := flag.Bool("reset-test-server", false, "required: the run REPLACES the album list and changes settings (alerts, poll interval) of the target server")
	flag.Parse()
	if !*resetOK {
		fmt.Println("Bộ giả lập sẽ THAY danh sách album và ĐỔI cài đặt (cảnh báo, chu kỳ poll, giờ nghỉ) của server đích.")
		fmt.Println("Chỉ chạy vào một server thử nghiệm với DATA_FILE riêng, không chạy vào server thật.")
		fmt.Println("Thêm -reset-test-server để xác nhận.")
		os.Exit(2)
	}

	r := &runner{
		httpBase:  strings.TrimRight(*server, "/"),
		token:     *token,
		duration:  *duration,
		stateSeen: map[string]map[string]bool{},
		telemetry: map[string]models.TelemetryLog{},
	}
	r.wsBase = "ws" + strings.TrimPrefix(r.httpBase, "http")

	hook, err := r.startHook(*hookAddr)
	if err != nil {
		fmt.Println("fake Telegram API:", err)
		os.Exit(2)
	}
	defer hook.Close()

	jar, _ := cookiejar.New(nil)
	sharedAdmin = &http.Client{Jar: jar, Timeout: 30 * time.Second}
	a := &admin{base: r.httpBase, hc: sharedAdmin}
	r.start = time.Now()
	if err := r.setupServer(a, *user, *pass); err != nil {
		fmt.Println("setup:", err)
		os.Exit(2)
	}

	// Build the fleet.
	counts := map[profile]int{}
	assigned := 0
	for _, p := range profileOrder[:len(profileOrder)-1] {
		counts[p] = int(math.Round(profileShare[p] * float64(*devices)))
		assigned += counts[p]
	}
	counts[pDup] = *devices - assigned
	if counts[pDup]%2 == 1 {
		counts[pDup]--
		counts[pNormal]++
	}
	n := 0
	for _, p := range profileOrder {
		for i := 0; i < counts[p]; i++ {
			n++
			id := fmt.Sprintf("sim-%s-%03d", p, i+1)
			s := newSim(r, id, fmt.Sprintf("Sim iPhone %03d", n), p, int64(n)*7919)
			if p == pDup {
				s.id = fmt.Sprintf("sim-dup-%03d", i/2+1) // pairs share an ID
				if i%2 == 1 {
					s.startDelay = 5 * time.Second
				}
			}
			r.sims = append(r.sims, s)
		}
	}
	r.logf("starting %d virtual iPhones: %v", len(r.sims), counts)

	ctx, cancel := context.WithTimeout(context.Background(), *duration)
	defer cancel()
	go r.dashboardLoop(ctx, a)
	go r.chaos(ctx)
	// Burst: everyone connects within ~2s; the second phone of each dup
	// pair comes 5s later.
	for _, s := range r.sims {
		s := s
		delay := s.startDelay + time.Duration(rand.Intn(2000))*time.Millisecond
		time.AfterFunc(delay, func() { s.run(ctx) })
	}
	<-ctx.Done()
	time.Sleep(2 * time.Second) // let the last alerts arrive

	ok := r.evaluate(a, counts)
	if *report != "" {
		r.writeReport(*report, counts)
	}
	if !ok {
		os.Exit(1)
	}
}
