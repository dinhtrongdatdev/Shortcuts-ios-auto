package scheduler

import (
	"context"
	"fmt"
	"time"

	"music-orchestrator-be/internal/models"
	"music-orchestrator-be/internal/proxycheck"
)

// A phone on a proxy must never play through its own IP: while its proxy
// does not work, or its VPN is not connected, the phone holds. Its music
// is paused, no album is opened and no IP is changed, until both are fine
// again. A hold is not a failure of the album or of its platform.

const (
	// proxyGraceSec is how long, mid-album, a phone's VPN may be down
	// (reconnecting after new proxy details, say) before the album stops.
	proxyGraceSec = 15
	// proxyHoldCheckSec is how often a holding phone looks again.
	proxyHoldCheckSec = 5
	// proxyCheckTimeout bounds the check of a proxy when music stopped.
	proxyCheckTimeout = 10 * time.Second
)

// ProxyChecker checks a proxy now (proxycheck.CheckOne).
type ProxyChecker func(ctx context.Context, p models.ProxyEndpoint) proxycheck.Result

func defaultProxyChecker(ctx context.Context, p models.ProxyEndpoint) proxycheck.Result {
	return proxycheck.CheckOne(ctx, p, proxycheck.DefaultCheckURL)
}

// proxyNotReady says why a phone on a proxy may not open an album now: its
// proxy is not known to work, or its VPN is not connected. "" when it may,
// or when it has no proxy.
func proxyNotReady(dev *models.Device) string {
	if dev.ProxyID == "" {
		return ""
	}
	switch {
	case dev.ProxyStatus == models.ProxyStatusDead:
		return "proxy không kết nối được"
	case dev.ProxyStatus != models.ProxyStatusLive:
		return "proxy chưa kiểm tra xong"
	case dev.TunnelState != models.TunnelConnected:
		return "VPN " + tunnelText(dev.TunnelState)
	}
	return ""
}

// proxyLost says why an album playing must stop: its proxy stopped
// working, or the VPN has been down for proxyGraceSec. "" while it may go
// on.
func (e *Engine) proxyLost(dev *models.Device, now time.Time) string {
	if dev.ProxyID == "" {
		return ""
	}
	if dev.ProxyStatus == models.ProxyStatusDead {
		return "proxy không kết nối được"
	}
	if dev.TunnelState != models.TunnelConnected &&
		(dev.TunnelState == "" || now.Sub(dev.TunnelStateAt) >= e.secs(proxyGraceSec)) {
		return "VPN " + tunnelText(dev.TunnelState)
	}
	return ""
}

func tunnelText(state string) string {
	switch state {
	case models.TunnelError:
		return "lỗi"
	case models.TunnelDisconnected:
		return "đã ngắt"
	case models.TunnelConnecting:
		return "đang kết nối lại"
	case "":
		return "chưa báo trạng thái"
	}
	return state
}

// proxyBroken checks the phone's proxy now, when its music stopped on its
// own: a proxy that does not work explains that, so neither the album nor
// its platform is blamed. A failed check marks the proxy dead, so every
// phone on it holds, until the proxy monitor sees it work again.
func (e *Engine) proxyBroken(ctx context.Context, deviceID string) bool {
	dev, ok := e.store.GetDevice(deviceID)
	if !ok || dev.ProxyID == "" || e.checkProxy == nil {
		return false
	}
	if proxyNotReady(dev) != "" {
		return true
	}
	p, ok := e.store.GetProxy(dev.ProxyID)
	if !ok {
		return false
	}
	cctx, cancel := context.WithTimeout(ctx, proxyCheckTimeout)
	defer cancel()
	r := e.checkProxy(cctx, p)
	if r.Status == models.ProxyStatusLive || ctx.Err() != nil {
		return false
	}
	e.store.UpdateProxyHealth(p.ID, models.ProxyStatusDead, "", r.Error, r.LatencyMs, time.Now())
	e.logEvent(deviceID, "", "", "PROXY_CHECK_FAILED", "WARN",
		fmt.Sprintf("Nhạc dừng và proxy '%s' không kết nối được (%s): không tính lỗi cho album hay nền tảng.", p.Name, r.Error))
	return true
}

// holdForProxy keeps a phone whose proxy or VPN failed from playing: the
// music it may still play is paused (apps that know the playback state,
// v4.2+, as for a platform switch), then it waits, opening nothing and
// changing no IP, until the proxy works and the VPN is connected. title
// is the album that was stopped, "" between albums. It reports false when
// the worker should end (stopped, phone offline).
func (e *Engine) holdForProxy(ctx context.Context, deviceID, title string) bool {
	dev, ok := e.store.GetDevice(deviceID)
	if !ok {
		return false
	}
	reason := proxyNotReady(dev)
	if reason == "" {
		reason = "proxy không kết nối được"
	}
	paused := ""
	if p := dev.LastPlatform; p != "" && dev.SupportsPlayback {
		label := models.PlatformLabel(p)
		e.setState(deviceID, fmt.Sprintf("Tắt nhạc %s: %s", label, reason))
		switch e.dispatch(ctx, deviceID, models.CommandPayload{
			TaskID:      fmt.Sprintf("proxy_hold_%s_%d", p, time.Now().UnixNano()),
			Action:      models.ActionPause,
			Platform:    p,
			NextPollSec: e.pollSec(),
		}) {
		case dispatchOK:
			e.store.UpdateDeviceProgress(deviceID, func(d *models.Device) {
				if d.LastPlatform == p {
					d.LastPlatform = "" // paused: the next album need not pause it again
				}
			})
			paused = ", đã tắt nhạc " + label
		case dispatchCancelled, dispatchOffline:
			if ctx.Err() == nil {
				e.logStoppedOffline(deviceID)
			}
			return false
		}
	}
	where := "trước khi mở album"
	if title != "" {
		where = fmt.Sprintf("giữa album '%s'", title)
	}
	e.logEvent(deviceID, "", "", "PROXY_HOLD", "WARN",
		fmt.Sprintf("Tạm dừng máy %s: %s%s. Máy không mở album, không đổi IP cho tới khi proxy và VPN ổn lại, để không phát bằng IP thật.",
			where, reason, paused))
	start := time.Now()
	for {
		e.setState(deviceID, "Tạm dừng: "+reason+" (chờ proxy/VPN)")
		if !e.sleep(ctx, proxyHoldCheckSec) {
			return false
		}
		dev, ok := e.store.GetDevice(deviceID)
		if !ok {
			return false
		}
		if reason = proxyNotReady(dev); reason == "" {
			break
		}
	}
	e.logEvent(deviceID, "", "", "PROXY_RESUMED", "OK",
		fmt.Sprintf("Proxy và VPN ổn lại sau %s: máy chạy tiếp.", durationText(int(time.Since(start).Seconds()))))
	return true
}
