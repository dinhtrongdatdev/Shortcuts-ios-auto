package models

import "time"

type ProxyEndpoint struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	Host          string    `json:"host"`
	Port          int       `json:"port"`
	Username      string    `json:"username,omitempty"`
	Password      string    `json:"-"`
	Status        string    `json:"status"`
	ExitIP        string    `json:"exit_ip"`
	LatencyMs     int       `json:"latency_ms"`
	LastCheckedAt time.Time `json:"last_checked_at"`
	LastError     string    `json:"last_error"`
	// The devices using this proxy; one proxy can serve many. Each device's
	// ProxyID is the record of the assignment: the store fills this in when
	// it hands proxies out and never saves it.
	AssignedDeviceIDs []string `json:"assigned_device_ids,omitempty"`
}

const (
	ProxyStatusUnknown = "unknown"
	ProxyStatusLive    = "live"
	ProxyStatusDead    = "dead"
)

// ProxyConfig is the payload pushed to the iOS app over WebSocket.
type ProxyConfig struct {
	Enabled  bool   `json:"enabled"`
	Host     string `json:"host,omitempty"`
	Port     int    `json:"port,omitempty"`
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
	ExitIP   string `json:"exit_ip,omitempty"`
}

const (
	ActionSetProxy ActionType = "set_proxy"

	TunnelDisconnected = "disconnected"
	TunnelConnecting   = "connecting"
	TunnelConnected    = "connected"
	TunnelError        = "error"

	DeviceProxyNone = "none"
)
