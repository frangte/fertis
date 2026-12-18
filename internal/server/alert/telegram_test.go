package alert

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"ferti/internal/server/model"
)

type tgFixture struct {
	n      *TelegramNotifier
	mu     sync.Mutex
	got    []map[string]any // sendMessage bodies
	path   []string
	logs   strings.Builder
	linked map[int64]int64 // user → chat, via SetChat
}

func newTG(t *testing.T, chats []int64, ok bool) *tgFixture {
	f := &tgFixture{linked: map[int64]int64{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/getMe") {
			_, _ = io.WriteString(w, `{"ok":true,"result":{"username":"ferti_bot"}}`)
			return
		}
		var b map[string]any
		_ = json.NewDecoder(r.Body).Decode(&b)
		f.mu.Lock()
		f.got, f.path = append(f.got, b), append(f.path, r.URL.Path)
		f.mu.Unlock()
		if !ok {
			_, _ = io.WriteString(w, `{"ok":false,"description":"Bad Request: chat not found"}`)
			return
		}
		_, _ = io.WriteString(w, `{"ok":true,"result":{}}`)
	}))
	t.Cleanup(srv.Close)
	f.n = &TelegramNotifier{Token: "123:SECRET", BaseURL: srv.URL, Log: slog.New(slog.NewTextHandler(&f.logs, nil)),
		Lookup: func(context.Context, int64) (TelegramTarget, error) {
			return TelegramTarget{ChatIDs: chats, Farm: "Trại A", Cluster: "Cụm 1", Timezone: "Asia/Ho_Chi_Minh"}, nil
		},
		SetChat: func(_ context.Context, user int64, chat *int64) (string, error) {
			f.linked[user] = *chat
			return "an", nil
		}}
	return f
}

func alarm() model.Alarm {
	c := int64(1)
	return model.Alarm{ID: 1, ClusterID: &c, Code: "overpressure", Severity: "critical", Message: "p=9bar",
		RaisedAt: time.Date(2026, 1, 2, 3, 4, 0, 0, time.UTC)}
}

func TestTelegramRaisedSendsToEveryLinkedUser(t *testing.T) {
	f := newTG(t, []int64{111, -100123}, true)
	_ = f.n.Notify(context.Background(), alarm(), Raised)
	f.n.Wait()
	if len(f.got) != 2 || f.path[0] != "/bot123:SECRET/sendMessage" || f.got[0]["chat_id"] != float64(111) || f.got[1]["chat_id"] != float64(-100123) {
		t.Fatalf("got %v %v", f.path, f.got)
	}
	for _, want := range []string{"Trại A · Cụm 1", "Quá áp (Khẩn)", "p=9bar", "10:04 02/01"} {
		if !strings.Contains(f.got[0]["text"].(string), want) {
			t.Errorf("text %q lacks %q", f.got[0]["text"], want)
		}
	}
}

func TestTelegramSkips(t *testing.T) {
	f := newTG(t, []int64{111}, true)
	_ = f.n.Notify(context.Background(), alarm(), Cleared)
	_ = f.n.Notify(context.Background(), alarm(), Acked)
	e := newTG(t, nil, true) // nobody linked
	_ = e.n.Notify(context.Background(), alarm(), Raised)
	f.n.Wait()
	e.n.Wait()
	if len(f.got)+len(e.got) != 0 {
		t.Fatal("sent when it should not")
	}
}

func TestTelegramErrorsNeverLeakToken(t *testing.T) {
	f := newTG(t, []int64{1}, false)
	err := f.n.Send(context.Background(), 1, "x")
	if err == nil || err.Error() != "Bad Request: chat not found" {
		t.Fatalf("want Telegram description, got %v", err)
	}
	f.n.BaseURL = "http://127.0.0.1:1" // connection refused: url.Error embeds the URL
	err = f.n.Send(context.Background(), 1, "x")
	if err == nil || strings.Contains(err.Error(), "SECRET") {
		t.Fatalf("token leaked or no error: %v", err)
	}
	_ = f.n.Notify(context.Background(), alarm(), Raised)
	f.n.Wait()
	if strings.Contains(f.logs.String(), "SECRET") {
		t.Fatal("token logged")
	}
}

func TestTelegramLinkByStart(t *testing.T) {
	f := newTG(t, nil, true)
	ctx := context.Background()
	url, err := f.n.LinkURL(ctx, 7)
	if err != nil || !strings.HasPrefix(url, "https://t.me/ferti_bot?start=") {
		t.Fatalf("url %q, err %v", url, err)
	}
	code := strings.TrimPrefix(url, "https://t.me/ferti_bot?start=")
	reply := func() string { return f.got[len(f.got)-1]["text"].(string) }

	f.n.handleMessage(ctx, 555, "/start "+code)
	if f.linked[7] != 555 || !strings.Contains(reply(), "Đã kết nối Ferti cho tài khoản an") {
		t.Fatalf("linked %v, reply %q", f.linked, reply())
	}
	f.n.handleMessage(ctx, 999, "/start "+code) // one-time
	if f.linked[7] != 555 || !strings.Contains(reply(), "hết hạn") {
		t.Fatalf("code reused: linked %v, reply %q", f.linked, reply())
	}
	url, _ = f.n.LinkURL(ctx, 8)
	code = strings.TrimPrefix(url, "https://t.me/ferti_bot?start=")
	f.n.links[code] = pendingLink{user: 8, exp: time.Now().Add(-time.Second)}
	f.n.handleMessage(ctx, 556, "/start "+code)
	if _, ok := f.linked[8]; ok || !strings.Contains(reply(), "hết hạn") {
		t.Fatalf("expired code linked: %v %q", f.linked, reply())
	}
	f.n.handleMessage(ctx, 557, "/start")
	if !strings.Contains(reply(), "Kết nối Telegram") {
		t.Fatalf("bare /start reply %q", reply())
	}
	n := len(f.got)
	f.n.handleMessage(ctx, 557, "hello")
	if len(f.got) != n {
		t.Fatal("answered a non-command")
	}
}
