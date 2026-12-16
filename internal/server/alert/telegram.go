package alert

import (
	"bytes"
	"context"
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

// TelegramTarget is where one cluster's alarms go and how to word them.
type TelegramTarget struct{ ChatID, Farm, Cluster, Timezone string }

// TelegramNotifier sends newly raised alarms through the one shared Ferti bot to the
// chat each farm configured. Cleared/Acked changes are not sent.
type TelegramNotifier struct {
	Token   string
	BaseURL string // default https://api.telegram.org; tests point it at httptest
	HTTP    *http.Client
	Log     *slog.Logger
	Lookup  func(ctx context.Context, clusterID int64) (TelegramTarget, error)

	wg sync.WaitGroup
}

func NewTelegram(token string, q *store.Queries, log *slog.Logger) *TelegramNotifier {
	return &TelegramNotifier{Token: token, Log: log, Lookup: func(ctx context.Context, id int64) (TelegramTarget, error) {
		r, err := q.GetAlarmTelegramTarget(ctx, id)
		return TelegramTarget{ChatID: r.TelegramChatID, Farm: r.FarmName, Cluster: r.ClusterName, Timezone: r.Timezone}, err
	}}
}

// Wait blocks until in-flight sends finish (tests).
func (n *TelegramNotifier) Wait() { n.wg.Wait() }

func (n *TelegramNotifier) Notify(_ context.Context, a model.Alarm, c Change) error {
	if c != Raised || a.ClusterID == nil {
		return nil
	}
	// Own context: Raise runs on the ingest path and its ctx may end before the HTTP call does.
	n.wg.Add(1)
	go func() {
		defer n.wg.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		t, err := n.Lookup(ctx, *a.ClusterID)
		if err != nil {
			n.Log.Warn("telegram lookup", "alarm", a.ID, "err", err)
			return
		}
		if t.ChatID == "" {
			return
		}
		if err := n.Send(ctx, t.ChatID, telegramText(t, a)); err != nil {
			n.Log.Warn("telegram send", "alarm", a.ID, "err", err)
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
func (n *TelegramNotifier) Send(ctx context.Context, chatID, text string) error {
	base := n.BaseURL
	if base == "" {
		base = "https://api.telegram.org"
	}
	body, _ := json.Marshal(map[string]string{"chat_id": chatID, "text": text})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/bot"+n.Token+"/sendMessage", bytes.NewReader(body))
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
		OK          bool   `json:"ok"`
		Description string `json:"description"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&r)
	if !r.OK {
		if r.Description == "" {
			r.Description = resp.Status
		}
		return errors.New(strings.ReplaceAll(r.Description, n.Token, "***"))
	}
	return nil
}

func (n *TelegramNotifier) redact(err error) error {
	return errors.New(strings.ReplaceAll(err.Error(), n.Token, "***"))
}
