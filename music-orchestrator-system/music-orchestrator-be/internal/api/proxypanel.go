package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"music-orchestrator-be/internal/models"
	"music-orchestrator-be/internal/proxypanel"
	"music-orchestrator-be/internal/proxyrotate"
	"music-orchestrator-be/internal/store"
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

// ImportProxyPanel adds every active proxy of one ProxyPanel account to
// the list, under its key, or updates the ones already there (the same
// host, port and login: a proxy pasted by hand becomes the ProxyPanel one,
// keeping its phones). The request names a saved key (key_id), or gives a
// new one (api_key, and a name), saved once it works. With neither, the
// only saved key is used.
func (h *Handler) ImportProxyPanel(w http.ResponseWriter, r *http.Request) {
	var req struct {
		KeyID  string `json:"key_id"`
		APIKey string `json:"api_key"`
		Name   string `json:"name"`
	}
	if r.ContentLength != 0 {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Dữ liệu không hợp lệ"})
			return
		}
	}
	settings := h.store.GetSettings()
	key := strings.TrimSpace(req.APIKey)
	var saved models.ProxyPanelKey
	switch {
	case req.KeyID != "":
		k, ok := settings.PanelKey(req.KeyID)
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Không tìm thấy key ProxyPanel này (đã xoá?)"})
			return
		}
		saved, key = k, k.APIKey
	case key != "":
		if !validProxyPanelKey(key) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "API key ProxyPanel không đúng dạng (ví dụ pt_live_…)"})
			return
		}
	case len(settings.ProxyPanelKeys) == 1:
		saved = settings.ProxyPanelKeys[0]
		key = saved.APIKey
	default:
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
	// The key works: keep it, so its proxies can get new IPs.
	if saved.ID == "" {
		if saved, err = h.store.SaveProxyPanelKey(req.Name, key); err != nil {
			writePanelKeyError(w, err)
			return
		}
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
		ep := res.ep.ProxyEndpoint
		ep.PanelKeyID = saved.ID
		items = append(items, ep)
	}
	added, updated := 0, 0
	if len(items) > 0 {
		added, updated = h.store.UpsertProxies(items)
	}
	// Proxies imported with this key before that the account no longer
	// has: left in the list (phones may use them) and named, to delete by
	// hand.
	var gone []string
	for _, p := range h.store.ListProxies() {
		if p.PanelKeyID == saved.ID && p.ProxyPanelID != "" && !inAccount[p.ProxyPanelID] {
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
		"key":             panelKeyView{ID: saved.ID, Name: saved.Name},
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
	}
	if _, ok := h.store.GetSettings().PanelKey(p.PanelKeyID); !ok {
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

// panelKeyView is a ProxyPanel key as the dashboard gets it: never the
// key itself.
type panelKeyView struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func panelKeyViews(keys []models.ProxyPanelKey) []panelKeyView {
	out := make([]panelKeyView, len(keys))
	for i, k := range keys {
		out[i] = panelKeyView{ID: k.ID, Name: k.Name}
	}
	return out
}

func writePanelKeyError(w http.ResponseWriter, err error) {
	var inUse *store.PanelKeyInUseError
	switch {
	case errors.Is(err, store.ErrPanelKeyNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Không tìm thấy key ProxyPanel này (đã xoá?)"})
	case errors.Is(err, store.ErrPanelKeyNameTaken):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Đã có key ProxyPanel tên này: đặt tên khác"})
	case errors.As(err, &inUse):
		writeJSON(w, http.StatusConflict, map[string]string{"error": fmt.Sprintf(
			"Không xoá được: %d máy đang dùng %d proxy của key này. Gỡ các máy đó khỏi proxy (nút Gán máy) rồi xoá lại.", inUse.Devices, inUse.Proxies)})
	default:
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
	}
}

// UpdateProxyPanelKey renames a ProxyPanel key, or replaces its API key
// (when ProxyPanel gave the account a new one: it is checked first).
func (h *Handler) UpdateProxyPanelKey(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name   string `json:"name"`
		APIKey string `json:"api_key"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Dữ liệu không hợp lệ"})
		return
	}
	id := r.PathValue("id")
	if _, ok := h.store.GetSettings().PanelKey(id); !ok {
		writePanelKeyError(w, store.ErrPanelKeyNotFound)
		return
	}
	key := strings.TrimSpace(req.APIKey)
	if key != "" {
		if !validProxyPanelKey(key) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "API key ProxyPanel không đúng dạng (ví dụ pt_live_…)"})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		if _, err := h.panel(key).List(ctx); err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "ProxyPanel không nhận key mới: " + err.Error()})
			return
		}
	}
	k, err := h.store.UpdateProxyPanelKey(id, req.Name, key)
	if err != nil {
		writePanelKeyError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"key": panelKeyView{ID: k.ID, Name: k.Name}})
}

// DeleteProxyPanelKey removes a ProxyPanel key and the proxies imported
// with it; refused while phones use any of them.
func (h *Handler) DeleteProxyPanelKey(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	k, _ := h.store.GetSettings().PanelKey(id)
	removed, err := h.store.DeleteProxyPanelKey(id)
	if err != nil {
		writePanelKeyError(w, err)
		return
	}
	h.store.AddTelemetry(models.TelemetryLog{
		ID:      fmt.Sprintf("ppkey_del_%d", time.Now().UnixNano()),
		Action:  "PROXYPANEL_KEY_DELETED",
		Status:  "OK",
		Message: fmt.Sprintf("Đã xoá key ProxyPanel '%s' và %d proxy của key đó.", k.Name, removed),
	})
	writeJSON(w, http.StatusOK, map[string]any{"removed": removed})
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
