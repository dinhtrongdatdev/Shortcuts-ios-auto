package ws

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"music-orchestrator-be/internal/models"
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
}

// clientMessage is what the iOS app sends up the socket. App v3 sent bare
// TelemetryLog objects (no "type"); app v4 adds "heartbeat" and "ack".
type clientMessage struct {
	Type string `json:"type"`
	models.TelemetryLog
}

func NewHub(st *store.Store) *Hub {
	return &Hub{
		clients:    make(map[string]*Client),
		store:      st,
		ackWaiters: make(map[ackKey]chan struct{}),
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
	supportsAck := false
	for _, c := range strings.Split(r.URL.Query().Get("caps"), ",") {
		if strings.TrimSpace(c) == "ack" {
			supportsAck = true
		}
	}

	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("[WS] upgrade error for %s: %v", deviceID, err)
		return
	}

	h.store.UpsertDevice(deviceID, deviceName, osVer, r.RemoteAddr)
	h.store.SetDeviceOnline(deviceID, true)
	h.store.SetDeviceClient(deviceID, appVer, supportsAck)
	clientDesc := "app v3 (không có ACK)"
	if supportsAck {
		clientDesc = fmt.Sprintf("app %s, có ACK", appVer)
	}
	h.store.AddTelemetry(models.TelemetryLog{
		ID:       fmt.Sprintf("ws_%d", time.Now().UnixNano()),
		DeviceID: deviceID,
		Action:   "WS_CONNECTED",
		Status:   "OK",
		Message:  fmt.Sprintf("Thiết bị %s (%s) đã kết nối — %s", deviceName, osVer, clientDesc),
	})

	client := &Client{
		hub:      h,
		deviceID: deviceID,
		conn:     conn,
		send:     make(chan []byte, 64),
	}

	h.mu.Lock()
	if old, exists := h.clients[deviceID]; exists {
		// Only close the socket: closing old.send could panic a SendCommand
		// that already holds the old client. The old pumps exit on their
		// next read/write error.
		_ = old.conn.Close()
	}
	h.clients[deviceID] = client
	h.mu.Unlock()

	go client.writePump()
	go client.readPump()

	if h.OnDeviceConnected != nil {
		go h.OnDeviceConnected(deviceID)
	}
}

func (h *Hub) SendCommand(deviceID string, cmd models.CommandPayload) error {
	if cmd.Timestamp == 0 {
		cmd.Timestamp = time.Now().UnixMilli()
	}
	raw, err := json.Marshal(cmd)
	if err != nil {
		return err
	}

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
		c.hub.store.RecordAck(c.deviceID, msg.Action, now)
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
