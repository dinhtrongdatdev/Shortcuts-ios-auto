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
	// ProxyPanelID is the proxy's ID at ProxyPanel (proxypanel.io), set by
	// the import from ProxyPanel: such a proxy can be given a new IP.
	ProxyPanelID string `json:"proxypanel_id,omitempty"`
	// PanelKeyID is the ProxyPanel key (SystemSettings.ProxyPanelKeys) the
	// proxy was imported with: it gives the proxy new IPs, and the dashboard
	// groups proxies by it. Empty for a proxy added by hand.
	PanelKeyID string `json:"panel_key_id,omitempty"`
	// Place is where ProxyPanel says the proxy is: "City, ST · Carrier".
	Place string `json:"place,omitempty"`
	// LastRotatedAt is when the proxy last got a new IP from this server.
	LastRotatedAt time.Time `json:"last_rotated_at"`
	// Rotating is true while the proxy is getting a new IP. Filled in for
	// the dashboard; never saved.
	Rotating bool `json:"rotating,omitempty"`
	// RotateWaitSec is how long until the proxy can get a new IP again
	// (at most one every 3 minutes). Filled in for the dashboard; never
	// saved.
	RotateWaitSec int `json:"rotate_wait_sec,omitempty"`
}

// CanRotate reports whether the proxy can be given a new IP (through
// ProxyPanel).
func (p ProxyEndpoint) CanRotate() bool {
	return p.ProxyPanelID != ""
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
	// RotatedAt is when this server last gave the proxy a new IP (Unix
	// seconds; 0 never). An app from 5.5 that sees a later one than its
	// tunnel's restarts the tunnel's engine: the old IP's sessions are dead.
	RotatedAt int64 `json:"rotated_at,omitempty"`
}

const (
	ActionSetProxy ActionType = "set_proxy"

	TunnelDisconnected = "disconnected"
	TunnelConnecting   = "connecting"
	TunnelConnected    = "connected"
	TunnelError        = "error"

	DeviceProxyNone = "none"
)
