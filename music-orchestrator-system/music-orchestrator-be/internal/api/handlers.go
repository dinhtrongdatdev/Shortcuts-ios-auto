package api

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"music-orchestrator-be/internal/auth"
	"music-orchestrator-be/internal/models"
	"music-orchestrator-be/internal/parser"
	"music-orchestrator-be/internal/scheduler"
	"music-orchestrator-be/internal/store"
	"music-orchestrator-be/internal/ws"
)

type Handler struct {
	store   *store.Store
	authMgr *auth.Manager
	hub     *ws.Hub
	engine  *scheduler.Engine
}

func NewHandler(st *store.Store, am *auth.Manager, hub *ws.Hub, eng *scheduler.Engine) *Handler {
	return &Handler{store: st, authMgr: am, hub: hub, engine: eng}
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func (h *Handler) Health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "ok",
		"time":   time.Now().Format(time.RFC3339),
	})
}

// --- Auth Endpoints ---

func (h *Handler) Login(w http.ResponseWriter, r *http.Request) {
	if !h.authMgr.CheckRateLimit(r) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "Quá nhiều lần thử đăng nhập. Vui lòng đợi 1 phút."})
		return
	}
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Dữ liệu không hợp lệ"})
		return
	}
	sess, err := h.authMgr.Login(strings.TrimSpace(req.Username), req.Password)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "Sai tên đăng nhập hoặc mật khẩu"})
		return
	}
	h.authMgr.ResetRateLimit(r)
	h.authMgr.SetSessionCookie(w, r, sess)
	writeJSON(w, http.StatusOK, map[string]any{
		"authenticated": true,
		"username":      sess.Username,
	})
}

func (h *Handler) Logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(auth.SessionCookieName); err == nil && c.Value != "" {
		h.store.DeleteSession(c.Value)
	}
	h.authMgr.ClearSessionCookie(w)
	writeJSON(w, http.StatusOK, map[string]bool{"logged_out": true})
}

func (h *Handler) ChangePassword(w http.ResponseWriter, r *http.Request) {
	var req struct {
		OldPassword string `json:"old_password"`
		NewPassword string `json:"new_password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Dữ liệu không hợp lệ"})
		return
	}
	sess, err := h.authMgr.ChangePassword(req.OldPassword, req.NewPassword)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	h.authMgr.SetSessionCookie(w, r, sess)
	writeJSON(w, http.StatusOK, map[string]any{"updated": true})
}

func (h *Handler) RotateDeviceToken(w http.ResponseWriter, r *http.Request) {
	tok, err := h.authMgr.RotateDeviceToken()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"device_api_token": tok})
}

func (h *Handler) GetAdminProfileAndSettings(w http.ResponseWriter, r *http.Request) {
	adm := h.store.GetAdmin()
	st := h.store.GetSettings()
	writeJSON(w, http.StatusOK, map[string]any{
		"admin": map[string]any{
			"username":            adm.Username,
			"must_change_pass":    adm.MustChangePass,
			"password_updated_at": adm.PasswordUpdatedAt,
		},
		"settings": st,
	})
}

func (h *Handler) UpdateSettings(w http.ResponseWriter, r *http.Request) {
	// Pointers so a field left out of the request keeps its current value
	// (a missing int would otherwise decode as 0 and reset quiet hours).
	var req struct {
		QuietStartHour    *int    `json:"quiet_start_hour"`
		QuietEndHour      *int    `json:"quiet_end_hour"`
		DefaultPollSec    *int    `json:"default_poll_sec"`
		VoiceControlSleep *bool   `json:"voice_control_sleep"`
		RandomAlbumOrder  *bool   `json:"random_album_order"`
		AutoStartDevices  *bool   `json:"auto_start_devices"`
		SyncURL           *string `json:"sync_url"`
		SyncFormat        *string `json:"sync_format"`
		SyncIntervalMin   *int    `json:"sync_interval_min"`
		// Raw so that "sync_preset": null (clear) differs from leaving it out.
		SyncPreset json.RawMessage `json:"sync_preset"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	bad := func(msg string) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": msg})
	}

	// Validate the scheduled-sync fields before changing anything.
	current := h.store.GetSettings()
	syncURL, syncFormat, syncInterval := current.SyncURL, current.SyncFormat, current.SyncIntervalMin
	if req.SyncURL != nil {
		syncURL = strings.TrimSpace(*req.SyncURL)
		if syncURL != "" {
			u, err := url.Parse(syncURL)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
				bad("URL đồng bộ phải bắt đầu bằng http:// hoặc https://")
				return
			}
		}
	}
	if req.SyncFormat != nil {
		syncFormat = strings.ToLower(strings.TrimSpace(*req.SyncFormat))
		if syncFormat != "txt" && syncFormat != "xml" && syncFormat != "json" {
			bad("Định dạng đồng bộ phải là txt, xml hoặc json")
			return
		}
	}
	if req.SyncIntervalMin != nil {
		syncInterval = *req.SyncIntervalMin
		if syncInterval != 0 && (syncInterval < 5 || syncInterval > 1440) {
			bad("Chu kỳ đồng bộ: 0 (tắt) hoặc từ 5 đến 1440 phút")
			return
		}
	}
	if syncInterval > 0 && syncURL == "" {
		bad("Cần nhập URL danh sách để bật đồng bộ tự động")
		return
	}
	presetGiven, clearPreset := len(req.SyncPreset) > 0, string(bytes.TrimSpace(req.SyncPreset)) == "null"
	var syncPreset *models.RulePreset
	if presetGiven && !clearPreset {
		syncPreset = &models.RulePreset{}
		if err := json.Unmarshal(req.SyncPreset, syncPreset); err != nil {
			bad("Preset đồng bộ không hợp lệ: " + err.Error())
			return
		}
		if err := syncPreset.Validate(); err != nil {
			bad("Preset đồng bộ: " + err.Error())
			return
		}
	}

	updated := h.store.UpdateSettings(func(st *models.SystemSettings) {
		if req.QuietStartHour != nil && *req.QuietStartHour >= 0 && *req.QuietStartHour <= 23 {
			st.QuietStartHour = *req.QuietStartHour
		}
		if req.QuietEndHour != nil && *req.QuietEndHour >= 0 && *req.QuietEndHour <= 23 {
			st.QuietEndHour = *req.QuietEndHour
		}
		if req.DefaultPollSec != nil && *req.DefaultPollSec >= 2 && *req.DefaultPollSec <= 60 {
			st.DefaultPollSec = *req.DefaultPollSec
		}
		if req.VoiceControlSleep != nil {
			st.VoiceControlSleep = *req.VoiceControlSleep
		}
		if req.RandomAlbumOrder != nil {
			st.RandomAlbumOrder = *req.RandomAlbumOrder
		}
		if req.AutoStartDevices != nil {
			st.AutoStartDevices = *req.AutoStartDevices
		}
		st.SyncURL, st.SyncFormat, st.SyncIntervalMin = syncURL, syncFormat, syncInterval
		if presetGiven {
			st.SyncPreset = syncPreset
		}
	})
	writeJSON(w, http.StatusOK, updated)
}

// --- Device & Scheduler Endpoints ---

func (h *Handler) RegisterDevice(w http.ResponseWriter, r *http.Request) {
	var req struct {
		DeviceID  string `json:"device_id"`
		Name      string `json:"name"`
		OSVersion string `json:"os_version"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.DeviceID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "device_id is required"})
		return
	}
	dev := h.store.UpsertDevice(req.DeviceID, req.Name, req.OSVersion, r.RemoteAddr)
	writeJSON(w, http.StatusOK, dev)
}

func (h *Handler) ListDevices(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, h.store.ListDevices())
}

func (h *Handler) DeleteDevice(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	h.engine.StopDeviceWorker(id)
	h.store.DeleteDevice(id)
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

func (h *Handler) SendDeviceCommand(w http.ResponseWriter, r *http.Request) {
	deviceID := r.PathValue("id")
	var cmd models.CommandPayload
	if err := json.NewDecoder(r.Body).Decode(&cmd); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if cmd.TaskID == "" {
		cmd.TaskID = fmt.Sprintf("manual_%d", time.Now().UnixMilli())
	}
	if cmd.NextPollSec <= 0 {
		cmd.NextPollSec = h.store.GetSettings().DefaultPollSec
	}
	if err := h.hub.SendCommand(deviceID, cmd); err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sent": true, "command": cmd})
}

func (h *Handler) StartWorker(w http.ResponseWriter, r *http.Request) {
	deviceID := r.PathValue("id")
	if err := h.engine.StartDeviceWorker(deviceID); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"worker_running": true, "device_id": deviceID})
}

func (h *Handler) StopWorker(w http.ResponseWriter, r *http.Request) {
	deviceID := r.PathValue("id")
	h.engine.StopDeviceWorker(deviceID)
	writeJSON(w, http.StatusOK, map[string]any{"worker_running": false, "device_id": deviceID})
}

func (h *Handler) BatchDeviceAction(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Action string `json:"action"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	switch req.Action {
	case "start_all":
		count := h.engine.StartAllOnline()
		writeJSON(w, http.StatusOK, map[string]any{"started": count})
	case "stop_all":
		h.engine.StopAll()
		writeJSON(w, http.StatusOK, map[string]any{"stopped": true})
	case "play_pause", "next":
		sent := 0
		pollSec := h.store.GetSettings().DefaultPollSec
		for _, id := range h.hub.OnlineDeviceIDs() {
			err := h.hub.SendCommand(id, models.CommandPayload{
				TaskID:      fmt.Sprintf("batch_%d", time.Now().UnixMilli()),
				Action:      models.ActionType(req.Action),
				NextPollSec: pollSec,
			})
			if err == nil {
				sent++
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"sent": sent})
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unsupported batch action"})
	}
}

// --- Catalog Endpoints ---

func (h *Handler) GetCatalog(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, h.store.GetCatalog())
}

// importRequest is the JSON form of a catalog import. The v4 form (raw
// catalog text as the body, format and mode in the query) still works.
type importRequest struct {
	Format string             `json:"format"`
	Mode   string             `json:"mode"`
	Raw    *string            `json:"raw"`
	Preset *models.RulePreset `json:"preset"`
}

// decodeImportRequest recognises the JSON form: an object with a "raw" key.
// A v4 JSON catalog is an array, so it is never mistaken for one.
func decodeImportRequest(body []byte) (importRequest, bool) {
	var req importRequest
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return req, false
	}
	if err := json.Unmarshal(trimmed, &req); err != nil || req.Raw == nil {
		return req, false
	}
	return req, true
}

// noItemsError explains an import that produced nothing, so the admin knows
// the current list was kept.
func noItemsError(skipped int) map[string]any {
	return map[string]any{
		"error":   fmt.Sprintf("Không có album hợp lệ nào (đã bỏ qua %d dòng/mục không hợp lệ). Danh sách hiện tại được giữ nguyên.", skipped),
		"skipped": skipped,
	}
}

func (h *Handler) ImportCatalog(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 5<<20))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	format := r.URL.Query().Get("format")
	mode := r.URL.Query().Get("mode")
	raw := body
	var preset *models.RulePreset
	if req, ok := decodeImportRequest(body); ok {
		if req.Format != "" {
			format = req.Format
		}
		if req.Mode != "" {
			mode = req.Mode
		}
		raw = []byte(*req.Raw)
		preset = req.Preset
	}
	if format == "" {
		format = "txt"
	}
	if err := preset.Validate(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	items, skipped, err := parser.ParseCatalogWithPreset(format, raw, preset)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	// Never let a bad paste wipe the list that is playing.
	if len(items) == 0 {
		writeJSON(w, http.StatusBadRequest, noItemsError(skipped))
		return
	}

	updated := h.store.SetCatalog(items, mode != "append")
	writeJSON(w, http.StatusOK, map[string]any{
		"imported": len(items),
		"skipped":  skipped,
		"total":    len(updated),
		"items":    updated,
	})
}

func (h *Handler) SyncCatalogURL(w http.ResponseWriter, r *http.Request) {
	var req struct {
		URL    string             `json:"url"`
		Format string             `json:"format"`
		Mode   string             `json:"mode"`
		Preset *models.RulePreset `json:"preset"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.URL == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "URL không hợp lệ"})
		return
	}
	if req.Format == "" {
		req.Format = "txt"
	}
	if err := req.Preset.Validate(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	items, skipped, err := parser.FetchAndParseURLWithPreset(req.URL, req.Format, req.Preset)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	// A remote error page or a wrong format must not wipe the current list.
	if len(items) == 0 {
		writeJSON(w, http.StatusBadRequest, noItemsError(skipped))
		return
	}
	updated := h.store.SetCatalog(items, req.Mode != "append")
	writeJSON(w, http.StatusOK, map[string]any{
		"imported": len(items),
		"skipped":  skipped,
		"total":    len(updated),
		"items":    updated,
	})
}

func (h *Handler) DeleteCatalogItem(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	updated := h.store.DeleteCatalogItem(id)
	writeJSON(w, http.StatusOK, updated)
}

// --- Telemetry Endpoints ---

func (h *Handler) PostTelemetry(w http.ResponseWriter, r *http.Request) {
	var entry models.TelemetryLog
	if err := json.NewDecoder(r.Body).Decode(&entry); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if entry.ID == "" {
		entry.ID = fmt.Sprintf("tel_%d", time.Now().UnixNano())
	}
	h.store.AddTelemetry(entry)
	writeJSON(w, http.StatusOK, map[string]bool{"recorded": true})
}

func (h *Handler) ListTelemetry(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, h.store.ListTelemetry(200))
}

func (h *Handler) ExportTelemetryCSV(w http.ResponseWriter, r *http.Request) {
	logs := h.store.ListTelemetry(1000)
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", "attachment; filename=telemetry_export.csv")
	writer := csv.NewWriter(w)
	_ = writer.Write([]string{"ID", "Time", "DeviceID", "Platform", "Action", "Status", "Message"})
	for _, l := range logs {
		_ = writer.Write([]string{
			l.ID,
			l.CreatedAt.Format(time.RFC3339),
			l.DeviceID,
			string(l.Platform),
			l.Action,
			l.Status,
			l.Message,
		})
	}
	writer.Flush()
}
