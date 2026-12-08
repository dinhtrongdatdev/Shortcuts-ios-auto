package alert

import (
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"music-orchestrator-be/internal/models"
)

// Proxy alerts: a proxy that phones use stops working, or a phone's VPN
// stays down. Either way the phones hold (scheduler, proxyhold.go) so
// they never play through their own IP; the alert says so. Each outage is
// reported once, and its end once (with "Báo khi kết nối lại").

// proxyOutage is a dead proxy known to the monitor.
type proxyOutage struct {
	name  string
	since time.Time
}

// proxyEvent is a proxy going dead or working again, with its phones.
type proxyEvent struct {
	proxy  models.ProxyEndpoint
	phones []*models.Device
	since  time.Time
}

// tunnelEvent is a phone's VPN down past the threshold, or back.
type tunnelEvent struct {
	dev   *models.Device
	since time.Time
}

// checkProxies compares the dead proxies that phones use with the ones
// known, and returns those that work again and those newly dead. A proxy
// deleted or left by its phones is forgotten without a message. Called
// with m.mu held.
func (m *Monitor) checkProxies(devs []*models.Device, enabled, onRecovery bool, now time.Time) (back, down []proxyEvent) {
	byID := make(map[string]*models.Device, len(devs))
	for _, d := range devs {
		byID[d.ID] = d
	}
	phonesOf := func(p models.ProxyEndpoint) []*models.Device {
		var out []*models.Device
		for _, id := range p.AssignedDeviceIDs {
			if d, ok := byID[id]; ok {
				out = append(out, d)
			}
		}
		slices.SortFunc(out, byName)
		return out
	}
	used := make(map[string]bool)
	for _, p := range m.store.AssignedProxies() {
		used[p.ID] = true
		known, was := m.proxies[p.ID]
		switch {
		case p.Status == models.ProxyStatusDead && !was:
			m.proxies[p.ID] = proxyOutage{name: p.Name, since: now}
			if enabled {
				down = append(down, proxyEvent{proxy: p, phones: phonesOf(p), since: now})
			}
		case p.Status == models.ProxyStatusLive && was:
			delete(m.proxies, p.ID)
			if enabled && onRecovery {
				back = append(back, proxyEvent{proxy: p, phones: phonesOf(p), since: known.since})
			}
		}
	}
	for id := range m.proxies {
		if !used[id] {
			delete(m.proxies, id)
		}
	}
	return back, down
}

// checkTunnels finds phones whose VPN has been down (error, disconnected,
// stuck connecting) for threshold while they are online and their proxy
// works (a dead proxy has its own alert, an offline phone too), and those
// whose VPN is connected again. Called with m.mu held.
func (m *Monitor) checkTunnels(devs []*models.Device, enabled, onRecovery bool, threshold time.Duration, now time.Time) (back, down []tunnelEvent) {
	present := make(map[string]bool, len(devs))
	for _, d := range devs {
		present[d.ID] = true
		since, was := m.tunnels[d.ID]
		if was {
			switch {
			case d.ProxyID != "" && d.TunnelState == models.TunnelConnected:
				delete(m.tunnels, d.ID)
				if enabled && onRecovery {
					back = append(back, tunnelEvent{dev: d, since: since})
				}
			case d.ProxyID == "" || !d.Online:
				// Off the proxy, or offline (reported as such): over.
				delete(m.tunnels, d.ID)
			}
			continue
		}
		if d.ProxyID == "" || !d.Online || d.ProxyStatus != models.ProxyStatusLive ||
			d.TunnelState == "" || d.TunnelState == models.TunnelConnected ||
			d.TunnelStateAt.Before(m.startedAt) || now.Sub(d.TunnelStateAt) < threshold {
			continue
		}
		m.tunnels[d.ID] = d.TunnelStateAt
		if enabled {
			down = append(down, tunnelEvent{dev: d, since: d.TunnelStateAt})
		}
	}
	for id := range m.tunnels {
		if !present[id] {
			delete(m.tunnels, id)
		}
	}
	return back, down
}

func phoneNames(devs []*models.Device) string {
	names := make([]string, len(devs))
	for i, d := range devs {
		names[i] = phoneName(d)
	}
	return strings.Join(names, ", ")
}

func phoneIDs(devs []*models.Device) []string {
	ids := make([]string, len(devs))
	for i, d := range devs {
		ids[i] = d.ID
	}
	return ids
}

// shortErr keeps a proxy error readable in a message.
func shortErr(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "không rõ lỗi"
	}
	if utf8.RuneCountInString(s) > 150 {
		s = string([]rune(s)[:150]) + "…"
	}
	return s
}

func proxyDownMessages(evs []proxyEvent, now time.Time) []Message {
	if len(evs) == 0 {
		return nil
	}
	if len(evs) == 1 {
		e := evs[0]
		text := fmt.Sprintf("⚠️ Proxy '%s' (%s:%d) không kết nối được từ %s: %s.",
			e.proxy.Name, e.proxy.Host, e.proxy.Port, e.since.Format(timeFmt), shortErr(e.proxy.LastError))
		text += fmt.Sprintf("\n%d iPhone dùng proxy này đã tạm dừng (tắt nhạc, không mở album) để không phát bằng IP thật: %s.",
			len(e.phones), phoneNames(e.phones))
		text += "\nKiểm tra proxy, bấm Đổi IP hoặc gán proxy khác trên dashboard."
		return []Message{{Event: EventProxyDown, DeviceIDs: phoneIDs(e.phones), Text: text}}
	}
	var lines []line
	for _, e := range evs {
		lines = append(lines, line{text: fmt.Sprintf("• '%s' (%s:%d): %s — %s",
			e.proxy.Name, e.proxy.Host, e.proxy.Port, shortErr(e.proxy.LastError), phoneNames(e.phones))})
	}
	msgs := grouped(EventProxyDown, lines,
		fmt.Sprintf("⚠️ %d proxy không kết nối được từ %s (các iPhone dùng chúng đã tạm dừng)", len(evs), now.Format(timeFmt)),
		"Kiểm tra proxy, bấm Đổi IP hoặc gán proxy khác trên dashboard.")
	return withPhoneIDs(msgs, evs)
}

func proxyBackMessages(evs []proxyEvent, now time.Time) []Message {
	if len(evs) == 0 {
		return nil
	}
	if len(evs) == 1 {
		e := evs[0]
		text := fmt.Sprintf("✅ Proxy '%s' hoạt động lại lúc %s, sau %s. %d iPhone chạy tiếp: %s.",
			e.proxy.Name, now.Format(timeFmt), HumanDuration(now.Sub(e.since)), len(e.phones), phoneNames(e.phones))
		return []Message{{Event: EventProxyBack, DeviceIDs: phoneIDs(e.phones), Text: text}}
	}
	var lines []line
	for _, e := range evs {
		lines = append(lines, line{text: fmt.Sprintf("• '%s' sau %s — %s", e.proxy.Name, HumanDuration(now.Sub(e.since)), phoneNames(e.phones))})
	}
	return withPhoneIDs(grouped(EventProxyBack, lines,
		fmt.Sprintf("✅ %d proxy hoạt động lại lúc %s, các iPhone chạy tiếp", len(evs), now.Format(timeFmt)), ""), evs)
}

// withPhoneIDs files grouped proxy messages under every phone they name.
func withPhoneIDs(msgs []Message, evs []proxyEvent) []Message {
	var ids []string
	for _, e := range evs {
		ids = append(ids, phoneIDs(e.phones)...)
	}
	for i := range msgs {
		msgs[i].DeviceIDs = ids
	}
	return msgs
}

func tunnelDownMessages(evs []tunnelEvent, now time.Time) []Message {
	if len(evs) == 0 {
		return nil
	}
	if len(evs) == 1 {
		d := evs[0].dev
		text := fmt.Sprintf("⚠️ VPN của %s không kết nối được từ %s (đã %s, trạng thái: %s). Máy đã tạm dừng (tắt nhạc, không mở album) để không phát bằng IP thật.",
			phoneName(d), evs[0].since.Format(timeFmt), HumanDuration(now.Sub(evs[0].since)), tunnelStateText(d.TunnelState))
		text += "\nMở app MusicBridge trên máy để bật lại VPN.\n" + phoneRef(d)
		return []Message{{Event: EventTunnelDown, DeviceIDs: []string{d.ID}, Text: text}}
	}
	evs = slices.Clone(evs)
	slices.SortFunc(evs, func(a, b tunnelEvent) int { return byName(a.dev, b.dev) })
	lines := make([]line, len(evs))
	for i, e := range evs {
		lines[i] = line{id: e.dev.ID, text: fmt.Sprintf("• %s từ %s (%s) %s",
			phoneName(e.dev), e.since.Format(timeFmt), tunnelStateText(e.dev.TunnelState), phoneRef(e.dev))}
	}
	return grouped(EventTunnelDown, lines,
		fmt.Sprintf("⚠️ VPN của %d iPhone không kết nối được (các máy đã tạm dừng để không phát bằng IP thật)", len(evs)),
		"Mở app MusicBridge trên các máy để bật lại VPN.")
}

func tunnelBackMessages(evs []tunnelEvent, now time.Time) []Message {
	if len(evs) == 0 {
		return nil
	}
	if len(evs) == 1 {
		d := evs[0].dev
		return []Message{{Event: EventTunnelBack, DeviceIDs: []string{d.ID},
			Text: fmt.Sprintf("✅ VPN của %s kết nối lại lúc %s, sau %s. Máy chạy tiếp.\n%s",
				phoneName(d), now.Format(timeFmt), HumanDuration(now.Sub(evs[0].since)), phoneRef(d))}}
	}
	evs = slices.Clone(evs)
	slices.SortFunc(evs, func(a, b tunnelEvent) int { return byName(a.dev, b.dev) })
	lines := make([]line, len(evs))
	for i, e := range evs {
		lines[i] = line{id: e.dev.ID, text: fmt.Sprintf("• %s sau %s %s", phoneName(e.dev), HumanDuration(now.Sub(e.since)), phoneRef(e.dev))}
	}
	return grouped(EventTunnelBack, lines,
		fmt.Sprintf("✅ VPN của %d iPhone kết nối lại lúc %s, các máy chạy tiếp", len(evs), now.Format(timeFmt)), "")
}

func tunnelStateText(state string) string {
	switch state {
	case models.TunnelError:
		return "lỗi"
	case models.TunnelDisconnected:
		return "đã ngắt"
	case models.TunnelConnecting:
		return "kẹt ở đang kết nối"
	}
	return state
}
