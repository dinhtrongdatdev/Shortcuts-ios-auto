package api

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"music-orchestrator-be/internal/alert"
	"music-orchestrator-be/internal/auth"
	"music-orchestrator-be/internal/models"
	"music-orchestrator-be/internal/netutil"
	"music-orchestrator-be/internal/parser"
	"music-orchestrator-be/internal/proxyrotate"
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
	// telegram sends the dashboard's test alert and finds chats for a bot.
	telegram alert.Telegram
	// rotator gives ProxyPanel proxies a new IP (nil until SetRotator).
	rotator *proxyrotate.Rotator
	// newPanel makes the ProxyPanel client for the import; nil means the
	// real API. Tests set it.
	newPanel func(key string) proxyPanelAPI
}

func NewHandler(st *store.Store, am *auth.Manager, hub *ws.Hub, eng *scheduler.Engine, tracks *trackcount.Filler, tg alert.Telegram) *Handler {
	return &Handler{store: st, authMgr: am, hub: hub, engine: eng, tracks: tracks, telegram: tg}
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

// settingsView is the settings as the dashboard gets them, without secrets.
// The device token is fixed by the server's DEVICE_API_TOKEN and built into
// the iPhone app, so the dashboard neither shows nor changes it. The
// Telegram bot token can be replaced but is never read back: the dashboard
// only learns whether one is saved.
type settingsView struct {
	models.SystemSettings
	TelegramBotTokenSet bool `json:"telegram_bot_token_set"`
	// The ProxyPanel API key and the default proxy password are handled
	// like the bot token.
	ProxyPanelKeySet    bool `json:"proxypanel_key_set"`
	ProxyDefaultPassSet bool `json:"proxy_default_pass_set"`
}

func dashboardSettings(st models.SystemSettings) settingsView {
	v := settingsView{SystemSettings: st, TelegramBotTokenSet: st.TelegramBotToken != "", ProxyPanelKeySet: st.ProxyPanelAPIKey != "",
		ProxyDefaultPassSet: st.ProxyDefaultPass != ""}
	v.DeviceAPIToken = ""
	v.TelegramBotToken = ""
	v.ProxyPanelAPIKey = ""
	v.ProxyDefaultPass = ""
	return v
}

func (h *Handler) GetAdminProfileAndSettings(w http.ResponseWriter, r *http.Request) {
	adm := h.store.GetAdmin()
	writeJSON(w, http.StatusOK, map[string]any{
		"admin": map[string]any{
			"username":            adm.Username,
			"must_change_pass":    adm.MustChangePass,
			"password_updated_at": adm.PasswordUpdatedAt,
		},
		"settings": dashboardSettings(h.store.GetSettings()),
	})
}

func (h *Handler) UpdateSettings(w http.ResponseWriter, r *http.Request) {
	// Pointers so a field left out of the request keeps its current value
	// (a missing int would otherwise decode as 0 and reset the poll interval).
	// random_album_order and auto_start_devices are always on
	// (SystemSettings.PinAlwaysOn): an old dashboard sending them is ignored.
	var req struct {
		DefaultPollSec *int `json:"default_poll_sec"`
		// Network alerts through a Telegram bot. An empty or missing token
		// keeps the saved one (the dashboard never gets it back to resend).
		AlertEnabled         *bool   `json:"alert_enabled"`
		AlertOfflineAfterSec *int    `json:"alert_offline_after_sec"`
		AlertOnRecovery      *bool   `json:"alert_on_recovery"`
		TelegramBotToken     *string `json:"telegram_bot_token"`
		TelegramChatID       *string `json:"telegram_chat_id"`
		// What phones do when a place cannot get its share of phones, for
		// every album group: "share" or "wait".
		ShortageMode *string `json:"shortage_mode"`
		// ProxyPanel: an empty or missing key keeps the saved one;
		// proxypanel_key_clear removes it.
		ProxyPanelAPIKey   *string `json:"proxypanel_api_key"`
		ProxyPanelKeyClear bool    `json:"proxypanel_key_clear"`
		ProxyRotateOff     *bool   `json:"proxy_rotate_off"`
		// Default login of ProxyPanel proxies (the macOS app's User and
		// Pass mặc định). An empty or missing password keeps the saved
		// one; proxy_default_pass_clear goes back to the built-in one.
		ProxyDefaultUser      *string `json:"proxy_default_user"`
		ProxyDefaultPass      *string `json:"proxy_default_pass"`
		ProxyDefaultPassClear bool    `json:"proxy_default_pass_clear"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	// Validate the alert fields against the saved values before changing
	// anything, so a bad request leaves the settings as they were.
	current := h.store.GetSettings()
	botToken, chatID, alertEnabled := current.TelegramBotToken, current.TelegramChatID, current.AlertEnabled
	if req.TelegramBotToken != nil {
		if t := strings.TrimSpace(*req.TelegramBotToken); t != "" {
			if !alert.ValidBotToken(t) {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Bot token Telegram không đúng dạng (ví dụ 123456789:AAH...). Lấy token ở @BotFather."})
				return
			}
			botToken = t
		}
	}
	if req.TelegramChatID != nil {
		chatID = strings.TrimSpace(*req.TelegramChatID)
		if chatID != "" && !alert.ValidChatID(chatID) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Chat ID Telegram không đúng dạng: một số (nhóm bắt đầu bằng -100…) hoặc @tenkenh"})
			return
		}
	}
	if req.AlertEnabled != nil {
		alertEnabled = *req.AlertEnabled
	}
	if alertEnabled && (botToken == "" || chatID == "") {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Cần bot token và Chat ID Telegram để bật cảnh báo"})
		return
	}
	if req.AlertOfflineAfterSec != nil && (*req.AlertOfflineAfterSec < 30 || *req.AlertOfflineAfterSec > 3600) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Thời gian chờ trước khi báo: từ 30 đến 3600 giây"})
		return
	}
	if req.ShortageMode != nil && !models.ValidShortageMode(*req.ShortageMode) {
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error": fmt.Sprintf("Chế độ khi thiếu máy phải là %q hoặc %q", models.ShortageShare, models.ShortageWait),
		})
		return
	}
	panelKey := current.ProxyPanelAPIKey
	if req.ProxyPanelAPIKey != nil {
		if k := strings.TrimSpace(*req.ProxyPanelAPIKey); k != "" {
			if !validProxyPanelKey(k) {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "API key ProxyPanel không đúng dạng (ví dụ pt_live_…)"})
				return
			}
			panelKey = k
		}
	}
	if req.ProxyPanelKeyClear {
		panelKey = ""
	}
	defUser, defPass := current.ProxyDefaultUser, current.ProxyDefaultPass
	if req.ProxyDefaultUser != nil {
		defUser = strings.TrimSpace(*req.ProxyDefaultUser)
		if len(defUser) > 128 || strings.ContainsAny(defUser, " \t\r\n:@") {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "User mặc định: tối đa 128 ký tự, không có dấu cách, ':' hay '@'"})
			return
		}
	}
	if req.ProxyDefaultPass != nil {
		if p := strings.TrimSpace(*req.ProxyDefaultPass); p != "" {
			if !proxyrotate.ValidDefaultPass(p) || strings.ContainsAny(p, " \t\r\n") {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Pass mặc định phải dài 6–128 ký tự, không có dấu cách (ProxyPanel chỉ nhận như vậy)"})
				return
			}
			defPass = p
		}
	}
	if req.ProxyDefaultPassClear {
		defPass = ""
	}

	updated := h.store.UpdateSettings(func(st *models.SystemSettings) {
		st.TelegramBotToken, st.TelegramChatID, st.AlertEnabled = botToken, chatID, alertEnabled
		if req.AlertOfflineAfterSec != nil {
			st.AlertOfflineAfterSec = *req.AlertOfflineAfterSec
		}
		if req.AlertOnRecovery != nil {
			st.AlertOnRecovery = *req.AlertOnRecovery
		}
		if req.DefaultPollSec != nil && *req.DefaultPollSec >= 2 && *req.DefaultPollSec <= 60 {
			st.DefaultPollSec = *req.DefaultPollSec
		}
		if req.ShortageMode != nil {
			st.ShortageMode = *req.ShortageMode
		}
		st.ProxyPanelAPIKey = panelKey
		st.ProxyDefaultUser, st.ProxyDefaultPass = defUser, defPass
		if req.ProxyRotateOff != nil {
			st.ProxyRotateOff = *req.ProxyRotateOff
		}
	})
	if req.ProxyRotateOff != nil && *req.ProxyRotateOff != current.ProxyRotateOff {
		state := "bật"
		if *req.ProxyRotateOff {
			state = "tắt"
		}
		h.store.AddTelemetry(models.TelemetryLog{
			ID:      fmt.Sprintf("rotate_rule_%d", time.Now().UnixNano()),
			Action:  "PROXY_ROTATE_RULE",
			Status:  "OK",
			Message: "Đã " + state + " tự đổi IP: máy không mở lại album bằng IP đã phát album đó (proxy ProxyPanel đổi IP trước).",
		})
	}
	if req.ShortageMode != nil && *req.ShortageMode != current.ShortageMode {
		h.store.AddTelemetry(models.TelemetryLog{
			ID:      fmt.Sprintf("shortage_%d", time.Now().UnixNano()),
			Action:  "SHORTAGE_MODE_CHANGED",
			Status:  "OK",
			Message: "Khi thiếu máy: " + shortageText(*req.ShortageMode) + ". Áp dụng cho mọi nhóm, từ album kế tiếp của mỗi máy.",
		})
	}
	writeJSON(w, http.StatusOK, dashboardSettings(updated))
}

// alertTarget is the bot and chat for a test or a chat lookup: values typed
// in the form and not saved yet win over the saved ones.
func (h *Handler) alertTarget(token, chatID *string) alert.Target {
	t := alert.TargetFromSettings(h.store.GetSettings())
	if token != nil {
		if v := strings.TrimSpace(*token); v != "" {
			t.BotToken = v
		}
	}
	if chatID != nil {
		if v := strings.TrimSpace(*chatID); v != "" {
			t.ChatID = v
		}
	}
	return t
}

// TestAlert sends a test message through the Telegram bot, so the setup can
// be checked before an iPhone actually drops.
func (h *Handler) TestAlert(w http.ResponseWriter, r *http.Request) {
	var req struct {
		TelegramBotToken *string `json:"telegram_bot_token"`
		TelegramChatID   *string `json:"telegram_chat_id"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	target := h.alertTarget(req.TelegramBotToken, req.TelegramChatID)
	switch {
	case target.BotToken == "":
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Chưa có bot token Telegram"})
		return
	case !alert.ValidBotToken(target.BotToken):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Bot token Telegram không đúng dạng (ví dụ 123456789:AAH...)"})
		return
	case target.ChatID == "":
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Chưa có Chat ID Telegram: bấm Tìm chat hoặc nhập tay"})
		return
	case !alert.ValidChatID(target.ChatID):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Chat ID Telegram không đúng dạng: một số (nhóm bắt đầu bằng -100…) hoặc @tenkenh"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	if err := h.telegram.Send(ctx, target, alert.TestMessage(time.Now()).Text); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "Gửi thử thất bại: " + alert.Explain(err)})
		return
	}
	h.store.AddTelemetry(models.TelemetryLog{
		ID:      fmt.Sprintf("alert_%d", time.Now().UnixNano()),
		Action:  "ALERT_TEST",
		Status:  "OK",
		Message: "Đã gửi tin nhắn thử qua bot Telegram tới chat " + target.ChatID,
	})
	writeJSON(w, http.StatusOK, map[string]bool{"sent": true})
}

// TelegramChats lists the chats the bot heard from recently, so the Chat ID
// can be picked instead of looked up by hand: add the bot to the group, send
// any message there, then ask.
func (h *Handler) TelegramChats(w http.ResponseWriter, r *http.Request) {
	var req struct {
		TelegramBotToken *string `json:"telegram_bot_token"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	token := h.alertTarget(req.TelegramBotToken, nil).BotToken
	if !alert.ValidBotToken(token) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Nhập bot token Telegram (ví dụ 123456789:AAH...) trước"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	chats, err := h.telegram.Chats(ctx, token)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "Không đọc được chat của bot: " + alert.Explain(err)})
		return
	}
	if chats == nil {
		chats = []alert.Chat{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"chats": chats})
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
	dev := h.store.UpsertDevice(req.DeviceID, req.Name, req.OSVersion, netutil.ClientIP(r))
	writeJSON(w, http.StatusOK, dev)
}

func (h *Handler) ListDevices(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, h.store.ListDevices())
}

// UpdateDevice saves the name typed for a phone on the dashboard. An empty
// display_name goes back to the iPhone's own name, which the app keeps
// reporting in "name".
// UpdateDevice changes a phone's dashboard settings: its display name
// and/or its platforms ("platforms": {"spotify": false} turns Spotify off,
// true turns it on; platforms left out keep their setting). A field left
// out is kept.
func (h *Handler) UpdateDevice(w http.ResponseWriter, r *http.Request) {
	var req struct {
		DisplayName *string                  `json:"display_name"`
		Platforms   map[models.Platform]bool `json:"platforms"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || (req.DisplayName == nil && len(req.Platforms) == 0) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Thiếu display_name hoặc platforms"})
		return
	}
	// Check what can be checked before saving anything.
	var name string
	if req.DisplayName != nil {
		var err error
		if name, err = models.CleanDisplayName(*req.DisplayName); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
	}
	if err := models.CheckPlatformChange(req.Platforms); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	id := r.PathValue("id")
	notFound := func() {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Không tìm thấy thiết bị này (có thể vừa bị xoá)"})
	}
	var dev models.Device
	if len(req.Platforms) > 0 {
		// First: it is the part that can still be refused.
		before, ok := h.store.GetDevice(id)
		if !ok {
			notFound()
			return
		}
		var err error
		if dev, ok, err = h.store.SetDevicePlatforms(id, req.Platforms); !ok {
			notFound()
			return
		} else if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if !slices.Equal(before.DisabledPlatforms, dev.DisabledPlatforms) {
			h.store.AddTelemetry(models.TelemetryLog{
				ID:       fmt.Sprintf("platforms_%d", time.Now().UnixNano()),
				DeviceID: id,
				Action:   "PLATFORMS_CHANGED",
				Status:   "OK",
				Message:  platformsMessage(&dev),
			})
		}
	}
	if req.DisplayName != nil {
		var ok bool
		if dev, ok = h.store.SetDeviceDisplayName(id, name); !ok {
			notFound()
			return
		}
	}
	writeJSON(w, http.StatusOK, dev)
}

// platformsMessage says, for the log, which platforms a phone plays now.
func platformsMessage(d *models.Device) string {
	var on, off []string
	for _, p := range models.AllPlatforms {
		if d.PlatformOn(p) {
			on = append(on, models.PlatformLabel(p))
		} else {
			off = append(off, models.PlatformLabel(p))
		}
	}
	msg := "Nền tảng phát trên máy này: " + strings.Join(on, ", ")
	if len(off) > 0 {
		msg += ". Đã tắt: " + strings.Join(off, ", ") + " (không mở album của các nền tảng này)"
	}
	return msg + "."
}

// RetryPlatform ends the pause of a platform failing on a phone ("Đã sửa
// tài khoản" on the dashboard), after the operator fixed it (logged back
// in): the phone may open albums of it again at once. The first one that
// plays clears the error; if it does not play, the platform is paused
// again until the next press.
func (h *Handler) RetryPlatform(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	p := models.Platform(r.PathValue("platform"))
	if !slices.Contains(models.AllPlatforms, p) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("Không có nền tảng %q (chỉ có apple_music, spotify, amazon_music, youtube)", p)})
		return
	}
	dev, ok := h.store.GetDevice(id)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Không tìm thấy thiết bị này (có thể vừa bị xoá)"})
		return
	}
	if cur, has := dev.IssueFor(p); has && cur.WaitsForApp() {
		writeJSON(w, http.StatusConflict, map[string]string{"error": fmt.Sprintf(
			"iPhone báo chưa cài app %[1]s: cài app %[1]s trên máy rồi mở MusicBridgeApp, server tự gỡ khi iPhone báo đã có app", models.PlatformLabel(p))})
		return
	}
	iss, ok := h.store.RetryPlatformNow(id, p, time.Now())
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": models.PlatformLabel(p) + " không bị tạm ngưng trên máy này"})
		return
	}
	h.store.AddTelemetry(models.TelemetryLog{
		ID:       fmt.Sprintf("platform_retry_%d", time.Now().UnixNano()),
		DeviceID: id,
		Platform: p,
		Action:   "PLATFORM_RETRY_MANUAL",
		Status:   "OK",
		Message: fmt.Sprintf("Đã sửa tài khoản %[1]s (bấm trên dashboard, sau %[2]d lần tạm ngưng): máy mở lại album %[1]s, album %[1]s kế tiếp là lượt thử; phát được thì hết lỗi, không phát thì ngừng lại và chờ bấm Đã sửa tài khoản lần nữa.",
			models.PlatformLabel(p), iss.Level),
	})
	dev, _ = h.store.GetDevice(id)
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

// IdentifyDevice pings one phone so the operator can find it: the iPhone
// (app v4.5+) shows its dashboard name full screen and as a notification
// until someone taps "Đã thấy" there, or for IdentifyDurationSec. Its answers
// show on the phone's dashboard row. Only a connected phone can be pinged:
// the app has no push notifications.
func (h *Handler) IdentifyDevice(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	dev, ok := h.store.GetDevice(id)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Không tìm thấy thiết bị này (có thể vừa bị xoá)"})
		return
	}
	if !h.hub.IsOnline(id) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "iPhone đang offline: chỉ ping được máy đang kết nối"})
		return
	}
	p, err := h.identifyOne(dev, time.Now())
	if errors.Is(err, errIdentifyOldApp) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": oldIdentifyAppMessage(dev)})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	h.store.AddTelemetry(models.TelemetryLog{
		ID:       fmt.Sprintf("identify_%d", time.Now().UnixNano()),
		DeviceID: id,
		TaskID:   p.PingID,
		Action:   "IDENTIFY_SENT",
		Status:   "OK",
		Message:  fmt.Sprintf("Đã ping iPhone \"%s\": máy hiện cảnh báo trong %d giây", p.Label, p.DurationSec),
	})
	writeJSON(w, http.StatusOK, map[string]any{"sent": true, "ping_id": p.PingID, "label": p.Label, "duration_sec": p.DurationSec})
}

// errIdentifyOldApp: the phone's app is older than v4.5 and would drop the
// identify ping.
var errIdentifyOldApp = errors.New("app does not support identify")

func oldIdentifyAppMessage(dev *models.Device) string {
	ver := dev.ClientVersion
	if ver == "" {
		ver = "cũ"
	}
	return fmt.Sprintf("App MusicBridge trên máy này là bản %s: cần cài bản 4.5 trở lên để hiện cảnh báo", ver)
}

// identifyOne sends the identify ping to a connected phone. The ping is
// marked sent before it goes out, so an answer that comes back at once is
// not taken for one to an older ping.
func (h *Handler) identifyOne(dev *models.Device, now time.Time) (models.IdentifyPayload, error) {
	if !dev.SupportsIdentify {
		return models.IdentifyPayload{}, errIdentifyOldApp
	}
	p := models.IdentifyPayload{
		PingID:      fmt.Sprintf("idf_%d", now.UnixNano()),
		Label:       models.IdentifyLabel(dev),
		DurationSec: models.IdentifyDurationSec,
		Timestamp:   now.UnixMilli(),
	}
	h.store.SetIdentifyState(dev.ID, p.PingID, models.IdentifySent, now)
	if err := h.hub.SendIdentify(dev.ID, p); err != nil {
		h.store.ClearIdentify(dev.ID, p.PingID)
		return p, err
	}
	return p, nil
}

// identifyAll pings every connected phone at once: each shows its own name,
// which helps label a whole rack. Phones with an app older than v4.5 are
// counted, not pinged. One log line covers them all.
func (h *Handler) identifyAll() (sent, oldApp int) {
	now := time.Now()
	for _, id := range h.hub.OnlineDeviceIDs() {
		dev, ok := h.store.GetDevice(id)
		if !ok {
			continue
		}
		_, err := h.identifyOne(dev, now)
		switch {
		case err == nil:
			sent++
		case errors.Is(err, errIdentifyOldApp):
			oldApp++
		}
	}
	if sent+oldApp == 0 {
		return 0, 0
	}
	msg := fmt.Sprintf("Đã ping %d iPhone đang online: mỗi máy hiện tên của chính nó trong %d giây", sent, models.IdentifyDurationSec)
	status := "OK"
	if oldApp > 0 {
		msg += fmt.Sprintf(". %d máy dùng app cũ (trước 4.5) không hiện được cảnh báo", oldApp)
		status = "WARN"
	}
	h.store.AddTelemetry(models.TelemetryLog{
		ID:      fmt.Sprintf("identify_%d", time.Now().UnixNano()),
		Action:  "IDENTIFY_ALL_SENT",
		Status:  status,
		Message: msg,
	})
	return sent, oldApp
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
	case "identify_all":
		sent, oldApp := h.identifyAll()
		writeJSON(w, http.StatusOK, map[string]any{"sent": sent, "old_app": oldApp})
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
	// GroupID is the album group to import into; "" for the one playing.
	GroupID string `json:"group_id"`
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
	groupID := r.URL.Query().Get("group_id")
	raw := body
	var preset *models.RulePreset
	if req, ok := decodeImportRequest(body); ok {
		if req.Format != "" {
			format = req.Format
		}
		if req.Mode != "" {
			mode = req.Mode
		}
		if req.GroupID != "" {
			groupID = req.GroupID
		}
		raw = []byte(*req.Raw)
		preset = req.Preset
	}
	if groupID != "" {
		if _, ok := h.store.GetGroup(groupID); !ok {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": store.ErrGroupNotFound.Error()})
			return
		}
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

	// No rhythm sent: new albums take the rhythm the group already uses for
	// their platform (else the group's), so a rhythm set for the group or
	// one of its platforms carries over to albums added later.
	if preset == nil && groupID != "" {
		for i := range items {
			if rule, ok := h.store.GroupRuleFor(groupID, items[i].Platform); ok {
				items[i].Rule = rule
			}
		}
	}

	h.writeImportResult(w, groupID, items, skipped, mode != "append")
}

// writeImportResult adds parsed albums to a group ("" for the one playing),
// skipping those already in it, and answers with the counts: imported
// (added), duplicates (already in the group, or repeated in the batch),
// skipped (not a valid album).
func (h *Handler) writeImportResult(w http.ResponseWriter, groupID string, items []models.MediaItem, skipped int, replace bool) {
	updated, added, duplicates, err := h.store.ImportCatalogTo(groupID, items, replace)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}
	if added > 0 {
		h.tracks.Kick()
	}
	if groupID == "" {
		groupID = h.store.ImportGroupID()
	}
	inGroup := 0
	for _, it := range updated {
		if it.GroupID == groupID {
			inGroup++
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"imported":    added,
		"duplicates":  duplicates,
		"skipped":     skipped,
		"total":       len(updated),
		"group_id":    groupID,
		"group_total": inGroup,
		"items":       updated,
	})
}

// UpdateCatalogItem saves the playback rule and track total edited on the
// dashboard for one album. With apply_all the rule (not the track total,
// which belongs to each album) is given to every album of the album's
// group. Workers pick the change up the next time they open an album.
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
	groupID, found := "", false
	for _, it := range h.store.GetCatalog() {
		if it.ID == id {
			groupID, found = it.GroupID, true
			break
		}
	}
	if !found {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Không tìm thấy album này (có thể vừa bị xoá hoặc danh sách đã được nhập lại)"})
		return
	}

	rule := req.Rule
	// The edit form sets a range; the v3 single count must not replace it.
	rule.TracksPerAlbum = rule.MaxTracks
	rule.Normalize("")

	count := 1
	if req.ApplyAll {
		count = h.store.SetGroupRules(groupID, rule)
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
