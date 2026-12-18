// Command boarddemo shows one simulated cluster as its two KinCony boards (B8 + E8v3)
// on a page at 127.0.0.1:7008. Underneath it is the same device as simdevice: the real
// firmware (jobs, schedule, interlocks, faults), the rig physics and MQTT. Relay clicks
// go through the firmware; DI keys, RS485 links and sensor sliders drive the rig.
package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"ferti/internal/sim/device"
)

//go:embed board.html
var page []byte

// routes serves the page, the device snapshot, and the hub methods (relay, fault,
// override, reset; docs/hub-protocol.md) the page calls.
func routes(dev *device.Device) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(page)
	})
	mux.HandleFunc("GET /api/state", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, dev.Snapshot()) })
	mux.HandleFunc("POST /api/{method}", func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(io.LimitReader(r.Body, 4096))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, dev.Handle(r.PathValue("method"), body))
	})
	return mux
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func main() {
	cfg := device.Config{Greenhouses: 5, Seed: 42}
	flag.StringVar(&cfg.ID, "id", "board-001", "device id (must be registered first)")
	flag.StringVar(&cfg.API, "api", "http://localhost:8080", "backend base URL")
	flag.StringVar(&cfg.Broker, "broker", "", "MQTT broker URL; overrides mqtt_url from hello")
	flag.StringVar(&cfg.ClaimKey, "claim-key", os.Getenv("FERTI_CLAIM_KEY"), "factory claim key (env FERTI_CLAIM_KEY)")
	flag.StringVar(&cfg.DataDir, "data", "./data", "data dir; files go to {data}/{id}/")
	port := flag.Int("port", 7008, "board page port on 127.0.0.1")
	flag.Parse()
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	cfg.Log = log
	dev, err := device.New(cfg)
	if err != nil {
		log.Error("boarddemo", "err", err)
		os.Exit(2)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	addr := fmt.Sprintf("127.0.0.1:%d", *port)
	srv := &http.Server{Addr: addr, Handler: routes(dev)}
	go func() {
		if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			log.Error("board page", "err", err)
			stop()
		}
	}()
	log.Info("board page", "url", "http://"+addr)
	dev.Run(ctx) // hello retries until the device is registered
	srv.Shutdown(context.Background())
}
