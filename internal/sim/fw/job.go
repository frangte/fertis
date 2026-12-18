package fw

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"ferti/internal/sim/hal"
	"ferti/pkg/protocol"
)

func secs(n int) time.Duration { return time.Duration(n) * time.Second }

// ---------- output guard: the only path to the actuator relays ----------

func (c *Controller) openZones() (n int, which int) {
	b8 := c.d.IO.B8()
	for i := range 5 {
		if b8[hal.B8Zone1+i] {
			n, which = n+1, i+1
		}
	}
	return n, which
}

// pumpRunning: commanded on, or the aux contact says the motor is turning.
func (c *Controller) pumpRunning() bool {
	return c.d.IO.B8()[hal.B8Pump] || c.in.di[hal.DIPumpAux]
}

// zoneCloseGuard: never close the outlet while the pump runs.
func (c *Controller) zoneCloseGuard(n int) error {
	if c.d.IO.B8()[hal.B8Zone1+n-1] && c.pumpRunning() {
		return reject(protocol.ReasonPumpRunning)
	}
	return nil
}

func (c *Controller) setZone(n int, on bool) error {
	if n < 1 || n > 5 {
		return reject(protocol.ReasonInvalidGreenhouse)
	}
	idx := hal.B8Zone1 + n - 1
	if on {
		if cnt, which := c.openZones(); cnt > 0 && which != n {
			return reject(protocol.ReasonInterlock) // one zone valve at a time
		}
		if !c.d.IO.B8()[idx] {
			c.zoneOnAt[n-1] = c.now
		}
	} else if err := c.zoneCloseGuard(n); err != nil {
		return err
	}
	c.d.IO.SetB8(idx, on)
	return nil
}

func (c *Controller) setPump(on bool) error {
	if on {
		cnt, which := c.openZones()
		if cnt != 1 || c.now.Sub(c.zoneOnAt[which-1]) < secs(c.th.TValveS) {
			return reject(protocol.ReasonInterlock) // pump needs exactly one outlet, open for t_valve
		}
	}
	c.d.IO.SetB8(hal.B8Pump, on)
	return nil
}

func (c *Controller) setPair(k int, on bool) error {
	if k < 1 || k > 5 {
		return reject(protocol.ReasonInvalidPair)
	}
	if on {
		if c.state != protocol.StateDosing {
			return reject(protocol.ReasonInterlock) // pairs only open in DOSING
		}
		e8 := c.d.IO.E8()
		for i := range 5 {
			if e8[hal.E8Pair1+i] && i != k-1 {
				return reject(protocol.ReasonInterlock) // one pair at a time
			}
		}
	}
	return c.d.IO.SetE8(hal.E8Pair1+k-1, on)
}

// enforcePairs keeps every pair off except the running job's pair in DOSING
// (retries while the E8 link is down).
func (c *Controller) enforcePairs() {
	keep := 0
	if c.job != nil && c.state == protocol.StateDosing {
		keep = c.job.DosingPair
	}
	e8 := c.d.IO.E8()
	for i := range 5 {
		if e8[hal.E8Pair1+i] && i+1 != keep {
			_ = c.d.IO.SetE8(hal.E8Pair1+i, false)
		}
	}
}

// ---------- precheck and job lifecycle ----------

func (c *Controller) safetyInput() bool {
	di := c.in.di
	return di[hal.DIThermal] || di[hal.DIEStop] || di[hal.DIPSwitch]
}

// precheck returns "" when job may start now, else a protocol.Reason*.
func (c *Controller) precheck(j protocol.ScheduleJob) string {
	switch {
	case c.fl.ClaimState != protocol.ClaimAssigned || c.fl.Config == nil:
		return protocol.ReasonNotAssigned
	case c.mode != protocol.ModeAuto:
		return protocol.ReasonManualMode
	case c.fault != nil:
		return protocol.ReasonFaultLatched
	case c.job != nil:
		return protocol.ReasonBusy
	case j.JobID == "" || j.PreS < 0 || j.FlushS < 0:
		return protocol.ReasonBadPayload
	case j.DosingPair == 0 && (j.DoseS != 0 || j.FlushS != 0 || j.PreS == 0): // plain water: pre_s is the watering time
		return protocol.ReasonBadPayload
	case j.DosingPair != 0 && j.DoseS <= 0:
		return protocol.ReasonBadPayload
	}
	gh := slices.IndexFunc(c.fl.Config.Greenhouses, func(g protocol.GreenhouseCfg) bool { return g.No == j.Greenhouse })
	switch {
	case j.Greenhouse < 1 || j.Greenhouse > c.d.Greenhouses || gh < 0:
		return protocol.ReasonInvalidGreenhouse
	case !c.fl.Config.Greenhouses[gh].Enabled:
		return protocol.ReasonGreenhouseDisabled
	}
	pr := slices.IndexFunc(c.fl.Config.DosingPairs, func(p protocol.DosingPairCfg) bool { return p.No == j.DosingPair })
	water := j.DosingPair == 0
	switch {
	case !water && (j.DosingPair < 1 || j.DosingPair > 5 || pr < 0):
		return protocol.ReasonInvalidPair
	case !water && !c.fl.Config.DosingPairs[pr].Enabled:
		return protocol.ReasonPairDisabled
	case c.safetyInput() || c.in.di[hal.DIPumpAux]:
		return protocol.ReasonSafetyInput
	case c.in.p == nil || !c.in.probeOK:
		return protocol.ReasonSensorFault
	case *c.in.p >= c.th.PIdleBar:
		return protocol.ReasonPressureNotIdle
	case !c.in.e8OK:
		return protocol.ReasonE8Offline
	}
	b8, e8 := c.d.IO.B8(), c.d.IO.E8()
	for i := range 5 {
		if b8[hal.B8Zone1+i] || e8[hal.E8Pair1+i] {
			return protocol.ReasonInterlock
		}
	}
	if b8[hal.B8Pump] {
		return protocol.ReasonInterlock
	}
	return ""
}

func (c *Controller) startJob(j protocol.ScheduleJob) {
	c.job = &job{ScheduleJob: j, startedAt: c.now, step: protocol.StateIdle}
	c.fl.ActiveJob = j.JobID
	if isCirc(j.JobID) {
		c.store() // never in Done: circulation ids are not in the schedule, so nothing would prune them
	} else {
		c.markDone(j.JobID) // also stores flash
	}
	c.lowSince = time.Time{}
	c.stepTo(protocol.StatePrecheck)
	c.stepTo(protocol.StateOpenZone)
}

func (c *Controller) stepTo(next protocol.State) {
	j := c.job
	prev := j.step
	j.step, j.stepAt = next, c.now
	c.state = next
	switch next {
	case protocol.StateOpenZone:
		if err := c.setZone(j.Greenhouse, true); err != nil {
			c.log.Error("open zone refused", "err", err) // precheck guarantees all zones closed
		}
	case protocol.StatePumpStart:
		if err := c.setPump(true); err != nil {
			c.log.Error("pump start refused", "err", err)
		}
	case protocol.StateDosing:
		if c.in.probeOK {
			ec := c.in.probe.EC
			j.ec0 = &ec
		}
		_ = c.setPair(j.DosingPair, true) // a failure is handled by dosingChecks on the next tick
	case protocol.StateFlush:
		_ = c.setPair(j.DosingPair, false)
	case protocol.StatePumpStop:
		_ = c.setPair(j.DosingPair, false)
		_ = c.setPump(false)
	}
	c.event(protocol.EvJobStep, j.JobID, protocol.JobStepData{Step: next, Prev: prev, Greenhouse: j.Greenhouse, DosingPair: j.DosingPair})
}

// e8Lost: RS485 to E8 gone while dosing → pair off (best effort), warn, FLUSH.
func (c *Controller) e8Lost() {
	_ = c.setPair(c.job.DosingPair, false)
	c.raiseWarning(protocol.AlarmRS485E8, "RS485 to E8 lost while dosing", nil)
	c.stepTo(protocol.StateFlush)
}

func (c *Controller) runJob() {
	j := c.job
	if j == nil || c.fault != nil {
		return
	}
	th := c.th
	if c.now.Sub(j.startedAt) > secs(j.PreS+j.DoseS+j.FlushS+th.TOverheadS) {
		c.enterFault(protocol.AlarmJobTimeout, "job exceeded its time ceiling", nil)
		return
	}
	el := c.now.Sub(j.stepAt)
	p := c.in.p
	switch j.step {
	case protocol.StateOpenZone:
		if el >= secs(th.TValveS) {
			c.stepTo(protocol.StatePumpStart)
		}
	case protocol.StatePumpStart:
		if c.in.di[hal.DIPumpAux] && p != nil && *p >= th.PMinBar {
			c.stepTo(protocol.StatePreWater)
		} else if el >= secs(th.TRiseS) {
			c.enterFault(protocol.AlarmNoPressureRise, "no pressure within t_rise", p)
		}
	case protocol.StatePreWater, protocol.StateDosing, protocol.StateFlush:
		if p != nil && *p < th.PMinBar {
			if c.lowSince.IsZero() {
				c.lowSince = c.now
			}
			if c.now.Sub(c.lowSince) > secs(th.TLowS) {
				c.enterFault(protocol.AlarmLowPressure, "pressure below p_min while running", p)
				return
			}
		} else {
			c.lowSince = time.Time{}
		}
		switch j.step {
		case protocol.StatePreWater:
			if el >= secs(j.PreS) && j.DosingPair == 0 {
				c.stepTo(protocol.StatePumpStop) // plain water never opens a pair
			} else if el >= secs(j.PreS) {
				c.stepTo(protocol.StateDosing)
			}
		case protocol.StateDosing:
			c.dosingChecks(el)
		case protocol.StateFlush:
			if el >= secs(j.FlushS) {
				c.stepTo(protocol.StatePumpStop)
			}
		}
	case protocol.StatePumpStop:
		if (p != nil && *p < th.PIdleBar) || el >= secs(th.TStopS) {
			c.stepTo(protocol.StateCloseZone)
		}
	case protocol.StateCloseZone:
		if c.setZone(j.Greenhouse, false) == nil {
			res := protocol.JobDone
			if j.cancelled {
				res = protocol.JobCancelled
			}
			c.endJob(res, "")
		}
	}
}

func (c *Controller) dosingChecks(el time.Duration) {
	j := c.job
	if !c.in.e8OK {
		c.e8Lost()
		return
	}
	if !c.d.IO.E8()[hal.E8Pair1+j.DosingPair-1] {
		if err := c.setPair(j.DosingPair, true); err != nil && !c.d.IO.E8Alive() {
			c.e8Lost()
			return
		}
	}
	if c.in.probeOK {
		ec, ph := c.in.probe.EC, c.in.probe.PH
		if j.ec0 == nil {
			j.ec0 = &ec
		}
		if c.outOfRange(ec, j.ECMin, j.ECMax, &j.ecOutSince, protocol.AlarmECOutOfRange, "EC") ||
			c.outOfRange(ph, j.PHMin, j.PHMax, &j.phOutSince, protocol.AlarmPHOutOfRange, "pH") {
			if j.StopOnEC {
				c.stepTo(protocol.StateFlush)
				return
			}
		}
		if !j.riseDone && el >= secs(c.th.TECRiseS) {
			j.riseDone = true
			if rise := ec - *j.ec0; rise < c.th.ECRiseMin {
				c.raiseWarning(protocol.AlarmECNoRise, "EC did not rise: tank empty or filter clogged?", &rise)
			}
		}
	}
	if el >= secs(j.DoseS) {
		c.stepTo(protocol.StateFlush)
	}
}

// outOfRange raises the warning once the value has been outside [lo, hi] for
// t_ec and reports true at that moment (to trigger stop_on_ec).
func (c *Controller) outOfRange(v float64, lo, hi *float64, since *time.Time, code, what string) bool {
	if (lo == nil || v >= *lo) && (hi == nil || v <= *hi) {
		*since = time.Time{}
		c.clearWarning(code)
		return false
	}
	if since.IsZero() {
		*since = c.now
	}
	if c.now.Sub(*since) >= secs(c.th.TECS) && !c.warn[code] {
		c.raiseWarning(code, what+" outside recipe range", &v)
		return true
	}
	return false
}

func (c *Controller) endJob(res protocol.JobResult, code string) {
	j := c.job
	c.event(protocol.EvJobDone, j.JobID, protocol.JobDoneData{Result: res, FaultCode: code, StartedAt: protocol.TP(j.startedAt), EndedAt: protocol.T(c.now)})
	if isCirc(j.JobID) {
		c.circDone[j.Greenhouse-1] = c.now
		if j.cancelled {
			c.holdCirc() // a manual stop pauses circulation, so run_now can get the rig
		}
	}
	c.job = nil
	c.fl.ActiveJob = ""
	c.store()
	for _, w := range []string{protocol.AlarmECOutOfRange, protocol.AlarmPHOutOfRange, protocol.AlarmECNoRise} {
		c.clearWarning(w)
	}
	if c.fault == nil {
		c.state = protocol.StateIdle
	}
}

func (c *Controller) stop(jobID string) string {
	j := c.job
	if j == nil || (jobID != "" && jobID != j.JobID) {
		return protocol.ReasonNoJob
	}
	j.cancelled = true
	switch j.step {
	case protocol.StatePrecheck, protocol.StateOpenZone:
		c.stepTo(protocol.StateCloseZone)
	case protocol.StatePumpStart, protocol.StatePreWater, protocol.StateDosing, protocol.StateFlush:
		c.stepTo(protocol.StatePumpStop)
	}
	return ""
}

// ---------- faults ----------

// checkSafety runs the interlocks that apply in any state.
func (c *Controller) checkSafety() {
	if c.fault != nil {
		return
	}
	di, th := c.in.di, c.th
	switch {
	case di[hal.DIEStop]:
		c.enterFault(protocol.AlarmEStop, "e-stop pressed", nil)
		return
	case di[hal.DIPSwitch]:
		c.enterFault(protocol.AlarmPressureSwitch, "mechanical pressure switch tripped", c.in.p)
		return
	case di[hal.DIThermal]:
		c.enterFault(protocol.AlarmThermal, "pump thermal relay tripped", nil)
		return
	}
	if p := c.in.p; p != nil && *p > th.PTripBar {
		if c.overSince.IsZero() {
			c.overSince = c.now
		}
		if c.now.Sub(c.overSince) >= time.Duration(th.TTripMS)*time.Millisecond {
			c.enterFault(protocol.AlarmOverpressure, "pressure above p_trip", p)
			return
		}
	} else {
		c.overSince = time.Time{}
	}
	if c.mode == protocol.ModeAuto && c.d.IO.B8()[hal.B8Pump] != di[hal.DIPumpAux] {
		if c.mismatchSince.IsZero() {
			c.mismatchSince = c.now
		}
		if c.now.Sub(c.mismatchSince) > time.Duration(th.TMismatchMS)*time.Millisecond {
			c.enterFault(protocol.AlarmContactor, "R6 command and contactor feedback disagree", nil)
			return
		}
	} else {
		c.mismatchSince = time.Time{}
	}
	pumpPhase := c.d.IO.B8()[hal.B8Pump]
	if j := c.job; j != nil && j.step != protocol.StatePrecheck && j.step != protocol.StateOpenZone {
		pumpPhase = true
	}
	if c.in.p == nil && pumpPhase {
		c.enterFault(protocol.AlarmPressureSensor, fmt.Sprintf("pressure transmitter %.1f mA", c.in.ai[hal.AIPress1]), nil)
	}
}

// enterFault: pump off now, pairs off, keep the zone open to relieve
// pressure, alarm lamp on, latch.
func (c *Controller) enterFault(code, msg string, value *float64) {
	c.d.IO.SetB8(hal.B8Pump, false)
	for i := range 5 {
		_ = c.d.IO.SetE8(hal.E8Pair1+i, false)
	}
	c.d.IO.SetB8(hal.B8Alarm, true)
	c.fault = &protocol.Fault{Code: code, Message: msg, Since: protocol.T(c.now), JobID: c.jobID()}
	c.relief, c.reliefAt = true, c.now
	c.alarm(code, true, msg, c.jobID(), round(value, 2))
	if j := c.job; j != nil {
		prev := j.step
		j.step = protocol.StateFault
		c.event(protocol.EvJobStep, j.JobID, protocol.JobStepData{Step: protocol.StateFault, Prev: prev, Greenhouse: j.Greenhouse, DosingPair: j.DosingPair})
		c.endJob(protocol.JobFailed, code)
	}
	c.state = protocol.StateFault
}

// runFault closes the relief zone after t_relief, and only once the pump has
// really stopped (a welded contactor keeps the outlet open: safer).
func (c *Controller) runFault() {
	if !c.relief || c.now.Sub(c.reliefAt) < secs(c.th.TReliefS) {
		return
	}
	done := true
	for n := 1; n <= 5; n++ {
		if c.setZone(n, false) != nil {
			done = false
		}
	}
	c.relief = !done
}

func (c *Controller) resetFault() string {
	di := c.in.di
	switch {
	case c.fault == nil:
		return protocol.ReasonNoFault
	case c.safetyInput() || (di[hal.DIPumpAux] && !c.d.IO.B8()[hal.B8Pump]):
		return protocol.ReasonSafetyInput
	case c.in.p == nil:
		return protocol.ReasonSensorFault
	case *c.in.p > c.th.PTripBar:
		return protocol.ReasonPressureNotIdle
	case c.relief:
		return reasonReliefInProgress
	}
	code := c.fault.Code
	c.fault = nil
	c.state = protocol.StateIdle
	c.overSince, c.mismatchSince = time.Time{}, time.Time{}
	c.d.IO.SetB8(hal.B8Alarm, false)
	c.event(protocol.EvAlarmCleared, "", protocol.AlarmClearedData{Code: code})
	return ""
}

// ---------- warnings (not latched) ----------

func (c *Controller) updateWarnings() {
	c.cond(!c.in.probeOK, protocol.AlarmProbe, "EC/pH probe not responding")
	c.cond(!c.in.e8OK, protocol.AlarmRS485E8, "RS485 to E8 lost")
	sensorWarn := c.in.p == nil && (c.fault == nil || c.fault.Code != protocol.AlarmPressureSensor)
	c.cond(sensorWarn, protocol.AlarmPressureSensor, "pressure transmitter out of range")
	low := ""
	for i, di := range []int{hal.DIFloat6, hal.DIFloat7} {
		if c.in.di[di] {
			low += fmt.Sprintf("DI%d tank %d low; ", 6+i, c.floatTank(6+i))
		}
	}
	c.cond(low != "", protocol.AlarmTankLow, low)
}

func (c *Controller) cond(active bool, code, msg string) {
	if active {
		c.raiseWarning(code, msg, nil)
	} else {
		c.clearWarning(code)
	}
}

func (c *Controller) floatTank(di int) int {
	if c.fl.Config == nil {
		return 0
	}
	return c.fl.Config.Floats[fmt.Sprintf("DI%d", di)]
}

// ---------- schedule runner (device clock) ----------

func (c *Controller) isDone(id string) bool { return slices.Contains(c.fl.Done, id) }

func (c *Controller) markDone(id string) {
	if !c.isDone(id) {
		c.fl.Done = append(c.fl.Done, id)
	}
	c.store()
}

// Reasons not yet in pkg/protocol (the orchestrator adds the constants).
const (
	reasonLateStart        = protocol.ReasonLateStart
	reasonReliefInProgress = protocol.ReasonReliefInProgress
)

// terminal reasons fail a due job at once; others are retried until start_at + startGrace.
var transient = map[string]bool{protocol.ReasonBusy: true, protocol.ReasonPressureNotIdle: true, protocol.ReasonInterlock: true}

func (c *Controller) runSchedule() {
	if c.fl.ClaimState != protocol.ClaimAssigned {
		return
	}
	for _, j := range c.fl.Schedule {
		if c.isDone(j.JobID) || j.StartAt == nil || c.dueAt(j).After(c.now) {
			continue
		}
		at := j.StartAt.Time
		if at.Before(c.bootAt) { // came due while unpowered: never start a pump unexpectedly after boot
			c.markDone(j.JobID)
			continue
		}
		if c.now.Sub(at) > startGrace { // never start late, even after a tick gap or clock jump (host sleep)
			c.markDone(j.JobID)
			c.event(protocol.EvJobDone, j.JobID, protocol.JobDoneData{Result: protocol.JobFailed, FaultCode: reasonLateStart, EndedAt: protocol.T(c.now)})
			continue
		}
		reason := c.precheck(j)
		if reason == "" {
			c.startJob(j)
			return
		}
		if !transient[reason] {
			c.markDone(j.JobID)
			c.event(protocol.EvJobDone, j.JobID, protocol.JobDoneData{Result: protocol.JobFailed, FaultCode: reason, EndedAt: protocol.T(c.now)})
		}
	}
}

// ---------- circulation (device-side cycle) ----------

func isCirc(id string) bool { return strings.HasPrefix(id, protocol.CircJobPrefix) }

// holdCirc makes every greenhouse wait its rest_s from now.
func (c *Controller) holdCirc() {
	for i := range c.circDone {
		c.circDone[i] = c.now
	}
}

// runCirculation starts the circulation recipe on the next due greenhouse while idle.
// A greenhouse is due when it is in its window and its rest_s (its own or the
// cluster's) has passed since its last run ended, boot, or a manual stop.
func (c *Controller) runCirculation() {
	cfg := c.fl.Config
	if c.job != nil || cfg == nil || !cfg.Circulation.Enabled || cfg.Circulation.Job == nil {
		return
	}
	ci := cfg.Circulation
	run := secs(ci.Job.PreS + ci.Job.DoseS + ci.Job.FlushS + c.th.TOverheadS)
	if c.scheduleDueBy(c.now.Add(run)) {
		return
	}
	n := len(cfg.Greenhouses)
	for k := range n {
		i := (c.circNext + k) % n
		g := cfg.Greenhouses[i]
		if !g.Enabled || g.No < 1 || g.No > c.d.Greenhouses {
			continue
		}
		if w, on := ci.For(g.No); !on || !w.InWindow(c.now) || c.now.Sub(c.circDone[g.No-1]) < secs(w.RestS) {
			continue
		}
		j := *ci.Job
		j.JobID, j.StartAt, j.Greenhouse = fmt.Sprintf("%sg%d-%s", protocol.CircJobPrefix, g.No, c.now.UTC().Format("20060102-150405")), nil, g.No
		// shortcut: a lasting reason (pair disabled, sensor fault) stalls circulation silently
		// beyond the sensor warnings; raise a circulation alarm if farms miss it.
		if c.precheck(j) != "" {
			return // retried next tick
		}
		c.circNext = i + 1
		c.startJob(j)
		return
	}
}

// scheduleDueBy: a scheduled job not yet run starts at or before t.
func (c *Controller) scheduleDueBy(t time.Time) bool {
	return slices.ContainsFunc(c.fl.Schedule, func(j protocol.ScheduleJob) bool {
		return j.StartAt != nil && !c.dueAt(j).After(t) && !c.isDone(j.JobID)
	})
}

// dueAt: a job may start at earliest_at when the pump frees up early (jobs start in list
// order, so greenhouses of one run follow each other as each really ends). One whose
// earliest_at came while unpowered keeps its start_at, like the boot rule in runSchedule.
func (c *Controller) dueAt(j protocol.ScheduleJob) time.Time {
	if e := j.EarliestAt; e != nil && e.Before(j.StartAt.Time) && !e.Before(c.bootAt) {
		return e.Time
	}
	return j.StartAt.Time
}
