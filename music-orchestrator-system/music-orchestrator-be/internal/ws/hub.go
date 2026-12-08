package ws

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"music-orchestrator-be/internal/models"
	"music-orchestrator-be/internal/netutil"
	"music-orchestrator-be/internal/store"
)

const (
	writeWait      = 10 * time.Second
	pongWait       = 60 * time.Second
	pingPeriod     = 25 * time.Second
	maxMessageSize = 65536
)

var upgrader = websocket.Upgrader{
	ReadBufferSize:  1024,
	WriteBufferSize: 1024,
	CheckOrigin:     func(r *http.Request) bool { return true },
}

type Client struct {
	hub      *Hub
	deviceID string
	conn     *websocket.Conn
	send     chan []byte
}

type ackKey struct {
	deviceID string
	taskID   string
}

type Hub struct {
	mu      sync.RWMutex
	clients map[string]*Client
	store   *store.Store

	ackMu      sync.Mutex
	ackWaiters map[ackKey]chan struct{}

	// OnDeviceConnected, when set (before serving), runs after a device's
	// socket is registered. main wires it to the scheduler's auto start.
	OnDeviceConnected func(deviceID string)

	// Connections replacing a live one under the same ID (under mu), to
	// spot two phones configured with one device ID.
	takeovers   map[string][]time.Time
	dupLoggedAt map[string]time.Time
}

// Two phones sharing an ID keep replacing each other: dupTakeovers
// replacements within dupWindow flag the ID; the warning is logged at most
// once per dupLogEvery.
const (
	dupTakeovers = 3
	dupWindow    = time.Minute
	dupLogEvery  = 10 * time.Minute
)

// noteTakeoverLocked records that a new connection replaced a live one and
// reports whether the ID now looks shared, and whether to log it.
func (h *Hub) noteTakeoverLocked(deviceID string, now time.Time) (shared, logIt bool) {
	recent := h.takeovers[deviceID][:0]
	for _, t := range h.takeovers[deviceID] {
		if now.Sub(t) < dupWindow {
			recent = append(recent, t)
		}
	}
	recent = append(recent, now)
	h.takeovers[deviceID] = recent
	if len(recent) < dupTakeovers {
		return false, false
	}
	if now.Sub(h.dupLoggedAt[deviceID]) >= dupLogEvery {
		h.dupLoggedAt[deviceID] = now
		return true, true
	}
	return true, false
}

// clientMessage is what the iOS app sends up the socket. App v3 sent bare
// TelemetryLog objects (no "type"); app v4 adds "heartbeat" and "ack", and
// v4.2 "playback" with State "playing" or "paused", v4.5 "identify".
type clientMessage struct {
	Type  string `json:"type"`
	State string `json:"state"`
	// The identify ping answered ("identify" messages, app v4.5+): State is
	// "shown", "seen" or "expired".
	PingID string `json:"ping_id"`
	// Why a platform cannot play ("platform_status" messages, app v4.6+,
	// with State "error"): only "not_installed" so far.
	Reason string `json:"reason"`
	// Proxy tunnel status ("proxy_status" messages, app v4.7+).
	ExitIP string `json:"exit_ip"`
	models.TelemetryLog
}

// handlePlatformStatus records what the iPhone found about one music app
// (app v4.6+). An app not installed pauses its platform on the phone at
// once: iOS would open its links in Safari. "ok" ends that pause; a pause
// for albums that did not play stays until one plays. Reasons this server
// does not know yet are ignored.
func (c *Client) handlePlatformStatus(msg clientMessage, now time.Time) {
	p := models.Platform(msg.Platform)
	if !slices.Contains(models.AllPlatforms, p) {
		return
	}
	label := models.PlatformLabel(p)
	record := func(action, status, text string) {
		c.hub.store.AddTelemetry(models.TelemetryLog{
			ID:        fmt.Sprintf("tel_%d", now.UnixNano()),
			DeviceID:  c.deviceID,
			Platform:  p,
			Action:    action,
			Status:    status,
			Message:   text,
			CreatedAt: now,
		})
	}
	switch {
	case msg.State == "ok":
		if _, had := c.hub.store.PlatformAppInstalled(c.deviceID, p); had {
			record("PLATFORM_RECOVERED", "OK", fmt.Sprintf("iPhone báo đã cài app %[1]s: bỏ khỏi danh sách nền tảng lỗi, máy mở lại album %[1]s.", label))
		}
	case msg.State == "error" && msg.Reason == models.IssueNotInstalled:
		why := fmt.Sprintf("iPhone báo chưa cài app %s (mở link sẽ ra trình duyệt, không phát)", label)
		if _, news := c.hub.store.PlatformAppMissing(c.deviceID, p, why, now); news {
			record("PLATFORM_BLOCKED", "WARN", fmt.Sprintf("Tạm ngưng %[1]s trên máy này: %[2]s. Máy phát các nền tảng khác; cài app %[1]s rồi mở MusicBridgeApp thì tự gỡ.", label, why))
		}
	}
}

// handleIdentify records the phone's answer to an identify ping on its
// dashboard row. Only "seen" (someone tapped "Đã thấy" on the iPhone) goes to
// the log: "Ping tất cả" on 200 phones would otherwise push everything else
// out of it. Unlike an ACK, it says nothing about Shortcuts.
func (c *Client) handleIdentify(msg clientMessage, now time.Time) {
	if !c.hub.store.SetIdentifyState(c.deviceID, msg.PingID, msg.State, now) {
		return
	}
	if msg.State != models.IdentifySeen {
		return
	}
	c.hub.store.AddTelemetry(models.TelemetryLog{
		ID:       fmt.Sprintf("idf_%d", now.UnixNano()),
		DeviceID: c.deviceID,
		TaskID:   msg.PingID,
		Action:   "IDENTIFY_SEEN",
		Status:   "OK",
		Message:  "Đã có người bấm \"Đã thấy\" trên iPhone này",
	})
}

func NewHub(st *store.Store) *Hub {
	return &Hub{
		clients:     make(map[string]*Client),
		store:       st,
		ackWaiters:  make(map[ackKey]chan struct{}),
		takeovers:   make(map[string][]time.Time),
		dupLoggedAt: make(map[string]time.Time),
	}
}

// ExpectAck registers interest in the ACK for one command. Call it before
// SendCommand so a fast ACK cannot arrive first, and pair it with CancelAck.
func (h *Hub) ExpectAck(deviceID, taskID string) <-chan struct{} {
	ch := make(chan struct{})
	h.ackMu.Lock()
	h.ackWaiters[ackKey{deviceID, taskID}] = ch
	h.ackMu.Unlock()
	return ch
}

func (h *Hub) CancelAck(deviceID, taskID string) {
	h.ackMu.Lock()
	delete(h.ackWaiters, ackKey{deviceID, taskID})
	h.ackMu.Unlock()
}

func (h *Hub) resolveAck(deviceID, taskID string) {
	h.ackMu.Lock()
	defer h.ackMu.Unlock()
	key := ackKey{deviceID, taskID}
	if ch, ok := h.ackWaiters[key]; ok {
		close(ch)
		delete(h.ackWaiters, key)
	}
}

func (h *Hub) ServeWS(w http.ResponseWriter, r *http.Request) {
	deviceID := r.URL.Query().Get("device_id")
	if deviceID == "" {
		http.Error(w, "missing device_id", http.StatusBadRequest)
		return
	}
	deviceName := r.URL.Query().Get("name")
	osVer := r.URL.Query().Get("os")
	appVer := r.URL.Query().Get("app_ver")
	var caps models.ClientCaps
	for _, c := range strings.Split(r.URL.Query().Get("caps"), ",") {
		switch strings.TrimSpace(c) {
		case "ack":
			caps.Ack = true
		case "playback":
			caps.Playback = true
		case "identify":
			caps.Identify = true
		case "proxy":
			caps.Proxy = true
		}
	}

	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("[WS] upgrade error for %s: %v", deviceID, err)
		return
	}

	// Up to app 5.0 the app reaches the server outside its proxy tunnel, so
	// this is the iPhone's own public address (its Wi-Fi's). From 5.1 (kill
	// switch) it comes through the proxy while the VPN is up: the own
	// address is then the one the VPN extension asks from, outside the
	// tunnel (api.DeviceProxy).
	remoteIP := netutil.ClientIP(r)
	if dev, ok := h.store.GetDevice(deviceID); ok && dev.ProxyID != "" &&
		dev.TunnelState == models.TunnelConnected && viaProxy(appVer) {
		remoteIP = ""
	}
	h.store.UpsertDevice(deviceID, deviceName, osVer, remoteIP)
	h.store.SetDeviceClient(deviceID, appVer, caps)
	client := &Client{
		hub:      h,
		deviceID: deviceID,
		conn:     conn,
		send:     make(chan []byte, 64),
	}

	now := time.Now()
	shared, logShared := false, false
	oldAddr := ""
	h.mu.Lock()
	if old, exists := h.clients[deviceID]; exists {
		// Only close the socket: closing old.send could panic a SendCommand
		// that already holds the old client. The old pumps exit on their
		// next read/write error.
		oldAddr = old.conn.RemoteAddr().String()
		_ = old.conn.Close()
		shared, logShared = h.noteTakeoverLocked(deviceID, now)
	}
	h.clients[deviceID] = client
	// Mark online only now, under the same lock as readPump's cleanup.
	// Marking it before registering let a previous connection that was
	// closing at the same moment mark the device offline after this one
	// had connected (seen with quick reconnects): the dashboard showed a
	// connected phone as offline and the alert monitor counted it down.
	h.store.SetDeviceOnline(deviceID, true)
	h.mu.Unlock()

	if shared {
		h.store.MarkDuplicateID(deviceID, now)
	}
	if logShared {
		h.store.AddTelemetry(models.TelemetryLog{
			ID:       fmt.Sprintf("ws_%d", now.UnixNano()),
			DeviceID: deviceID,
			Action:   "DUPLICATE_DEVICE_ID",
			Status:   "WARN",
			Message: fmt.Sprintf("Device ID %s bị %d kết nối thay nhau trong 1 phút (IP %s và %s): có thể 2 iPhone đang dùng chung Device ID. Đổi Device ID trên một máy trong app MusicBridge.",
				deviceID, dupTakeovers, oldAddr, r.RemoteAddr),
		})
	}
	// Two phones replacing each other would log a line every few seconds.
	if !shared {
		clientDesc := "app v3 (không có ACK)"
		if caps.Ack {
			clientDesc = fmt.Sprintf("app %s, có ACK", appVer)
		}
		h.store.AddTelemetry(models.TelemetryLog{
			ID:       fmt.Sprintf("ws_%d", now.UnixNano()),
			DeviceID: deviceID,
			Action:   "WS_CONNECTED",
			Status:   "OK",
			Message:  fmt.Sprintf("Thiết bị %s (%s) đã kết nối — %s", deviceName, osVer, clientDesc),
		})
	}

	go client.writePump()
	go client.readPump()

	if h.OnDeviceConnected != nil {
		go h.OnDeviceConnected(deviceID)
	}

	if cfg := h.store.ProxyConfigForDevice(deviceID); cfg != nil {
		go func() {
			_ = h.SendCommand(deviceID, models.CommandPayload{
				TaskID:    fmt.Sprintf("proxy_reconnect_%d", time.Now().UnixMilli()),
				Action:    models.ActionSetProxy,
				Proxy:     cfg,
				Timestamp: time.Now().UnixMilli(),
			})
		}()
	}
}

func (h *Hub) SendCommand(deviceID string, cmd models.CommandPayload) error {
	if cmd.Timestamp == 0 {
		cmd.Timestamp = time.Now().UnixMilli()
	}
	// Apps before v4.2 cannot tell whether music is playing and pass any
	// unknown word to Shortcuts, which ignores it: send them the toggle.
	if cmd.Action == models.ActionPlay || cmd.Action == models.ActionPause {
		if dev, ok := h.store.GetDevice(deviceID); !ok || !dev.SupportsPlayback {
			cmd.Action = models.ActionPlayPause
		}
	}
	raw, err := json.Marshal(cmd)
	if err != nil {
		return err
	}
	return h.sendRaw(deviceID, raw)
}

// SendIdentify sends the identify ping to one phone: its app (v4.5+) shows
// the label full screen and answers with "identify" messages. The caller
// checks Device.SupportsIdentify; older apps drop the message.
func (h *Hub) SendIdentify(deviceID string, p models.IdentifyPayload) error {
	p.Type = models.IdentifyType
	if p.Timestamp == 0 {
		p.Timestamp = time.Now().UnixMilli()
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return h.sendRaw(deviceID, raw)
}

func (h *Hub) sendRaw(deviceID string, raw []byte) error {
	h.mu.RLock()
	client, ok := h.clients[deviceID]
	h.mu.RUnlock()

	if !ok {
		return fmt.Errorf("device %s is offline", deviceID)
	}

	select {
	case client.send <- raw:
		return nil
	default:
		return fmt.Errorf("device %s send buffer full", deviceID)
	}
}

func (h *Hub) OnlineDeviceIDs() []string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	ids := make([]string, 0, len(h.clients))
	for id := range h.clients {
		ids = append(ids, id)
	}
	return ids
}

func (h *Hub) IsOnline(deviceID string) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	_, ok := h.clients[deviceID]
	return ok
}

func (c *Client) readPump() {
	defer func() {
		c.hub.mu.Lock()
		if curr, ok := c.hub.clients[c.deviceID]; ok && curr == c {
			delete(c.hub.clients, c.deviceID)
			c.hub.store.SetDeviceOnline(c.deviceID, false)
			c.hub.store.AddTelemetry(models.TelemetryLog{
				ID:       fmt.Sprintf("ws_%d", time.Now().UnixNano()),
				DeviceID: c.deviceID,
				Action:   "WS_DISCONNECTED",
				Status:   "WARN",
				Message:  "Thiết bị đã ngắt kết nối WebSocket",
			})
		}
		c.hub.mu.Unlock()
		_ = c.conn.Close()
	}()

	c.conn.SetReadLimit(maxMessageSize)
	_ = c.conn.SetReadDeadline(time.Now().Add(pongWait))
	c.conn.SetPongHandler(func(string) error {
		_ = c.conn.SetReadDeadline(time.Now().Add(pongWait))
		c.hub.store.SetDeviceOnline(c.deviceID, true)
		return nil
	})

	for {
		_, message, err := c.conn.ReadMessage()
		if err != nil {
			break
		}
		c.handleMessage(message)
	}
}

func (c *Client) handleMessage(raw []byte) {
	var msg clientMessage
	if err := json.Unmarshal(raw, &msg); err != nil {
		return
	}
	now := time.Now()
	switch msg.Type {
	case "heartbeat":
		c.hub.store.TouchShortcutPoll(c.deviceID, now)
		return
	case "ack":
		if msg.TaskID != "" {
			c.hub.resolveAck(c.deviceID, msg.TaskID)
		}
		// The device row shows the last ACK. Logging every ACK filled the
		// 1000-line log within minutes with 200 phones and pushed warnings
		// and alerts out of it.
		c.hub.store.RecordAck(c.deviceID, msg.Action, now)
		return
	case "playback":
		c.hub.store.SetPlaybackState(c.deviceID, msg.State, now)
		return
	case models.IdentifyType:
		c.handleIdentify(msg, now)
		return
	case models.PlatformStatusType:
		c.handlePlatformStatus(msg, now)
		return
	case "proxy_status":
		c.hub.store.SetDeviceTunnelStatus(c.deviceID, msg.State, msg.ExitIP, now)
		return
	}
	if msg.Action == "" {
		return
	}
	tel := msg.TelemetryLog
	tel.ID = fmt.Sprintf("tel_%d", now.UnixNano())
	tel.DeviceID = c.deviceID
	tel.CreatedAt = now
	if tel.Status == "" {
		tel.Status = "OK"
	}
	c.hub.store.AddTelemetry(tel)
	// What the app saw go wrong (Apple Music, app v4.3+) explains why the
	// platform gets paused if its albums keep not playing. It does not
	// count as a failure itself: the engine already counts that album.
	if tel.Action == "AUTOPLAY_FAILED" && tel.Platform != "" {
		c.hub.store.NotePlatformHint(c.deviceID, tel.Platform, tel.Message, now)
	}
}

func (c *Client) writePump() {
	ticker := time.NewTicker(pingPeriod)
	defer func() {
		ticker.Stop()
		_ = c.conn.Close()
	}()

	for {
		select {
		case msg, ok := <-c.send:
			_ = c.conn.SetWriteDeadline(time.Now().Add(writeWait))
			if !ok {
				_ = c.conn.WriteMessage(websocket.CloseMessage, []byte{})
				return
			}
			if err := c.conn.WriteMessage(websocket.TextMessage, msg); err != nil {
				return
			}
		case <-ticker.C:
			_ = c.conn.SetWriteDeadline(time.Now().Add(writeWait))
			if err := c.conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}

// viaProxy says whether an app of this version reaches the server through
// its proxy while its VPN is up: 5.1 and later, whose VPN has a kill switch
// that sends all traffic into the tunnel.
func viaProxy(appVer string) bool {
	major, rest, _ := strings.Cut(appVer, ".")
	minor, _, _ := strings.Cut(rest, ".")
	ma, err1 := strconv.Atoi(major)
	mi, err2 := strconv.Atoi(minor)
	if err1 != nil || err2 != nil {
		return false
	}
	return ma > 5 || ma == 5 && mi >= 1
}
