package scenario

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"ferti/internal/sim/fw"
	"ferti/internal/sim/hal/halsim"
	"ferti/internal/sim/plant"
	"ferti/internal/sim/simapi"
	"ferti/pkg/protocol"
)

var t0 = time.Date(2026, 12, 10, 6, 0, 0, 0, time.FixedZone("ICT", 7*3600))

// ---------- scripted fake Env ----------

type fakeEnv struct {
	now       time.Time
	fw        simapi.FWState
	plant     simapi.PlantState
	faults    map[string]bool
	overrides map[string]float64
	log       []string
	buf       int
	cleared   bool
}

func newFake() *fakeEnv {
	return &fakeEnv{now: t0, faults: map[string]bool{}, overrides: map[string]float64{}, fw: simapi.FWState{State: protocol.StateIdle}}
}

func (e *fakeEnv) Now() time.Time           { return e.now }
func (e *fakeEnv) FW() simapi.FWState       { return e.fw }
func (e *fakeEnv) Plant() simapi.PlantState { return e.plant }
func (e *fakeEnv) ClearAll()                { e.cleared = true; e.faults = map[string]bool{} }
func (e *fakeEnv) Narrate(m string)         { e.log = append(e.log, m) }
func (e *fakeEnv) BufferLen() int           { return e.buf }
func (e *fakeEnv) SetOverride(p string, v *float64) error {
	if v == nil {
		delete(e.overrides, p)
	} else {
		e.overrides[p] = *v
	}
	return nil
}
func (e *fakeEnv) SetFault(n string, on bool, _ map[string]any) error { e.faults[n] = on; return nil }

func (e *fakeEnv) run(r *Runner, d time.Duration) {
	for el := time.Duration(0); el < d; el += 50 * time.Millisecond {
		e.now = e.now.Add(50 * time.Millisecond)
		r.Step()
	}
}

func (e *fakeEnv) running(state protocol.State, gh, pair int) {
	e.fw.State = state
	e.fw.Job = &simapi.JobState{ScheduleJob: protocol.ScheduleJob{JobID: "j1", Greenhouse: gh, DosingPair: pair, ECMax: ptr(2.5), StopOnEC: true}, Step: state}
	e.plant.Pump.Contactor = true
}

func ptr(v float64) *float64 { return &v }

func TestStartNames(t *testing.T) {
	for _, n := range append(slices.Clone(simapi.Scenarios), simapi.ScClear) {
		if _, err := Start(n, newFake()); err != nil {
			t.Errorf("%s: %v", n, err)
		}
	}
	if _, err := Start("meteor", newFake()); err == nil {
		t.Fatal("unknown scenario accepted")
	}
	e := newFake()
	r, _ := Start(simapi.ScClear, e)
	if !r.Done() || !e.cleared || len(e.log) != 1 {
		t.Fatal("clear must clear, narrate once and finish")
	}
}

func TestOverpressureScripted(t *testing.T) {
	e := newFake()
	r, _ := Start(simapi.ScOverpressure, e)
	e.run(r, time.Second)
	if len(e.log) != 1 || !strings.Contains(e.log[0], "Đang chờ job chạy") || r.Done() {
		t.Fatalf("must wait for a job: %v", e.log)
	}
	e.running(protocol.StateDosing, 3, 1)
	e.run(r, 100*time.Millisecond)
	if !e.faults["zone.3.stuck_closed"] {
		t.Fatalf("faults %v", e.faults)
	}
	e.plant.Pump.Contactor = false
	e.fw.Fault = &protocol.Fault{Code: protocol.AlarmPressureSwitch}
	e.run(r, 100*time.Millisecond)
	if !r.Done() || !strings.Contains(r.State().Narration, "pressure_switch") {
		t.Fatalf("done=%v narration=%q", r.Done(), r.State().Narration)
	}
	if st := r.State(); st.Steps != 4 || st.Step != 4 || !st.Done {
		t.Fatalf("state %+v", st)
	}
}

func TestNetLossScripted(t *testing.T) {
	e := newFake()
	e.running(protocol.StatePreWater, 1, 1)
	r, _ := Start(simapi.ScNetLoss, e)
	e.run(r, 100*time.Millisecond)
	if !e.faults[simapi.FaultNetDown] {
		t.Fatal("net.down not injected")
	}
	e.buf = 30
	e.run(r, 61*time.Second)
	if r.Done() {
		t.Fatal("done before the buffer drained")
	}
	if !slices.ContainsFunc(e.log, func(s string) bool { return strings.Contains(s, "bộ đệm SD: 30") }) {
		t.Fatalf("buffer growth not narrated: %v", e.log)
	}
	e.buf = 0
	e.run(r, 100*time.Millisecond)
	if !r.Done() {
		t.Fatalf("not done: %+v", r.State())
	}
}

func TestECHighScripted(t *testing.T) {
	e := newFake()
	e.running(protocol.StateDosing, 1, 2)
	r, _ := Start(simapi.ScECHigh, e)
	e.run(r, 100*time.Millisecond)
	if e.overrides["flowmeter.3"] != 11 || e.overrides["flowmeter.4"] != 11 {
		t.Fatalf("overrides %v", e.overrides)
	}
	e.fw.Warnings = []string{protocol.AlarmECOutOfRange}
	e.fw.State = protocol.StateFlush
	e.run(r, 100*time.Millisecond)
	if !r.Done() || !strings.Contains(r.State().Narration, "FLUSH") {
		t.Fatalf("done=%v %q", r.Done(), r.State().Narration)
	}
}

func TestTimeoutEndsWithWarning(t *testing.T) {
	e := newFake()
	e.running(protocol.StateDosing, 1, 1)
	r, _ := Start(simapi.ScThermalTrip, e)
	e.run(r, 4*time.Second) // fw never latches in the fake
	if !r.Done() || !strings.HasPrefix(r.State().Narration, "⚠") {
		t.Fatalf("%+v", r.State())
	}
	e2 := newFake()
	r2, _ := Start(simapi.ScEStop, e2)
	r2.Cancel()
	if !r2.Done() || !strings.Contains(r2.State().Narration, "huỷ") {
		t.Fatal("cancel")
	}
}

// ---------- headless: real plant + halsim + fw ----------

type clock struct{ t time.Time }

func (c *clock) Now() time.Time { return c.t }

type link struct {
	up   bool
	msgs [][]byte
}

func (l *link) Connected() bool { return l.up }
func (l *link) Publish(topic string, _ byte, _ bool, p []byte) bool {
	if l.up && strings.HasSuffix(topic, "/event") {
		l.msgs = append(l.msgs, append([]byte(nil), p...))
	}
	return l.up
}

type flash struct{ b []byte }

func (f *flash) Load() ([]byte, error) { return f.b, nil }
func (f *flash) Store(b []byte) error  { f.b = append([]byte(nil), b...); return nil }

type sd struct{ l [][]byte }

func (s *sd) Append(b []byte) error        { s.l = append(s.l, b); return nil }
func (s *sd) Peek(n int) ([][]byte, error) { return s.l[:min(n, len(s.l))], nil }
func (s *sd) Drop(n int) error             { s.l = s.l[min(n, len(s.l)):]; return nil }
func (s *sd) Len() int                     { return len(s.l) }

// simEnv mirrors what cmd/simdevice does, with runtime faults (net, power) emulated.
type simEnv struct {
	clk            *clock
	p              *plant.Plant
	io             *halsim.IO
	c              *fw.Controller
	link           *link
	fl             *flash
	sd             *sd
	powered        bool
	netUp, powerUp time.Time
	log            []string
	n              int
}

func newSimEnv() *simEnv {
	e := &simEnv{clk: &clock{t0}, link: &link{up: true}, fl: &flash{}, sd: &sd{}, powered: true}
	e.p = plant.New(plant.DefaultConfig(), e.clk, 3, 5)
	e.io = halsim.New(e.p)
	e.boot()
	cfg := &protocol.DeviceConfig{ConfigVersion: 1, Thresholds: protocol.DefaultThresholds(), Floats: map[string]int{"DI6": 1, "DI7": 2}}
	for n := 1; n <= 5; n++ {
		cfg.Greenhouses = append(cfg.Greenhouses, protocol.GreenhouseCfg{No: n, Name: fmt.Sprint(n), Enabled: true})
		cfg.DosingPairs = append(cfg.DosingPairs, protocol.DosingPairCfg{No: n, Name: fmt.Sprint(n), Enabled: true})
	}
	e.cmd(protocol.Cmd{Type: protocol.CmdSetConfig, DeviceConfig: cfg})
	return e
}

func (e *simEnv) boot() {
	e.c = fw.New(fw.Deps{DeviceID: "sim-001", FWVersion: "test", Greenhouses: 5, IO: e.io, Clock: e.clk,
		Link: e.link, Flash: e.fl, SD: e.sd, ResetCause: protocol.BootPowerOn})
	e.c.OnConnected()
}

func (e *simEnv) cmd(c protocol.Cmd) {
	e.n++
	c.CmdID = fmt.Sprint("c-", e.n)
	b, _ := json.Marshal(c)
	e.c.OnMessage(protocol.Topic("sim-001", protocol.TopicCmd), b)
}

func (e *simEnv) Now() time.Time           { return e.clk.t }
func (e *simEnv) FW() simapi.FWState       { return e.c.Snapshot() }
func (e *simEnv) Plant() simapi.PlantState { return e.p.Snapshot() }
func (e *simEnv) ClearAll()                { e.p.ClearAll() }
func (e *simEnv) Narrate(m string)         { e.log = append(e.log, m) }
func (e *simEnv) BufferLen() int           { return e.sd.Len() }
func (e *simEnv) SetOverride(p string, v *float64) error {
	return e.p.SetOverride(p, v)
}
func (e *simEnv) SetFault(name string, on bool, params map[string]any) error {
	secs, _ := params["seconds"].(float64)
	sec := time.Duration(secs * float64(time.Second))
	switch name {
	case simapi.FaultNetDown:
		e.link.up, e.netUp = false, e.clk.t.Add(sec)
	case simapi.FaultPowerLoss:
		e.io.PowerOff()
		e.powered, e.powerUp = false, e.clk.t.Add(sec)
	default:
		return e.p.SetFault(name, on, params)
	}
	return nil
}

func (e *simEnv) step(r *Runner) {
	e.clk.t = e.clk.t.Add(50 * time.Millisecond)
	e.p.Step(50 * time.Millisecond)
	switch {
	case !e.powered && !e.clk.t.Before(e.powerUp):
		e.io.PowerOn()
		e.powered = true
		e.boot()
	case !e.powered:
	default:
		if !e.link.up && !e.clk.t.Before(e.netUp) {
			e.link.up = true
			e.c.OnConnected()
		}
		e.c.Tick()
	}
	if r != nil {
		r.Step()
	}
}

func (e *simEnv) alarms() (raised, cleared []string) {
	for _, m := range e.link.msgs {
		var ev protocol.Event
		_ = json.Unmarshal(m, &ev)
		var d struct {
			Code   string `json:"code"`
			Result string `json:"result"`
		}
		_ = json.Unmarshal(ev.Data, &d)
		switch ev.Type {
		case protocol.EvAlarmRaised:
			raised = append(raised, d.Code)
		case protocol.EvAlarmCleared:
			cleared = append(cleared, d.Code)
		case protocol.EvJobDone:
			raised = append(raised, "job_done:"+d.Result)
		case protocol.EvBufferReplayed:
			raised = append(raised, "buffer_replayed")
		}
	}
	return raised, cleared
}

// Every scenario against the real device model, with the outcome it must reach.
func TestScenariosHeadless(t *testing.T) {
	cases := []struct {
		name       string
		startAfter protocol.State // run the job to this state before starting the scenario ("" = scenario first)
		want       []string       // events that must have been published
		fault      []string       // acceptable latched fault codes ("" = must not be latched)
	}{
		{simapi.ScOverpressure, "", nil, []string{protocol.AlarmPressureSwitch, protocol.AlarmOverpressure}},
		{simapi.ScPressureOpenWire, protocol.StatePreWater, nil, []string{protocol.AlarmPressureSensor}},
		{simapi.ScTankEmpty, "", []string{protocol.AlarmECOutOfRange, protocol.AlarmTankLow}, []string{""}}, // ec_min+stop_on_ec fires first
		{simapi.ScTankEmpty + "/no-ec-limits", "", []string{protocol.AlarmECNoRise, protocol.AlarmTankLow}, []string{""}},
		{simapi.ScFilterClog, "", nil, []string{protocol.AlarmLowPressure}},
		{simapi.ScNetLoss, "", []string{"buffer_replayed"}, []string{""}},
		{simapi.ScPowerLoss, "", []string{"job_done:interrupted", protocol.AlarmJobInterrupted}, []string{""}},
		{simapi.ScContactorStuck, "", nil, []string{protocol.AlarmContactor}},
		{simapi.ScThermalTrip, "", nil, []string{protocol.AlarmThermal}},
		{simapi.ScEStop, "", nil, []string{protocol.AlarmEStop}},
		{simapi.ScECHigh, "", []string{protocol.AlarmECOutOfRange}, []string{""}},
		{simapi.ScRS485E8Lost, "", []string{protocol.AlarmRS485E8}, []string{""}},
	}
	if len(cases) != len(simapi.Scenarios)+1 {
		t.Fatalf("table covers %d of %d scenarios", len(cases), len(simapi.Scenarios))
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newSimEnv()
			name, variant, _ := strings.Cut(tc.name, "/")
			j := protocol.ScheduleJob{JobID: "j-" + name, Greenhouse: 2, DosingPair: 1, PreS: 5, DoseS: 60, FlushS: 10,
				ECMin: ptr(1.0), ECMax: ptr(2.5), StopOnEC: true}
			if variant == "no-ec-limits" {
				j.ECMin, j.ECMax, j.StopOnEC = nil, nil, false
			}
			var r *Runner
			start := func() {
				var err error
				if r, err = Start(name, e); err != nil {
					t.Fatal(err)
				}
			}
			if tc.startAfter == "" {
				start()
			}
			e.step(r)
			e.cmd(protocol.Cmd{Type: protocol.CmdRunNow, Job: &j})
			for range 6000 { // ≤ 5 min simulated
				if r == nil && e.c.Snapshot().State == tc.startAfter {
					start()
				}
				e.step(r)
				if r != nil && r.Done() {
					break
				}
			}
			if r == nil || !r.Done() {
				t.Fatalf("scenario not done; log %v", e.log)
			}
			for _, l := range e.log {
				if strings.Contains(l, "⚠") {
					t.Fatalf("scenario missed its outcome: %v", e.log)
				}
			}
			raised, cleared := e.alarms()
			for _, w := range tc.want {
				if !slices.Contains(raised, w) {
					t.Errorf("want %s in %v", w, raised)
				}
			}
			got := ""
			if f := e.c.Snapshot().Fault; f != nil {
				got = f.Code
			}
			if !slices.Contains(tc.fault, got) {
				t.Errorf("latched fault %q, want one of %v", got, tc.fault)
			}
			switch name {
			case simapi.ScRS485E8Lost:
				if !slices.Contains(cleared, protocol.AlarmRS485E8) {
					t.Error("rs485 warning not cleared after restore")
				}
			case simapi.ScNetLoss:
				if e.sd.Len() != 0 {
					t.Errorf("buffer not drained: %d", e.sd.Len())
				}
			case simapi.ScEStop:
				if _, on := e.p.Faults()[simapi.FaultEStop]; on {
					t.Error("e-stop not released")
				}
			}
			t.Logf("%s: %s", tc.name, r.State().Narration)
		})
	}
}
