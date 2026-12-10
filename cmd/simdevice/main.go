// Command simdevice simulates one fertigation cluster (KinCony B8 + E8v3
// controller, rig physics, MQTT) and shares the 3D hub UI on 127.0.0.1:7007.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"sync"
	"syscall"

	"ferti/internal/sim/device"
	"ferti/internal/sim/hub"
	"ferti/internal/sim/web"
)

func main() {
	var cfg device.Config
	port := flag.Int("port", 7007, "hub UI port (first process to bind it becomes the hub)")
	flag.StringVar(&cfg.ID, "id", "", "device id (required), e.g. sim-001")
	flag.StringVar(&cfg.API, "api", "http://localhost:8080", "backend base URL")
	flag.StringVar(&cfg.Broker, "broker", "", "MQTT broker URL; overrides mqtt_url from hello")
	flag.StringVar(&cfg.ClaimKey, "claim-key", os.Getenv("FERTI_CLAIM_KEY"), "factory claim key (env FERTI_CLAIM_KEY)")
	flag.StringVar(&cfg.AdminUser, "admin-user", os.Getenv("ADMIN_USER"), "backend superadmin login for compare panel / run-now (env ADMIN_USER)")
	flag.StringVar(&cfg.AdminPass, "admin-pass", os.Getenv("ADMIN_PASS"), "password of -admin-user (env ADMIN_PASS)")
	flag.IntVar(&cfg.Greenhouses, "greenhouses", 5, "greenhouses in this cluster (1..5)")
	flag.Int64Var(&cfg.Seed, "seed", 42, "physics noise seed")
	flag.StringVar(&cfg.DataDir, "data", "./data", "data dir; files go to {data}/{id}/")
	flag.StringVar(&cfg.PlantConfig, "plant-config", "", "JSON file overriding plant physics defaults")
	debug := flag.Bool("debug", false, "debug logging")
	flag.Parse()

	level := slog.LevelInfo
	if *debug {
		level = slog.LevelDebug
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))
	cfg.Log = log
	if cfg.ID == "" {
		fmt.Fprintln(os.Stderr, "simdevice: -id is required")
		os.Exit(2)
	}
	dev, err := device.New(cfg)
	if err != nil {
		log.Error("simdevice", "err", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); dev.Run(ctx) }()
	go func() { defer wg.Done(); hub.Run(ctx, fmt.Sprintf("127.0.0.1:%d", *port), dev, web.FS, log) }()
	wg.Wait()
}
