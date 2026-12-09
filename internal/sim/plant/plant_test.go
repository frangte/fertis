package plant

import (
	"os"
	"testing"
	"time"

	"ferti/internal/sim/hal"
	"ferti/internal/sim/simapi"
)

func newP(t *testing.T) *Plant {
	t.Helper()
	return New(DefaultConfig(), hal.SystemClock{}, 1, 5)
}

func (p *Plant) run(d time.Duration) {
	for el := time.Duration(0); el < d; el += 50 * time.Millisecond {
		p.Step(50 * time.Millisecond)
	}
}

func relays(on ...int) [8]bool {
	var b [8]bool
	for _, i := range on {
		b[i] = true
	}
	return b
}

func TestOperatingPressureAndRamp(t *testing.T) {
	p := newP(t)
	p.SetB8(relays(0, hal.B8Pump))
	p.run(3 * time.Second)
	s := p.Snapshot()
	if s.PressureBar < 2.4 || s.PressureBar > 2.6 || s.MainFlowLpm != 40 || !s.Pump.Running {
		t.Fatalf("p=%v flow=%v", s.PressureBar, s.MainFlowLpm)
	}
	// Pump off with the outlet open → near zero within ~2.5 s.
	p.SetB8(relays(0))
	p.run(2500 * time.Millisecond)
	if s := p.Snapshot(); s.PressureBar > 0.1 {
		t.Fatalf("pressure did not bleed off: %v", s.PressureBar)
	}
}

// The hardware chain stops the pump on a deadhead with no firmware involved.
func TestDeadheadTripsPressureSwitchWithoutFirmware(t *testing.T) {
	p := newP(t)
	p.SetB8(relays(hal.B8Pump)) // R6 on, no zone: a hung firmware
	p.run(2 * time.Second)
	s := p.Snapshot()
	if !s.PressureSwitchOpen || s.Pump.Coil || s.Pump.SafetyChainOK {
		t.Fatalf("switch=%v coil=%v", s.PressureSwitchOpen, s.Pump.Coil)
	}
	if !p.DI()[hal.DIPSwitch] {
		t.Fatal("DI5 not asserted")
	}
	// Firmware turns R6 off; outlet closed: pressure holds (slow leak), switch resets below 3.5 bar.
	p.SetB8(relays())
	p.run(2 * time.Second)
	if s := p.Snapshot(); s.PressureBar < 4 {
		t.Fatalf("closed outlet must hold pressure, got %v", s.PressureBar)
	}
	p.run(30 * time.Second)
	if s := p.Snapshot(); s.PressureSwitchOpen {
		t.Fatalf("switch did not reset at %v bar", s.PressureBar)
	}
}

func TestEStopAndThermalOpenChain(t *testing.T) {
	for _, f := range []string{simapi.FaultEStop, simapi.FaultThermalTrip} {
		p := newP(t)
		p.SetB8(relays(0, hal.B8Pump))
		p.run(time.Second)
		if err := p.SetFault(f, true, nil); err != nil {
			t.Fatal(err)
		}
		p.run(100 * time.Millisecond)
		if s := p.Snapshot(); s.Pump.Coil || s.Pump.Contactor {
			t.Fatalf("%s: coil still energized", f)
		}
	}
}

func TestContactorFaultsAndAuxDelay(t *testing.T) {
	p := newP(t)
	p.SetB8(relays(0, hal.B8Pump))
	p.Step(50 * time.Millisecond)
	if p.DI()[hal.DIPumpAux] {
		t.Fatal("aux must lag 100 ms")
	}
	p.run(100 * time.Millisecond)
	if !p.DI()[hal.DIPumpAux] {
		t.Fatal("aux did not follow")
	}
	_ = p.SetFault(simapi.FaultContactorStuckOn, true, nil)
	p.SetB8(relays(0))
	p.run(time.Second)
	if s := p.Snapshot(); !s.Pump.Contactor || !p.DI()[hal.DIPumpAux] {
		t.Fatal("welded contactor must keep running")
	}
	_ = p.SetFault(simapi.FaultContactorStuckOff, true, nil) // replaces stuck_closed
	if _, ok := p.Faults()[simapi.FaultContactorStuckOn]; ok {
		t.Fatal("exclusive faults must replace each other")
	}
}

func TestVenturiThresholdAndEC(t *testing.T) {
	p := newP(t)
	p.SetB8(relays(0, hal.B8Pump))
	p.run(2 * time.Second)
	_ = p.WriteE8(0, true) // pair 1 → lines 1, 2
	p.run(30 * time.Second)
	s := p.Snapshot()
	if s.Lines[0].FlowLpm < 2.9 || s.Lines[1].FlowLpm < 2.9 || s.Lines[2].FlowLpm != 0 {
		t.Fatalf("line flows %v %v %v", s.Lines[0].FlowLpm, s.Lines[1].FlowLpm, s.Lines[2].FlowLpm)
	}
	if s.EC < 1.6 || s.PH > 6.4 {
		t.Fatalf("EC %v pH %v", s.EC, s.PH)
	}
	if s.Tanks[0].LevelL >= 100 {
		t.Fatal("tank level did not drop")
	}
	// Clog the filter until main flow < 20 L/min: suction stops.
	_ = p.SetFault(simapi.FaultFilterClog, true, map[string]any{"pct": 60.0})
	p.run(2 * time.Second)
	s = p.Snapshot()
	if s.MainFlowLpm >= 20 || s.Lines[0].FlowLpm != 0 {
		t.Fatalf("flow %v line %v", s.MainFlowLpm, s.Lines[0].FlowLpm)
	}
	if s.PressureBar > 1.05 {
		t.Fatalf("clog must lower pressure: %v", s.PressureBar)
	}
}

func TestTankEmptySucksAir(t *testing.T) {
	p := newP(t)
	_ = p.SetFault("tank.1.empty", true, nil)
	p.SetB8(relays(0, hal.B8Pump))
	_ = p.WriteE8(0, true)
	p.run(3 * time.Second)
	s := p.Snapshot()
	if !s.Lines[0].Air || s.Lines[0].FlowLpm != 0 || !s.Tanks[0].Low || !p.DI()[hal.DIFloat6] {
		t.Fatalf("line1 %+v tank %+v", s.Lines[0], s.Tanks[0])
	}
}

func TestTransmitterFaultsAndOverrides(t *testing.T) {
	p := newP(t)
	v := 3.0
	if err := p.SetOverride(simapi.PointPressure, &v); err != nil {
		t.Fatal(err)
	}
	if ai := p.AImA(); ai[hal.AIPress1] != 4+3.0/10*16 {
		t.Fatalf("override mA %v", ai[hal.AIPress1])
	}
	_ = p.SetFault(simapi.FaultPressureOpenWire, true, nil)
	if p.AImA()[hal.AIPress1] != 0 {
		t.Fatal("open wire must read 0 mA")
	}
	_ = p.SetFault(simapi.FaultPressureOpenWire, false, nil)
	_ = p.SetFault(simapi.FaultPressureShort, true, nil)
	if p.AImA()[hal.AIPress1] != 22 {
		t.Fatal("short must read 22 mA")
	}
	if err := p.SetFault(simapi.FaultPressureOffset, true, nil); err == nil {
		t.Fatal("offset without value accepted")
	}
	if err := p.SetFault("net.down", true, nil); err == nil {
		t.Fatal("non-plant fault accepted")
	}
	bad := 99.0
	if err := p.SetOverride(simapi.PointPH, &bad); err == nil {
		t.Fatal("out-of-range override accepted")
	}
	if err := p.SetOverride("nope", &v); err == nil {
		t.Fatal("unknown point accepted")
	}
	ec := 2.0
	_ = p.SetOverride(simapi.PointEC, &ec)
	_ = p.SetFault(simapi.FaultECOffset, true, map[string]any{"value": 0.5})
	if got := p.Probe().EC; got != 2.5 {
		t.Fatalf("ec override+offset %v", got)
	}
}

func TestManualSwitchesAndStuckValves(t *testing.T) {
	p := newP(t)
	_ = p.SetFault(simapi.FaultModeManual, true, nil)
	p.SetB8(relays(0, hal.B8Pump)) // relays ignored in Manual
	_ = p.SetSwitch("zone.2", true)
	_ = p.SetSwitch("pump", true)
	p.run(2 * time.Second)
	s := p.Snapshot()
	if s.Zones[0].Open || !s.Zones[1].Open || !s.Pump.Running || p.DI()[hal.DIAuto] {
		t.Fatalf("manual: zones %+v pump %+v", s.Zones[:2], s.Pump)
	}
	if err := p.SetSwitch("zone.9", true); err == nil {
		t.Fatal("bad switch accepted")
	}
	_ = p.SetFault("zone.2.stuck_closed", true, nil)
	p.run(2 * time.Second)
	if s := p.Snapshot(); s.Zones[1].Open || s.Zones[1].Stuck != "closed" || s.PressureBar < 4 {
		t.Fatalf("stuck closed zone: %+v p=%v", s.Zones[1], s.PressureBar)
	}
}

func TestE8DropsCoilsAfterCommsLoss(t *testing.T) {
	p := newP(t)
	_ = p.WriteE8(2, true)
	_ = p.SetFault(simapi.FaultRS485E8, true, nil)
	if err := p.WriteE8(2, false); err == nil {
		t.Fatal("write must fail while the link is down")
	}
	p.run(500 * time.Millisecond)
	if !p.E8Coils()[2] {
		t.Fatal("coil dropped before the timeout")
	}
	p.run(600 * time.Millisecond)
	if p.E8Coils()[2] {
		t.Fatal("coil still on after comms timeout")
	}
}

func TestLoadConfigOverlay(t *testing.T) {
	path := t.TempDir() + "/plant.json"
	if err := writeFile(path, `{"operating_bar": 3.0}`); err != nil {
		t.Fatal(err)
	}
	c, err := LoadConfig(path)
	if err != nil || c.OperatingBar != 3.0 || c.DeadheadBar != 6.0 {
		t.Fatalf("%v %+v", err, c)
	}
	_ = writeFile(path, `{"pswitch_reset_bar": 5}`)
	if _, err := LoadConfig(path); err == nil {
		t.Fatal("invalid config accepted")
	}
}

func writeFile(path, s string) error { return os.WriteFile(path, []byte(s), 0o600) }
