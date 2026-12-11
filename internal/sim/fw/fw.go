// Package fw is the controller firmware: one 50 ms tick loop, job state
// machine, interlocks, schedule, offline buffer, seq persistence. It touches
// the world only through hal; no goroutines, no time.Now — portable to ESP-IDF.
//
// All methods must be called from one goroutine (the device loop).
package fw

import (
	"encoding/json"
	"log/slog"
	"slices"
	"sort"
	"time"

	"ferti/internal/sim/hal"
	"ferti/internal/sim/simapi"
	"ferti/pkg/protocol"
)

// TickPeriod is the nominal loop period.
const TickPeriod = 50_000_000 // ns; 50 ms

const (
	seqBlock      = 1000            // seq high-water reserved per flash write
	startGrace    = 5 * time.Minute // a due job may wait this long for a transient condition (matches server "missed")
	statusEvery   = 60 * time.Second
	replayBatch   = 20 // SD lines published per tick while draining
	defRunningMS  = 2000
	defIdleMS     = 60000
	codeManualOvr = "manual_override"
)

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

func reject(reason string) error { return &Reject{Reason: reason} }

// flashState is the single JSON document kept in flash.
type flashState struct {
	SeqHW           int64                  `json:"seq_hw"`
	ClaimState      protocol.ClaimState    `json:"claim_state"`
	Config          *protocol.DeviceConfig `json:"config,omitempty"`
	ScheduleVersion int64                  `json:"schedule_version"`
	Schedule        []protocol.ScheduleJob `json:"schedule"`
	ActiveJob       string                 `json:"active_job,omitempty"` // set while a job runs → power-loss detection
	Done            []string               `json:"done,omitempty"`       // job ids already started or given up
}

type inputs struct {
	di      [8]bool
	ai      [4]float64
	p, p2   *float64 // nil = transmitter out of 3.6–21 mA
	probe   hal.Probe
	probeOK bool
	e8OK    bool
}

type job struct {
	protocol.ScheduleJob
	startedAt  time.Time
	step       protocol.State
	stepAt     time.Time
	ec0        *float64
	riseDone   bool
	ecOutSince time.Time
	phOutSince time.Time
	cancelled  bool
}

type statusKey struct {
	mode       protocol.Mode
	state      protocol.State
	job, claim string
	fault      string
	cfgV, schV int64
}

type sentTel struct {
	t  protocol.Telemetry
	at time.Time
}

type Controller struct {
	d      Deps
	log    *slog.Logger
	now    time.Time
	bootAt time.Time
	fl     flashState
	th     protocol.Thresholds

	mode     protocol.Mode
	state    protocol.State
	fault    *protocol.Fault
	warn     map[string]bool
	job      *job
	relief   bool
	reliefAt time.Time

	in inputs

	overSince, lowSince, mismatchSince time.Time
	zoneOnAt                           [5]time.Time

	circDone [5]time.Time // per greenhouse: last circulation run ended (RAM only)
	circHold time.Time    // boot or manual stop of a circulation run
	circNext int          // rotation index into Config.Greenhouses

	seq        int64
	bootReason protocol.BootReason
	lastTel    *sentTel
	lastStatus statusKey
	statusAt   time.Time
	replay     struct {
		count       int
		first, last int64
	}
}

// New boots the firmware: all outputs OFF, load flash, queue the boot event.
func New(d Deps) *Controller {
	if d.Log == nil {
		d.Log = slog.Default()
	}
	if d.Greenhouses < 1 || d.Greenhouses > 5 {
		d.Greenhouses = 5
	}
	c := &Controller{d: d, log: d.Log.With("fw", d.DeviceID), warn: map[string]bool{}, state: protocol.StateIdle}
	c.now = d.Clock.Now()
	c.bootAt = c.now
	c.circHold = c.now
	for i := range 8 {
		d.IO.SetB8(i, false)
		_ = d.IO.SetE8(i, false) // E8 may be unreachable; it drops its coils on its own after a comms timeout
	}
	if raw, err := d.Flash.Load(); err != nil {
		c.log.Error("flash load", "err", err)
	} else if len(raw) > 0 {
		if err := json.Unmarshal(raw, &c.fl); err != nil {
			c.log.Error("flash corrupt, starting blank", "err", err)
			c.fl = flashState{}
		}
	}
	if c.fl.ClaimState == "" {
		c.fl.ClaimState = protocol.ClaimPending
	}
	c.applyConfig()
	c.seq = c.fl.SeqHW // every seq used before is < the stored high-water mark
	c.fl.SeqHW = c.seq + seqBlock

	c.bootReason = d.ResetCause
	if c.bootReason == "" {
		c.bootReason = protocol.BootPowerOn
	}
	interrupted := c.fl.ActiveJob
	if interrupted != "" && c.bootReason == protocol.BootPowerOn {
		c.bootReason = protocol.BootPowerLoss
	}
	c.fl.ActiveJob = ""
	c.store()

	c.readInputs()
	c.mode = modeOf(c.in.di)
	c.event(protocol.EvBoot, "", protocol.BootData{Reason: c.bootReason, FWVersion: d.FWVersion, InterruptedJobID: interrupted})
	if interrupted != "" {
		c.event(protocol.EvJobDone, interrupted, protocol.JobDoneData{Result: protocol.JobInterrupted, FaultCode: string(c.bootReason), EndedAt: protocol.T(c.now)})
		c.alarm(protocol.AlarmJobInterrupted, false, "job "+interrupted+" interrupted by "+string(c.bootReason), interrupted, nil)
	}
	if c.bootReason == protocol.BootWatchdog {
		c.alarm(protocol.AlarmWatchdog, false, "firmware restarted by watchdog", "", nil)
	}
	return c
}

func (c *Controller) applyConfig() {
	c.th = protocol.DefaultThresholds()
	if c.fl.Config != nil {
		c.th = c.fl.Config.Thresholds.WithDefaults()
	}
}

func (c *Controller) store() {
	b, _ := json.Marshal(c.fl)
	if err := c.d.Flash.Store(b); err != nil {
		c.log.Error("flash store", "err", err)
	}
}

func (c *Controller) nextSeq() int64 {
	c.seq++
	if c.seq >= c.fl.SeqHW {
		c.fl.SeqHW = c.seq + seqBlock
		c.store()
	}
	return c.seq
}

func modeOf(di [8]bool) protocol.Mode {
	if di[hal.DIAuto] {
		return protocol.ModeAuto
	}
	return protocol.ModeManual
}

// Tick runs one loop iteration (call every TickPeriod).
func (c *Controller) Tick() {
	c.now = c.d.Clock.Now()
	c.readInputs()
	c.updateMode()
	c.checkSafety()
	if c.mode == protocol.ModeAuto {
		c.runFault()
		c.runJob()
		c.enforcePairs()
	}
	c.runSchedule() // also in Manual: a due job fails with manual_mode instead of starting later by surprise
	if c.mode == protocol.ModeAuto && c.fault == nil {
		c.runCirculation()
	}
	c.updateWarnings()
	if b8 := c.d.IO.B8(); b8[hal.B8Alarm] != (c.fault != nil) {
		c.d.IO.SetB8(hal.B8Alarm, c.fault != nil)
	}
	c.drainBuffer()
	c.maybeTelemetry()
	c.maybeStatus()
}

func (c *Controller) readInputs() {
	io := c.d.IO
	c.in.di = io.DI()
	c.in.ai = io.AI()
	c.in.p = c.bar(c.in.ai[hal.AIPress1])
	c.in.p2 = c.bar(c.in.ai[hal.AIPress2])
	probe, err := io.ReadProbe()
	c.in.probe, c.in.probeOK = probe, err == nil
	c.in.e8OK = io.E8Alive()
}

// bar converts a 4–20 mA transmitter to 0–10 bar; nil outside the healthy band.
func (c *Controller) bar(mA float64) *float64 {
	if mA < c.th.SensorLoMA || mA > c.th.SensorHiMA {
		return nil
	}
	v := (mA - 4) / 16 * 10
	if v < 0 {
		v = 0
	}
	return &v
}

func (c *Controller) updateMode() {
	m := modeOf(c.in.di)
	if m == c.mode {
		return
	}
	prev := c.mode
	c.mode = m
	c.event(protocol.EvModeChanged, "", protocol.ModeChangedData{Mode: m, Prev: prev})
	if m == protocol.ModeManual {
		// The selector hands the actuators to the cabinet switches; drop our outputs
		// so nothing stale is energized when it comes back to Auto.
		if c.job != nil {
			c.endJob(protocol.JobFailed, codeManualOvr)
		}
		c.relief = false
		for i := range 8 {
			if i != hal.B8Alarm {
				c.d.IO.SetB8(i, false)
			}
			_ = c.d.IO.SetE8(i, false)
		}
	}
}

// OnConnected is called after every (re)connect: publish retained status, start buffer replay.
func (c *Controller) OnConnected() {
	c.now = c.d.Clock.Now()
	c.publishStatus()
}

// RequestRelay is a software relay request (e.g. local HMI) in Auto mode; it
// goes through every interlock. ch is 1-based (R1..R8), like simapi.RelayReq.
// Returns *Reject when refused.
func (c *Controller) RequestRelay(b hal.Board, ch int, on bool) error {
	c.now = c.d.Clock.Now()
	switch {
	case c.mode != protocol.ModeAuto:
		return reject(protocol.ReasonManualMode)
	case c.fault != nil:
		return reject(protocol.ReasonFaultLatched)
	case ch < 1 || ch > 8:
		return reject(protocol.ReasonBadPayload)
	}
	idx := ch - 1
	if b == hal.BoardE8 {
		if idx >= hal.E8Pair1+5 { // spare
			return c.d.IO.SetE8(idx, on)
		}
		if c.job != nil {
			return reject(protocol.ReasonBusy)
		}
		if on {
			return c.setPair(ch, true) // refused outside DOSING
		}
		return c.d.IO.SetE8(idx, false)
	}
	switch {
	case idx < hal.B8Zone1+5:
		if !on {
			if err := c.zoneCloseGuard(ch); err != nil {
				return err // pump_running wins over busy: it is the interlock that matters
			}
		}
		if c.job != nil {
			return reject(protocol.ReasonBusy)
		}
		return c.setZone(ch, on)
	case idx == hal.B8Pump:
		if c.job != nil {
			return reject(protocol.ReasonBusy)
		}
		return c.setPump(on)
	case idx == hal.B8Alarm:
		return reject(protocol.ReasonInterlock) // owned by the fault logic
	default: // R8 spare
		c.d.IO.SetB8(idx, on)
		return nil
	}
}

// ResetFault is the cabinet reset button (same rules as the reset_fault cmd).
func (c *Controller) ResetFault() error {
	c.now = c.d.Clock.Now()
	if r := c.resetFault(); r != "" {
		return reject(r)
	}
	return nil
}

func (c *Controller) Snapshot() simapi.FWState {
	s := simapi.FWState{
		Mode: c.mode, State: c.state, ClaimState: c.fl.ClaimState, Fault: c.fault,
		ScheduleVersion: c.fl.ScheduleVersion, Config: c.fl.Config,
		Schedule: slices.Clone(c.fl.Schedule), Warnings: []string{}, BootReason: c.bootReason, Seq: c.seq,
		Readings: simapi.Readings{PressureBar: round(c.in.p, 3), Pressure2Bar: round(c.in.p2, 3)},
	}
	if c.in.probeOK {
		s.Readings.EC, s.Readings.PH, s.Readings.WaterTempC = round(&c.in.probe.EC, 3), round(&c.in.probe.PH, 3), round(&c.in.probe.TempC, 2)
	}
	if s.Schedule == nil {
		s.Schedule = []protocol.ScheduleJob{}
	}
	if c.fl.Config != nil {
		s.ConfigVersion = c.fl.Config.ConfigVersion
	}
	if j := c.job; j != nil {
		s.Job = &simapi.JobState{ScheduleJob: j.ScheduleJob, Step: j.step, StartedAt: protocol.T(j.startedAt), StepStartedAt: protocol.T(j.stepAt)}
	}
	for w := range c.warn {
		s.Warnings = append(s.Warnings, w)
	}
	sort.Strings(s.Warnings)
	return s
}

func (c *Controller) configVersion() int64 {
	if c.fl.Config == nil {
		return 0
	}
	return c.fl.Config.ConfigVersion
}

func (c *Controller) jobID() string {
	if c.job == nil {
		return ""
	}
	return c.job.JobID
}
