// Package halsim implements hal.IO on top of the plant model: B8 relays/DI/AI,
// E8v3 over a simulated RS485 Modbus link, and the RS485 EC/pH probe.
// Call it from the firmware loop goroutine (the plant itself is locked).
package halsim

import (
	"errors"

	"ferti/internal/sim/hal"
	"ferti/internal/sim/plant"
	"ferti/internal/sim/simapi"
	"ferti/pkg/protocol"
)

type IO struct {
	p   *plant.Plant
	b8  [8]bool
	off bool
}

var _ hal.IO = (*IO)(nil)

var (
	errPowerOff     = errors.New("controller unpowered")
	errProbeTimeout = errors.New("modbus: probe timeout")
)

func New(p *plant.Plant) *IO {
	io := &IO{p: p}
	p.SetB8(io.b8) // a fresh controller boots with every relay off
	return io
}

// PowerOff de-energizes every output (B8 and the E8 board on the same supply)
// and makes the controller unpowered until PowerOn.
func (io *IO) PowerOff() {
	io.off = true
	io.b8 = [8]bool{}
	io.p.SetB8(io.b8)
	io.p.ResetE8()
}

func (io *IO) PowerOn() { io.off = false }

func (io *IO) SetB8(ch int, on bool) {
	if io.off || ch < 0 || ch > 7 {
		return
	}
	io.b8[ch] = on
	io.p.SetB8(io.b8)
}

func (io *IO) B8() [8]bool { return io.b8 }

func (io *IO) SetE8(ch int, on bool) error {
	if io.off {
		return errPowerOff
	}
	return io.p.WriteE8(ch, on)
}

func (io *IO) E8() [8]bool   { return io.p.E8Coils() }
func (io *IO) E8Alive() bool { return !io.off && io.p.E8LinkOK() }

func (io *IO) DI() [8]bool {
	if io.off {
		return [8]bool{}
	}
	return io.p.DI()
}

func (io *IO) AI() [4]float64 {
	if io.off {
		return [4]float64{}
	}
	return io.p.AImA()
}

func (io *IO) ReadProbe() (hal.Probe, error) {
	if io.off || !io.p.ProbeLinkOK() {
		return hal.Probe{}, errProbeTimeout
	}
	return io.p.Probe(), nil
}

func (io *IO) Snapshot() simapi.IO {
	return simapi.IO{B8: io.b8, E8: io.p.E8Coils(), DI: io.DI(), AImA: io.AI(),
		RS485: protocol.RS485{E8: io.E8Alive(), Probe: !io.off && io.p.ProbeLinkOK()}}
}
