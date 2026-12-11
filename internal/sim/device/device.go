// Package device is the simdevice runtime: it wires plant + halsim + fw to the
// network (provisioning, MQTT, SD buffer, flash) and to the hub, runs the
// single 50 ms device loop, and injects runtime faults (net, power, watchdog).
package device

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"ferti/internal/sim/fw"
	"ferti/internal/sim/hal"
	"ferti/internal/sim/hal/halsim"
	"ferti/internal/sim/plant"
	"ferti/internal/sim/scenario"
	"ferti/internal/sim/simapi"
	"ferti/pkg/protocol"
)

const (
	FWVersion = "0.1.0"
	Model     = "B8+E8v3-sim"
	ringSize  = 200
)

type Config struct {
	ID          string
	API         string // backend base URL, e.g. http://localhost:8080
	Broker      string // overrides mqtt_url from hello when set
	ClaimKey    string
	AdminUser   string // superadmin login for compare panel / run-now
	AdminPass   string
	DataDir     string // device files live in DataDir/ID
	PlantConfig string
	Greenhouses int
	Seed        int64
	Log         *slog.Logger
}

// Firmware is what the runtime needs from fw.Controller (a fake in tests).
type Firmware interface {
	Tick()
	OnConnected()
	OnMessage(topic string, payload []byte)
	RequestRelay(b hal.Board, ch int, on bool) error
	ResetFault() error
	Snapshot() simapi.FWState
}

type inbound struct {
	topic   string
	payload []byte
}

type Device struct {
	cfg   Config
	dir   string
	log   *slog.Logger
	fwLog *slog.Logger
	clock hal.Clock
	newFW func(fw.Deps) Firmware

	// owned by the loop goroutine
	plant        *plant.Plant
	io           *halsim.IO
	fw           Firmware // nil while powered off
	lastFWTick   time.Time
	hangUntil    time.Time
	netDownUntil time.Time
	powerOnAt    time.Time
	rtFaults     map[string]simapi.ActiveFault
	wdTimeout    time.Duration
	scen         *scenario.Runner

	link  netLink
	flash hal.Flash
	sd    *FileSD

	calls  chan func()
	inbox  chan inbound
	connCh chan struct{}

	snap    atomic.Pointer[simapi.Snapshot]
	compare atomic.Pointer[simapi.Compare]
	lastTel atomic.Pointer[protocol.Telemetry] // last telemetry produced (sent or buffered)
	cluster atomic.Int64                       // cluster id from server-state, 0 = unknown
	pingRTT atomic.Int64                       // -1 = unknown

	credMu sync.Mutex // held during hello; never take it on the loop goroutine
	creds  *Creds
	broker atomic.Value // string: broker URL in use (for the Conn panel)

	mu      sync.Mutex // rings, sink, tx/rx stats
	mqttLog ring[simapi.MQTTLogEntry]
	logs    ring[simapi.LogEntry]
	sink    func(simapi.Msg)
	lastTx  *protocol.Time
	lastRx  *protocol.Time
	lastSeq int64
}

// New builds a device. It does no network I/O until Run.
func New(cfg Config) (*Device, error) {
	if !protocol.ValidDeviceID(cfg.ID) {
		return nil, fmt.Errorf("invalid device id %q", cfg.ID)
	}
	if cfg.Greenhouses < 1 || cfg.Greenhouses > 5 {
		return nil, fmt.Errorf("greenhouses must be 1..5, got %d", cfg.Greenhouses)
	}
	pcfg, err := plant.LoadConfig(cfg.PlantConfig)
	if err != nil {
		return nil, fmt.Errorf("plant config: %w", err)
	}
	d := newDevice(cfg, func(deps fw.Deps) Firmware { return fw.New(deps) })
	if err := os.MkdirAll(d.dir, 0o755); err != nil {
		return nil, err
	}
	d.plant = plant.New(pcfg, d.clock, cfg.Seed, cfg.Greenhouses)
	d.io = halsim.New(d.plant)
	d.flash = FileFlash{Path: filepath.Join(d.dir, "flash.json")}
	if d.sd, err = OpenSD(filepath.Join(d.dir, "buffer.jsonl")); err != nil {
		return nil, fmt.Errorf("sd buffer: %w", err)
	}
	d.sd.onAppend = d.onBuffered
	if d.creds, err = loadCreds(d.dir); err != nil {
		return nil, err
	}
	if d.creds != nil {
		d.broker.Store(d.creds.MQTTURL)
	}
	d.link = &mqttLink{id: cfg.ID, log: d.log, creds: d.credsFor, onMsg: d.onCmd, onConn: d.onConnected, onTx: d.onTx}
	d.boot(protocol.BootPowerOn)
	return d, nil
}

func newDevice(cfg Config, newFW func(fw.Deps) Firmware) *Device {
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	d := &Device{
		cfg: cfg, dir: filepath.Join(cfg.DataDir, cfg.ID), clock: hal.SystemClock{}, newFW: newFW,
		rtFaults: map[string]simapi.ActiveFault{}, wdTimeout: 2 * time.Second,
		calls: make(chan func(), 16), inbox: make(chan inbound, 64), connCh: make(chan struct{}, 1),
		mqttLog: ring[simapi.MQTTLogEntry]{max: ringSize}, logs: ring[simapi.LogEntry]{max: ringSize},
	}
	d.log = cfg.Log.With("device", cfg.ID)
	d.fwLog = slog.New(teeHandler{Handler: d.log.Handler().WithAttrs([]slog.Attr{slog.String("src", "fw")}), push: func(r slog.Record) {
		d.note(levelName(r.Level), "fw", recordText(r))
	}})
	d.pingRTT.Store(-1)
	return d
}

func (d *Device) ID() string { return d.cfg.ID }

// boot starts a fresh firmware instance (outputs OFF, state from flash).
func (d *Device) boot(cause protocol.BootReason) {
	d.fw = d.newFW(fw.Deps{
		DeviceID: d.cfg.ID, FWVersion: FWVersion, Model: Model, Greenhouses: d.cfg.Greenhouses,
		IO: d.io, Clock: d.clock, Link: d.link, Flash: d.flash, SD: d.sd, ResetCause: cause, Log: d.fwLog,
	})
	d.lastFWTick = d.clock.Now()
	d.hangUntil = time.Time{}
	delete(d.rtFaults, simapi.FaultFWHang)
}

// Run blocks until ctx ends. On exit the MQTT socket is cut abruptly (like a power cut) so the LWT fires.
func (d *Device) Run(ctx context.Context) {
	go d.link.Run(ctx)
	go d.comparePoller(ctx)
	d.note("info", "device", fmt.Sprintf("started: %d greenhouses, api %s", d.cfg.Greenhouses, d.cfg.API))
	tick := time.NewTicker(50 * time.Millisecond)
	snap := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	defer snap.Stop()
	last := d.clock.Now()
	d.buildSnapshot()
	for {
		select {
		case <-ctx.Done():
			return
		case f := <-d.calls:
			f()
		case m := <-d.inbox:
			if d.fw != nil {
				d.fw.OnMessage(m.topic, m.payload)
			}
		case <-d.connCh:
			if d.fw != nil {
				d.fw.OnConnected()
			}
		case <-tick.C:
			now := d.clock.Now()
			d.step(now, min(now.Sub(last), time.Second))
			last = now
		case <-snap.C:
			d.buildSnapshot()
		}
	}
}

func (d *Device) step(now time.Time, dt time.Duration) {
	d.plant.Step(dt) // the physical world (and the hardware safety chain) never stops
	if !d.powerOnAt.IsZero() && !now.Before(d.powerOnAt) {
		d.powerOn()
	}
	if !d.netDownUntil.IsZero() && !now.Before(d.netDownUntil) {
		d.endNetDown()
	}
	if d.scen != nil && !d.scen.Done() {
		d.scen.Step() // also while powered off: power_loss waits through the outage
	}
	if d.fw == nil {
		return
	}
	if now.Before(d.hangUntil) { // firmware stuck: no ticks, outputs frozen
		if now.Sub(d.lastFWTick) > d.wdTimeout {
			d.watchdogReset()
		}
		return
	}
	d.fw.Tick()
	d.lastFWTick = now
}

func (d *Device) watchdogReset() {
	d.note("warn", "device", "watchdog: firmware tick stalled > 2 s → reset, relays OFF")
	d.io.PowerOff()
	d.io.PowerOn()
	d.link.Kill() // a chip reset drops the network too
	d.boot(protocol.BootWatchdog)
}

func (d *Device) powerLoss(now time.Time, secs float64) {
	d.note("warn", "device", fmt.Sprintf("power loss for %.0f s", secs))
	d.fw = nil
	d.io.PowerOff()
	d.link.SetBlocked(true)
	d.link.Kill()
	d.powerOnAt = now.Add(time.Duration(secs * float64(time.Second)))
}

func (d *Device) powerOn() {
	d.note("info", "device", "power restored → boot")
	d.powerOnAt = time.Time{}
	delete(d.rtFaults, simapi.FaultPowerLoss)
	d.io.PowerOn()
	d.boot(protocol.BootPowerOn)
	d.link.SetBlocked(!d.netDownUntil.IsZero())
}

func (d *Device) netDown(now time.Time, secs float64) {
	d.note("warn", "device", fmt.Sprintf("network down for %.0f s", secs))
	d.netDownUntil = now.Add(time.Duration(secs * float64(time.Second)))
	d.link.SetBlocked(true)
	d.link.Kill()
}

func (d *Device) endNetDown() {
	d.note("info", "device", "network restored")
	d.netDownUntil = time.Time{}
	delete(d.rtFaults, simapi.FaultNetDown)
	d.link.SetBlocked(d.fw == nil)
}

// ---------- hub-facing API ----------

// Snapshot returns the latest snapshot (rebuilt every 100 ms by the loop).
func (d *Device) Snapshot() simapi.Snapshot {
	if s := d.snap.Load(); s != nil {
		return *s
	}
	return simapi.Snapshot{DeviceID: d.cfg.ID}
}

// SetSink receives every MQTT/log entry as it happens (hub or peer link). nil detaches.
func (d *Device) SetSink(f func(simapi.Msg)) {
	d.mu.Lock()
	d.sink = f
	d.mu.Unlock()
}

// History returns the buffered log entries and MQTT log entries as hub messages.
func (d *Device) History() []simapi.Msg {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]simapi.Msg, 0, len(d.logs.buf)+len(d.mqttLog.buf))
	for _, e := range d.logs.buf {
		out = append(out, msgOf("log", d.cfg.ID, e))
	}
	for _, e := range d.mqttLog.buf {
		out = append(out, msgOf("mqtt", d.cfg.ID, e))
	}
	return out
}

// Handle executes a hub request (docs/hub-protocol.md methods).
func (d *Device) Handle(method string, data json.RawMessage) simapi.Result {
	switch method {
	case "run_now_server":
		var req simapi.RunNowServerReq
		if err := json.Unmarshal(data, &req); err != nil {
			return fail(protocol.ReasonBadPayload)
		}
		return d.runNowServer(req)
	}
	res := make(chan simapi.Result, 1)
	f := func() { res <- d.handleOnLoop(method, data) }
	select {
	case d.calls <- f:
	case <-time.After(2 * time.Second):
		return fail("busy")
	}
	select {
	case r := <-res:
		return r
	case <-time.After(2 * time.Second):
		return fail("timeout")
	}
}

func (d *Device) handleOnLoop(method string, data json.RawMessage) simapi.Result {
	switch method {
	case "override":
		var r simapi.OverrideReq
		if json.Unmarshal(data, &r) != nil || r.Point == "" {
			return fail(protocol.ReasonBadPayload)
		}
		return result(d.plant.SetOverride(r.Point, r.Value))
	case "fault":
		var r simapi.FaultReq
		if json.Unmarshal(data, &r) != nil || r.Name == "" {
			return fail(protocol.ReasonBadPayload)
		}
		return result(d.setFault(r))
	case "relay":
		var r simapi.RelayReq
		if json.Unmarshal(data, &r) != nil || r.Channel < 1 || r.Channel > 8 {
			return fail(protocol.ReasonBadPayload)
		}
		board := map[string]hal.Board{"b8": hal.BoardB8, "e8": hal.BoardE8}
		b, ok := board[r.Board]
		if !ok {
			return fail(protocol.ReasonBadPayload)
		}
		if d.fw == nil {
			return fail("power_off")
		}
		return result(d.fw.RequestRelay(b, r.Channel, r.On)) // fw takes 1-based channels (R1..R8)
	case "switch":
		var r simapi.SwitchReq
		if json.Unmarshal(data, &r) != nil || r.Name == "" {
			return fail(protocol.ReasonBadPayload)
		}
		return result(d.plant.SetSwitch(r.Name, r.On))
	case "reset":
		if d.fw == nil {
			return fail("power_off")
		}
		return result(d.fw.ResetFault())
	case "scenario":
		var r simapi.ScenarioReq
		if json.Unmarshal(data, &r) != nil || r.Name == "" {
			return fail(protocol.ReasonBadPayload)
		}
		return result(d.startScenario(r.Name))
	}
	return fail(protocol.ReasonUnknownCmd)
}

func (d *Device) setFault(r simapi.FaultReq) error {
	now := d.clock.Now()
	secs := func(def float64) float64 {
		if v, ok := r.Params["seconds"].(float64); ok && v > 0 {
			return v
		}
		return def
	}
	runtime := func(apply func()) error {
		if r.On {
			d.rtFaults[r.Name] = simapi.ActiveFault{Name: r.Name, Params: r.Params, Since: protocol.T(now)}
		} else {
			delete(d.rtFaults, r.Name)
		}
		apply()
		return nil
	}
	switch r.Name {
	case simapi.FaultNetDown:
		return runtime(func() {
			if r.On {
				d.netDown(now, secs(60))
			} else if !d.netDownUntil.IsZero() {
				d.endNetDown()
			}
		})
	case simapi.FaultPowerLoss:
		if !r.On {
			return nil // power comes back by itself after `seconds`
		}
		if d.fw == nil {
			return errors.New("already powered off")
		}
		return runtime(func() { d.powerLoss(now, secs(3)) })
	case simapi.FaultFWHang:
		return runtime(func() {
			d.hangUntil = time.Time{}
			if r.On {
				d.note("warn", "device", fmt.Sprintf("firmware hang for %.1f s", secs(5)))
				d.hangUntil = now.Add(time.Duration(secs(5) * float64(time.Second)))
			}
		})
	}
	if strings.HasPrefix(r.Name, "net.") || strings.HasPrefix(r.Name, "power.") || strings.HasPrefix(r.Name, "fw.") {
		return fmt.Errorf("unknown runtime fault %q", r.Name)
	}
	return d.plant.SetFault(r.Name, r.On, r.Params)
}

func result(err error) simapi.Result {
	if err == nil {
		return simapi.Result{OK: true}
	}
	var rej *fw.Reject
	if errors.As(err, &rej) {
		return fail(rej.Reason)
	}
	return fail(err.Error())
}

func fail(reason string) simapi.Result { return simapi.Result{OK: false, Reason: reason} }

// ---------- snapshot ----------

func (d *Device) buildSnapshot() {
	now := d.clock.Now()
	var fws simapi.FWState
	if d.fw != nil {
		fws = d.fw.Snapshot()
	}
	faults := map[string]simapi.ActiveFault{}
	for k, v := range d.plant.Faults() {
		faults[k] = v
	}
	for k, v := range d.rtFaults {
		faults[k] = v
	}
	conn := simapi.Conn{MQTT: d.link.State(), Broker: d.brokerURL(), ClaimState: string(fws.ClaimState), BufferLen: d.sd.Len()}
	switch {
	case d.fw == nil:
		conn.MQTT = "power_off"
	case !d.netDownUntil.IsZero():
		conn.MQTT = "net_fault"
		conn.NetDownUntil = protocol.TP(d.netDownUntil)
	}
	if rtt := d.pingRTT.Load(); rtt >= 0 {
		conn.PingRTTms = &rtt
	}
	d.mu.Lock()
	conn.LastTx, conn.LastRx, conn.LastSeq = d.lastTx, d.lastRx, d.lastSeq
	d.mu.Unlock()
	var sc *simapi.ScenarioState
	if d.scen != nil {
		st := d.scen.State()
		sc = &st
	}
	d.snap.Store(&simapi.Snapshot{
		DeviceID: d.cfg.ID, TS: protocol.T(now), Greenhouses: d.cfg.Greenhouses, Conn: conn, FW: fws, IO: d.io.Snapshot(),
		Plant: d.plant.Snapshot(), Overrides: d.plant.Overrides(), Faults: faults, Scenario: sc, Compare: d.compare.Load(),
	})
}

func (d *Device) brokerURL() string {
	if d.cfg.Broker != "" {
		return d.cfg.Broker
	}
	s, _ := d.broker.Load().(string)
	return s
}

// ---------- link callbacks (paho goroutines) ----------

func (d *Device) onCmd(topic string, payload []byte) {
	p := bytes.Clone(payload)
	d.logMQTT("rx", topic, p)
	d.inbox <- inbound{topic, p} // blocks paho briefly if the loop is behind; commands must not be dropped
}

func (d *Device) onConnected() {
	d.note("info", "device", "MQTT connected")
	select {
	case d.connCh <- struct{}{}:
	default:
	}
}

func (d *Device) onTx(topic string, payload []byte) { d.logMQTT("tx", topic, payload) }

// onBuffered logs an SD append. Line format is fw's sdLine: {"t": topic suffix, "s": seq, "p": payload}.
func (d *Device) onBuffered(line []byte) {
	var l struct {
		T string          `json:"t"`
		P json.RawMessage `json:"p"`
	}
	if json.Unmarshal(line, &l) == nil && l.T != "" && len(l.P) > 0 {
		d.logMQTT("buf", protocol.Topic(d.cfg.ID, l.T), l.P)
		return
	}
	d.logMQTT("buf", "", line)
}

func (d *Device) logMQTT(dir, topic string, payload []byte) {
	now := protocol.T(d.clock.Now())
	var meta struct {
		Seq      int64 `json:"seq"`
		Replayed bool  `json:"replayed"`
	}
	raw := json.RawMessage(payload)
	if json.Unmarshal(payload, &meta) != nil {
		raw, _ = json.Marshal(string(payload))
	}
	if _, suffix, ok := protocol.ParseTopic(topic); ok && suffix == protocol.TopicTelemetry && dir != "rx" {
		var t protocol.Telemetry
		if json.Unmarshal(payload, &t) == nil {
			d.lastTel.Store(&t)
		}
	}
	e := simapi.MQTTLogEntry{TS: now, Dir: dir, Topic: topic, Seq: meta.Seq, Size: len(payload), Payload: raw, Replayed: meta.Replayed}
	d.mu.Lock()
	switch dir {
	case "tx":
		d.lastTx = &now
		if meta.Seq > d.lastSeq {
			d.lastSeq = meta.Seq
		}
	case "rx":
		d.lastRx = &now
	}
	d.mqttLog.add(e)
	sink := d.sink
	d.mu.Unlock()
	if sink != nil {
		sink(msgOf("mqtt", d.cfg.ID, e))
	}
}

// note records a human-readable log line (UI log panel) and mirrors it to slog.
func (d *Device) note(level, source, msg string) {
	e := simapi.LogEntry{TS: protocol.T(d.clock.Now()), Level: level, Source: source, Msg: msg}
	if source != "fw" { // fw lines already went through slog via teeHandler
		d.log.Info(msg, "src", source)
	}
	d.mu.Lock()
	d.logs.add(e)
	sink := d.sink
	d.mu.Unlock()
	if sink != nil {
		sink(msgOf("log", d.cfg.ID, e))
	}
}

func msgOf(typ, id string, v any) simapi.Msg {
	b, _ := json.Marshal(v)
	return simapi.Msg{Type: typ, DeviceID: id, Data: b}
}

type ring[T any] struct {
	buf []T
	max int
}

func (r *ring[T]) add(v T) {
	r.buf = append(r.buf, v)
	if len(r.buf) > r.max {
		r.buf = r.buf[len(r.buf)-r.max:]
	}
}

// teeHandler forwards Info+ records to push (the UI log) as well as to slog.
type teeHandler struct {
	slog.Handler
	push func(slog.Record)
}

func (h teeHandler) Handle(ctx context.Context, r slog.Record) error {
	if r.Level >= slog.LevelInfo {
		h.push(r)
	}
	return h.Handler.Handle(ctx, r)
}

func (h teeHandler) WithAttrs(a []slog.Attr) slog.Handler {
	return teeHandler{h.Handler.WithAttrs(a), h.push}
}

func (h teeHandler) WithGroup(g string) slog.Handler {
	return teeHandler{h.Handler.WithGroup(g), h.push}
}

func recordText(r slog.Record) string {
	var b strings.Builder
	b.WriteString(r.Message)
	r.Attrs(func(a slog.Attr) bool {
		b.WriteString(" " + a.String())
		return true
	})
	return b.String()
}

func levelName(l slog.Level) string {
	switch {
	case l >= slog.LevelError:
		return "error"
	case l >= slog.LevelWarn:
		return "warn"
	}
	return "info"
}
