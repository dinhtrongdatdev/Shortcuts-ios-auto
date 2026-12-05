package alert

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
)

// DefaultTelegramAPI is the Telegram Bot API. TELEGRAM_API_URL replaces it
// (a local Bot API server, or the load simulator's fake one).
const DefaultTelegramAPI = "https://api.telegram.org"

// Telegram talks to the Telegram Bot API. The zero value uses the public API.
type Telegram struct {
	BaseURL string
	Client  *http.Client
}

var defaultClient = &http.Client{Timeout: 15 * time.Second}

var (
	botTokenRe = regexp.MustCompile(`^\d+:[A-Za-z0-9_-]{20,}$`)
	chatIDRe   = regexp.MustCompile(`^(-?\d{1,20}|@[A-Za-z][A-Za-z0-9_]{3,31})$`)
)

// ValidBotToken reports whether s looks like a token from @BotFather,
// "123456789:AA...".
func ValidBotToken(s string) bool { return botTokenRe.MatchString(s) }

// ValidChatID reports whether s is a chat Telegram can post to: a numeric ID
// (groups are negative, supergroups start with -100) or a public @username.
func ValidChatID(s string) bool { return chatIDRe.MatchString(s) }

// SendError is an answer from Telegram refusing a call.
type SendError struct {
	Code        int
	Description string
	// RetryAfter is set on "Too Many Requests": how long Telegram asks to
	// wait before the next message.
	RetryAfter time.Duration
}

func (e *SendError) Error() string {
	return fmt.Sprintf("Telegram trả về lỗi %d: %s", e.Code, e.Description)
}

// apiResponse is the envelope of every Bot API answer.
type apiResponse struct {
	OK          bool            `json:"ok"`
	ErrorCode   int             `json:"error_code"`
	Description string          `json:"description"`
	Result      json.RawMessage `json:"result"`
	Parameters  struct {
		RetryAfter int `json:"retry_after"`
	} `json:"parameters"`
}

// call runs one Bot API method. Errors never contain the token: it is part
// of the URL, which Go's HTTP errors quote.
func (tg Telegram) call(ctx context.Context, token, method string, body any) (json.RawMessage, error) {
	base := strings.TrimRight(tg.BaseURL, "/")
	if base == "" {
		base = DefaultTelegramAPI
	}
	client := tg.Client
	if client == nil {
		client = defaultClient
	}
	var reader io.Reader = http.NoBody
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/bot"+token+"/"+method, reader)
	if err != nil {
		return nil, errors.New("địa chỉ Telegram API không hợp lệ")
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return nil, fmt.Errorf("không gọi được Telegram: %v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var ar apiResponse
	if json.Unmarshal(raw, &ar) != nil {
		return nil, fmt.Errorf("Telegram trả về HTTP %d không đọc được", resp.StatusCode)
	}
	if !ar.OK {
		code := ar.ErrorCode
		if code == 0 {
			code = resp.StatusCode
		}
		return nil, &SendError{
			Code:        code,
			Description: ar.Description,
			RetryAfter:  time.Duration(ar.Parameters.RetryAfter) * time.Second,
		}
	}
	return ar.Result, nil
}

// Send posts text as plain text (no Markdown, so phone names need no
// escaping) to the target chat.
func (tg Telegram) Send(ctx context.Context, t Target, text string) error {
	if !t.Ready() {
		return errors.New("chưa có bot token hoặc Chat ID Telegram")
	}
	_, err := tg.call(ctx, t.BotToken, "sendMessage", map[string]any{
		"chat_id":                  t.ChatID,
		"text":                     text,
		"disable_web_page_preview": true,
	})
	return err
}

// Chat is a group, channel or person the bot has heard from.
type Chat struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Type  string `json:"type"`
}

// Chats lists the chats in the bot's recent updates (Telegram keeps them for
// 24 hours), newest first: a group the bot was just added to, or where a
// message was just sent, shows up here with its Chat ID.
func (tg Telegram) Chats(ctx context.Context, token string) ([]Chat, error) {
	raw, err := tg.call(ctx, token, "getUpdates", map[string]any{
		"allowed_updates": []string{"message", "channel_post", "my_chat_member", "edited_message"},
	})
	if err != nil {
		return nil, err
	}
	type tgChat struct {
		ID        int64  `json:"id"`
		Type      string `json:"type"`
		Title     string `json:"title"`
		Username  string `json:"username"`
		FirstName string `json:"first_name"`
		LastName  string `json:"last_name"`
	}
	type holder struct {
		Chat *tgChat `json:"chat"`
	}
	var updates []struct {
		UpdateID      int64   `json:"update_id"`
		Message       *holder `json:"message"`
		EditedMessage *holder `json:"edited_message"`
		ChannelPost   *holder `json:"channel_post"`
		MyChatMember  *holder `json:"my_chat_member"`
	}
	if err := json.Unmarshal(raw, &updates); err != nil {
		return nil, errors.New("không đọc được danh sách cập nhật của bot")
	}
	sort.Slice(updates, func(i, j int) bool { return updates[i].UpdateID > updates[j].UpdateID })
	seen := map[int64]bool{}
	var out []Chat
	for _, u := range updates {
		for _, h := range []*holder{u.Message, u.EditedMessage, u.ChannelPost, u.MyChatMember} {
			if h == nil || h.Chat == nil || seen[h.Chat.ID] {
				continue
			}
			c := h.Chat
			seen[c.ID] = true
			title := c.Title
			if title == "" {
				title = strings.TrimSpace(c.FirstName + " " + c.LastName)
			}
			if c.Username != "" {
				title = strings.TrimSpace(title + " @" + c.Username)
			}
			out = append(out, Chat{ID: fmt.Sprint(c.ID), Title: title, Type: c.Type})
		}
	}
	return out, nil
}

// Explain turns an error into a sentence for the dashboard, with what to do
// for the usual setup mistakes. It keeps Telegram's own words.
func Explain(err error) string {
	var se *SendError
	if !errors.As(err, &se) {
		return err.Error()
	}
	d := strings.ToLower(se.Description)
	hint := ""
	switch {
	case se.Code == 401 || se.Code == 404:
		hint = "Bot token sai hoặc bot đã bị xoá: lấy lại token ở @BotFather."
	case strings.Contains(d, "chat not found"):
		hint = "Không tìm thấy chat: kiểm tra Chat ID và đã thêm bot vào nhóm chưa."
	case strings.Contains(d, "kicked") || strings.Contains(d, "not a member"):
		hint = "Bot đã bị xoá khỏi nhóm: thêm bot vào nhóm lại."
	case strings.Contains(d, "can't initiate") || strings.Contains(d, "blocked by the user"):
		hint = "Người nhận chưa bấm Start với bot (hoặc đã chặn bot)."
	case strings.Contains(d, "not enough rights") || strings.Contains(d, "have no rights"):
		hint = "Bot chưa có quyền gửi tin trong nhóm/kênh này."
	case strings.Contains(d, "upgraded to a supergroup"):
		hint = "Nhóm đã nâng cấp thành supergroup: Chat ID mới bắt đầu bằng -100, bấm Tìm chat để lấy lại."
	case se.Code == 409:
		hint = "Bot đang dùng webhook nên không đọc được cập nhật: nhập Chat ID bằng tay."
	case se.Code == 429:
		hint = fmt.Sprintf("Gửi quá nhiều tin: Telegram yêu cầu chờ %s.", HumanDuration(se.RetryAfter))
	}
	if hint == "" {
		return se.Error()
	}
	return se.Error() + ". " + hint
}
