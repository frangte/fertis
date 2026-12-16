package api

import (
	"context"
	"net/http"
	"time"

	"ferti/internal/server/model"
	"ferti/internal/server/store"
)

var errTelegramOff = model.Err(http.StatusServiceUnavailable, "telegram_disabled", "server has no TELEGRAM_BOT_TOKEN")

// telegramLink returns a one-time t.me link; pressing Start in it links the caller's Telegram.
func (s *Server) telegramLink(w http.ResponseWriter, r *http.Request) {
	if s.Telegram == nil {
		s.writeErr(w, errTelegramOff)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	url, err := s.Telegram.LinkURL(ctx, who(r.Context()).ID)
	if err != nil {
		s.writeErr(w, model.Err(http.StatusBadGateway, "telegram_failed", err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"url": url})
}

func (s *Server) telegramUnlink(w http.ResponseWriter, r *http.Request) {
	if _, err := s.Q.SetUserTelegram(r.Context(), store.SetUserTelegramParams{ID: who(r.Context()).ID}); err != nil {
		s.writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) telegramTest(w http.ResponseWriter, r *http.Request) {
	p := who(r.Context())
	if s.Telegram == nil {
		s.writeErr(w, errTelegramOff)
		return
	}
	if p.TelegramChatID == nil {
		s.writeErr(w, model.Err(http.StatusBadRequest, "bad_request", "link Telegram first"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	if err := s.Telegram.Send(ctx, *p.TelegramChatID, "✅ Ferti: tin thử. Cảnh báo mới sẽ được gửi vào đây."); err != nil {
		s.writeErr(w, model.Err(http.StatusBadGateway, "telegram_failed", err.Error()))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
