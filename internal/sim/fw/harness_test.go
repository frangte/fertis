package fw

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"ferti/internal/sim/hal"
	"ferti/pkg/protocol"
)

// ---------- fakes ----------

type fakeClock struct{ t time.Time }

func (c *fakeClock) Now() time.Time { return c.t }

type pub struct {
	Topic    string
	QoS      byte
	Retained bool
	Payload  []byte
}

type fakeLink struct {
	up   bool
	msgs []pub
}

func (l *fakeLink) Connected() bool { return l.up }
func (l *fakeLink) Publish(topic string, qos byte, retained bool, payload []byte) bool {
	if !l.up {
		return false
	}
	l.msgs = append(l.msgs, pub{topic, qos, retained, append([]byte(nil), payload...)})
	return true
}

type memFlash struct{ data []byte }

func (f *memFlash) Load() ([]byte, error) { return f.data, nil }
func (f *memFlash) Store(b []byte) error  { f.data = append([]byte(nil), b...); return nil }

type memSD struct{ lines [][]byte }

func (s *memSD) Append(l []byte) error {
	s.lines = append(s.lines, append([]byte(nil), l...))
	return nil
}
func (s *memSD) Peek(n int) ([][]byte, error) {
	return s.lines[:min(n, len(s.lines))], nil
}
func (s *memSD) Drop(n int) error { s.lines = s.lines[min(n, len(s.lines)):]; return nil }
func (s *memSD) Len() int         { return len(s.lines) }

// fakeIO is a controller with hooks standing in for physics.
type fakeIO struct {
	b8, e8   [8]bool
	di       [8]bool
	ai       [4]float64
	probe    hal.Probe
	probeErr bool
	e8Down   bool
}

func (io *fakeIO) SetB8(ch int, on bool) { io.b8[ch] = on }
func (io *fakeIO) B8() [8]bool           { return io.b8 }
func (io *fakeIO) SetE8(ch int, on bool) error {
	if io.e8Down {
		return fmt.Errorf("timeout")
	}
	io.e8[ch] = on
	return nil
}
func (io *fakeIO) E8() [8]bool    { return io.e8 }
func (io *fakeIO) E8Alive() bool  { return !io.e8Down }
func (io *fakeIO) DI() [8]bool    { return io.di }
func (io *fakeIO) AI() [4]float64 { return io.ai }
func (io *fakeIO) ReadProbe() (hal.Probe, error) {
	if io.probeErr {
		return hal.Probe{}, fmt.Errorf("timeout")
	}
	return io.probe, nil
}

func mA(bar float64) float64 { return 4 + bar/10*16 }

// ---------- rig ----------

type rig struct {
	t    *testing.T
	clk  *fakeClock
	io   *fakeIO
	link *fakeLink
	fl   *memFlash
	sd   *memSD
	c    *Controller
	// physics hooks, applied before every tick; nil = leave the IO alone
	pressure func() float64
	aux      func() bool
	ec       func() float64
	cmdN     int
}

var t0 = time.Date(2026, 12, 10, 6, 0, 0, 0, time.FixedZone("ICT", 7*3600))

// newRig boots a connected, assigned device with "follow" physics:
// aux follows R6, pressure 2.5 with one zone open, 5.0 deadheaded, 0 when stopped.
func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{t: t, clk: &fakeClock{t0}, io: &fakeIO{}, link: &fakeLink{up: true}, fl: &memFlash{}, sd: &memSD{}}
	r.io.di[hal.DIAuto] = true
	r.io.ai[hal.AIPress1], r.io.ai[hal.AIPress2] = mA(0), mA(0)
	r.io.probe = hal.Probe{EC: 0.3, PH: 7, TempC: 27}
	r.pressure = func() float64 {
		n, _ := r.c.openZones()
		switch {
		case !r.io.b8[hal.B8Pump]:
			return 0
		case n == 1:
			return 2.5
		}
		return 5
	}
	r.aux = func() bool { return r.io.b8[hal.B8Pump] }
	r.boot(protocol.BootPowerOn)
	r.c.OnConnected()
	if a := r.cmd(protocol.Cmd{Type: protocol.CmdSetConfig, DeviceConfig: testConfig(1)}); !a.OK {
		t.Fatalf("set_config: %+v", a)
	}
	r.tick(100 * time.Millisecond)
	return r
}

func (r *rig) boot(cause protocol.BootReason) {
	r.c = New(Deps{DeviceID: "sim-001", FWVersion: "test", Model: "B8+E8v3-sim", Greenhouses: 5,
		IO: r.io, Clock: r.clk, Link: r.link, Flash: r.fl, SD: r.sd, ResetCause: cause})
}

func testConfig(v int64) *protocol.DeviceConfig {
	cfg := &protocol.DeviceConfig{ConfigVersion: v, Thresholds: protocol.DefaultThresholds(),
		Telemetry: protocol.TelemetryCfg{RunningMS: 2000, IdleMS: 60000}, Floats: map[string]int{"DI6": 1, "DI7": 2}}
	for n := 1; n <= 5; n++ {
		cfg.Greenhouses = append(cfg.Greenhouses, protocol.GreenhouseCfg{No: n, Name: fmt.Sprintf("Nhà %d", n), Enabled: true})
		cfg.DosingPairs = append(cfg.DosingPairs, protocol.DosingPairCfg{No: n, Name: fmt.Sprintf("Cặp %d", n), Enabled: true})
	}
	return cfg
}

// tick advances d in 50 ms steps, applying the physics hooks first.
func (r *rig) tick(d time.Duration) {
	for el := time.Duration(0); el < d; el += 50 * time.Millisecond {
		r.clk.t = r.clk.t.Add(50 * time.Millisecond)
		r.physics()
		r.c.Tick()
	}
}

func (r *rig) physics() {
	if r.pressure != nil {
		r.io.ai[hal.AIPress1] = mA(r.pressure())
	}
	if r.aux != nil {
		r.io.di[hal.DIPumpAux] = r.aux()
	}
	if r.ec != nil {
		r.io.probe.EC = r.ec()
	}
}

// until ticks until cond holds; fails after max.
func (r *rig) until(cond func() bool, max time.Duration, what string) {
	r.t.Helper()
	for el := time.Duration(0); el <= max; el += 50 * time.Millisecond {
		if cond() {
			return
		}
		r.tick(50 * time.Millisecond)
	}
	r.t.Fatalf("timeout waiting for %s (state %s, fault %+v)", what, r.c.state, r.c.fault)
}

func (r *rig) untilState(s protocol.State, max time.Duration) {
	r.t.Helper()
	r.until(func() bool { return r.c.state == s }, max, string(s))
}

func (r *rig) cmd(c protocol.Cmd) protocol.Ack {
	r.t.Helper()
	r.cmdN++
	c.CmdID = fmt.Sprintf("c-%d", r.cmdN)
	b, _ := json.Marshal(c)
	r.c.OnMessage(protocol.Topic("sim-001", protocol.TopicCmd), b)
	for i := len(r.link.msgs) - 1; i >= 0; i-- {
		if strings.HasSuffix(r.link.msgs[i].Topic, "/cmd/ack") {
			var a protocol.Ack
			_ = json.Unmarshal(r.link.msgs[i].Payload, &a)
			if a.CmdID == c.CmdID {
				return a
			}
		}
	}
	r.t.Fatalf("no ack for %s", c.CmdID)
	return protocol.Ack{}
}

func mkJob(id string, gh, pair, pre, dose, flush int) protocol.ScheduleJob {
	return protocol.ScheduleJob{JobID: id, Greenhouse: gh, DosingPair: pair, PreS: pre, DoseS: dose, FlushS: flush}
}

func (r *rig) runNow(j protocol.ScheduleJob) protocol.Ack {
	r.t.Helper()
	return r.cmd(protocol.Cmd{Type: protocol.CmdRunNow, Job: &j})
}

// events returns published (or buffered) events of a type, in order.
func (r *rig) events(typ string) []protocol.Event {
	var out []protocol.Event
	for _, m := range r.link.msgs {
		if strings.HasSuffix(m.Topic, "/event") {
			var e protocol.Event
			_ = json.Unmarshal(m.Payload, &e)
			if typ == "" || e.Type == typ {
				out = append(out, e)
			}
		}
	}
	return out
}

func (r *rig) alarms(latched bool) []string {
	var codes []string
	for _, e := range r.events(protocol.EvAlarmRaised) {
		var a protocol.AlarmData
		_ = json.Unmarshal(e.Data, &a)
		if a.Latched == latched {
			codes = append(codes, a.Code)
		}
	}
	return codes
}

func (r *rig) lastJobDone() protocol.JobDoneData {
	r.t.Helper()
	ev := r.events(protocol.EvJobDone)
	if len(ev) == 0 {
		r.t.Fatal("no job_done")
	}
	var d protocol.JobDoneData
	_ = json.Unmarshal(ev[len(ev)-1].Data, &d)
	return d
}

func (r *rig) mustFault(code string) {
	r.t.Helper()
	if r.c.fault == nil || r.c.fault.Code != code {
		r.t.Fatalf("want fault %s, got %+v", code, r.c.fault)
	}
	if r.io.b8[hal.B8Pump] || !r.io.b8[hal.B8Alarm] || r.c.state != protocol.StateFault {
		r.t.Fatalf("fault outputs wrong: b8=%v state=%s", r.io.b8, r.c.state)
	}
	for i := range 5 {
		if r.io.e8[i] {
			r.t.Fatalf("pair %d still on in FAULT", i+1)
		}
	}
}

func f(v float64) *float64 { return &v }
