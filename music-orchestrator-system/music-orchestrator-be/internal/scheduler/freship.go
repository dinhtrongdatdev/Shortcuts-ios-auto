package scheduler

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"music-orchestrator-be/internal/models"
)

// rotateRetrySec is how long a phone waits after a failed IP change before
// it tries again.
const rotateRetrySec = 60

// freshIP applies the rule that a phone never opens an album again from an
// IP it already played that album from. It is called before each album: it
// notes the IP the phone opens the album from, and when that IP played the
// album before, it first gives the phone's proxy a new IP (ProxyPanel).
// Every phone on that proxy moves to the new IP with it.
//
// It returns ok to open the album now; otherwise how many seconds to wait
// before the loop looks again (an IP change failed, the proxy changed IP
// less than 3 minutes ago, or the new IP is one the album was played from
// too). failLogged keeps a failing change from being logged on every
// retry.
//
// The IP is the proxy's exit IP while the phone's tunnel is up (or not
// reported), else the phone's own IP: a phone without a working tunnel
// goes out directly, and only gets noted. Without a rotator, without
// ProxyPanel, with the rule turned off, or with no IP known, the album
// opens as before.
func (e *Engine) freshIP(ctx context.Context, deviceID string, item models.MediaItem, failLogged *bool) (float64, bool) {
	dev, ok := e.store.GetDevice(deviceID)
	if !ok {
		return 0, true
	}
	key := item.AlbumKey()
	ip := dev.RemoteIP
	var proxy *models.ProxyEndpoint
	if dev.ProxyID != "" && (dev.TunnelState == models.TunnelConnected || dev.TunnelState == "") {
		if p, ok := e.store.GetProxy(dev.ProxyID); ok {
			proxy = &p
			ip = firstNonEmpty(p.ExitIP, dev.TunnelExitIP, dev.ProxyExitIP)
		}
	}
	if ip == "" {
		return 0, true
	}
	if !e.store.AlbumPlayedFromIP(deviceID, key, ip) {
		e.store.RecordAlbumIP(deviceID, key, ip)
		return 0, true
	}
	if proxy == nil || !proxy.CanRotate() || e.rotator == nil || !e.store.GetSettings().ProxyRotateOn() {
		return 0, true
	}

	e.setState(deviceID, "Đổi IP proxy trước khi mở lại album")
	reason := fmt.Sprintf("máy '%s' sắp mở lại album '%s' (%s) đã phát bằng IP %s.",
		dev.Label(), item.Title, models.PlatformLabel(item.Platform), ip)
	newIP, err := e.rotator.Rotate(ctx, proxy.ID, reason, deviceID)
	if ctx.Err() != nil {
		return 0, false
	}
	// The proxy changed IP less than 3 minutes ago (the macOS app's lock):
	// wait for the rest, it is not a failure.
	var locked interface{ RetryAfter() time.Duration }
	if errors.As(err, &locked) {
		wait := math.Max(1, math.Ceil(locked.RetryAfter().Seconds()))
		e.setState(deviceID, fmt.Sprintf("Chờ %.0fs: proxy vừa đổi IP (mỗi proxy đổi tối đa 1 lần / 3 phút)", wait))
		return wait, false
	}
	if err != nil {
		if !*failLogged {
			*failLogged = true
			e.logEvent(deviceID, "", item.Platform, "PROXY_ROTATE_FAILED", "WARN",
				fmt.Sprintf("Không đổi được IP proxy '%s' trước khi mở lại album '%s' (đã phát bằng IP %s): %v. Máy chờ, thử lại mỗi %ds. Muốn máy phát luôn: tắt \"Tự đổi IP\" ở trang Proxy.",
					proxy.Name, item.Title, ip, err, rotateRetrySec))
		}
		e.setState(deviceID, fmt.Sprintf("Chờ đổi IP proxy (lỗi), thử lại sau %ds", rotateRetrySec))
		return rotateRetrySec, false
	}
	*failLogged = false
	if newIP == "" {
		// ProxyPanel and the proxy did not tell the new IP yet: it is a
		// new one all the same. The monitor fills it in within a minute.
		return 0, true
	}
	if e.store.AlbumPlayedFromIP(deviceID, key, newIP) {
		// The carrier handed back an IP this album was played from: get
		// another one, once the proxy's 3 minutes are up.
		return 1, false
	}
	e.store.RecordAlbumIP(deviceID, key, newIP)
	return 0, true
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
