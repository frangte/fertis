package hub

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"ferti/internal/sim/simapi"
	"ferti/pkg/protocol"
)

type hub struct {
	local Device
	ui    fs.FS
	log   *slog.Logger

	mu     sync.Mutex
	closed bool // set by closeAll: late websocket upgrades are refused
	devs   map[string]*entry
	uis    map[*client]struct{}
	reqSeq atomic.Int64
}

type entry struct {
	snap  json.RawMessage // latest Snapshot JSON
	sum   simapi.DeviceSummary
	peer  *peerConn // nil = the hub's own device
	mqtt  []simapi.Msg
	logs  []simapi.Msg
	since time.Time
}

type peerConn struct {
	conn    *websocket.Conn
	pending map[string]chan simapi.Result // guarded by hub.mu
}

type client struct {
	conn *websocket.Conn
	send chan []byte
}

func newHub(dev Device, ui fs.FS, log *slog.Logger) *hub {
	h := &hub{local: dev, ui: ui, log: log, devs: map[string]*entry{}, uis: map[*client]struct{}{}}
	e := &entry{since: time.Now()}
	h.devs[dev.ID()] = e
	for _, m := range dev.History() {
		h.store(e, m)
	}
	dev.SetSink(h.ingest)
	return h
}

func (h *hub) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/devices", h.listDevices)
	mux.HandleFunc("GET /api/devices/{id}/state", h.state)
	mux.HandleFunc("GET /api/devices/{id}/mqtt-log", h.mqttLog)
	mux.HandleFunc("POST /api/devices/{id}/{action}", h.action)
	mux.HandleFunc("GET /ws", h.uiWS)
	mux.HandleFunc("GET /peer", h.peerWS)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) { // every API reply is a Result, even 404/405
		writeJSON(w, 404, simapi.Result{Reason: "not found"})
	})
	if h.ui != nil {
		mux.Handle("/", http.FileServerFS(h.ui))
	} else {
		mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			io.WriteString(w, `<!doctype html><meta charset="utf-8"><title>ferti sim hub</title>
<h1>ferti simulator hub</h1><p>3D UI not built yet. API: <a href="/api/devices">/api/devices</a></p>`)
		})
	}
	return mux
}

// localLoop publishes the hub's own device: snapshot 10×/s, device list 1×/s.
func (h *hub) localLoop(ctx context.Context) {
	t := time.NewTicker(snapshotEvery)
	defer t.Stop()
	for i := 0; ; i++ {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		s := h.local.Snapshot()
		s.IsHub = true
		raw, _ := json.Marshal(s)
		h.setSnapshot(h.local.ID(), raw, &s)
		if i%10 == 0 {
			h.broadcastDevices()
		}
	}
}

func (h *hub) setSnapshot(id string, raw json.RawMessage, s *simapi.Snapshot) {
	h.mu.Lock()
	e := h.devs[id]
	if e != nil {
		e.snap = raw
		e.sum = summaryOf(s, e.peer == nil)
	}
	h.mu.Unlock()
	if e != nil {
		h.broadcast(mustJSON(simapi.Msg{Type: "snapshot", DeviceID: id, Data: raw}))
	}
}

func summaryOf(s *simapi.Snapshot, isHub bool) simapi.DeviceSummary {
	sum := simapi.DeviceSummary{ID: s.DeviceID, IsHub: isHub, MQTT: s.Conn.MQTT, ClaimState: s.FW.ClaimState,
		State: s.FW.State, Mode: s.FW.Mode, LastSeen: s.TS}
	if s.FW.Fault != nil {
		sum.Fault = s.FW.Fault.Code
	}
	return sum
}

// ingest stores an mqtt/log message in the device's ring and fans it out.
func (h *hub) ingest(m simapi.Msg) {
	h.mu.Lock()
	e := h.devs[m.DeviceID]
	if e != nil {
		h.store(e, m)
	}
	h.mu.Unlock()
	if e != nil {
		h.broadcast(mustJSON(m))
	}
}

// store appends to a ring; caller holds h.mu (or owns e exclusively).
func (h *hub) store(e *entry, m simapi.Msg) {
	ring := &e.logs
	if m.Type == "mqtt" {
		ring = &e.mqtt
	}
	*ring = append(*ring, m)
	if len(*ring) > ringSize {
		*ring = (*ring)[len(*ring)-ringSize:]
	}
}

func (h *hub) summaries() []simapi.DeviceSummary {
	h.mu.Lock()
	out := make([]simapi.DeviceSummary, 0, len(h.devs))
	for id, e := range h.devs {
		s := e.sum
		if s.ID == "" { // no snapshot yet
			s = simapi.DeviceSummary{ID: id, IsHub: e.peer == nil, LastSeen: protocol.T(e.since)}
		}
		out = append(out, s)
	}
	h.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (h *hub) broadcastDevices() {
	data, _ := json.Marshal(h.summaries())
	h.broadcast(mustJSON(simapi.Msg{Type: "devices", Data: data}))
}

// broadcast never blocks: a slow UI loses messages rather than stalling the hub.
func (h *hub) broadcast(b []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.uis {
		select {
		case c.send <- b:
		default:
		}
	}
}

func (h *hub) closeAll() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	for _, e := range h.devs {
		if e.peer != nil {
			e.peer.conn.CloseNow()
		}
	}
	for c := range h.uis {
		c.conn.CloseNow()
	}
}

// ---------- REST ----------

var actions = map[string]string{
	"override": "override", "fault": "fault", "scenario": "scenario", "relay": "relay",
	"switch": "switch", "reset": "reset", "run-now-server": "run_now_server",
}

func (h *hub) listDevices(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, h.summaries()) }

func (h *hub) state(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	e := h.devs[r.PathValue("id")]
	var snap json.RawMessage
	if e != nil {
		snap = e.snap
	}
	h.mu.Unlock()
	if snap == nil {
		writeJSON(w, 404, simapi.Result{Reason: "unknown device"})
		return
	}
	writeJSON(w, 200, snap)
}

func (h *hub) mqttLog(w http.ResponseWriter, r *http.Request) {
	filter := r.URL.Query().Get("topic")
	h.mu.Lock()
	e := h.devs[r.PathValue("id")]
	var msgs []simapi.Msg
	if e != nil {
		msgs = append(msgs, e.mqtt...)
	}
	h.mu.Unlock()
	if e == nil {
		writeJSON(w, 404, simapi.Result{Reason: "unknown device"})
		return
	}
	out := []json.RawMessage{}
	for _, m := range msgs {
		var t struct {
			Topic string `json:"topic"`
		}
		if json.Unmarshal(m.Data, &t) == nil && strings.Contains(t.Topic, filter) {
			out = append(out, m.Data)
		}
	}
	writeJSON(w, 200, out)
}

func (h *hub) action(w http.ResponseWriter, r *http.Request) {
	method, ok := actions[r.PathValue("action")]
	if !ok {
		writeJSON(w, 404, simapi.Result{Reason: "unknown action"})
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
	if len(body) == 0 {
		body = []byte("{}")
	}
	if err != nil || !json.Valid(body) {
		writeJSON(w, 400, simapi.Result{Reason: protocol.ReasonBadPayload})
		return
	}
	res, status := h.dispatch(r.PathValue("id"), method, body)
	writeJSON(w, status, res)
}

// dispatch routes a request to the local device or over /peer to its process.
func (h *hub) dispatch(id, method string, body json.RawMessage) (simapi.Result, int) {
	h.mu.Lock()
	e := h.devs[id]
	if e == nil {
		h.mu.Unlock()
		return simapi.Result{Reason: "unknown device"}, 404
	}
	if e.peer == nil {
		h.mu.Unlock()
		return h.local.Handle(method, body), 200
	}
	p := e.peer
	reqID := fmt.Sprintf("r%d", h.reqSeq.Add(1))
	ch := make(chan simapi.Result, 1)
	p.pending[reqID] = ch
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(p.pending, reqID)
		h.mu.Unlock()
	}()
	timeout := replyTimeout
	if method == "run_now_server" {
		timeout = 12 * time.Second // the backend itself waits up to 5 s for the device ack
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	if err := p.conn.Write(ctx, websocket.MessageText, mustJSON(simapi.Msg{Type: "request", DeviceID: id, ReqID: reqID, Method: method, Data: body})); err != nil {
		return simapi.Result{Reason: "peer unreachable"}, 504
	}
	select {
	case res := <-ch:
		return res, 200
	case <-ctx.Done():
		return simapi.Result{Reason: "peer timeout"}, 504
	}
}

// ---------- websockets ----------

func (h *hub) uiWS(w http.ResponseWriter, r *http.Request) {
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()
	cl := &client{conn: c, send: make(chan []byte, 1024)}
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	h.uis[cl] = struct{}{}
	initial := [][]byte{}
	for id, e := range h.devs {
		for _, m := range append(append([]simapi.Msg{}, e.logs...), e.mqtt...) {
			initial = append(initial, mustJSON(m))
		}
		if e.snap != nil {
			initial = append(initial, mustJSON(simapi.Msg{Type: "snapshot", DeviceID: id, Data: e.snap}))
		}
	}
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.uis, cl)
		h.mu.Unlock()
	}()
	ctx := c.CloseRead(r.Context()) // the UI sends nothing; this just detects close
	data, _ := json.Marshal(h.summaries())
	initial = append([][]byte{mustJSON(simapi.Msg{Type: "devices", Data: data})}, initial...)
	write := func(b []byte) bool {
		wctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		return c.Write(wctx, websocket.MessageText, b) == nil
	}
	for _, b := range initial {
		if !write(b) {
			return
		}
	}
	for {
		select {
		case <-ctx.Done():
			return
		case b := <-cl.send:
			if !write(b) {
				return
			}
		}
	}
}

func (h *hub) peerWS(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if !protocol.ValidDeviceID(id) {
		http.Error(w, "bad id", 400)
		return
	}
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()
	c.SetReadLimit(4 << 20)
	p := &peerConn{conn: c, pending: map[string]chan simapi.Result{}}
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	if _, dup := h.devs[id]; dup {
		h.mu.Unlock()
		c.Close(websocket.StatusPolicyViolation, "duplicate device id")
		return
	}
	h.devs[id] = &entry{peer: p, since: time.Now()}
	h.mu.Unlock()
	h.log.Info("hub: peer joined", "peer", id)
	h.broadcastDevices()
	defer func() {
		h.mu.Lock()
		delete(h.devs, id)
		h.mu.Unlock()
		h.log.Info("hub: peer left", "peer", id)
		h.broadcastDevices()
	}()
	for {
		_, data, err := c.Read(r.Context())
		if err != nil {
			return
		}
		var m simapi.Msg
		if json.Unmarshal(data, &m) != nil {
			continue
		}
		m.DeviceID = id // a peer speaks only for itself
		switch m.Type {
		case "snapshot":
			var s simapi.Snapshot
			if json.Unmarshal(m.Data, &s) == nil {
				s.DeviceID = id
				h.setSnapshot(id, m.Data, &s)
			}
		case "mqtt", "log":
			h.ingest(m)
		case "reply":
			var res simapi.Result
			_ = json.Unmarshal(m.Data, &res)
			h.mu.Lock()
			ch := p.pending[m.ReqID]
			h.mu.Unlock()
			if ch != nil {
				select {
				case ch <- res:
				default: // duplicate reply
				}
			}
		}
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if raw, ok := v.(json.RawMessage); ok {
		w.Write(raw)
		return
	}
	json.NewEncoder(w).Encode(v)
}

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err) // only our own types are marshaled
	}
	return b
}
