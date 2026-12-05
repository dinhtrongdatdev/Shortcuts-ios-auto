package api

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"music-orchestrator-be/internal/alert"
	"music-orchestrator-be/internal/auth"
	"music-orchestrator-be/internal/models"
	"music-orchestrator-be/internal/parser"
	"music-orchestrator-be/internal/scheduler"
	"music-orchestrator-be/internal/store"
	"music-orchestrator-be/internal/trackcount"
	"music-orchestrator-be/internal/ws"
)

type Handler struct {
	store   *store.Store
	authMgr *auth.Manager
	hub     *ws.Hub
	engine  *scheduler.Engine
	// tracks looks up album track totals after the list changes (may be nil).
	tracks *trackcount.Filler
}

func NewHandler(st *store.Store, am *auth.Manager, hub *ws.Hub, eng *scheduler.Engine, tracks *trackcount.Filler) *Handler {
	return &Handler{store: st, authMgr: am, hub: hub, engine: eng, tracks: tracks}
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
	// (a missing int would otherwise decode as 0 and reset the poll interval).
	var req struct {
		DefaultPollSec   *int  `json:"default_poll_sec"`
		RandomAlbumOrder *bool `json:"random_album_order"`
		AutoStartDevices *bool `json:"auto_start_devices"`
		// Network alerts to a webhook (n8n → Zalo).
		AlertEnabled         *bool   `json:"alert_enabled"`
		AlertWebhookURL      *string `json:"alert_webhook_url"`
		AlertOfflineAfterSec *int    `json:"alert_offline_after_sec"`
		AlertOnRecovery      *bool   `json:"alert_on_recovery"`
		AlertWebhookSecret   *string `json:"alert_webhook_secret"`
		AlertZaloGroupID     *string `json:"alert_zalo_group_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	// Validate the alert fields against the saved values before changing
	// anything, so a bad request leaves the settings as they were.
	current := h.store.GetSettings()
	alertURL, alertEnabled := current.AlertWebhookURL, current.AlertEnabled
	if req.AlertWebhookURL != nil {
		alertURL = strings.TrimSpace(*req.AlertWebhookURL)
		if alertURL != "" && !validWebhookURL(alertURL) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "URL webhook phải bắt đầu bằng http:// hoặc https://"})
			return
		}
	}
	if req.AlertEnabled != nil {
		alertEnabled = *req.AlertEnabled
	}
	if alertEnabled && alertURL == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Cần nhập URL webhook (n8n) để bật cảnh báo"})
		return
	}
	if req.AlertOfflineAfterSec != nil && (*req.AlertOfflineAfterSec < 30 || *req.AlertOfflineAfterSec > 3600) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Thời gian chờ trước khi báo: từ 30 đến 3600 giây"})
		return
	}

	updated := h.store.UpdateSettings(func(st *models.SystemSettings) {
		st.AlertWebhookURL, st.AlertEnabled = alertURL, alertEnabled
		if req.AlertOfflineAfterSec != nil {
			st.AlertOfflineAfterSec = *req.AlertOfflineAfterSec
		}
		if req.AlertOnRecovery != nil {
			st.AlertOnRecovery = *req.AlertOnRecovery
		}
		if req.AlertWebhookSecret != nil {
			st.AlertWebhookSecret = strings.TrimSpace(*req.AlertWebhookSecret)
		}
		if req.AlertZaloGroupID != nil {
			st.AlertZaloGroupID = strings.TrimSpace(*req.AlertZaloGroupID)
		}
		if req.DefaultPollSec != nil && *req.DefaultPollSec >= 2 && *req.DefaultPollSec <= 60 {
			st.DefaultPollSec = *req.DefaultPollSec
		}
		if req.RandomAlbumOrder != nil {
			st.RandomAlbumOrder = *req.RandomAlbumOrder
		}
		if req.AutoStartDevices != nil {
			st.AutoStartDevices = *req.AutoStartDevices
		}
	})
	writeJSON(w, http.StatusOK, updated)
}

func validWebhookURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != ""
}

// TestAlert sends a test message to the alert webhook, so the n8n/Zalo side
// can be checked before relying on it. The body may carry form values not
// saved yet (webhook_url, secret, zalo_group_id); what it leaves out comes
// from the saved settings.
func (h *Handler) TestAlert(w http.ResponseWriter, r *http.Request) {
	var req struct {
		WebhookURL  string  `json:"webhook_url"`
		Secret      *string `json:"secret"`
		ZaloGroupID *string `json:"zalo_group_id"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	target := alert.TargetFromSettings(h.store.GetSettings())
	if u := strings.TrimSpace(req.WebhookURL); u != "" {
		target.URL = u
	}
	if req.Secret != nil {
		target.Secret = strings.TrimSpace(*req.Secret)
	}
	if req.ZaloGroupID != nil {
		target.GroupID = strings.TrimSpace(*req.ZaloGroupID)
	}
	if !validWebhookURL(target.URL) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Chưa có URL webhook hợp lệ (http:// hoặc https://)"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	if err := alert.Post(ctx, target, alert.TestPayload(time.Now())); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "Gửi thử thất bại: " + err.Error()})
		return
	}
	h.store.AddTelemetry(models.TelemetryLog{
		ID:      fmt.Sprintf("alert_%d", time.Now().UnixNano()),
		Action:  "ALERT_TEST",
		Status:  "OK",
		Message: "Đã gửi tin nhắn thử tới webhook cảnh báo",
	})
	writeJSON(w, http.StatusOK, map[string]bool{"sent": true})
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

// UpdateDevice saves the name typed for a phone on the dashboard. An empty
// display_name goes back to the iPhone's own name, which the app keeps
// reporting in "name".
func (h *Handler) UpdateDevice(w http.ResponseWriter, r *http.Request) {
	var req struct {
		DisplayName *string `json:"display_name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.DisplayName == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Thiếu display_name"})
		return
	}
	name, err := models.CleanDisplayName(*req.DisplayName)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	dev, ok := h.store.SetDeviceDisplayName(r.PathValue("id"), name)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Không tìm thấy thiết bị này (có thể vừa bị xoá)"})
		return
	}
	writeJSON(w, http.StatusOK, dev)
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
	h.noteManualPlayback(deviceID, cmd.Action)
	if err := h.hub.SendCommand(deviceID, cmd); err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sent": true, "command": cmd})
}

// noteManualPlayback remembers a pause pressed on the dashboard, so the
// engine does not take the paused music for music that stopped on its own
// and reopen the album; Play clears it. A toggle counts as a pause when the
// phone reports music playing. Call it before sending the command: the
// phone may report the new state before SendCommand returns.
func (h *Handler) noteManualPlayback(deviceID string, action models.ActionType) {
	pause := false
	switch action {
	case models.ActionPause:
		pause = true
	case models.ActionPlay:
	case models.ActionPlayPause:
		dev, ok := h.store.GetDevice(deviceID)
		pause = ok && dev.PlaybackState == models.PlaybackPlaying
	default:
		return
	}
	if pause {
		h.store.SetManualPause(deviceID, time.Now())
	} else {
		h.store.SetManualPause(deviceID, time.Time{})
	}
}

// StartWorker is the On switch of one phone. An offline phone is turned On
// too and starts when it connects ("waiting": true); a phone already
// playing keeps its album.
func (h *Handler) StartWorker(w http.ResponseWriter, r *http.Request) {
	deviceID := r.PathValue("id")
	res, err := h.engine.EnableOne(deviceID)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled":        true,
		"worker_running": res != scheduler.EnabledOffline,
		"waiting":        res == scheduler.EnabledOffline,
		"device_id":      deviceID,
	})
}

// StopWorker is the Off switch of one phone: playback ends and the music is
// paused now, or when an offline phone reconnects.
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
	case "enable_all":
		started, waiting, running := h.engine.EnableAll()
		writeJSON(w, http.StatusOK, map[string]any{"started": started, "waiting": waiting, "running": running})
	case "start_all":
		count := h.engine.StartAllOnline()
		writeJSON(w, http.StatusOK, map[string]any{"started": count})
	case "stop_all":
		stopped, offline := h.engine.StopAll()
		writeJSON(w, http.StatusOK, map[string]any{"stopped": stopped, "offline": offline})
	case "play", "pause", "play_pause", "next":
		sent, skipped := 0, 0
		pollSec := h.store.GetSettings().DefaultPollSec
		explicit := req.Action == "play" || req.Action == "pause"
		for _, id := range h.hub.OnlineDeviceIDs() {
			// Apps before v4.2 can only toggle: "pause all" would start
			// the music on a phone that was paused, so they are left out.
			if dev, ok := h.store.GetDevice(id); explicit && (!ok || !dev.SupportsPlayback) {
				skipped++
				continue
			}
			h.noteManualPlayback(id, models.ActionType(req.Action))
			err := h.hub.SendCommand(id, models.CommandPayload{
				TaskID:      fmt.Sprintf("batch_%d", time.Now().UnixMilli()),
				Action:      models.ActionType(req.Action),
				NextPollSec: pollSec,
			})
			if err == nil {
				sent++
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"sent": sent, "skipped": skipped})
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

	h.writeImportResult(w, items, skipped, mode != "append")
}

// writeImportResult adds parsed albums to the list, skipping those already
// in it, and answers with the counts: imported (added), duplicates
// (already listed, or repeated in the batch), skipped (not a valid album).
func (h *Handler) writeImportResult(w http.ResponseWriter, items []models.MediaItem, skipped int, replace bool) {
	updated, added, duplicates := h.store.ImportCatalog(items, replace)
	if added > 0 {
		h.tracks.Kick()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"imported":   added,
		"duplicates": duplicates,
		"skipped":    skipped,
		"total":      len(updated),
		"items":      updated,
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
	h.writeImportResult(w, items, skipped, req.Mode != "append")
}

// UpdateCatalogItem saves the playback rule and track total edited on the
// dashboard for one album. With apply_all the rule (not the track total,
// which belongs to each album) is given to every album in the list. Workers
// pick the change up the next time they open an album.
func (h *Handler) UpdateCatalogItem(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Rule        models.PlaybackRule `json:"rule"`
		TotalTracks *int                `json:"total_tracks"`
		ApplyAll    bool                `json:"apply_all"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Dữ liệu không hợp lệ"})
		return
	}
	if err := models.ValidateRule(req.Rule); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if req.TotalTracks != nil && (*req.TotalTracks < 0 || *req.TotalTracks > models.MaxTotalTracks) {
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error": fmt.Sprintf("Tổng số bài của album: từ 0 (chưa biết) đến %d", models.MaxTotalTracks),
		})
		return
	}
	if !h.store.HasCatalogItem(id) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Không tìm thấy album này (có thể vừa bị xoá hoặc danh sách đã được nhập lại)"})
		return
	}

	rule := req.Rule
	// The edit form sets a range; the v3 single count must not replace it.
	rule.TracksPerAlbum = rule.MaxTracks
	rule.Normalize("")

	count := 1
	if req.ApplyAll {
		count = h.store.SetAllRules(rule)
	}
	item, ok := h.store.UpdateCatalogItem(id, func(it *models.MediaItem) {
		r := rule
		v := *rule.FullListenProb
		r.FullListenProb = &v
		it.Rule = r
		if req.TotalTracks != nil {
			it.TotalTracks = *req.TotalTracks
		}
	})
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Không tìm thấy album này (có thể vừa bị xoá hoặc danh sách đã được nhập lại)"})
		return
	}
	// A total cleared back to 0 on an Apple Music album is looked up again.
	h.tracks.Kick()
	writeJSON(w, http.StatusOK, map[string]any{"updated": count, "item": item})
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
	writeJSON(w, http.StatusOK, h.store.ListTelemetry(0))
}

func (h *Handler) ExportTelemetryCSV(w http.ResponseWriter, r *http.Request) {
	logs := h.store.ListTelemetry(0)
	names := map[string]string{}
	for _, d := range h.store.ListDevices() {
		names[d.ID] = d.Label()
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", "attachment; filename=telemetry_export.csv")
	writer := csv.NewWriter(w)
	// DeviceName (the name shown on the dashboard) comes last so the columns
	// of older exports keep their places.
	_ = writer.Write([]string{"ID", "Time", "DeviceID", "Platform", "Action", "Status", "Message", "DeviceName"})
	for _, l := range logs {
		_ = writer.Write([]string{
			l.ID,
			l.CreatedAt.Format(time.RFC3339),
			l.DeviceID,
			string(l.Platform),
			l.Action,
			l.Status,
			l.Message,
			names[l.DeviceID],
		})
	}
	writer.Flush()
}
