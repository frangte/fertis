package api

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"time"

	"ferti/internal/server/model"
	"ferti/internal/server/store"
)

// A numeric chat/group id (groups are negative) or a public @channel name.
var chatIDRe = regexp.MustCompile(`^(-?\d{1,20}|@[A-Za-z0-9_]{5,32})$`)

func (s *Server) setTelegram(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r)
	if err == nil {
		err = inFarm(r.Context(), id)
	}
	var b struct {
		ChatID string `json:"chat_id"`
	}
	if err == nil {
		err = decode(w, r, &b)
	}
	if err != nil {
		s.writeErr(w, err)
		return
	}
	b.ChatID = strings.TrimSpace(b.ChatID)
	if b.ChatID != "" && !chatIDRe.MatchString(b.ChatID) {
		s.writeErr(w, model.Err(http.StatusBadRequest, "bad_request", "chat_id must be a number or @channel"))
		return
	}
	f, err := s.Q.SetFarmTelegramChat(r.Context(), store.SetFarmTelegramChatParams{ID: id, TelegramChatID: b.ChatID})
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, model.FarmFrom(f))
}

func (s *Server) testTelegram(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r)
	if err == nil {
		err = inFarm(r.Context(), id)
	}
	if err == nil && s.Telegram == nil {
		err = model.Err(http.StatusServiceUnavailable, "telegram_disabled", "server has no TELEGRAM_BOT_TOKEN")
	}
	if err != nil {
		s.writeErr(w, err)
		return
	}
	f, err := s.Q.GetFarm(r.Context(), id)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	if f.TelegramChatID == "" {
		s.writeErr(w, model.Err(http.StatusBadRequest, "bad_request", "set a chat id first"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	if err := s.Telegram.Send(ctx, f.TelegramChatID, "✅ Ferti: kết nối Telegram cho "+f.Name+" hoạt động."); err != nil {
		s.writeErr(w, model.Err(http.StatusBadGateway, "telegram_failed", err.Error()))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
