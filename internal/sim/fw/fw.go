// Package fw is the controller firmware: one 50 ms tick loop, job state
// machine, interlocks, schedule, offline buffer, seq persistence. It touches
// the world only through hal; no goroutines, no time.Now — portable to ESP-IDF.
//
// STUB: exported API frozen in Wave 0; agent A implements the bodies.
// All methods must be called from one goroutine (the device loop).
package fw

import (
	"log/slog"

	"ferti/internal/sim/hal"
	"ferti/internal/sim/simapi"
	"ferti/pkg/protocol"
)

// TickPeriod is the nominal loop period.
const TickPeriod = 50_000_000 // ns; 50 ms

type Deps struct {
	DeviceID    string
	FWVersion   string
	Model       string
	Greenhouses int // physical zone count reported by hello (1..5)
	IO          hal.IO
	Clock       hal.Clock
	Link        hal.Link
	Flash       hal.Flash
	SD          hal.SDCard
	// ResetCause is what the "chip" reports: power_on or watchdog. fw reports
	// boot reason power_loss instead of power_on when flash shows a job was running.
	ResetCause protocol.BootReason
	Log        *slog.Logger
}

// Reject is returned when a request is refused by an interlock or precondition.
type Reject struct{ Reason string } // protocol.Reason*

func (r *Reject) Error() string { return "rejected: " + r.Reason }

type Controller struct{ d Deps }

// New boots the firmware: all outputs OFF, load flash, queue the boot event.
func New(d Deps) *Controller { return &Controller{d: d} }

// Tick runs one loop iteration (call every TickPeriod).
func (c *Controller) Tick() {}

// OnConnected is called after every (re)connect: publish retained status, start buffer replay.
func (c *Controller) OnConnected() {}

// OnMessage handles a message on ferti/{id}/cmd; it always publishes an ack.
func (c *Controller) OnMessage(topic string, payload []byte) {}

// RequestRelay is a software relay request (e.g. local HMI) in Auto mode; it
// goes through every interlock. Returns *Reject when refused.
func (c *Controller) RequestRelay(b hal.Board, ch int, on bool) error {
	return &Reject{Reason: protocol.ReasonInterlock}
}

// ResetFault is the cabinet reset button (same rules as the reset_fault cmd).
func (c *Controller) ResetFault() error { return &Reject{Reason: protocol.ReasonNoFault} }

func (c *Controller) Snapshot() simapi.FWState { return simapi.FWState{} }
