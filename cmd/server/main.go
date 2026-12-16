// Command server is the Ferti backend: REST + WS API, EMQX hooks, MQTT ingest.
package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"golang.org/x/crypto/bcrypt"

	"ferti/internal/server/alert"
	"ferti/internal/server/api"
	"ferti/internal/server/command"
	"ferti/internal/server/emqxhook"
	"ferti/internal/server/ingest"
	"ferti/internal/server/live"
	"ferti/internal/server/model"
	"ferti/internal/server/provision"
	"ferti/internal/server/scheduler"
	"ferti/internal/server/store"
	"ferti/internal/server/ws"
	"ferti/migrations"
	"ferti/pkg/protocol"
)

func main() {
	loadDotEnv(".env")
	if len(os.Args) > 1 && os.Args[1] == "setuser" {
		if err := setUser(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "setuser:", err)
			os.Exit(1)
		}
		return
	}
	migrate := flag.Bool("migrate", true, "apply embedded goose migrations at startup")
	flag.Parse()

	level := slog.LevelInfo
	if os.Getenv("LOG_LEVEL") == "debug" {
		level = slog.LevelDebug
	}
	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: level}))
	if err := run(log, *migrate); err != nil {
		log.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func run(log *slog.Logger, migrate bool) error {
	required := []string{"DATABASE_URL", "MQTT_URL", "MQTT_SUPERUSER", "MQTT_SUPERPASS", "EMQX_HOOK_SECRET", "FERTI_CLAIM_KEY"}
	for _, k := range required {
		if os.Getenv(k) == "" {
			return fmt.Errorf("missing env %s (see .env.example)", k)
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := connectDB(ctx, os.Getenv("DATABASE_URL"), log)
	if err != nil {
		return err
	}
	defer pool.Close()
	if migrate {
		goose.SetBaseFS(migrations.FS)
		if err := goose.SetDialect("postgres"); err != nil {
			return err
		}
		db := stdlib.OpenDBFromPool(pool)
		if err := goose.UpContext(ctx, db, "."); err != nil {
			return fmt.Errorf("migrate: %w", err)
		}
		db.Close()
	}

	q := store.New(pool)
	lv := live.New()
	if err := seedLive(ctx, q, lv); err != nil {
		return err
	}
	hub := ws.NewHub(log, strings.Split(env("ALLOWED_ORIGINS", "localhost:*,127.0.0.1:*"), ","))
	bus := command.NewBus(q, hub, lv, log)
	syncer := &scheduler.Syncer{Q: q, Bus: bus, Log: log}
	writer := ingest.NewWriter(q, log)
	ing := ingest.New(q, lv, hub, bus, syncer, writer, log)
	bus.Pub = ing
	alerts := &alert.Service{Q: q, Live: lv, Log: log, Now: time.Now,
		Notifiers: []alert.Notifier{alert.UINotifier{Hub: hub, Live: lv}}} // phase 2: append Zalo/SMS notifiers
	var tg *alert.TelegramNotifier // one shared bot; each farm sets only its chat id
	if tok := os.Getenv("TELEGRAM_BOT_TOKEN"); tok != "" {
		tg = alert.NewTelegram(tok, q, log)
		alerts.Notifiers = append(alerts.Notifiers, tg)
		go tg.Run(ctx) // answers /start <code> from the "Kết nối Telegram" links
	}
	sched := scheduler.New(q, pool, lv, hub, syncer, alerts, log)
	bus.OnNoAck = alerts.OnNoAck
	bus.OnAck = func(ctx context.Context, c model.Command, a protocol.Ack) {
		sched.OnAck(ctx, c, a)
		alerts.OnAck(ctx, c, a)
	}
	ing.EventHooks = []ingest.EventHook{sched.HandleEvent, alerts.HandleEvent}

	secret := []byte(os.Getenv("SESSION_SECRET"))
	if len(secret) == 0 {
		sum := sha256.Sum256([]byte(os.Getenv("EMQX_HOOK_SECRET") + "|session"))
		secret = sum[:]
	}
	srv := &api.Server{
		Auth: api.Auth{SessionSecret: secret},
		Pool: pool, Q: q, Live: lv, Hub: hub, Bus: bus, Syncer: syncer, Sched: sched, Alerts: alerts, Telegram: tg, Log: log,
		Prov: &provision.Service{Pool: pool, Q: q, Live: lv, Hub: hub, Syncer: syncer,
			ClaimKey: os.Getenv("FERTI_CLAIM_KEY"), MQTTPublicURL: env("MQTT_PUBLIC_URL", os.Getenv("MQTT_URL")), Log: log},
		Hook: &emqxhook.Hook{Secret: os.Getenv("EMQX_HOOK_SECRET"), SuperUser: os.Getenv("MQTT_SUPERUSER"),
			SuperPass: os.Getenv("MQTT_SUPERPASS"), Log: log,
			Lookup: func(ctx context.Context, id string) (string, error) {
				d, err := q.GetDevice(ctx, id)
				return d.MqttPasswordHash, err
			}},
	}

	// HTTP first: EMQX authenticates our own MQTT client through the hook.
	addr := env("HTTP_ADDR", ":8080")
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	httpSrv := &http.Server{Handler: srv.Routes(), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		if err := httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("http", "err", err)
			stop()
		}
	}()
	log.Info("http listening", "addr", addr)

	var wg sync.WaitGroup
	wctx, wcancel := context.WithCancel(context.Background())
	wg.Add(1)
	go func() { defer wg.Done(); writer.Run(wctx) }()
	go sched.Run(ctx)
	go alerts.Run(ctx)
	ingDone := make(chan struct{})
	go func() {
		defer close(ingDone)
		ing.Run(ctx, ingest.MQTTConfig{URL: os.Getenv("MQTT_URL"), Username: os.Getenv("MQTT_SUPERUSER"), Password: os.Getenv("MQTT_SUPERPASS")})
	}()

	<-ctx.Done()
	log.Info("shutting down")
	sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(sctx)
	<-ingDone
	wcancel() // writer drains and flushes after ingest stopped
	wg.Wait()
	return nil
}

// setUser creates a user or resets its password (read from stdin). It bootstraps the first
// superadmin: `echo "$PASS" | server setuser -username root`. The server must have migrated the DB.
func setUser(args []string) error {
	fs := flag.NewFlagSet("setuser", flag.ExitOnError)
	username := fs.String("username", "", "login name")
	role := fs.String("role", "superadmin", "superadmin | admin | member")
	farm := fs.Int64("farm", 0, "farm id (admin and member only)")
	_ = fs.Parse(args)
	pass, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	pass = strings.TrimRight(pass, "\r\n")
	if *username == "" || len(pass) < 8 || len(pass) > 72 {
		return errors.New("need -username and a password of 8..72 chars on stdin")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(pass), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	var fid *int64
	if *farm > 0 {
		fid = farm
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := store.New(pool).UpsertUser(ctx, store.UpsertUserParams{Username: *username, PasswordHash: string(hash), Role: *role, FarmID: fid}); err != nil {
		return err
	}
	fmt.Printf("user %q (%s) saved\n", *username, *role)
	return nil
}

func connectDB(ctx context.Context, url string, log *slog.Logger) (*pgxpool.Pool, error) {
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		return nil, err
	}
	for i := 0; ; i++ {
		if err = pool.Ping(ctx); err == nil {
			return pool, nil
		}
		if i == 30 || ctx.Err() != nil {
			pool.Close()
			return nil, fmt.Errorf("database: %w", err)
		}
		log.Warn("waiting for database", "err", err)
		time.Sleep(time.Second)
	}
}

func seedLive(ctx context.Context, q *store.Queries, lv *live.Store) error {
	rows, err := q.ListDevicesWithCluster(ctx)
	if err != nil {
		return err
	}
	for _, r := range rows {
		lv.Update(r.ID, true, func(s *live.State) {
			s.ClaimState, s.FWVersion, s.Online, s.LastSeen = r.ClaimState, r.FwVersion, r.Online, r.LastSeen
			s.ClusterID, s.FarmID = r.ClusterID, r.FarmID
			if r.ClusterConfigVersion != nil {
				s.DesiredConfig, s.DesiredSchedule = *r.ClusterConfigVersion, *r.ClusterScheduleVersion
			}
		})
	}
	return nil
}

// loadDotEnv sets KEY=VALUE pairs from path without overriding the real environment.
func loadDotEnv(path string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		k, v, ok := strings.Cut(line, "=")
		if !ok || strings.HasPrefix(line, "#") {
			continue
		}
		k, v = strings.TrimSpace(k), strings.Trim(strings.TrimSpace(v), `"'`)
		if _, set := os.LookupEnv(k); !set {
			os.Setenv(k, v)
		}
	}
}
