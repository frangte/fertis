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
	n    *TelegramNotifier
	mu   sync.Mutex
	got  []map[string]string
	path []string
	logs strings.Builder
}

func newTG(t *testing.T, chat string, ok bool) *tgFixture {
	f := &tgFixture{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b map[string]string
		_ = json.NewDecoder(r.Body).Decode(&b)
		f.mu.Lock()
		f.got, f.path = append(f.got, b), append(f.path, r.URL.Path)
		f.mu.Unlock()
		if !ok {
			_, _ = io.WriteString(w, `{"ok":false,"description":"Bad Request: chat not found"}`)
			return
		}
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	t.Cleanup(srv.Close)
	f.n = &TelegramNotifier{Token: "123:SECRET", BaseURL: srv.URL, Log: slog.New(slog.NewTextHandler(&f.logs, nil)),
		Lookup: func(context.Context, int64) (TelegramTarget, error) {
			return TelegramTarget{ChatID: chat, Farm: "Trại A", Cluster: "Cụm 1", Timezone: "Asia/Ho_Chi_Minh"}, nil
		}}
	return f
}

func alarm() model.Alarm {
	c := int64(1)
	return model.Alarm{ID: 1, ClusterID: &c, Code: "overpressure", Severity: "critical", Message: "p=9bar",
		RaisedAt: time.Date(2026, 1, 2, 3, 4, 0, 0, time.UTC)}
}

func TestTelegramRaisedSendsOnce(t *testing.T) {
	f := newTG(t, "-100123", true)
	_ = f.n.Notify(context.Background(), alarm(), Raised)
	f.n.Wait()
	if len(f.got) != 1 || f.path[0] != "/bot123:SECRET/sendMessage" || f.got[0]["chat_id"] != "-100123" {
		t.Fatalf("got %v %v", f.path, f.got)
	}
	for _, want := range []string{"Trại A · Cụm 1", "Quá áp (Khẩn)", "p=9bar", "10:04 02/01"} {
		if !strings.Contains(f.got[0]["text"], want) {
			t.Errorf("text %q lacks %q", f.got[0]["text"], want)
		}
	}
}

func TestTelegramSkips(t *testing.T) {
	f := newTG(t, "-100123", true)
	_ = f.n.Notify(context.Background(), alarm(), Cleared)
	_ = f.n.Notify(context.Background(), alarm(), Acked)
	e := newTG(t, "", true)
	_ = e.n.Notify(context.Background(), alarm(), Raised)
	f.n.Wait()
	e.n.Wait()
	if len(f.got)+len(e.got) != 0 {
		t.Fatal("sent when it should not")
	}
}

func TestTelegramErrorsNeverLeakToken(t *testing.T) {
	f := newTG(t, "1", false)
	err := f.n.Send(context.Background(), "1", "x")
	if err == nil || err.Error() != "Bad Request: chat not found" {
		t.Fatalf("want Telegram description, got %v", err)
	}
	f.n.BaseURL = "http://127.0.0.1:1" // connection refused: url.Error embeds the URL
	err = f.n.Send(context.Background(), "1", "x")
	if err == nil || strings.Contains(err.Error(), "SECRET") {
		t.Fatalf("token leaked or no error: %v", err)
	}
	_ = f.n.Notify(context.Background(), alarm(), Raised)
	f.n.Wait()
	if strings.Contains(f.logs.String(), "SECRET") {
		t.Fatal("token logged")
	}
}
