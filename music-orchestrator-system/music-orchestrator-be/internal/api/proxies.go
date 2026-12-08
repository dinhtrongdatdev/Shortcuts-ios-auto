package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"music-orchestrator-be/internal/models"
	"music-orchestrator-be/internal/proxycheck"
	"music-orchestrator-be/internal/store"
)

func (h *Handler) ListProxies(w http.ResponseWriter, r *http.Request) {
	proxies := h.store.ListProxies()
	if proxies == nil {
		proxies = []models.ProxyEndpoint{}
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
		ep.ID = fmt.Sprintf("proxy_%s_%d", ep.Host, ep.Port)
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
	p, ok := h.store.GetProxy(id)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Không tìm thấy proxy"})
		return
	}
	if p.AssignedDeviceID != "" {
		h.pushProxyToDevice(p.AssignedDeviceID, false)
	}
	if err := h.store.DeleteProxy(id); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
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
		if p.Status == models.ProxyStatusDead {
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
	dev, _ := h.store.GetDevice(deviceID)
	h.store.AddTelemetry(models.TelemetryLog{
		ID:       fmt.Sprintf("proxy_%d", time.Now().UnixNano()),
		DeviceID: deviceID,
		Action:   "PROXY_ASSIGNED",
		Status:   "OK",
		Message:  proxyAssignMessage(dev, req.ProxyID),
	})
	writeJSON(w, http.StatusOK, dev)
}

func proxyAssignMessage(dev *models.Device, proxyID string) string {
	if proxyID == "" {
		return fmt.Sprintf("Đã gỡ proxy khỏi máy '%s': traffic ra trực tiếp qua Wi-Fi.", dev.Label())
	}
	return fmt.Sprintf("Đã gán proxy '%s' cho máy '%s'.", proxyID, dev.Label())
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
