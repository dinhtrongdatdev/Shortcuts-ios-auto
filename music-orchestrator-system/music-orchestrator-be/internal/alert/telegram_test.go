package alert

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// fakeBotAPI answers like the Telegram Bot API. It records sendMessage
// calls and replies with reply(chatID) for them.
type fakeBotAPI struct {
	srv     *httptest.Server
	paths   []string
	bodies  []map[string]any
	reply   func(chatID string) (int, string)
	updates string
}

func newFakeBotAPI(t *testing.T) *fakeBotAPI {
	f := &fakeBotAPI{
		reply:   func(string) (int, string) { return 200, `{"ok":true,"result":{"message_id":1}}` },
		updates: `{"ok":true,"result":[]}`,
	}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.paths = append(f.paths, r.URL.Path)
		f.bodies = append(f.bodies, body)
		if strings.HasSuffix(r.URL.Path, "/getUpdates") {
			_, _ = w.Write([]byte(f.updates))
			return
		}
		chatID, _ := body["chat_id"].(string)
		code, out := f.reply(chatID)
		w.WriteHeader(code)
		_, _ = w.Write([]byte(out))
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func TestTelegramSend(t *testing.T) {
	f := newFakeBotAPI(t)
	tg := Telegram{BaseURL: f.srv.URL}
	target := Target{BotToken: testToken, ChatID: "-1001234567890"}

	if err := tg.Send(context.Background(), target, "⚠️ thử \"Máy 01\" <b>"); err != nil {
		t.Fatalf("send: %v", err)
	}
	if f.paths[0] != "/bot"+testToken+"/sendMessage" {
		t.Fatalf("path %q", f.paths[0])
	}
	b := f.bodies[0]
	if b["chat_id"] != "-1001234567890" || b["text"] != "⚠️ thử \"Máy 01\" <b>" || b["parse_mode"] != nil {
		t.Fatalf("body %v: want the chat, the text as is and no parse_mode", b)
	}

	f.reply = func(string) (int, string) {
		return 400, `{"ok":false,"error_code":400,"description":"Bad Request: chat not found"}`
	}
	err := tg.Send(context.Background(), target, "x")
	if se, ok := err.(*SendError); !ok || se.Code != 400 {
		t.Fatalf("want a SendError 400, got %v", err)
	}
	if msg := Explain(err); !strings.Contains(msg, "chat not found") || !strings.Contains(msg, "thêm bot vào nhóm") {
		t.Fatalf("explanation: %q", msg)
	}

	f.reply = func(string) (int, string) {
		return 429, `{"ok":false,"error_code":429,"description":"Too Many Requests: retry after 7","parameters":{"retry_after":7}}`
	}
	if se, ok := tg.Send(context.Background(), target, "x").(*SendError); !ok || se.RetryAfter != 7*time.Second {
		t.Fatalf("429 should carry retry_after, got %+v", se)
	}

	if err := tg.Send(context.Background(), Target{BotToken: testToken}, "x"); err == nil {
		t.Fatalf("a target without a chat must not be sent")
	}
}

// The token is in the URL, which Go's HTTP errors quote: it must not reach
// the dashboard or the log.
func TestTelegramErrorsHideToken(t *testing.T) {
	f := newFakeBotAPI(t)
	base := f.srv.URL
	f.srv.Close() // connection refused
	err := Telegram{BaseURL: base}.Send(context.Background(), Target{BotToken: testToken, ChatID: "1"}, "x")
	if err == nil {
		t.Fatalf("want a connection error")
	}
	if strings.Contains(err.Error(), testToken) || strings.Contains(Explain(err), testToken) {
		t.Fatalf("error shows the token: %v", err)
	}
}

func TestTelegramChats(t *testing.T) {
	f := newFakeBotAPI(t)
	f.updates = `{"ok":true,"result":[
		{"update_id":10,"my_chat_member":{"chat":{"id":-1001111111111,"type":"supergroup","title":"Cửa hàng A"}}},
		{"update_id":12,"message":{"chat":{"id":-1001111111111,"type":"supergroup","title":"Cửa hàng A"}}},
		{"update_id":11,"message":{"chat":{"id":55555,"type":"private","first_name":"Tuấn","username":"tuan"}}},
		{"update_id":13,"channel_post":{"chat":{"id":-1002222222222,"type":"channel","title":"Kênh báo"}}}
	]}`
	chats, err := Telegram{BaseURL: f.srv.URL}.Chats(context.Background(), testToken)
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, c := range chats {
		got = append(got, c.ID+" "+c.Type+" "+c.Title)
	}
	want := []string{"-1002222222222 channel Kênh báo", "-1001111111111 supergroup Cửa hàng A", "55555 private Tuấn @tuan"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("chats (newest first, once each):\n got %v\nwant %v", got, want)
	}
	if f.paths[0] != "/bot"+testToken+"/getUpdates" {
		t.Fatalf("path %q", f.paths[0])
	}
}

func TestValidBotTokenAndChatID(t *testing.T) {
	for s, want := range map[string]bool{
		testToken:                  true,
		"123:short":                false,
		"AAH:" + testToken[10:]:    false,
		"https://api.telegram.org": false,
	} {
		if ValidBotToken(s) != want {
			t.Errorf("ValidBotToken(%q) = %v", s, !want)
		}
	}
	for s, want := range map[string]bool{
		"-1001234567890": true,
		"55555":          true,
		"@kenh_bao":      true,
		"kenh":           false,
		"@ab":            false,
		"-100 123":       false,
	} {
		if ValidChatID(s) != want {
			t.Errorf("ValidChatID(%q) = %v", s, !want)
		}
	}
}
