// Package plant is the physics model of one fertigation rig (docs/SPEC.md §5.2),
// including the hardware safety chain (e-stop → pressure switch → thermal → R6).
// Pure and deterministic given (Config, seed, dt sequence).
//
// STUB: exported API frozen in Wave 0; agent A implements the bodies.
package plant

import (
	"errors"
	"time"

	"ferti/internal/sim/hal"
	"ferti/internal/sim/simapi"
)

var errTODO = errors.New("plant: not implemented")

// Config holds every physical parameter (all are simulation assumptions).
type Config struct{}

func DefaultConfig() Config { return Config{} }

// LoadConfig overlays a JSON file on DefaultConfig. Empty path = defaults.
func LoadConfig(path string) (Config, error) { return DefaultConfig(), nil }

type Plant struct{}

// New builds a rig with the given number of greenhouses (1..5).
func New(cfg Config, clock hal.Clock, seed int64, greenhouses int) *Plant { return &Plant{} }

// Step advances the model by dt (nominally 50 ms).
func (p *Plant) Step(dt time.Duration) {}

// SetOverride pins a point (simapi.Point*) to v; nil returns it to simulation.
func (p *Plant) SetOverride(point string, v *float64) error { return errTODO }

// SetFault turns a plant-level fault (simapi.Fault*) on/off. net.*/power.*/fw.* are not plant faults.
func (p *Plant) SetFault(name string, on bool, params map[string]any) error { return errTODO }

// SetSwitch moves a cabinet hand switch ("pump", "zone.N", "pair.N"); effective only when the selector is at Manual.
func (p *Plant) SetSwitch(name string, on bool) error { return errTODO }

func (p *Plant) Snapshot() simapi.PlantState           { return simapi.PlantState{} }
func (p *Plant) Overrides() map[string]float64         { return map[string]float64{} }
func (p *Plant) Faults() map[string]simapi.ActiveFault { return map[string]simapi.ActiveFault{} }
