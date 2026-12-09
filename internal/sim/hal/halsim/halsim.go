// Package halsim implements hal.IO on top of the plant model: B8 relays/DI/AI,
// E8v3 over a simulated RS485 Modbus link, and the RS485 EC/pH probe.
//
// STUB: exported API frozen in Wave 0; agent A implements the bodies.
package halsim

import (
	"errors"

	"ferti/internal/sim/hal"
	"ferti/internal/sim/plant"
	"ferti/internal/sim/simapi"
)

type IO struct{ p *plant.Plant }

var _ hal.IO = (*IO)(nil)

func New(p *plant.Plant) *IO { return &IO{p: p} }

// PowerOff de-energizes every output and makes the controller unpowered until PowerOn.
func (io *IO) PowerOff() {}
func (io *IO) PowerOn()  {}

func (io *IO) SetB8(ch int, on bool)       {}
func (io *IO) B8() [8]bool                 { return [8]bool{} }
func (io *IO) SetE8(ch int, on bool) error { return errors.New("halsim: not implemented") }
func (io *IO) E8() [8]bool                 { return [8]bool{} }
func (io *IO) E8Alive() bool               { return false }
func (io *IO) DI() [8]bool                 { return [8]bool{} }
func (io *IO) AI() [4]float64              { return [4]float64{} }
func (io *IO) ReadProbe() (hal.Probe, error) {
	return hal.Probe{}, errors.New("halsim: not implemented")
}
func (io *IO) Snapshot() simapi.IO { return simapi.IO{} }
