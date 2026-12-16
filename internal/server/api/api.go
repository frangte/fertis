// Package api is the REST surface of docs/api.md plus the EMQX hook and WS routes.
package api

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"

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
	SessionSecret []byte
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

	// Telegram is nil when the server has no TELEGRAM_BOT_TOKEN.
	Telegram *alert.TelegramNotifier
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
			// Every role (member included): read the farms in scope, ack alarms.
			r.Get("/me", s.me)
			r.Post("/me/telegram/link", s.telegramLink)
			r.Post("/me/telegram/test", s.telegramTest)
			r.Delete("/me/telegram", s.telegramUnlink)
			r.Get("/ws", s.ws)
			r.Get("/farms", s.listFarms)
			r.Get("/farms/{id}/overview", s.overview)
			r.Get("/clusters/{id}", s.getCluster)
			r.Get("/clusters/{id}/telemetry", s.telemetry)
			r.Get("/clusters/{id}/commands", s.commands)
			r.Get("/recipes", s.listRecipes)
			r.Get("/recipes/{id}", s.getRecipe)
			r.Get("/schedules", s.listSchedules)
			r.Get("/schedules/preview", s.previewSchedules)
			r.Get("/schedules/{id}", s.getSchedule)
			r.Get("/jobs", s.listJobs)
			r.Get("/jobs/{id}", s.getJob)
			r.Get("/alarms", s.listAlarms)
			r.Post("/alarms/{id}/ack", s.ackAlarm)

			// Farm admins: run the devices of their own farm, its labels and its users.
			r.Group(func(r chi.Router) {
				r.Use(s.allow(roleSuper, roleAdmin))
				r.Patch("/clusters/{id}/config", s.patchConfig)
				r.Patch("/clusters/{id}/label", s.setClusterLabel)
				r.Post("/labels", s.createLabel)
				r.Patch("/labels/{id}", s.renameLabel)
				r.Delete("/labels/{id}", s.deleteLabel)
				r.Post("/clusters/{id}/ping", s.ping)
				r.Post("/clusters/{id}/run-now", s.runNow)
				r.Post("/clusters/{id}/stop", s.stop)
				r.Post("/clusters/{id}/reset-fault", s.resetFault)
				r.Post("/recipes", s.createRecipe)
				r.Patch("/recipes/{id}", s.patchRecipe)
				r.Delete("/recipes/{id}", s.deleteRecipe)
				r.Post("/schedules", s.createSchedule)
				r.Post("/schedules/preview", s.previewDraft)
				r.Patch("/schedules/{id}", s.patchSchedule)
				r.Delete("/schedules/{id}", s.deleteSchedule)
				r.Get("/users", s.listUsers)
				r.Post("/users", s.createUser)
				r.Patch("/users/{id}", s.patchUser)
				r.Delete("/users/{id}", s.deleteUser)
			})

			// Superadmin: farms, the product catalog, device registration before shipping.
			r.Group(func(r chi.Router) {
				r.Use(s.allow(roleSuper))
				r.Post("/farms", s.createFarm)
				r.Patch("/farms/{id}", s.updateFarm)
				r.Get("/products", s.listProducts)
				r.Post("/products", s.createProduct)
				r.Patch("/products/{id}", s.patchProduct)
				r.Delete("/products/{id}", s.deleteProduct)
				r.Put("/products/{id}/firmware", s.putFirmware)
				r.Get("/products/{id}/firmware", s.getFirmware)
				r.Get("/devices", s.listDevices)
				r.Post("/devices", s.registerDevice)
				r.Get("/devices/{id}/server-state", s.serverState)
			})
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
	case pgCode(err) == "23505":
		e = model.Err(http.StatusConflict, "conflict", "already exists")
	case pgCode(err) == "23503", pgCode(err) == "23514":
		e = model.Err(http.StatusBadRequest, "bad_request", "invalid reference or value")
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
	if !ok || err != nil || time.Now().Unix() > exp {
		return "", false
	}
	return user, true
}

const (
	roleSuper  = "superadmin"
	roleAdmin  = "admin"
	roleMember = "member"
)

// principal is the logged-in user, loaded from the DB on every request so a deleted user is out at once.
type principal = store.GetPrincipalRow

type ctxKey struct{}

func who(ctx context.Context) principal {
	p, _ := ctx.Value(ctxKey{}).(principal)
	return p
}

// inFarm hides other farms as 404 so their existence does not leak.
func inFarm(ctx context.Context, farmID int64) error {
	if p := who(ctx); p.Role == roleSuper || (p.FarmID != nil && *p.FarmID == farmID) {
		return nil
	}
	return model.Err(http.StatusNotFound, "not_found", "not found")
}

func (s *Server) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c, err := r.Cookie(cookieName); err == nil {
			if user, ok := s.sessionUser(c.Value); ok {
				p, err := s.Q.GetPrincipal(r.Context(), user)
				if err == nil {
					next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, p)))
					return
				}
				if !errors.Is(err, pgx.ErrNoRows) {
					s.writeErr(w, err)
					return
				}
			}
		}
		s.writeErr(w, model.Err(http.StatusUnauthorized, "unauthorized", "login required"))
	})
}

func (s *Server) allow(roles ...string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !slices.Contains(roles, who(r.Context()).Role) {
				s.writeErr(w, model.Err(http.StatusForbidden, "forbidden", "not allowed for your role"))
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// dummyHash keeps a login for an unknown user as slow as one with a wrong password.
var dummyHash, _ = bcrypt.GenerateFromPassword([]byte("no such user"), bcrypt.DefaultCost)

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var req struct{ Username, Password string }
	if err := decode(w, r, &req); err != nil {
		s.writeErr(w, err)
		return
	}
	p, err := s.Q.GetPrincipal(r.Context(), req.Username)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		s.writeErr(w, err)
		return
	}
	hash := dummyHash
	if err == nil {
		hash = []byte(p.PasswordHash)
	}
	if bcrypt.CompareHashAndPassword(hash, []byte(req.Password)) != nil || err != nil {
		s.writeErr(w, model.Err(http.StatusUnauthorized, "unauthorized", "invalid username or password"))
		return
	}
	exp := time.Now().Add(sessionTTL)
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: s.sessionValue(p.Username, exp), Path: "/",
		Expires: exp, MaxAge: int(sessionTTL.Seconds()), HttpOnly: true, SameSite: http.SameSiteLaxMode})
	s.me(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, p)))
}

func (s *Server) logout(w http.ResponseWriter, _ *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	p := who(r.Context())
	var farm any
	if p.FarmID != nil {
		farm = map[string]any{"id": *p.FarmID, "name": p.FarmName}
	}
	bot := "" // the shared alert bot's @name; "" = Telegram is off on this server
	if s.Telegram != nil {
		bot = s.Telegram.Username()
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": p.ID, "username": p.Username, "role": p.Role, "farm": farm,
		"telegram_bot": bot, "telegram_linked": p.TelegramChatID != nil})
}

// ws scopes the live stream to the user's farm (nil = superadmin, everything).
func (s *Server) ws(w http.ResponseWriter, r *http.Request) {
	var farms map[int64]bool
	if p := who(r.Context()); p.Role != roleSuper {
		farms = map[int64]bool{}
		if p.FarmID != nil {
			farms[*p.FarmID] = true
		}
	}
	s.Hub.Serve(w, r, farms)
}
