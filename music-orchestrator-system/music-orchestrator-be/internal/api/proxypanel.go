package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"music-orchestrator-be/internal/models"
	"music-orchestrator-be/internal/proxypanel"
	"music-orchestrator-be/internal/proxyrotate"
)

// proxyPanelAPI is the part of the ProxyPanel API the import uses.
type proxyPanelAPI interface {
	List(ctx context.Context) ([]proxypanel.Proxy, error)
	proxyrotate.CredentialSource
}

// SetRotator lets the dashboard give proxies a new IP and see which are
// getting one.
func (h *Handler) SetRotator(r *proxyrotate.Rotator) {
	h.rotator = r
}

func (h *Handler) panel(key string) proxyPanelAPI {
	if h.newPanel != nil {
		return h.newPanel(key)
	}
	return proxypanel.New(key)
}

// validProxyPanelKey accepts what looks like an API key: one word, no
// spaces (ProxyPanel's look like pt_live_…).
func validProxyPanelKey(k string) bool {
	return len(k) >= 10 && len(k) <= 200 && !strings.ContainsAny(k, " \t\r\n")
}

// ImportProxyPanel adds every active proxy of the ProxyPanel account to the
// list, or updates the ones already there (the same host, port and login:
// a proxy pasted by hand becomes the ProxyPanel one, keeping its phones).
// A key in the request is used, and saved once it works; otherwise the
// saved one.
func (h *Handler) ImportProxyPanel(w http.ResponseWriter, r *http.Request) {
	var req struct {
		APIKey string `json:"api_key"`
	}
	if r.ContentLength != 0 {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Dữ liệu không hợp lệ"})
			return
		}
	}
	key := strings.TrimSpace(req.APIKey)
	settings := h.store.GetSettings()
	if key != "" && !validProxyPanelKey(key) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "API key ProxyPanel không đúng dạng (ví dụ pt_live_…)"})
		return
	}
	if key == "" {
		key = settings.ProxyPanelAPIKey
	}
	if key == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Nhập API key ProxyPanel (tạo ở mục API trong tài khoản ProxyPanel)"})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	pp := h.panel(key)
	list, err := pp.List(ctx)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "Không lấy được danh sách proxy từ ProxyPanel: " + err.Error()})
		return
	}
	// The key works: keep it, so proxies can get new IPs.
	if req.APIKey != "" {
		h.store.UpdateSettings(func(st *models.SystemSettings) { st.ProxyPanelAPIKey = key })
	}

	// Connection details of each running proxy, 4 at a time. A proxy with
	// no password gets the default one (as the macOS app).
	def := proxyrotate.DefaultsFrom(settings)
	type result struct {
		ep  proxyrotate.Endpoint
		err error
	}
	var inactive, passwordSet, passwordFailed, failed []string
	inAccount := make(map[string]bool, len(list))
	results := make([]*result, len(list))
	var wg sync.WaitGroup
	slots := make(chan struct{}, 4)
	for i, p := range list {
		inAccount[p.ID] = true
		if p.State != "" && p.State != "active" {
			inactive = append(inactive, fmt.Sprintf("%s (%s)", firstNonEmptyStr(p.Label, p.ID), p.State))
			continue
		}
		wg.Add(1)
		go func(i int, p proxypanel.Proxy) {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			ep, err := proxyrotate.EndpointFor(ctx, pp, p, def)
			results[i] = &result{ep, err}
		}(i, p)
	}
	wg.Wait()
	var items []models.ProxyEndpoint
	for i, res := range results {
		if res == nil {
			continue
		}
		name := firstNonEmptyStr(list[i].Label, list[i].ID)
		if res.err != nil {
			failed = append(failed, fmt.Sprintf("%s: %v", name, res.err))
			continue
		}
		proxyrotate.LogPassword(h.store, name, res.ep)
		switch {
		case res.ep.PasswordSet:
			passwordSet = append(passwordSet, name)
		case res.ep.PasswordErr != nil:
			passwordFailed = append(passwordFailed, fmt.Sprintf("%s: %v", name, res.ep.PasswordErr))
		}
		items = append(items, res.ep.ProxyEndpoint)
	}
	added, updated := 0, 0
	if len(items) > 0 {
		added, updated = h.store.UpsertProxies(items)
	}
	// Proxies imported before that the account no longer has: left in the
	// list (phones may use them) and named, to delete by hand.
	var gone []string
	for _, p := range h.store.ListProxies() {
		if p.ProxyPanelID != "" && !inAccount[p.ProxyPanelID] {
			gone = append(gone, p.Name)
		}
	}
	// Phones on an updated proxy get its current details.
	for _, ep := range items {
		if p, ok := h.store.GetProxy(ep.ID); ok && len(p.AssignedDeviceIDs) > 0 {
			h.PushProxyToUsers(p.ID)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"found":           len(list),
		"added":           added,
		"updated":         updated,
		"inactive":        inactive,
		"password_set":    passwordSet,
		"password_failed": passwordFailed,
		"failed":          failed,
		"gone":            gone,
		"total":           len(h.store.ListProxies()),
	})
}

// RotateProxy starts giving a ProxyPanel proxy a new IP (the dashboard's
// Đổi IP button) and answers at once: a rotation takes 30–90 s, up to
// about 2 minutes of waiting for the new IP, longer than Cloudflare keeps
// a request open. The proxy shows rotating until it is done; the result
// goes to the log.
func (h *Handler) RotateProxy(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if h.rotator == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Máy chủ chưa bật đổi IP"})
		return
	}
	p, ok := h.store.GetProxy(id)
	switch {
	case !ok:
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Không tìm thấy proxy"})
		return
	case !p.CanRotate():
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": proxyrotate.ErrNotProxyPanel.Error()})
		return
	case h.store.GetSettings().ProxyPanelAPIKey == "":
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": proxyrotate.ErrNoKey.Error()})
		return
	}
	// At most one rotation every 3 minutes per proxy (as the macOS app);
	// one already under way is joined.
	if wait := h.rotator.RotateWait(id); wait > 0 && !h.rotator.Busy(id) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": (&proxyrotate.LockedError{Left: wait}).Error()})
		return
	}
	go func() {
		if _, err := h.rotator.Rotate(context.Background(), id, "bấm Đổi IP trên dashboard.", ""); err != nil {
			h.store.AddTelemetry(models.TelemetryLog{
				ID:      fmt.Sprintf("rotate_fail_%d", time.Now().UnixNano()),
				Action:  "PROXY_ROTATE_FAILED",
				Status:  "WARN",
				Message: fmt.Sprintf("Không đổi được IP proxy '%s': %v", p.Name, err),
			})
		}
	}()
	writeJSON(w, http.StatusAccepted, map[string]any{"started": true})
}

// proxyEndpointID names a proxy in the list (proxyrotate.EndpointID).
func proxyEndpointID(host string, port int, username string) string {
	return proxyrotate.EndpointID(host, port, username)
}

// PushProxyToUsers sends the proxy's current details to every phone using
// it (after ProxyPanel changed them).
func (h *Handler) PushProxyToUsers(proxyID string) {
	if h.hub == nil {
		return
	}
	p, ok := h.store.GetProxy(proxyID)
	if !ok {
		return
	}
	for _, devID := range p.AssignedDeviceIDs {
		h.pushProxyToDevice(devID, true)
	}
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
