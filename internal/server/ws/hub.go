// Package ws is the browser WebSocket fan-out for /api/v1/ws (docs/api.md).
package ws

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"ferti/pkg/protocol"
)

const (
	TypeClusterState  = "cluster_state"
	TypeTelemetry     = "telemetry"
	TypeJobUpdate     = "job_update"
	TypeAlarm         = "alarm"
	TypeDevicePending = "device_pending"
	TypeCmdAck        = "cmd_ack"
)

const (
	queueSoftCap = 256  // above this, oldest telemetry is dropped
	queueHardCap = 1024 // above this (non-telemetry backlog), the client is cut off
	pingEvery    = 20 * time.Second
	writeTimeout = 5 * time.Second
)

// Msg is the WS envelope.
type Msg struct {
	Type       string         `json:"type"`
	FarmID     *int64         `json:"farm_id"`
	ClusterID  *int64         `json:"cluster_id"`
	DeviceID   string         `json:"device_id"`
	DeviceTS   *protocol.Time `json:"device_ts"`
	ReceivedAt protocol.Time  `json:"received_at"`
	PushedAt   protocol.Time  `json:"pushed_at"`
	Data       any            `json:"data"`
}

type Hub struct {
	Log            *slog.Logger
	OriginPatterns []string

	mu      sync.Mutex
	clients map[*client]struct{}
}

func NewHub(log *slog.Logger, origins []string) *Hub {
	return &Hub{Log: log, OriginPatterns: origins, clients: map[*client]struct{}{}}
}

// Publish stamps pushed_at and fans the message out without blocking.
func (h *Hub) Publish(m Msg) {
	m.PushedAt = protocol.T(time.Now())
	if m.ReceivedAt.IsZero() {
		m.ReceivedAt = m.PushedAt
	}
	b, err := json.Marshal(m)
	if err != nil {
		h.Log.Error("ws marshal", "type", m.Type, "err", err)
		return
	}
	out := outMsg{b: b, telemetry: m.Type == TypeTelemetry}
	toAll := m.Type == TypeDevicePending || (m.Type == TypeAlarm && m.ClusterID == nil)
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.clients {
		if c.scope != nil && (toAll || m.FarmID == nil || !c.scope[*m.FarmID]) {
			continue // a tenant user only ever gets its own farms
		}
		if toAll || c.wants(m.FarmID, m.ClusterID) {
			if !c.enqueue(out) {
				h.Log.Warn("ws client too slow, closing")
				c.cancel()
			}
		}
	}
}

type subOp struct {
	Op        string `json:"op"`
	FarmID    *int64 `json:"farm_id"`
	ClusterID *int64 `json:"cluster_id"`
}

// ServeHTTP serves an unscoped client (sees every farm).
func (h *Hub) ServeHTTP(w http.ResponseWriter, r *http.Request) { h.Serve(w, r, nil) }

// Serve upgrades and serves one client until it disconnects. Auth is done by middleware;
// a non-nil scope limits the client to those farm ids whatever it subscribes to.
// shortcut: scope is fixed at connect, a farm handed to the tenant later shows after a reconnect.
func (h *Hub) Serve(w http.ResponseWriter, r *http.Request, scope map[int64]bool) {
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: h.OriginPatterns})
	if err != nil {
		return // Accept already wrote the HTTP error
	}
	ctx, cancel := context.WithCancel(context.Background())
	c := newClient(cancel)
	c.scope = scope
	h.mu.Lock()
	h.clients[c] = struct{}{}
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.clients, c)
		h.mu.Unlock()
		cancel()
		conn.Close(websocket.StatusNormalClosure, "")
	}()

	go c.writeLoop(ctx, conn)
	for {
		var op subOp
		if err := wsjson.Read(ctx, conn, &op); err != nil {
			return
		}
		c.apply(op)
	}
}

type outMsg struct {
	b         []byte
	telemetry bool
}

type client struct {
	cancel context.CancelFunc
	notify chan struct{}
	scope  map[int64]bool // read-only after connect; nil = all farms

	mu       sync.Mutex
	q        []outMsg
	farms    map[int64]bool
	clusters map[int64]bool
}

func newClient(cancel context.CancelFunc) *client {
	return &client{cancel: cancel, notify: make(chan struct{}, 1), farms: map[int64]bool{}, clusters: map[int64]bool{}}
}

func (c *client) apply(op subOp) {
	on := op.Op == "subscribe"
	if !on && op.Op != "unsubscribe" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if op.FarmID != nil {
		c.farms[*op.FarmID] = on
	}
	if op.ClusterID != nil {
		c.clusters[*op.ClusterID] = on
	}
}

func (c *client) wants(farm, cluster *int64) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return (farm != nil && c.farms[*farm]) || (cluster != nil && c.clusters[*cluster])
}

// enqueue drops the oldest telemetry when over the soft cap (never other
// types); it returns false when the backlog of non-droppable messages is hopeless.
func (c *client) enqueue(m outMsg) bool {
	c.mu.Lock()
	if len(c.q) >= queueSoftCap {
		dropped := false
		for i, x := range c.q {
			if x.telemetry {
				c.q = append(c.q[:i], c.q[i+1:]...)
				dropped = true
				break
			}
		}
		if !dropped && m.telemetry {
			c.mu.Unlock()
			return true // drop the new telemetry itself
		}
		if len(c.q) >= queueHardCap {
			c.mu.Unlock()
			return false
		}
	}
	c.q = append(c.q, m)
	c.mu.Unlock()
	select {
	case c.notify <- struct{}{}:
	default:
	}
	return true
}

func (c *client) drain() []outMsg {
	c.mu.Lock()
	defer c.mu.Unlock()
	q := c.q
	c.q = nil
	return q
}

func (c *client) writeLoop(ctx context.Context, conn *websocket.Conn) {
	ping := time.NewTicker(pingEvery)
	defer ping.Stop()
	defer c.cancel()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ping.C:
			pctx, cancel := context.WithTimeout(ctx, writeTimeout)
			err := conn.Ping(pctx)
			cancel()
			if err != nil {
				return
			}
		case <-c.notify:
			for _, m := range c.drain() {
				wctx, cancel := context.WithTimeout(ctx, writeTimeout)
				err := conn.Write(wctx, websocket.MessageText, m.b)
				cancel()
				if err != nil {
					return
				}
			}
		}
	}
}
