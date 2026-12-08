package api

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"music-orchestrator-be/internal/models"
	"music-orchestrator-be/internal/netutil"
	"music-orchestrator-be/internal/proxycheck"
	"music-orchestrator-be/internal/store"
)

func (h *Handler) ListProxies(w http.ResponseWriter, r *http.Request) {
	proxies := h.store.ListProxies()
	if proxies == nil {
		proxies = []models.ProxyEndpoint{}
	}
	if h.rotator != nil {
		for i := range proxies {
			proxies[i].Rotating = h.rotator.Busy(proxies[i].ID)
			proxies[i].RotateWaitSec = int(math.Ceil(h.rotator.RotateWait(proxies[i].ID).Seconds()))
		}
	}
	writeJSON(w, http.StatusOK, proxies)
}

func (h *Handler) ImportProxies(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Raw string `json:"raw"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Dữ liệu không hợp lệ"})
		return
	}
	items := parseProxyLines(req.Raw)
	if len(items) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Không có proxy hợp lệ nào"})
		return
	}
	added, updated := h.store.UpsertProxies(items)
	writeJSON(w, http.StatusOK, map[string]any{
		"added":   added,
		"updated": updated,
		"total":   len(h.store.ListProxies()),
	})
}

var socks5URLRe = regexp.MustCompile(`^socks5://(?:([^:@]+):([^@]+)@)?([^:]+):(\d+)$`)

func parseProxyLines(raw string) []models.ProxyEndpoint {
	var out []models.ProxyEndpoint
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		var ep models.ProxyEndpoint

		if m := socks5URLRe.FindStringSubmatch(line); m != nil {
			ep.Username = m[1]
			ep.Password = m[2]
			ep.Host = m[3]
			port, _ := strconv.Atoi(m[4])
			ep.Port = port
		} else {
			parts := strings.SplitN(line, ":", 4)
			if len(parts) < 2 {
				continue
			}
			ep.Host = strings.TrimSpace(parts[0])
			port, err := strconv.Atoi(strings.TrimSpace(parts[1]))
			if err != nil || port <= 0 || port > 65535 {
				continue
			}
			ep.Port = port
			if len(parts) >= 4 {
				ep.Username = strings.TrimSpace(parts[2])
				ep.Password = strings.TrimSpace(parts[3])
			}
		}
		if ep.Host == "" || ep.Port == 0 {
			continue
		}
		ep.ID = proxyEndpointID(ep.Host, ep.Port, ep.Username)
		ep.Name = fmt.Sprintf("%s:%d", ep.Host, ep.Port)
		ep.Status = models.ProxyStatusUnknown
		out = append(out, ep)
	}
	return out
}

func (h *Handler) CheckProxy(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	p, ok := h.store.GetProxy(id)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Không tìm thấy proxy"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	result := proxycheck.CheckOne(ctx, p, proxycheck.DefaultCheckURL)
	now := time.Now()
	h.store.UpdateProxyHealth(id, result.Status, result.ExitIP, result.Error, result.LatencyMs, now)
	writeJSON(w, http.StatusOK, map[string]any{
		"status":     result.Status,
		"exit_ip":    result.ExitIP,
		"latency_ms": result.LatencyMs,
		"error":      result.Error,
	})
}

func (h *Handler) CheckAllProxies(w http.ResponseWriter, r *http.Request) {
	proxies := h.store.ListProxies()
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	type checkResult struct {
		ID     string `json:"id"`
		Status string `json:"status"`
		ExitIP string `json:"exit_ip"`
		Error  string `json:"error"`
	}
	var results []checkResult
	for _, p := range proxies {
		if ctx.Err() != nil {
			break
		}
		result := proxycheck.CheckOne(ctx, p, proxycheck.DefaultCheckURL)
		h.store.UpdateProxyHealth(p.ID, result.Status, result.ExitIP, result.Error, result.LatencyMs, time.Now())
		results = append(results, checkResult{ID: p.ID, Status: result.Status, ExitIP: result.ExitIP, Error: result.Error})
	}
	if results == nil {
		results = []checkResult{}
	}
	writeJSON(w, http.StatusOK, results)
}

func (h *Handler) DeleteProxy(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	released, err := h.store.DeleteProxy(id)
	if err == store.ErrProxyNotFound {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Không tìm thấy proxy"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	for _, devID := range released {
		h.pushProxyToDevice(devID, false)
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "released": len(released)})
}

// SetProxyDevices makes the listed devices the ones using the proxy: listed
// devices move onto it, devices on it that are not listed come off it.
// Only the devices that changed are told; the others keep their tunnel.
func (h *Handler) SetProxyDevices(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		DeviceIDs []string `json:"device_ids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Dữ liệu không hợp lệ"})
		return
	}
	p, ok := h.store.GetProxy(id)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Không tìm thấy proxy"})
		return
	}
	if len(req.DeviceIDs) > 0 {
		p = h.checkIfUnchecked(r.Context(), p)
	}
	assigned, released, err := h.store.SetProxyDevices(id, req.DeviceIDs)
	switch {
	case err == store.ErrProxyDead:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Proxy đang dead, không thể gán"})
		return
	case err != nil:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	for _, devID := range released {
		h.pushProxyToDevice(devID, false)
		h.logProxyChange(devID, "")
	}
	for _, devID := range assigned {
		h.pushProxyToDevice(devID, true)
		h.logProxyChange(devID, p.Name)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"assigned": len(assigned),
		"released": len(released),
		"total":    len(req.DeviceIDs),
	})
}

// checkIfUnchecked checks a proxy nobody has checked yet and returns it
// with the result. Devices are sent only live proxies, so without the check
// a device put on a new proxy would get nothing until it reconnected.
func (h *Handler) checkIfUnchecked(ctx context.Context, p models.ProxyEndpoint) models.ProxyEndpoint {
	if p.Status != models.ProxyStatusUnknown && p.Status != "" {
		return p
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	result := proxycheck.CheckOne(ctx, p, proxycheck.DefaultCheckURL)
	h.store.UpdateProxyHealth(p.ID, result.Status, result.ExitIP, result.Error, result.LatencyMs, time.Now())
	p.Status, p.ExitIP = result.Status, result.ExitIP
	return p
}

func (h *Handler) logProxyChange(deviceID, proxyName string) {
	dev, ok := h.store.GetDevice(deviceID)
	if !ok {
		return
	}
	h.store.AddTelemetry(models.TelemetryLog{
		ID:       fmt.Sprintf("proxy_%d", time.Now().UnixNano()),
		DeviceID: deviceID,
		Action:   "PROXY_ASSIGNED",
		Status:   "OK",
		Message:  proxyAssignMessage(dev, proxyName),
	})
}

func (h *Handler) AssignDeviceProxy(w http.ResponseWriter, r *http.Request) {
	deviceID := r.PathValue("id")
	var req struct {
		ProxyID string `json:"proxy_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Dữ liệu không hợp lệ"})
		return
	}
	_, ok := h.store.GetDevice(deviceID)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Không tìm thấy thiết bị"})
		return
	}
	if req.ProxyID != "" {
		p, ok := h.store.GetProxy(req.ProxyID)
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Không tìm thấy proxy"})
			return
		}
		if p = h.checkIfUnchecked(r.Context(), p); p.Status == models.ProxyStatusDead {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Proxy đang dead, không thể gán"})
			return
		}
	}
	if err := h.store.AssignDeviceProxy(deviceID, req.ProxyID); err != nil {
		status := http.StatusInternalServerError
		if err == store.ErrProxyNotFound || err == store.ErrProxyDead {
			status = http.StatusBadRequest
		}
		writeJSON(w, status, map[string]string{"error": err.Error()})
		return
	}
	h.pushProxyToDevice(deviceID, req.ProxyID != "")
	proxyName := ""
	if p, ok := h.store.GetProxy(req.ProxyID); ok {
		proxyName = p.Name
	}
	h.logProxyChange(deviceID, proxyName)
	dev, _ := h.store.GetDevice(deviceID)
	writeJSON(w, http.StatusOK, dev)
}

func proxyAssignMessage(dev *models.Device, proxyName string) string {
	if proxyName == "" {
		return fmt.Sprintf("Đã gỡ proxy khỏi máy '%s': traffic ra trực tiếp qua Wi-Fi.", dev.Label())
	}
	return fmt.Sprintf("Đã gán proxy '%s' cho máy '%s'.", proxyName, dev.Label())
}

// DeviceProxy tells a phone which proxy to use now, asked by its VPN
// extension outside the tunnel (app 5.1+). Under the kill switch the app
// reaches the server through its proxy, so a dead proxy cuts it off and
// set_proxy cannot reach it: the extension asks here instead, and the app
// moves to the proxy assigned meanwhile.
//
//	200 {"enabled": false}: no proxy, turn the VPN off.
//	200 config:             the proxy to use.
//	204:                    its proxy does not work now; keep the VPN (and
//	                        the kill switch) as it is.
//
// The request comes from the phone's own IP, noted as its native one.
func (h *Handler) DeviceProxy(w http.ResponseWriter, r *http.Request) {
	deviceID := r.URL.Query().Get("device_id")
	dev, ok := h.store.GetDevice(deviceID)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "unknown device"})
		return
	}
	h.store.UpsertDevice(deviceID, "", "", netutil.ClientIP(r))
	if dev.ProxyID == "" {
		writeJSON(w, http.StatusOK, models.ProxyConfig{Enabled: false})
		return
	}
	cfg := h.store.ProxyConfigForDevice(deviceID)
	if cfg == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	writeJSON(w, http.StatusOK, cfg)
}

func (h *Handler) pushProxyToDevice(deviceID string, enabled bool) {
	if !enabled {
		_ = h.hub.SendCommand(deviceID, models.CommandPayload{
			TaskID:    fmt.Sprintf("proxy_%d", time.Now().UnixMilli()),
			Action:    models.ActionSetProxy,
			Proxy:     &models.ProxyConfig{Enabled: false},
			Timestamp: time.Now().UnixMilli(),
		})
		return
	}
	cfg := h.store.ProxyConfigForDevice(deviceID)
	if cfg == nil {
		return
	}
	_ = h.hub.SendCommand(deviceID, models.CommandPayload{
		TaskID:    fmt.Sprintf("proxy_%d", time.Now().UnixMilli()),
		Action:    models.ActionSetProxy,
		Proxy:     cfg,
		Timestamp: time.Now().UnixMilli(),
	})
}
