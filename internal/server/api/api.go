// Package api is the REST surface of docs/api.md plus the EMQX hook and WS routes.
package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"ferti/internal/server/alert"
	"ferti/internal/server/command"
	"ferti/internal/server/emqxhook"
	"ferti/internal/server/live"
	"ferti/internal/server/model"
	"ferti/internal/server/provision"
	"ferti/internal/server/scheduler"
	"ferti/internal/server/store"
	"ferti/internal/server/ws"
)

const (
	cookieName = "ferti_session"
	sessionTTL = 7 * 24 * time.Hour
)

type Auth struct {
	User, Pass, Token string
	SessionSecret     []byte
}

type Server struct {
	Auth   Auth
	Pool   *pgxpool.Pool
	Q      *store.Queries
	Live   *live.Store
	Hub    *ws.Hub
	Bus    *command.Bus
	Syncer *scheduler.Syncer
	Sched  *scheduler.Scheduler
	Alerts *alert.Service
	Prov   *provision.Service
	Hook   *emqxhook.Hook
	Log    *slog.Logger
}

func (s *Server) Routes() http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.Recoverer)
	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	r.Post("/internal/emqx/auth", s.Hook.Auth)
	r.Post("/internal/emqx/acl", s.Hook.ACL)

	r.Route("/api/v1", func(r chi.Router) {
		r.Post("/auth/login", s.login)
		r.Post("/auth/logout", s.logout)
		r.Post("/devices/hello", s.hello)

		r.Group(func(r chi.Router) {
			r.Use(s.requireAuth)
			r.Get("/me", s.me)
			r.Get("/ws", s.Hub.ServeHTTP)

			r.Get("/devices", s.listDevices)
			r.Post("/devices/{id}/assign", s.assign)
			r.Get("/devices/{id}/server-state", s.serverState)

			r.Get("/farms", s.listFarms)
			r.Post("/farms", s.createFarm)
			r.Patch("/farms/{id}", s.updateFarm)
			r.Get("/farms/{id}/overview", s.overview)

			r.Get("/clusters/{id}", s.getCluster)
			r.Patch("/clusters/{id}/config", s.patchConfig)
			r.Post("/clusters/{id}/ping", s.ping)
			r.Post("/clusters/{id}/run-now", s.runNow)
			r.Post("/clusters/{id}/stop", s.stop)
			r.Post("/clusters/{id}/reset-fault", s.resetFault)
			r.Get("/clusters/{id}/telemetry", s.telemetry)
			r.Get("/clusters/{id}/commands", s.commands)

			r.Get("/recipes", s.listRecipes)
			r.Post("/recipes", s.createRecipe)
			r.Get("/recipes/{id}", s.getRecipe)
			r.Patch("/recipes/{id}", s.patchRecipe)
			r.Delete("/recipes/{id}", s.deleteRecipe)

			r.Get("/schedules", s.listSchedules)
			r.Post("/schedules", s.createSchedule)
			r.Get("/schedules/preview", s.previewSchedules)
			r.Get("/schedules/{id}", s.getSchedule)
			r.Patch("/schedules/{id}", s.patchSchedule)
			r.Delete("/schedules/{id}", s.deleteSchedule)

			r.Get("/jobs", s.listJobs)
			r.Get("/jobs/{id}", s.getJob)

			r.Get("/alarms", s.listAlarms)
			r.Post("/alarms/{id}/ack", s.ackAlarm)
		})
	})
	return r
}

// ---------- helpers ----------

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) writeErr(w http.ResponseWriter, err error) {
	var e *model.Error
	switch {
	case errors.As(err, &e):
	case errors.Is(err, pgx.ErrNoRows):
		e = model.Err(http.StatusNotFound, "not_found", "not found")
	default:
		s.Log.Error("api", "err", err)
		e = model.Err(http.StatusInternalServerError, "internal", "internal error")
	}
	writeJSON(w, e.Status, map[string]any{"error": map[string]string{"code": e.Code, "message": e.Message}})
}

func decode(w http.ResponseWriter, r *http.Request, v any) error {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(v); err != nil {
		return model.Err(http.StatusBadRequest, "bad_request", "invalid JSON: "+err.Error())
	}
	return nil
}

func idParam(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, model.Err(http.StatusBadRequest, "bad_request", "invalid id")
	}
	return id, nil
}

// ---------- auth ----------

func eq(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

func (s *Server) sign(payload string) string {
	m := hmac.New(sha256.New, s.Auth.SessionSecret)
	m.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

func (s *Server) sessionValue(user string, exp time.Time) string {
	p := base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("%s|%d", user, exp.Unix())))
	return p + "." + s.sign(p)
}

// sessionUser returns the user of a valid, unexpired session cookie value.
func (s *Server) sessionUser(v string) (string, bool) {
	p, sig, ok := strings.Cut(v, ".")
	if !ok || !eq(sig, s.sign(p)) {
		return "", false
	}
	raw, err := base64.RawURLEncoding.DecodeString(p)
	if err != nil {
		return "", false
	}
	user, expS, ok := strings.Cut(string(raw), "|")
	exp, err := strconv.ParseInt(expS, 10, 64)
	if !ok || err != nil || time.Now().Unix() > exp || !eq(user, s.Auth.User) {
		return "", false
	}
	return user, true
}

func (s *Server) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token, isBearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !isBearer && strings.HasSuffix(r.URL.Path, "/ws") {
			token = r.URL.Query().Get("token") // browsers can't set headers on WS upgrades
		}
		if token != "" && s.Auth.Token != "" && eq(token, s.Auth.Token) {
			next.ServeHTTP(w, r)
			return
		}
		if c, err := r.Cookie(cookieName); err == nil {
			if _, ok := s.sessionUser(c.Value); ok {
				next.ServeHTTP(w, r)
				return
			}
		}
		s.writeErr(w, model.Err(http.StatusUnauthorized, "unauthorized", "login required"))
	})
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var req struct{ Username, Password string }
	if err := decode(w, r, &req); err != nil {
		s.writeErr(w, err)
		return
	}
	userOK, passOK := eq(req.Username, s.Auth.User), eq(req.Password, s.Auth.Pass)
	if !userOK || !passOK || s.Auth.Pass == "" {
		s.writeErr(w, model.Err(http.StatusUnauthorized, "unauthorized", "invalid username or password"))
		return
	}
	exp := time.Now().Add(sessionTTL)
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: s.sessionValue(s.Auth.User, exp), Path: "/",
		Expires: exp, MaxAge: int(sessionTTL.Seconds()), HttpOnly: true, SameSite: http.SameSiteLaxMode})
	writeJSON(w, http.StatusOK, map[string]string{"username": s.Auth.User})
}

func (s *Server) logout(w http.ResponseWriter, _ *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) me(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"username": s.Auth.User})
}
