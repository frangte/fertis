package api

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"ferti/internal/server/alert"
)

// Unlink and the DB side of linking run in scripts/e2e.sh; here: the 503 gate, link URLs and the test message.
func TestTelegramMeEndpoints(t *testing.T) {
	s := testServer()
	call := func(h http.HandlerFunc, p principal) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/", nil).WithContext(context.WithValue(context.Background(), ctxKey{}, p))
		w := httptest.NewRecorder()
		h(w, r)
		return w
	}
	me := principal{ID: 7, Role: roleMember}
	if c := call(s.telegramLink, me).Code; c != 503 {
		t.Errorf("link without bot: %d", c)
	}
	if c := call(s.telegramTest, me).Code; c != 503 {
		t.Errorf("test without bot: %d", c)
	}

	var sent int
	tg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/getMe") {
			_, _ = io.WriteString(w, `{"ok":true,"result":{"username":"ferti_bot"}}`)
			return
		}
		sent++
		_, _ = io.WriteString(w, `{"ok":true,"result":{}}`)
	}))
	defer tg.Close()
	s.Telegram = &alert.TelegramNotifier{Token: "1:X", BaseURL: tg.URL, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	if w := call(s.telegramLink, me); w.Code != 200 || !strings.Contains(w.Body.String(), `"url":"https://t.me/ferti_bot?start=`) {
		t.Errorf("link: %d %s", w.Code, w.Body)
	}
	if c := call(s.telegramTest, me).Code; c != 400 {
		t.Errorf("test before linking: %d", c)
	}
	chat := int64(555)
	me.TelegramChatID = &chat
	if c := call(s.telegramTest, me).Code; c != 204 || sent != 1 {
		t.Errorf("test linked: %d, sent %d", c, sent)
	}
}
