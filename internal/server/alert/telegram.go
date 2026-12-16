package alert

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"ferti/internal/server/model"
	"ferti/internal/server/store"
	"ferti/web/src/locales"
)

// LinkTTL is how long a "Kết nối Telegram" link stays valid.
const LinkTTL = 10 * time.Minute

// TelegramTarget is who gets one cluster's alarms and how to word them.
type TelegramTarget struct {
	ChatIDs                  []int64
	Farm, Cluster, Timezone string
}

// TelegramNotifier sends newly raised alarms through the one shared Ferti bot to every
// user who linked their Telegram (Cleared/Acked are not sent). A bot may only message
// people who pressed Start, so users link with t.me/<bot>?start=<one-time code>, which
// Run receives by long polling.
type TelegramNotifier struct {
	Token   string
	BaseURL string // default https://api.telegram.org; tests point it at httptest
	HTTP    *http.Client
	Log     *slog.Logger
	Lookup  func(ctx context.Context, clusterID int64) (TelegramTarget, error)
	// SetChat links (chatID != nil) or unlinks a user and returns its username.
	SetChat func(ctx context.Context, userID int64, chatID *int64) (string, error)

	mu       sync.Mutex
	username string // the bot's, from getMe
	links    map[string]pendingLink
	wg       sync.WaitGroup
}

type pendingLink struct {
	user int64
	exp  time.Time
}

func NewTelegram(token string, q *store.Queries, log *slog.Logger) *TelegramNotifier {
	return &TelegramNotifier{Token: token, Log: log,
		Lookup: func(ctx context.Context, id int64) (TelegramTarget, error) {
			rows, err := q.ListAlarmTelegramChats(ctx, id)
			var t TelegramTarget
			for _, r := range rows {
				t.ChatIDs = append(t.ChatIDs, r.ChatID)
				t.Farm, t.Cluster, t.Timezone = r.FarmName, r.ClusterName, r.Timezone
			}
			return t, err
		},
		SetChat: func(ctx context.Context, user int64, chat *int64) (string, error) {
			return q.SetUserTelegram(ctx, store.SetUserTelegramParams{ID: user, ChatID: chat})
		}}
}

// Wait blocks until in-flight sends finish (tests).
func (n *TelegramNotifier) Wait() { n.wg.Wait() }

func (n *TelegramNotifier) Notify(_ context.Context, a model.Alarm, c Change) error {
	if c != Raised || a.ClusterID == nil {
		return nil
	}
	// Own context: Raise runs on the ingest path and its ctx may end before the HTTP calls do.
	n.wg.Add(1)
	go func() {
		defer n.wg.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		t, err := n.Lookup(ctx, *a.ClusterID)
		if err != nil {
			n.Log.Warn("telegram lookup", "alarm", a.ID, "err", err)
			return
		}
		text := telegramText(t, a)
		for _, chat := range t.ChatIDs {
			// shortcut: a user who blocked the bot stays linked and fails here every time; unlink on 403 if logs get noisy.
			if err := n.Send(ctx, chat, text); err != nil {
				n.Log.Warn("telegram send", "alarm", a.ID, "chat", chat, "err", err)
			}
		}
	}()
	return nil
}

func telegramText(t TelegramTarget, a model.Alarm) string {
	loc, err := time.LoadLocation(t.Timezone)
	if err != nil {
		loc = time.UTC
	}
	var b strings.Builder
	fmt.Fprintf(&b, "🚨 %s · %s\n%s (%s)\n", t.Farm, t.Cluster, locales.AlarmLabel(a.Code), locales.SeverityLabel(a.Severity))
	// device_offline carries an English "offline since <RFC 3339>"; its label already says it.
	if a.Message != "" && a.Code != "device_offline" {
		b.WriteString(a.Message + "\n")
	}
	b.WriteString(a.RaisedAt.In(loc).Format("15:04 02/01"))
	return b.String()
}

// Send posts text to chatID. A Telegram refusal returns its description; the bot token never appears in the error.
func (n *TelegramNotifier) Send(ctx context.Context, chatID int64, text string) error {
	return n.call(ctx, "sendMessage", map[string]any{"chat_id": chatID, "text": text}, nil)
}

// call posts one Bot API method and decodes its result into out (may be nil).
func (n *TelegramNotifier) call(ctx context.Context, method string, params any, out any) error {
	base := n.BaseURL
	if base == "" {
		base = "https://api.telegram.org"
	}
	body, _ := json.Marshal(params)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/bot"+n.Token+"/"+method, bytes.NewReader(body))
	if err != nil {
		return n.redact(err)
	}
	req.Header.Set("Content-Type", "application/json")
	cl := n.HTTP
	if cl == nil {
		cl = http.DefaultClient
	}
	resp, err := cl.Do(req)
	if err != nil {
		return n.redact(err) // url.Error embeds the URL, and so the token
	}
	defer resp.Body.Close()
	var r struct {
		OK          bool            `json:"ok"`
		Description string          `json:"description"`
		Result      json.RawMessage `json:"result"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&r)
	if !r.OK {
		if r.Description == "" {
			r.Description = resp.Status
		}
		return errors.New(strings.ReplaceAll(r.Description, n.Token, "***"))
	}
	if out != nil {
		return json.Unmarshal(r.Result, out)
	}
	return nil
}

func (n *TelegramNotifier) redact(err error) error {
	return errors.New(strings.ReplaceAll(err.Error(), n.Token, "***"))
}

// Username is the bot's @name without the @, or "" until getMe has answered.
func (n *TelegramNotifier) Username() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.username
}

func (n *TelegramNotifier) loadUsername(ctx context.Context) error {
	var me struct {
		Username string `json:"username"`
	}
	if err := n.call(ctx, "getMe", struct{}{}, &me); err != nil {
		return err
	}
	n.mu.Lock()
	n.username = me.Username
	n.mu.Unlock()
	return nil
}

// LinkURL makes a one-time t.me link that links userID's Telegram chat when opened and started.
// shortcut: codes live in memory, so a server restart voids open links (the user taps again).
func (n *TelegramNotifier) LinkURL(ctx context.Context, userID int64) (string, error) {
	if n.Username() == "" {
		if err := n.loadUsername(ctx); err != nil {
			return "", err
		}
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	code := hex.EncodeToString(b)
	n.mu.Lock()
	defer n.mu.Unlock()
	now := time.Now()
	if n.links == nil {
		n.links = map[string]pendingLink{}
	}
	for c, l := range n.links {
		if now.After(l.exp) {
			delete(n.links, c)
		}
	}
	n.links[code] = pendingLink{user: userID, exp: now.Add(LinkTTL)}
	return "https://t.me/" + n.username + "?start=" + code, nil
}

// takeLink returns the user of a valid code and voids it.
func (n *TelegramNotifier) takeLink(code string) (int64, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	l, ok := n.links[code]
	delete(n.links, code)
	return l.user, ok && time.Now().Before(l.exp)
}

type tgUpdate struct {
	UpdateID int64 `json:"update_id"`
	Message  *struct {
		Text string `json:"text"`
		Chat struct {
			ID int64 `json:"id"`
		} `json:"chat"`
	} `json:"message"`
}

// Run long-polls the bot's updates until ctx ends and answers /start. Only one process may
// poll a bot token at a time, so a dev server must not use the production token.
func (n *TelegramNotifier) Run(ctx context.Context) {
	var offset int64
	for ctx.Err() == nil {
		if n.Username() == "" {
			if err := n.loadUsername(ctx); err != nil {
				n.Log.Warn("telegram getMe", "err", err)
				sleepCtx(ctx, 30*time.Second)
				continue
			}
		}
		var ups []tgUpdate
		pctx, cancel := context.WithTimeout(ctx, 70*time.Second)
		err := n.call(pctx, "getUpdates", map[string]any{"offset": offset, "timeout": 50, "allowed_updates": []string{"message"}}, &ups)
		cancel()
		if err != nil {
			if ctx.Err() == nil {
				n.Log.Warn("telegram getUpdates", "err", err)
				sleepCtx(ctx, 5*time.Second)
			}
			continue
		}
		for _, u := range ups {
			offset = u.UpdateID + 1
			if u.Message != nil {
				n.handleMessage(ctx, u.Message.Chat.ID, u.Message.Text)
			}
		}
	}
}

func (n *TelegramNotifier) handleMessage(ctx context.Context, chat int64, text string) {
	cmd, code, _ := strings.Cut(strings.TrimSpace(text), " ")
	if cmd != "/start" && !strings.HasPrefix(cmd, "/start@") {
		return
	}
	reply := "Đây là bot cảnh báo của Ferti. Mở Ferti → Quản trị → Kết nối Telegram để nhận cảnh báo."
	if code = strings.TrimSpace(code); code != "" {
		if user, ok := n.takeLink(code); !ok {
			reply = "Liên kết đã hết hạn hoặc đã được dùng. Mở Ferti → Quản trị → Kết nối Telegram để lấy liên kết mới."
		} else if name, err := n.SetChat(ctx, user, &chat); err != nil {
			n.Log.Warn("telegram link", "user", user, "err", err)
			reply = "Chưa kết nối được, vui lòng thử lại."
		} else {
			reply = "✅ Đã kết nối Ferti cho tài khoản " + name + ". Cảnh báo mới sẽ được gửi vào đây."
		}
	}
	if err := n.Send(ctx, chat, reply); err != nil {
		n.Log.Warn("telegram reply", "chat", chat, "err", err)
	}
}

func sleepCtx(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}
