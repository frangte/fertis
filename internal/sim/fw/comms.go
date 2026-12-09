package fw

import (
	"encoding/json"
	"math"
	"slices"

	"ferti/internal/sim/hal"
	"ferti/pkg/protocol"
)

// sdLine is one buffered message on the SD card.
type sdLine struct {
	Topic   string          `json:"t"` // topic suffix
	Seq     int64           `json:"s"`
	Payload json.RawMessage `json:"p"`
}

// send publishes a device→server message, or queues it on the SD card when the
// link is down or older messages are still waiting (keeps seq order).
// live and buffered are the same message without/with replayed:true.
func (c *Controller) send(suffix string, qos byte, seq int64, live, buffered []byte) {
	connected := c.d.Link.Connected()
	if connected && c.d.SD.Len() == 0 && c.d.Link.Publish(protocol.Topic(c.d.DeviceID, suffix), qos, false, live) {
		return
	}
	payload := buffered
	if connected {
		payload = live // only waiting behind the buffer, not an offline message
	}
	line, _ := json.Marshal(sdLine{Topic: suffix, Seq: seq, Payload: payload})
	if err := c.d.SD.Append(line); err != nil {
		c.log.Error("sd append: message lost", "err", err, "seq", seq)
	}
}

func (c *Controller) event(typ, jobID string, data any) {
	e := protocol.NewEvent(typ, jobID, data)
	e.Seq, e.TS = c.nextSeq(), protocol.T(c.now)
	live, _ := json.Marshal(e)
	e.Replayed = true
	buf, _ := json.Marshal(e)
	c.send(protocol.TopicEvent, 1, e.Seq, live, buf)
}

func (c *Controller) alarm(code string, latched bool, msg, jobID string, value *float64) {
	c.event(protocol.EvAlarmRaised, jobID, protocol.AlarmData{Code: code, Severity: protocol.DefaultSeverity[code], Latched: latched, Message: msg, Value: value})
}

func (c *Controller) raiseWarning(code, msg string, value *float64) {
	if c.warn[code] {
		return
	}
	c.warn[code] = true
	c.alarm(code, false, msg, c.jobID(), value)
}

func (c *Controller) clearWarning(code string) {
	if !c.warn[code] {
		return
	}
	delete(c.warn, code)
	c.event(protocol.EvAlarmCleared, "", protocol.AlarmClearedData{Code: code})
}

func (c *Controller) ack(cmdID string, reason string) {
	a := protocol.Ack{Seq: c.nextSeq(), CmdID: cmdID, OK: reason == "", Reason: reason, DeviceTS: protocol.T(c.now)}
	b, _ := json.Marshal(a)
	c.send(protocol.TopicCmdAck, 1, a.Seq, b, b)
}

// drainBuffer replays SD lines in order (QoS1) while connected.
func (c *Controller) drainBuffer() {
	if !c.d.Link.Connected() || c.d.SD.Len() == 0 {
		return
	}
	lines, err := c.d.SD.Peek(replayBatch)
	if err != nil {
		c.log.Error("sd peek", "err", err)
		return
	}
	n := 0
	for _, raw := range lines {
		var l sdLine
		if err := json.Unmarshal(raw, &l); err == nil {
			if !c.d.Link.Publish(protocol.Topic(c.d.DeviceID, l.Topic), 1, false, l.Payload) {
				break
			}
			if c.replay.count == 0 {
				c.replay.first = l.Seq
			}
			c.replay.last = l.Seq
			c.replay.count++
		} else {
			c.log.Error("sd line corrupt, dropped", "err", err)
		}
		n++
	}
	if err := c.d.SD.Drop(n); err != nil {
		c.log.Error("sd drop", "err", err)
	}
	if c.d.SD.Len() == 0 && c.replay.count > 0 {
		r := c.replay
		c.replay.count = 0
		c.event(protocol.EvBufferReplayed, "", protocol.BufferReplayedData{Count: r.count, FirstSeq: r.first, LastSeq: r.last})
	}
}

func (c *Controller) running() bool {
	return c.job != nil || c.d.IO.B8()[hal.B8Pump]
}

func (c *Controller) buildTelemetry() protocol.Telemetry {
	t := protocol.Telemetry{
		Mode: c.mode, State: c.state, JobID: c.jobID(),
		PressureBar: round(c.in.p, 2), Pressure2Bar: round(c.in.p2, 2),
		B8Relays: protocol.Bits(c.d.IO.B8()), E8Relays: protocol.Bits(c.d.IO.E8()), DI: protocol.Bits(c.in.di),
		RS485: protocol.RS485{E8: c.in.e8OK, Probe: c.in.probeOK},
	}
	for i, v := range c.in.ai {
		t.AImA[i] = math.Round(v*100) / 100
	}
	if c.in.probeOK {
		t.EC, t.PH, t.WaterTempC = round(&c.in.probe.EC, 2), round(&c.in.probe.PH, 2), round(&c.in.probe.TempC, 1)
	}
	return t
}

// maybeTelemetry: periodic, or immediately on IO/state change or a reading past
// its deadband; never closer than TelemetryMinGap.
func (c *Controller) maybeTelemetry() {
	t := c.buildTelemetry()
	last := c.lastTel
	if last != nil {
		since := c.now.Sub(last.at)
		if since < protocol.TelemetryMinGap {
			return
		}
		tc := c.telemetryCfg()
		period := tc.IdleMS
		if c.running() {
			period = tc.RunningMS
		}
		if since.Milliseconds() < int64(period) && !changed(last.t, t) {
			return
		}
	}
	t.Seq, t.TS = c.nextSeq(), protocol.T(c.now)
	c.lastTel = &sentTel{t: t, at: c.now}
	live, _ := json.Marshal(t)
	t.Replayed = true
	buf, _ := json.Marshal(t)
	c.send(protocol.TopicTelemetry, 0, t.Seq, live, buf)
}

func (c *Controller) telemetryCfg() protocol.TelemetryCfg {
	tc := protocol.TelemetryCfg{RunningMS: defRunningMS, IdleMS: defIdleMS}
	if c.fl.Config != nil {
		if c.fl.Config.Telemetry.RunningMS > 0 {
			tc.RunningMS = c.fl.Config.Telemetry.RunningMS
		}
		if c.fl.Config.Telemetry.IdleMS > 0 {
			tc.IdleMS = c.fl.Config.Telemetry.IdleMS
		}
	}
	return tc
}

func changed(a, b protocol.Telemetry) bool {
	return a.B8Relays != b.B8Relays || a.E8Relays != b.E8Relays || a.DI != b.DI ||
		a.State != b.State || a.Mode != b.Mode || a.JobID != b.JobID || a.RS485 != b.RS485 ||
		moved(a.PressureBar, b.PressureBar, protocol.DeadbandPressure) ||
		moved(a.EC, b.EC, protocol.DeadbandEC) || moved(a.PH, b.PH, protocol.DeadbandPH)
}

func moved(a, b *float64, band float64) bool {
	if (a == nil) != (b == nil) {
		return true
	}
	return a != nil && math.Abs(*a-*b) >= band-1e-9
}

func round(v *float64, d int) *float64 {
	if v == nil {
		return nil
	}
	m := math.Pow10(d)
	r := math.Round(*v*m) / m
	return &r
}

func (c *Controller) statusKey() statusKey {
	k := statusKey{mode: c.mode, state: c.state, job: c.jobID(), claim: string(c.fl.ClaimState), cfgV: c.configVersion(), schV: c.fl.ScheduleVersion}
	if c.fault != nil {
		k.fault = c.fault.Code
	}
	return k
}

func (c *Controller) maybeStatus() {
	if !c.d.Link.Connected() {
		return
	}
	if c.statusKey() != c.lastStatus || c.now.Sub(c.statusAt) >= statusEvery {
		c.publishStatus()
	}
}

// publishStatus sends the retained status directly (never buffered: it is a snapshot).
func (c *Controller) publishStatus() {
	if !c.d.Link.Connected() {
		return
	}
	s := protocol.Status{
		Seq: c.nextSeq(), TS: protocol.TP(c.now), Online: true, FWVersion: c.d.FWVersion, Model: c.d.Model,
		Mode: c.mode, State: c.state, JobID: c.jobID(), ClaimState: c.fl.ClaimState, Fault: c.fault,
		ConfigVersion: c.configVersion(), ScheduleVersion: c.fl.ScheduleVersion, BufferLen: c.d.SD.Len(),
	}
	b, _ := json.Marshal(s)
	if c.d.Link.Publish(protocol.Topic(c.d.DeviceID, protocol.TopicStatus), 1, true, b) {
		c.lastStatus, c.statusAt = c.statusKey(), c.now
	}
}

// OnMessage handles a message on ferti/{id}/cmd; it always publishes an ack.
func (c *Controller) OnMessage(topic string, payload []byte) {
	c.now = c.d.Clock.Now()
	if topic != protocol.Topic(c.d.DeviceID, protocol.TopicCmd) {
		return
	}
	var cmd protocol.Cmd
	if err := json.Unmarshal(payload, &cmd); err != nil {
		var id struct {
			CmdID string `json:"cmd_id"`
		}
		_ = json.Unmarshal(payload, &id)
		c.ack(id.CmdID, protocol.ReasonBadPayload)
		return
	}
	c.ack(cmd.CmdID, c.handle(cmd))
}

func (c *Controller) handle(cmd protocol.Cmd) string {
	switch cmd.Type {
	case protocol.CmdPing:
		return ""
	case protocol.CmdSetConfig:
		return c.setConfig(cmd.DeviceConfig)
	case protocol.CmdSyncSchedule:
		return c.syncSchedule(cmd)
	case protocol.CmdRunNow:
		if cmd.Job == nil {
			return protocol.ReasonBadPayload
		}
		if r := c.precheck(*cmd.Job); r != "" {
			return r
		}
		c.startJob(*cmd.Job)
		return ""
	case protocol.CmdStop:
		return c.stop(cmd.JobID)
	case protocol.CmdResetFault:
		return c.resetFault()
	}
	return protocol.ReasonUnknownCmd
}

func (c *Controller) setConfig(cfg *protocol.DeviceConfig) string {
	if cfg == nil {
		return protocol.ReasonBadPayload
	}
	switch held := c.configVersion(); {
	case cfg.ConfigVersion == held && c.fl.Config != nil:
		return "" // resend of what we hold
	case cfg.ConfigVersion <= held:
		return protocol.ReasonStaleVersion
	}
	cp := *cfg
	cp.Greenhouses = slices.Clone(cfg.Greenhouses)
	cp.DosingPairs = slices.Clone(cfg.DosingPairs)
	c.fl.Config = &cp
	c.fl.ClaimState = protocol.ClaimAssigned
	c.applyConfig()
	c.store()
	return ""
}

func (c *Controller) syncSchedule(cmd protocol.Cmd) string {
	if c.fl.ClaimState != protocol.ClaimAssigned {
		return protocol.ReasonNotAssigned
	}
	switch {
	case cmd.ScheduleVersion == c.fl.ScheduleVersion && cmd.ScheduleVersion > 0:
		return ""
	case cmd.ScheduleVersion <= c.fl.ScheduleVersion:
		return protocol.ReasonStaleVersion
	}
	for _, j := range cmd.Jobs {
		if j.JobID == "" || j.StartAt == nil {
			return protocol.ReasonBadPayload
		}
	}
	c.fl.ScheduleVersion = cmd.ScheduleVersion
	c.fl.Schedule = slices.Clone(cmd.Jobs)
	// Forget done-markers of jobs no longer scheduled (keep the running one).
	c.fl.Done = slices.DeleteFunc(c.fl.Done, func(id string) bool {
		return id != c.jobID() && !slices.ContainsFunc(c.fl.Schedule, func(j protocol.ScheduleJob) bool { return j.JobID == id })
	})
	c.store()
	return ""
}
