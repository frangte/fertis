package fw

import (
	"encoding/json"
	"testing"
	"time"

	"ferti/internal/sim/hal"
	"ferti/internal/sim/hal/halsim"
	"ferti/internal/sim/plant"
	"ferti/pkg/protocol"
)

// device is plant + halsim + fw stepped together in simulated time, as cmd/simdevice does.
type device struct {
	t    *testing.T
	clk  *fakeClock
	p    *plant.Plant
	io   *halsim.IO
	link *fakeLink
	c    *Controller
	n    int
}

func newDevice(t *testing.T) *device {
	d := &device{t: t, clk: &fakeClock{t0}, link: &fakeLink{up: true}}
	d.p = plant.New(plant.DefaultConfig(), d.clk, 7, 5)
	d.io = halsim.New(d.p)
	d.c = New(Deps{DeviceID: "sim-001", FWVersion: "test", Model: "B8+E8v3-sim", Greenhouses: 5,
		IO: d.io, Clock: d.clk, Link: d.link, Flash: &memFlash{}, SD: &memSD{}, ResetCause: protocol.BootPowerOn})
	d.c.OnConnected()
	d.cmd(protocol.Cmd{Type: protocol.CmdSetConfig, DeviceConfig: testConfig(1)})
	return d
}

func (d *device) step(dur time.Duration, each func()) {
	for el := time.Duration(0); el < dur; el += 50 * time.Millisecond {
		d.clk.t = d.clk.t.Add(50 * time.Millisecond)
		d.p.Step(50 * time.Millisecond)
		d.c.Tick()
		if each != nil {
			each()
		}
	}
}

func (d *device) cmd(c protocol.Cmd) {
	d.n++
	c.CmdID = "c" + string(rune('0'+d.n))
	b, _ := json.Marshal(c)
	d.c.OnMessage(protocol.Topic("sim-001", protocol.TopicCmd), b)
}

func TestE2EFullJobRelayOrder(t *testing.T) {
	d := newDevice(t)
	j := mkJob("j-e2e", 2, 1, 5, 40, 10)
	j.ECMin, j.ECMax = f(1.0), f(2.5)
	prev := d.io.Snapshot()
	d.cmd(protocol.Cmd{Type: protocol.CmdRunNow, Job: &j})

	type edge struct {
		what string
		on   bool
	}
	var order []edge
	var ecMax float64
	d.step(2*time.Minute, func() {
		s := d.io.Snapshot()
		for _, x := range []struct {
			what       string
			was, isNow bool
		}{{"zone", prev.B8[1], s.B8[1]}, {"pump", prev.B8[hal.B8Pump], s.B8[hal.B8Pump]}, {"pair", prev.E8[0], s.E8[0]}} {
			if x.was != x.isNow {
				order = append(order, edge{x.what, x.isNow})
			}
		}
		prev = s
		ecMax = max(ecMax, d.p.Snapshot().EC)
	})
	want := []edge{{"zone", true}, {"pump", true}, {"pair", true}, {"pair", false}, {"pump", false}, {"zone", false}}
	if len(order) != len(want) {
		t.Fatalf("relay edges %v", order)
	}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("relay edges %v, want %v", order, want)
		}
	}
	var done protocol.JobDoneData
	for _, m := range d.link.msgs {
		var e protocol.Event
		if json.Unmarshal(m.Payload, &e) == nil && e.Type == protocol.EvJobDone {
			_ = json.Unmarshal(e.Data, &done)
		}
	}
	if done.Result != protocol.JobDone {
		t.Fatalf("job_done %+v (fault %+v)", done, d.c.fault)
	}
	if ecMax < 1.5 {
		t.Fatalf("EC never rose during dosing: max %v", ecMax)
	}
	if len(d.c.warn) != 0 {
		t.Fatalf("unexpected warnings: %v", d.c.warn)
	}
}

// Spec scenario 1 / acceptance 6: the open zone valve sticks closed mid-job →
// pressure rises → pump cut within 1 s, FAULT latched.
func TestE2EOverpressureStuckZone(t *testing.T) {
	d := newDevice(t)
	j := mkJob("j-op", 1, 1, 5, 60, 10)
	d.cmd(protocol.Cmd{Type: protocol.CmdRunNow, Job: &j})
	d.step(15*time.Second, nil)
	if d.c.state != protocol.StateDosing {
		t.Fatalf("state %s", d.c.state)
	}
	if err := d.p.SetFault("zone.1.stuck_closed", true, nil); err != nil {
		t.Fatal(err)
	}
	var off time.Duration
	for el := 50 * time.Millisecond; el <= 3*time.Second; el += 50 * time.Millisecond {
		d.step(50*time.Millisecond, nil)
		if off == 0 && !d.p.Snapshot().Pump.Contactor {
			off = el
		}
	}
	if off == 0 || off > time.Second {
		t.Fatalf("pump cut after %v, want ≤ 1 s", off)
	}
	code := d.c.fault.Code // the mechanical switch (4.5 bar) usually beats the 400 ms fw trip
	if code != protocol.AlarmPressureSwitch && code != protocol.AlarmOverpressure {
		t.Fatalf("fault %+v", d.c.fault)
	}
	if protocol.DefaultSeverity[code] != protocol.SevCritical {
		t.Fatalf("severity of %s", code)
	}
	d.step(30*time.Second, nil)
	if d.c.state != protocol.StateFault || d.io.B8()[hal.B8Pump] {
		t.Fatal("fault did not stay latched")
	}
}

// Power loss through halsim: relays drop; fw reboots from flash without resuming.
func TestE2EPowerLoss(t *testing.T) {
	d := newDevice(t)
	fl := d.c.d.Flash
	j := mkJob("j-pl", 1, 1, 30, 30, 10)
	d.cmd(protocol.Cmd{Type: protocol.CmdRunNow, Job: &j})
	d.step(8*time.Second, nil)
	d.io.PowerOff()
	for range 20 { // unpowered: the plant keeps running, the firmware does not
		d.clk.t = d.clk.t.Add(50 * time.Millisecond)
		d.p.Step(50 * time.Millisecond)
	}
	if d.p.Snapshot().Pump.Coil {
		t.Fatal("pump coil energized while unpowered")
	}
	d.io.PowerOn()
	d.c = New(Deps{DeviceID: "sim-001", FWVersion: "test", Greenhouses: 5, IO: d.io, Clock: d.clk, Link: d.link,
		Flash: fl, SD: &memSD{}, ResetCause: protocol.BootPowerOn})
	d.step(time.Second, nil)
	if d.c.job != nil || d.io.Snapshot().B8 != ([8]bool{}) {
		t.Fatalf("after reboot job=%v b8=%v", d.c.job, d.io.Snapshot().B8)
	}
	if d.c.bootReason != protocol.BootPowerLoss {
		t.Fatalf("boot reason %s", d.c.bootReason)
	}
}
