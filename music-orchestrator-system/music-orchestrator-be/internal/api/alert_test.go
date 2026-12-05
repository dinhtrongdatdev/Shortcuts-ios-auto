package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"music-orchestrator-be/internal/alert"
	"music-orchestrator-be/internal/config"
	"music-orchestrator-be/internal/models"
	"music-orchestrator-be/internal/store"
)

const (
	botToken  = "123456789:AAHdqTcvCH1vGWJxfSeofSAs0K5PALDsaw"
	botToken2 = "987654321:BBHdqTcvCH1vGWJxfSeofSAs0K5PALDsaw"
)

func newAlertHandler(t *testing.T) (*Handler, *store.Store) {
	t.Helper()
	st, err := store.New(&config.Config{
		DefaultDeviceTok: "tok", DefaultAdminUser: "admin", DefaultAdminPass: "admin123",
		DataFile: filepath.Join(t.TempDir(), "state.json"), DefaultPollSec: 6,
	})
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return &Handler{store: st}, st
}

func TestAlertSettingsValidation(t *testing.T) {
	h, st := newAlertHandler(t)
	put := func(body string) (int, string) {
		rec := httptest.NewRecorder()
		h.UpdateSettings(rec, httptest.NewRequest(http.MethodPut, "/api/v1/admin/settings", strings.NewReader(body)))
		return rec.Code, rec.Body.String()
	}

	for body, why := range map[string]string{
		`{"alert_enabled":true}`: "enabled without a bot",
		`{"alert_enabled":true,"telegram_bot_token":"` + botToken + `"}`: "enabled without a chat",
		`{"telegram_bot_token":"not-a-token"}`:                           "malformed token",
		`{"telegram_chat_id":"my group"}`:                                "malformed chat ID",
		`{"telegram_chat_id":"-100123","alert_offline_after_sec":10}`:    "threshold below 30s",
	} {
		if code, _ := put(body); code != http.StatusBadRequest {
			t.Fatalf("%s: status %d, want 400", why, code)
		}
	}
	if got := st.GetSettings(); got.AlertEnabled || got.TelegramBotToken != "" || got.TelegramChatID != "" {
		t.Fatalf("rejected requests changed settings: %+v", got)
	}

	code, body := put(`{"alert_enabled":true,"telegram_bot_token":" ` + botToken + ` ","telegram_chat_id":" -1001234567890 ","alert_offline_after_sec":120,"alert_on_recovery":true}`)
	if code != http.StatusOK {
		t.Fatalf("valid alert settings refused: %d %s", code, body)
	}
	got := st.GetSettings()
	if !got.AlertEnabled || got.TelegramBotToken != botToken || got.TelegramChatID != "-1001234567890" ||
		got.AlertOfflineAfterSec != 120 || !got.AlertOnRecovery {
		t.Fatalf("alert settings not stored: %+v", got)
	}
	if strings.Contains(body, botToken) || !strings.Contains(body, `"telegram_bot_token_set":true`) {
		t.Fatalf("the answer must say a token is saved without showing it: %s", body)
	}

	// The dashboard sends an empty token box: the saved token stays.
	if code, _ := put(`{"default_poll_sec":8,"telegram_bot_token":"","telegram_chat_id":"-1001234567890"}`); code != http.StatusOK {
		t.Fatalf("saving the form without retyping the token: %d", code)
	}
	if got = st.GetSettings(); got.TelegramBotToken != botToken || !got.AlertEnabled {
		t.Fatalf("an empty token box changed the alert settings: %+v", got)
	}
	if code, _ := put(`{"telegram_bot_token":"` + botToken2 + `"}`); code != http.StatusOK || st.GetSettings().TelegramBotToken != botToken2 {
		t.Fatalf("a new token should replace the saved one")
	}

	if code, _ := put(`{"telegram_chat_id":""}`); code != http.StatusBadRequest {
		t.Fatalf("clearing the chat while alerts are on should be refused, got %d", code)
	}
	if code, _ := put(`{"alert_enabled":false,"telegram_chat_id":""}`); code != http.StatusOK {
		t.Fatalf("turning alerts off and clearing the chat should work, got %d", code)
	}

	rec := httptest.NewRecorder()
	h.GetAdminProfileAndSettings(rec, httptest.NewRequest(http.MethodGet, "/api/v1/admin/settings", nil))
	if strings.Contains(rec.Body.String(), botToken2) || !strings.Contains(rec.Body.String(), `"telegram_bot_token_set":true`) {
		t.Fatalf("GET settings must not show the bot token: %s", rec.Body.String())
	}
}

// fakeTelegram answers sendMessage and getUpdates like the Bot API.
func fakeTelegram(t *testing.T) (*httptest.Server, *[]string, *[]map[string]any) {
	var paths []string
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		paths = append(paths, r.URL.Path)
		bodies = append(bodies, body)
		switch {
		case strings.HasSuffix(r.URL.Path, "/getUpdates"):
			_, _ = w.Write([]byte(`{"ok":true,"result":[{"update_id":1,"my_chat_member":{"chat":{"id":-1001234567890,"type":"supergroup","title":"Cửa hàng A"}}}]}`))
		case body["chat_id"] == "-100999":
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"ok":false,"error_code":400,"description":"Bad Request: chat not found"}`))
		default:
			_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":1}}`))
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &paths, &bodies
}

func TestAlertTestEndpoint(t *testing.T) {
	h, st := newAlertHandler(t)
	srv, paths, bodies := fakeTelegram(t)
	h.telegram = alert.Telegram{BaseURL: srv.URL}

	call := func(body string) (int, map[string]any) {
		rec := httptest.NewRecorder()
		h.TestAlert(rec, httptest.NewRequest(http.MethodPost, "/api/v1/admin/alert/test", strings.NewReader(body)))
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}

	if code, _ := call(`{}`); code != http.StatusBadRequest {
		t.Fatalf("no bot anywhere: status %d, want 400", code)
	}
	if code, _ := call(`{"telegram_bot_token":"` + botToken + `"}`); code != http.StatusBadRequest {
		t.Fatalf("no chat anywhere: status %d, want 400", code)
	}

	// Unsaved form values are used.
	code, out := call(`{"telegram_bot_token":"` + botToken + `","telegram_chat_id":"-1001234567890"}`)
	if code != http.StatusOK || len(*paths) != 1 || (*paths)[0] != "/bot"+botToken+"/sendMessage" {
		t.Fatalf("test send: %d %v, calls %v", code, out, *paths)
	}
	if text, _ := (*bodies)[0]["text"].(string); !strings.Contains(text, "tin nhắn thử") || (*bodies)[0]["chat_id"] != "-1001234567890" {
		t.Fatalf("sent %v", (*bodies)[0])
	}

	// Telegram's refusal comes back with a hint.
	code, out = call(`{"telegram_bot_token":"` + botToken + `","telegram_chat_id":"-100999"}`)
	if msg, _ := out["error"].(string); code != http.StatusBadGateway || !strings.Contains(msg, "chat not found") || !strings.Contains(msg, "thêm bot vào nhóm") {
		t.Fatalf("refused send: %d %v", code, out)
	}

	// Empty form boxes fall back to the saved bot and chat.
	st.UpdateSettings(func(s *models.SystemSettings) { s.TelegramBotToken, s.TelegramChatID = botToken2, "@kenh_bao" })
	if code, out := call(`{"telegram_bot_token":"","telegram_chat_id":""}`); code != http.StatusOK ||
		(*paths)[len(*paths)-1] != "/bot"+botToken2+"/sendMessage" || (*bodies)[len(*bodies)-1]["chat_id"] != "@kenh_bao" {
		t.Fatalf("saved target not used: %d %v", code, out)
	}
}

func TestTelegramChatsEndpoint(t *testing.T) {
	h, st := newAlertHandler(t)
	srv, paths, _ := fakeTelegram(t)
	h.telegram = alert.Telegram{BaseURL: srv.URL}
	call := func(body string) (int, map[string]any) {
		rec := httptest.NewRecorder()
		h.TelegramChats(rec, httptest.NewRequest(http.MethodPost, "/api/v1/admin/alert/telegram-chats", strings.NewReader(body)))
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}

	if code, _ := call(`{}`); code != http.StatusBadRequest {
		t.Fatalf("no token: status %d, want 400", code)
	}
	st.UpdateSettings(func(s *models.SystemSettings) { s.TelegramBotToken = botToken })
	code, out := call(`{"telegram_bot_token":""}`)
	chats, _ := out["chats"].([]any)
	if code != http.StatusOK || len(chats) != 1 || (*paths)[0] != "/bot"+botToken+"/getUpdates" {
		t.Fatalf("chat lookup with the saved token: %d %v", code, out)
	}
	if c := chats[0].(map[string]any); c["id"] != "-1001234567890" || c["title"] != "Cửa hàng A" {
		t.Fatalf("chat: %v", c)
	}
}
