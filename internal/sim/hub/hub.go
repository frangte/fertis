// Package hub runs the shared simulator UI on 127.0.0.1:7007. The first
// process to bind the port is the hub (serves UI, REST, /ws and accepts peers);
// the others join as peers over /peer and take over when the hub dies.
// Protocol: docs/hub-protocol.md.
package hub

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"time"

	"ferti/internal/sim/simapi"
)

// Device is one simulated cluster as the hub sees it (device.Device in production).
type Device interface {
	ID() string
	Snapshot() simapi.Snapshot
	Handle(method string, data json.RawMessage) simapi.Result
	SetSink(func(simapi.Msg))
	History() []simapi.Msg
}

const (
	snapshotEvery = 100 * time.Millisecond
	replyTimeout  = 3 * time.Second
	ringSize      = 200
)

// Run alternates between hub and peer roles until ctx ends.
// ui may be nil (a placeholder page is served).
func Run(ctx context.Context, addr string, dev Device, ui fs.FS, log *slog.Logger) {
	log = log.With("device", dev.ID())
	backoff := time.Second
	for ctx.Err() == nil {
		if ln, err := net.Listen("tcp", addr); err == nil {
			log.Info("hub: serving", "addr", "http://"+addr)
			serveHub(ctx, ln, dev, ui, log)
			backoff = time.Second
			continue
		}
		since := time.Now()
		joined, err := runPeer(ctx, addr, dev, log)
		if err != nil && ctx.Err() == nil {
			log.Debug("hub: peer link ended", "err", err)
		}
		dev.SetSink(nil)
		if joined {
			backoff = time.Second
			if time.Since(since) > 500*time.Millisecond {
				continue // the hub just died: try to bind right away (a link that dies at once, e.g. a rejected id, backs off)
			}
		}
		// backoff 1–5 s with jitter, then try to bind first (take over a dead hub)
		wait := backoff + time.Duration(rand.Int64N(int64(backoff/2)))
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
		backoff = min(backoff*2, 5*time.Second)
	}
}

func serveHub(ctx context.Context, ln net.Listener, dev Device, ui fs.FS, log *slog.Logger) {
	h := newHub(dev, ui, log)
	srv := &http.Server{Handler: h.routes(), ReadHeaderTimeout: 5 * time.Second}
	hctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go h.localLoop(hctx)
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	select {
	case <-ctx.Done():
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			log.Warn("hub: server stopped", "err", err)
		}
	}
	ln.Close()   // stop accepting first, so a peer that reconnects at once cannot join this dying hub
	h.closeAll() // hijacked websockets are not closed by Shutdown
	sctx, scancel := context.WithTimeout(context.Background(), time.Second)
	defer scancel()
	_ = srv.Shutdown(sctx)
	dev.SetSink(nil)
}
