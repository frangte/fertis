package hub

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/url"
	"time"

	"github.com/coder/websocket"

	"ferti/internal/sim/simapi"
)

// runPeer joins the hub at addr and serves it until the link drops.
// joined reports whether the link was ever established.
func runPeer(ctx context.Context, addr string, dev Device, log *slog.Logger) (joined bool, err error) {
	dctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	c, _, err := websocket.Dial(dctx, "ws://"+addr+"/peer?id="+url.QueryEscape(dev.ID()), nil)
	cancel()
	if err != nil {
		return false, err
	}
	defer c.CloseNow()
	c.SetReadLimit(4 << 20)
	log.Info("hub: joined as peer", "hub", addr)

	pctx, pcancel := context.WithCancel(ctx)
	defer pcancel()
	write := func(m simapi.Msg) error {
		wctx, cancel := context.WithTimeout(pctx, 5*time.Second)
		defer cancel()
		return c.Write(wctx, websocket.MessageText, mustJSON(m))
	}
	if err := write(simapi.Msg{Type: "hello", DeviceID: dev.ID()}); err != nil {
		return true, err
	}
	for _, m := range dev.History() {
		if err := write(m); err != nil {
			return true, err
		}
	}
	logs := make(chan simapi.Msg, 1024)
	replies := make(chan simapi.Msg, 16)
	dev.SetSink(func(m simapi.Msg) {
		select {
		case logs <- m:
		default: // hub link congested: drop log lines, never block the device
		}
	})
	defer dev.SetSink(nil)

	go func() { // single writer: snapshots 10×/s, logs, replies
		defer pcancel()
		t := time.NewTicker(snapshotEvery)
		defer t.Stop()
		for {
			var m simapi.Msg
			select {
			case <-pctx.Done():
				return
			case <-t.C:
				data, _ := json.Marshal(dev.Snapshot())
				m = simapi.Msg{Type: "snapshot", DeviceID: dev.ID(), Data: data}
			case m = <-logs:
			case m = <-replies:
			}
			if write(m) != nil {
				return
			}
		}
	}()

	for {
		_, data, err := c.Read(pctx)
		if err != nil {
			return true, err
		}
		var m simapi.Msg
		if json.Unmarshal(data, &m) != nil || m.Type != "request" {
			continue
		}
		go func(m simapi.Msg) {
			res, _ := json.Marshal(dev.Handle(m.Method, m.Data))
			select {
			case replies <- simapi.Msg{Type: "reply", DeviceID: dev.ID(), ReqID: m.ReqID, Data: res}:
			case <-pctx.Done():
			}
		}(m)
	}
}
