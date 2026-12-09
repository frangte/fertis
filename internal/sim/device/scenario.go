package device

import (
	"time"

	"ferti/internal/sim/scenario"
	"ferti/internal/sim/simapi"
)

// scenEnv implements scenario.Env. Every call happens on the device loop
// (scenario.Start and Runner.Step both run there), so it may touch plant/fw.
type scenEnv struct{ d *Device }

var (
	_ scenario.Env         = scenEnv{}
	_ scenario.BufferLener = scenEnv{}
)

func (e scenEnv) Now() time.Time { return e.d.clock.Now() }

func (e scenEnv) FW() simapi.FWState {
	if e.d.fw == nil {
		return simapi.FWState{} // powered off
	}
	return e.d.fw.Snapshot()
}

func (e scenEnv) Plant() simapi.PlantState { return e.d.plant.Snapshot() }

func (e scenEnv) SetFault(name string, on bool, params map[string]any) error {
	return e.d.setFault(simapi.FaultReq{Name: name, On: on, Params: params})
}

func (e scenEnv) SetOverride(point string, v *float64) error { return e.d.plant.SetOverride(point, v) }

// ClearAll returns the rig to normal: plant faults/overrides off, network up,
// firmware unstuck, power back on.
func (e scenEnv) ClearAll() {
	d := e.d
	d.plant.ClearAll()
	if !d.netDownUntil.IsZero() {
		d.endNetDown()
	}
	d.hangUntil = time.Time{}
	delete(d.rtFaults, simapi.FaultFWHang)
	if !d.powerOnAt.IsZero() {
		d.powerOn()
	}
}

func (e scenEnv) Narrate(msg string) { e.d.note("info", "scenario", msg) }

// startScenario runs on the loop: a new scenario cancels the running one.
func (d *Device) startScenario(name string) error {
	if d.scen != nil && !d.scen.Done() {
		d.scen.Cancel()
	}
	r, err := scenario.Start(name, scenEnv{d})
	if err != nil {
		return err
	}
	d.scen = r
	return nil
}

// BufferLen implements scenario.BufferLener: net_loss narrates the SD buffer growing and draining.
func (e scenEnv) BufferLen() int { return e.d.sd.Len() }
