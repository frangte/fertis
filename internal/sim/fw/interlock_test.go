package fw

import (
	"errors"
	"slices"
	"testing"
	"time"

	"ferti/internal/sim/hal"
	"ferti/pkg/protocol"
)

// One test per row of the interlock table in docs/SPEC.md §5.3.

func rejectReason(err error) string {
	var r *Reject
	if errors.As(err, &r) {
		return r.Reason
	}
	return ""
}

// Row 1: 1 job per cluster.
func TestInterlock_OneJobPerCluster(t *testing.T) {
	r := newRig(t)
	if a := r.runNow(mkJob("j1", 1, 1, 5, 10, 5)); !a.OK {
		t.Fatalf("first run: %+v", a)
	}
	a := r.runNow(mkJob("j2", 2, 2, 5, 10, 5))
	if a.OK || a.Reason != protocol.ReasonBusy {
		t.Fatalf("second run must be refused busy: %+v", a)
	}
}

// Row 2: never more than one zone relay.
func TestInterlock_OneZoneValve(t *testing.T) {
	r := newRig(t)
	if err := r.c.RequestRelay(hal.BoardB8, 1, true); err != nil {
		t.Fatal(err)
	}
	if got := rejectReason(r.c.RequestRelay(hal.BoardB8, 2, true)); got != protocol.ReasonInterlock {
		t.Fatalf("second zone: got %q", got)
	}
	if r.io.b8[1] {
		t.Fatal("zone 2 energized")
	}
	if err := r.c.setZone(3, true); rejectReason(err) != protocol.ReasonInterlock {
		t.Fatalf("internal guard must refuse too: %v", err)
	}
}

// Row 3: never more than one pair; pairs only in DOSING.
func TestInterlock_OneDosingPair(t *testing.T) {
	r := newRig(t)
	if got := rejectReason(r.c.RequestRelay(hal.BoardE8, 1, true)); got != protocol.ReasonInterlock {
		t.Fatalf("pair outside DOSING: got %q", got)
	}
	r.runNow(mkJob("j1", 1, 2, 1, 30, 1))
	r.untilState(protocol.StateDosing, 10*time.Second)
	r.tick(100 * time.Millisecond)
	if !r.io.e8[1] {
		t.Fatal("pair 2 should be on in DOSING")
	}
	if got := rejectReason(r.c.setPair(3, true)); got != protocol.ReasonInterlock {
		t.Fatalf("second pair: got %q", got)
	}
	// A stray coil (e.g. written by hand) is switched off by the invariant.
	r.io.e8[4] = true
	r.tick(50 * time.Millisecond)
	if r.io.e8[4] || !r.io.e8[1] {
		t.Fatalf("e8 = %v", r.io.e8)
	}
}

// Row 4: pump only with exactly one zone open for t_valve.
func TestInterlock_PumpNeedsOutlet(t *testing.T) {
	r := newRig(t)
	if got := rejectReason(r.c.RequestRelay(hal.BoardB8, 6, true)); got != protocol.ReasonInterlock {
		t.Fatalf("pump with no zone: got %q", got)
	}
	_ = r.c.RequestRelay(hal.BoardB8, 4, true)
	r.tick(2 * time.Second)
	if got := rejectReason(r.c.RequestRelay(hal.BoardB8, 6, true)); got != protocol.ReasonInterlock {
		t.Fatalf("pump before t_valve: got %q", got)
	}
	r.tick(1100 * time.Millisecond)
	if err := r.c.RequestRelay(hal.BoardB8, 6, true); err != nil {
		t.Fatalf("pump after t_valve: %v", err)
	}
}

// Row 5: closing the zone valve while R6 is on is refused (also mid-job).
func TestInterlock_NoCloseOutletWhilePumpRuns(t *testing.T) {
	r := newRig(t)
	r.runNow(mkJob("j1", 3, 1, 30, 10, 5))
	r.untilState(protocol.StatePreWater, 10*time.Second)
	if got := rejectReason(r.c.RequestRelay(hal.BoardB8, 3, false)); got != protocol.ReasonPumpRunning {
		t.Fatalf("close zone while pumping: got %q", got)
	}
	if !r.io.b8[2] {
		t.Fatal("zone 3 closed")
	}
	// Aux still on after R6 off (coasting/welded) is also refused.
	r.io.b8[hal.B8Pump] = false
	r.aux = func() bool { return true }
	r.physics()
	r.c.readInputs()
	if got := rejectReason(r.c.zoneCloseGuard(3)); got != protocol.ReasonPumpRunning {
		t.Fatalf("aux on: got %q", got)
	}
}

// Row 6: pressure > p_trip for t_trip → FAULT.
func TestInterlock_Overpressure(t *testing.T) {
	r := newRig(t)
	r.pressure = func() float64 { return 4.2 }
	r.tick(300 * time.Millisecond)
	if r.c.fault != nil {
		t.Fatal("tripped before t_trip")
	}
	r.pressure = func() float64 { return 3.9 }
	r.tick(100 * time.Millisecond)
	r.pressure = func() float64 { return 4.2 }
	r.tick(350 * time.Millisecond)
	if r.c.fault != nil {
		t.Fatal("timer must restart after pressure dropped")
	}
	r.tick(100 * time.Millisecond)
	r.mustFault(protocol.AlarmOverpressure)
}

// Row 7: running with pressure < p_min for > t_low → FAULT.
func TestInterlock_LowPressure(t *testing.T) {
	r := newRig(t)
	r.runNow(mkJob("j1", 1, 1, 60, 10, 5))
	r.untilState(protocol.StatePreWater, 10*time.Second)
	r.pressure = func() float64 { return 0.6 }
	r.tick(4900 * time.Millisecond)
	if r.c.fault != nil {
		t.Fatal("tripped before t_low")
	}
	r.tick(300 * time.Millisecond)
	r.mustFault(protocol.AlarmLowPressure)
	if d := r.lastJobDone(); d.Result != protocol.JobFailed || d.FaultCode != protocol.AlarmLowPressure {
		t.Fatalf("job_done %+v", d)
	}
}

// Row 8: p_min not reached within t_rise → FAULT.
func TestInterlock_NoPressureRise(t *testing.T) {
	r := newRig(t)
	r.pressure = func() float64 { return 0.2 }
	r.runNow(mkJob("j1", 1, 1, 5, 10, 5))
	r.untilState(protocol.StatePumpStart, 4*time.Second)
	r.tick(9900 * time.Millisecond)
	if r.c.fault != nil {
		t.Fatalf("tripped early: %+v", r.c.fault)
	}
	r.tick(200 * time.Millisecond)
	r.mustFault(protocol.AlarmNoPressureRise)
}

// Row 9: R6 command and DI1 disagree for > 1 s → FAULT (both directions).
func TestInterlock_ContactorMismatch(t *testing.T) {
	t.Run("no feedback while commanded", func(t *testing.T) {
		r := newRig(t)
		r.aux = func() bool { return false }
		r.runNow(mkJob("j1", 1, 1, 5, 10, 5))
		r.untilState(protocol.StatePumpStart, 4*time.Second)
		r.tick(900 * time.Millisecond)
		if r.c.fault != nil {
			t.Fatal("tripped before 1 s")
		}
		r.tick(200 * time.Millisecond)
		r.mustFault(protocol.AlarmContactor)
	})
	t.Run("running while not commanded", func(t *testing.T) {
		r := newRig(t)
		r.aux = func() bool { return true } // welded contactor
		r.tick(1200 * time.Millisecond)
		r.mustFault(protocol.AlarmContactor)
	})
}

// Row 10: DI2, DI3, DI5 → FAULT immediately.
func TestInterlock_SafetyInputs(t *testing.T) {
	for _, tc := range []struct {
		di   int
		code string
	}{{hal.DIThermal, protocol.AlarmThermal}, {hal.DIEStop, protocol.AlarmEStop}, {hal.DIPSwitch, protocol.AlarmPressureSwitch}} {
		t.Run(tc.code, func(t *testing.T) {
			r := newRig(t)
			r.runNow(mkJob("j1", 1, 1, 30, 10, 5))
			r.untilState(protocol.StatePreWater, 10*time.Second)
			r.io.di[tc.di] = true
			r.tick(50 * time.Millisecond)
			r.mustFault(tc.code)
		})
	}
}

// Row 11: transmitter < 3.6 or > 21 mA → no start; running → FAULT.
func TestInterlock_PressureSensorBroken(t *testing.T) {
	for _, bad := range []float64{0, 22} {
		r := newRig(t)
		r.pressure = nil
		r.io.ai[hal.AIPress1] = bad
		r.tick(50 * time.Millisecond)
		if a := r.runNow(mkJob("j1", 1, 1, 5, 10, 5)); a.OK || a.Reason != protocol.ReasonSensorFault {
			t.Fatalf("%v mA: run must be refused: %+v", bad, a)
		}
		if !slices.Contains(r.alarms(false), protocol.AlarmPressureSensor) {
			t.Fatal("idle sensor fault should warn")
		}
	}
	r := newRig(t)
	r.runNow(mkJob("j1", 1, 1, 30, 10, 5))
	r.untilState(protocol.StatePreWater, 10*time.Second)
	r.pressure = nil
	r.io.ai[hal.AIPress1] = 0
	r.tick(50 * time.Millisecond)
	r.mustFault(protocol.AlarmPressureSensor)
}

// Row 12: EC/pH outside recipe range for t_ec in DOSING → warning; stop_on_ec → FLUSH.
func TestInterlock_ECOutOfRange(t *testing.T) {
	for _, stop := range []bool{false, true} {
		r := newRig(t)
		r.ec = func() float64 { return 3.5 }
		j := mkJob("j1", 1, 1, 1, 60, 5)
		j.ECMin, j.ECMax, j.StopOnEC = f(1.0), f(2.5), stop
		r.runNow(j)
		r.untilState(protocol.StateDosing, 10*time.Second)
		r.tick(14900 * time.Millisecond)
		if slices.Contains(r.alarms(false), protocol.AlarmECOutOfRange) {
			t.Fatal("warned before t_ec")
		}
		r.tick(200 * time.Millisecond)
		if !slices.Contains(r.alarms(false), protocol.AlarmECOutOfRange) {
			t.Fatal("no ec_out_of_range warning")
		}
		want := protocol.StateDosing
		if stop {
			want = protocol.StateFlush
		}
		if r.c.state != want || r.c.fault != nil {
			t.Fatalf("stop_on_ec=%v: state %s fault %+v", stop, r.c.state, r.c.fault)
		}
	}
}

// Row 13: EC rises < 0.1 within t_ec_rise of DOSING → warning.
func TestInterlock_ECNoRise(t *testing.T) {
	r := newRig(t)
	r.runNow(mkJob("j1", 1, 1, 1, 60, 5))
	r.untilState(protocol.StateDosing, 10*time.Second)
	r.tick(29 * time.Second)
	if slices.Contains(r.alarms(false), protocol.AlarmECNoRise) {
		t.Fatal("warned early")
	}
	r.tick(1100 * time.Millisecond)
	if !slices.Contains(r.alarms(false), protocol.AlarmECNoRise) {
		t.Fatal("no ec_no_rise warning")
	}
	if r.c.state != protocol.StateDosing {
		t.Fatal("ec_no_rise must not stop dosing")
	}
	// And with a rising EC: no warning.
	r2 := newRig(t)
	r2.ec = func() float64 {
		if r2.io.e8[0] {
			return 1.8
		}
		return 0.3
	}
	r2.runNow(mkJob("j1", 1, 1, 1, 60, 5))
	r2.untilState(protocol.StateDosing, 10*time.Second)
	r2.tick(31 * time.Second)
	if slices.Contains(r2.alarms(false), protocol.AlarmECNoRise) {
		t.Fatal("false ec_no_rise")
	}
}

// Row 14: RS485 to E8 lost in DOSING → pair off, warning, FLUSH; job completes.
func TestInterlock_RS485E8Lost(t *testing.T) {
	r := newRig(t)
	r.runNow(mkJob("j1", 1, 1, 1, 60, 3))
	r.untilState(protocol.StateDosing, 10*time.Second)
	r.tick(2 * time.Second)
	r.io.e8Down = true
	r.io.e8[0] = false // the E8 board drops its coils on comms loss
	r.tick(50 * time.Millisecond)
	if r.c.state != protocol.StateFlush || r.c.fault != nil {
		t.Fatalf("state %s fault %+v", r.c.state, r.c.fault)
	}
	if !slices.Contains(r.alarms(false), protocol.AlarmRS485E8) {
		t.Fatal("no rs485 warning")
	}
	r.until(func() bool { return r.c.job == nil }, 20*time.Second, "job end")
	if d := r.lastJobDone(); d.Result != protocol.JobDone {
		t.Fatalf("job should still finish: %+v", d)
	}
	// While E8 is down nothing can start.
	if a := r.runNow(mkJob("j2", 1, 1, 1, 10, 1)); a.OK || a.Reason != protocol.ReasonE8Offline {
		t.Fatalf("%+v", a)
	}
}

// Row 15: job longer than pre+dose+flush+t_overhead → FAULT.
func TestInterlock_JobTimeCeiling(t *testing.T) {
	r := newRig(t)
	cfg := testConfig(2)
	cfg.Thresholds.TOverheadS = 5 // t_valve 3 s + slow pump stop exceed it
	r.cmd(protocol.Cmd{Type: protocol.CmdSetConfig, DeviceConfig: cfg})
	base := r.pressure
	r.pressure = func() float64 {
		if r.c.state == protocol.StatePumpStop {
			return 1.0 // pressure that will not bleed off: PUMP_STOP waits t_stop
		}
		return base()
	}
	r.runNow(mkJob("j1", 1, 1, 2, 2, 2))
	r.until(func() bool { return r.c.fault != nil }, 30*time.Second, "fault")
	r.mustFault(protocol.AlarmJobTimeout)
}
