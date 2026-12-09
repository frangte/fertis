// Package scenario runs the prebuilt fault scenarios (docs/SPEC.md §8.5).
// A scenario only changes faults, overrides and environment and narrates each
// step; it never starts a job (jobs come from the management UI or schedule).
//
// STUB: exported API frozen before Wave 2; agent A implements, agent D wires it
// into the device loop and implements Env.
package scenario

import (
	"errors"
	"time"

	"ferti/internal/sim/simapi"
)

// Env is everything a scenario may touch. Implemented by the device runtime.
type Env interface {
	Now() time.Time
	FW() simapi.FWState
	Plant() simapi.PlantState
	// SetFault accepts plant faults and runtime faults (net.*, power.*, fw.*).
	SetFault(name string, on bool, params map[string]any) error
	SetOverride(point string, v *float64) error
	ClearAll() // every fault and override off
	// Narrate logs one step to the hub log (source "scenario"), in Vietnamese.
	Narrate(msg string)
}

type Runner struct{ name string }

// Start validates name (simapi.Sc*). ScClear calls env.ClearAll and returns a finished runner.
func Start(name string, env Env) (*Runner, error) {
	return nil, errors.New("scenario: not implemented")
}

// Step advances the scenario; call it every device-loop tick (also during a simulated power loss). No goroutines.
func (r *Runner) Step() {}

func (r *Runner) State() simapi.ScenarioState { return simapi.ScenarioState{Name: r.name} }
func (r *Runner) Done() bool                  { return true }

// Cancel stops the scenario; the faults it injected stay until cleared.
func (r *Runner) Cancel() {}
