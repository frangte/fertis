package device

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"ferti/internal/sim/fw"
	"ferti/internal/sim/hal"
	"ferti/internal/sim/hal/halsim"
	"ferti/internal/sim/plant"
	"ferti/internal/sim/simapi"
	"ferti/pkg/protocol"
)

type fakeLink struct {
	mu                 sync.Mutex
	connected, blocked bool
	kills              int
}

func (l *fakeLink) Connected() bool                         { l.mu.Lock(); defer l.mu.Unlock(); return l.connected }
func (l *fakeLink) Publish(string, byte, bool, []byte) bool { return l.Connected() }
func (l *fakeLink) Run(ctx context.Context)                 { <-ctx.Done() }
func (l *fakeLink) Kill()                                   { l.mu.Lock(); l.connected = false; l.kills++; l.mu.Unlock() }
func (l *fakeLink) SetBlocked(on bool)                      { l.mu.Lock(); l.blocked = on; l.mu.Unlock() }
func (l *fakeLink) State() string                           { return "connected" }
func (l *fakeLink) get() (bool, bool, int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.connected, l.blocked, l.kills
}

// fakeFW mimics the firmware's offline rule: publish, else write to the SD card.
type fakeFW struct {
	deps     fw.Deps
	mu       sync.Mutex
	conns    int
	relayCh  int
	relayErr error
}

func (f *fakeFW) Tick() {
	msg := []byte(`{"seq":1,"b8_relays":"00000000"}`)
	if !f.deps.Link.Publish(protocol.Topic(f.deps.DeviceID, protocol.TopicTelemetry), 0, false, msg) {
		f.deps.SD.Append([]byte(`{"t":"telemetry","s":1,"p":` + string(msg) + `}`))
	}
}
func (f *fakeFW) OnConnected()             { f.mu.Lock(); f.conns++; f.mu.Unlock() }
func (f *fakeFW) OnMessage(string, []byte) {}
func (f *fakeFW) RequestRelay(_ hal.Board, ch int, _ bool) error {
	f.relayCh = ch
	return f.relayErr
}
func (f *fakeFW) ResetFault() error        { return nil }
func (f *fakeFW) Snapshot() simapi.FWState { return simapi.FWState{State: protocol.StateIdle} }

type harness struct {
	d    *Device
	link *fakeLink
	mu   sync.Mutex
	fws  []*fakeFW
}

func (h *harness) fw(i int) *fakeFW { h.mu.Lock(); defer h.mu.Unlock(); return h.fws[i] }
func (h *harness) n() int           { h.mu.Lock(); defer h.mu.Unlock(); return len(h.fws) }

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{link: &fakeLink{connected: true}}
	d := newDevice(Config{ID: "sim-test", DataDir: t.TempDir(), Greenhouses: 5}, func(deps fw.Deps) Firmware {
		f := &fakeFW{deps: deps}
		h.mu.Lock()
		h.fws = append(h.fws, f)
		h.mu.Unlock()
		return f
	})
	d.plant = plant.New(plant.DefaultConfig(), d.clock, 1, 5)
	d.io = halsim.New(d.plant)
	d.flash = FileFlash{Path: filepath.Join(d.dir, "flash.json")}
	var err error
	if d.sd, err = OpenSD(filepath.Join(t.TempDir(), "buffer.jsonl")); err != nil {
		t.Fatal(err)
	}
	d.sd.onAppend = d.onBuffered
	d.link = h.link
	d.boot(protocol.BootPowerOn)
	h.d = d
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go d.Run(ctx)
	return h
}

func fault(name string, on bool, secs float64) json.RawMessage {
	b, _ := json.Marshal(simapi.FaultReq{Name: name, On: on, Params: map[string]any{"seconds": secs}})
	return b
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if cond() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestNetDownBuffersThenReconnects(t *testing.T) {
	h := newHarness(t)
	if r := h.d.Handle("fault", fault(simapi.FaultNetDown, true, 0.5)); !r.OK {
		t.Fatal(r)
	}
	conn, blocked, kills := h.link.get()
	if conn || !blocked || kills != 1 {
		t.Fatalf("net.down must kill and block: conn=%v blocked=%v kills=%d", conn, blocked, kills)
	}
	eventually(t, "messages buffered while down", func() bool { return h.d.sd.Len() > 2 })
	eventually(t, "snapshot shows net_fault", func() bool { return h.d.Snapshot().Conn.MQTT == "net_fault" })
	eventually(t, "net.down to expire", func() bool { _, b, _ := h.link.get(); return !b })
	if _, ok := h.d.Snapshot().Faults[simapi.FaultNetDown]; ok {
		time.Sleep(150 * time.Millisecond) // snapshot is rebuilt every 100 ms
		if _, ok := h.d.Snapshot().Faults[simapi.FaultNetDown]; ok {
			t.Fatal("net.down fault still listed after expiry")
		}
	}
	h.link.mu.Lock()
	h.link.connected = true
	h.link.mu.Unlock()
	h.d.onConnected()
	eventually(t, "fw.OnConnected after reconnect", func() bool { f := h.fw(0); f.mu.Lock(); defer f.mu.Unlock(); return f.conns == 1 })
	var bufEntries int
	for _, m := range h.d.History() {
		var e simapi.MQTTLogEntry
		if m.Type == "mqtt" && json.Unmarshal(m.Data, &e) == nil && e.Dir == "buf" && e.Topic == "ferti/sim-test/telemetry" {
			bufEntries++
		}
	}
	if bufEntries == 0 {
		t.Fatal("SD appends must show as buf entries in the MQTT log")
	}
}

func TestPowerLossReboots(t *testing.T) {
	h := newHarness(t)
	if r := h.d.Handle("fault", fault(simapi.FaultPowerLoss, true, 0.3)); !r.OK {
		t.Fatal(r)
	}
	if _, blocked, kills := h.link.get(); !blocked || kills != 1 {
		t.Fatal("power loss must cut the network")
	}
	eventually(t, "power_off in snapshot", func() bool { return h.d.Snapshot().Conn.MQTT == "power_off" })
	if r := h.d.Handle("reset", nil); r.OK || r.Reason != "power_off" {
		t.Fatalf("requests while powered off: %+v", r)
	}
	eventually(t, "reboot", func() bool { return h.n() == 2 })
	if h.fw(1).deps.ResetCause != protocol.BootPowerOn {
		t.Fatal(h.fw(1).deps.ResetCause)
	}
	eventually(t, "network unblocked", func() bool { _, b, _ := h.link.get(); return !b })
}

func TestWatchdogResetsHungFirmware(t *testing.T) {
	h := newHarness(t)
	done := make(chan struct{})
	h.d.calls <- func() { h.d.wdTimeout = 100 * time.Millisecond; close(done) }
	<-done
	if r := h.d.Handle("fault", fault(simapi.FaultFWHang, true, 5)); !r.OK {
		t.Fatal(r)
	}
	eventually(t, "watchdog reboot", func() bool { return h.n() == 2 })
	if h.fw(1).deps.ResetCause != protocol.BootWatchdog {
		t.Fatal(h.fw(1).deps.ResetCause)
	}
	eventually(t, "hang cleared", func() bool { _, ok := h.d.Snapshot().Faults[simapi.FaultFWHang]; return !ok })
}

func TestRelayRequestMapsChannelAndReject(t *testing.T) {
	h := newHarness(t)
	h.fw(0).relayErr = &fw.Reject{Reason: protocol.ReasonPumpRunning}
	r := h.d.Handle("relay", json.RawMessage(`{"board":"b8","channel":1,"on":false}`))
	if r.OK || r.Reason != protocol.ReasonPumpRunning || h.fw(0).relayCh != 1 {
		t.Fatalf("%+v ch=%d", r, h.fw(0).relayCh)
	}
	for _, bad := range []string{`{"board":"x","channel":1}`, `{"board":"e8","channel":9}`, `nope`} {
		if r := h.d.Handle("relay", json.RawMessage(bad)); r.Reason != protocol.ReasonBadPayload {
			t.Errorf("%s → %+v", bad, r)
		}
	}
	if r := h.d.Handle("bogus", nil); r.Reason != protocol.ReasonUnknownCmd {
		t.Fatal(r)
	}
}

func TestCompareState(t *testing.T) {
	now := time.Now()
	p := protocol.F(2.5)
	tel := &protocol.Telemetry{Seq: 10, TS: protocol.T(now.Add(-300 * time.Millisecond)), State: protocol.StateIdle, Mode: protocol.ModeAuto,
		PressureBar: p, B8Relays: "00000000", E8Relays: "00000000", DI: "00010000"}
	snap := &simapi.Snapshot{FW: simapi.FWState{State: protocol.StateIdle, Mode: protocol.ModeAuto}}
	snap.IO.DI[3] = true
	recv := now.Add(-250 * time.Millisecond)
	srvTel := *tel
	srvTel.PressureBar = protocol.F(2.53) // within deadband
	ss := &serverState{Telemetry: &srvTel, ReceivedAt: &recv}
	c := compareState(now, snap, tel, ss)
	if !c.OK || c.LagMs != 50 {
		t.Fatalf("want match: %+v", c)
	}
	// device produced seq 11 three seconds ago; server still has 10 → stale
	newer := *tel
	newer.Seq, newer.TS = 11, protocol.T(now.Add(-3*time.Second))
	if c := compareState(now, snap, &newer, ss); c.OK || c.LagMs < 2000 {
		t.Fatalf("want stale: %+v", c)
	}
	srvTel.PressureBar = protocol.F(2.7)
	if c := compareState(now, snap, tel, ss); c.OK {
		t.Fatal("pressure outside deadband must not match")
	}
}

func TestScenarioEnvRoutesFaultsAndClearAll(t *testing.T) {
	h := newHarness(t)
	onLoop := func(f func()) {
		done := make(chan struct{})
		h.d.calls <- func() { f(); close(done) }
		<-done
	}
	env := scenEnv{h.d}
	onLoop(func() {
		if err := env.SetFault(simapi.FaultNetDown, true, map[string]any{"seconds": 60.0}); err != nil {
			t.Error(err)
		}
		if err := env.SetFault(simapi.FaultEStop, true, nil); err != nil {
			t.Error(err)
		}
		if err := env.SetFault(simapi.FaultPowerLoss, true, map[string]any{"seconds": 60.0}); err != nil {
			t.Error(err)
		}
		env.Narrate("bước 1")
	})
	if _, blocked, _ := h.link.get(); !blocked {
		t.Fatal("net.down must reach the runtime")
	}
	eventually(t, "estop in plant", func() bool { return h.d.Snapshot().Plant.EStop })
	onLoop(func() {
		if env.FW().State != "" {
			t.Error("FW() must be empty while powered off")
		}
		env.ClearAll()
	})
	eventually(t, "cleared", func() bool {
		s := h.d.Snapshot()
		_, b, _ := h.link.get()
		return !s.Plant.EStop && len(s.Faults) == 0 && !b && s.Conn.MQTT != "power_off" && s.Greenhouses == 5
	})
	if h.n() != 2 || h.fw(1).deps.ResetCause != protocol.BootPowerOn {
		t.Fatal("ClearAll must restore power with a fresh boot")
	}
	var narrated bool
	for _, m := range h.d.History() {
		var e simapi.LogEntry
		if m.Type == "log" && json.Unmarshal(m.Data, &e) == nil && e.Source == "scenario" && e.Msg == "bước 1" {
			narrated = true
		}
	}
	if !narrated {
		t.Fatal("Narrate must log with source scenario")
	}
}
