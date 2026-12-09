// Package hal is the hardware abstraction the firmware (internal/sim/fw) talks
// to. It mirrors what ESP-IDF would give a KinCony B8 + E8v3 controller, so fw
// can be ported to C++ nearly 1:1. All methods are called from the single
// firmware loop goroutine; implementations need no locking for fw's sake.
package hal

import "time"

// Channel map (0-based index = channel-1). See docs/SPEC.md §5.1.
const (
	B8Zone1   = 0 // R1..R5 = zone valves 1..5 → index 0..4
	B8Pump    = 5 // R6 contactor coil
	B8Alarm   = 6 // R7 horn + red lamp
	E8Pair1   = 0 // E8 R1..R5 = dosing pairs 1..5 → index 0..4
	DIPumpAux = 0 // DI1 contactor aux contact (1 = pump running)
	DIThermal = 1 // DI2 thermal relay (1 = tripped)
	DIEStop   = 2 // DI3 e-stop (1 = pressed)
	DIAuto    = 3 // DI4 selector (1 = Auto, 0 = Manual)
	DIPSwitch = 4 // DI5 mechanical pressure switch (1 = tripped/open)
	DIFloat6  = 5 // DI6 tank-low float (1 = low)
	DIFloat7  = 6 // DI7 tank-low float (1 = low)
	AIPress1  = 2 // A3 after-pump pressure 4–20 mA ↔ 0–10 bar
	AIPress2  = 3 // A4 after-filter pressure 4–20 mA ↔ 0–10 bar
)

// Board selects a relay board.
type Board int

const (
	BoardB8 Board = iota
	BoardE8
)

// Probe is one reading of the RS485 EC/pH/temperature probe (Modbus addr 2).
type Probe struct {
	EC    float64 // mS/cm
	PH    float64
	TempC float64
}

// IO is the controller's physical I/O. DI values are logical ("asserted"),
// i.e. NC safety contacts are already inverted: true always means the
// condition named in the channel map is present.
type IO interface {
	SetB8(ch int, on bool)
	B8() [8]bool // commanded outputs
	// SetE8 writes a coil over Modbus; it fails when the RS485 link to E8 is down.
	SetE8(ch int, on bool) error
	E8() [8]bool // last known coil states
	E8Alive() bool
	DI() [8]bool
	AI() [4]float64 // mA (A1–A2 unused → 0)
	// ReadProbe polls the probe over Modbus; error = timeout/link down.
	ReadProbe() (Probe, error)
}

// Clock is the RTC plus the time base for all timers. Firmware never calls time.Now.
type Clock interface{ Now() time.Time }

// SystemClock is the real wall clock.
type SystemClock struct{}

func (SystemClock) Now() time.Time { return time.Now() }

// Link is the network/MQTT stack. Publish is non-blocking; it returns false
// when not connected, in which case firmware writes the message to the SD card.
type Link interface {
	Connected() bool
	Publish(topic string, qos byte, retained bool, payload []byte) bool
}

// Flash is small non-volatile storage holding one JSON document
// (config, schedule, seq high-water mark, claim state, active job marker).
type Flash interface {
	Load() ([]byte, error)   // (nil, nil) when empty
	Store(data []byte) error // atomic replace
}

// SDCard is the append-only offline buffer (one JSON line per message).
type SDCard interface {
	Append(line []byte) error
	Peek(n int) ([][]byte, error) // first n lines, oldest first
	Drop(n int) error             // remove the first n lines
	Len() int
}
