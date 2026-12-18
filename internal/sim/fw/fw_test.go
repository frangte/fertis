package fw

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"ferti/internal/sim/hal"
	"ferti/pkg/protocol"
)

// Every step of the happy path, with the outputs expected in that step.
func TestStateMachineSteps(t *testing.T) {
	r := newRig(t)
	if a := r.runNow(mkJob("j1", 2, 3, 5, 10, 5)); !a.OK {
		t.Fatalf("run_now: %+v", a)
	}
	zone, pump, pair := hal.B8Zone1+1, hal.B8Pump, hal.E8Pair1+2
	steps := []struct {
		s                protocol.State
		zone, pump, pair bool
	}{
		{protocol.StateOpenZone, true, false, false},
		{protocol.StatePumpStart, true, true, false},
		{protocol.StatePreWater, true, true, false},
		{protocol.StateDosing, true, true, true},
		{protocol.StateFlush, true, true, false},
		{protocol.StatePumpStop, true, false, false},
	}
	for _, st := range steps {
		t.Run(string(st.s), func(t *testing.T) {
			r.untilState(st.s, 20*time.Second)
			if r.io.b8[zone] != st.zone || r.io.b8[pump] != st.pump || r.io.e8[pair] != st.pair {
				t.Fatalf("outputs zone=%v pump=%v pair=%v", r.io.b8[zone], r.io.b8[pump], r.io.e8[pair])
			}
		})
	}
	t.Run("CLOSE_ZONE→done", func(t *testing.T) {
		r.until(func() bool { return r.c.job == nil }, 15*time.Second, "job end")
		if r.io.b8[zone] || r.c.state != protocol.StateIdle {
			t.Fatalf("zone still open or state %s", r.c.state)
		}
		if d := r.lastJobDone(); d.Result != protocol.JobDone {
			t.Fatalf("%+v", d)
		}
	})
	t.Run("job_step events", func(t *testing.T) {
		var got []protocol.State
		for _, e := range r.events(protocol.EvJobStep) {
			var d protocol.JobStepData
			_ = json.Unmarshal(e.Data, &d)
			got = append(got, d.Step)
		}
		if !slices.Equal(got, protocol.JobSteps) {
			t.Fatalf("steps %v", got)
		}
	})
}

// Plain water (pair 0): pump runs pre_s, no pair ever opens, no DOSING/FLUSH.
func TestPlainWaterJob(t *testing.T) {
	r := newRig(t)
	if a := r.runNow(mkJob("w1", 2, 0, 10, 0, 0)); !a.OK {
		t.Fatalf("run_now: %+v", a)
	}
	r.until(func() bool {
		if slices.Contains(r.io.e8[hal.E8Pair1:hal.E8Pair1+5], true) {
			t.Fatal("a dosing pair opened")
		}
		return r.c.job == nil
	}, 60*time.Second, "job end")
	if d := r.lastJobDone(); d.Result != protocol.JobDone {
		t.Fatalf("%+v", d)
	}
	var got []protocol.State
	for _, e := range r.events(protocol.EvJobStep) {
		var d protocol.JobStepData
		_ = json.Unmarshal(e.Data, &d)
		got = append(got, d.Step)
	}
	want := []protocol.State{protocol.StatePrecheck, protocol.StateOpenZone, protocol.StatePumpStart, protocol.StatePreWater, protocol.StatePumpStop, protocol.StateCloseZone}
	if !slices.Equal(got, want) {
		t.Fatalf("steps %v", got)
	}
}

func TestPrecheckRejects(t *testing.T) {
	r := newRig(t)
	cases := []struct {
		j    protocol.ScheduleJob
		want string
	}{
		{mkJob("a", 6, 1, 1, 1, 1), protocol.ReasonInvalidGreenhouse},
		{mkJob("b", 1, 6, 1, 1, 1), protocol.ReasonInvalidPair},
		{mkJob("c", 1, 1, 1, 0, 1), protocol.ReasonBadPayload},
		{mkJob("c2", 1, 0, 1, 1, 0), protocol.ReasonBadPayload}, // plain water with a dose
		{mkJob("c3", 1, 0, 0, 0, 0), protocol.ReasonBadPayload}, // plain water with no watering time
	}
	for _, tc := range cases {
		if a := r.runNow(tc.j); a.OK || a.Reason != tc.want {
			t.Errorf("%s: %+v want %s", tc.j.JobID, a, tc.want)
		}
	}
	cfg := testConfig(2)
	cfg.Greenhouses[1].Enabled = false
	cfg.DosingPairs[2].Enabled = false
	r.cmd(protocol.Cmd{Type: protocol.CmdSetConfig, DeviceConfig: cfg})
	if a := r.runNow(mkJob("d", 2, 1, 1, 1, 1)); a.Reason != protocol.ReasonGreenhouseDisabled {
		t.Errorf("%+v", a)
	}
	if a := r.runNow(mkJob("e", 1, 3, 1, 1, 1)); a.Reason != protocol.ReasonPairDisabled {
		t.Errorf("%+v", a)
	}
	r.pressure = func() float64 { return 0.5 }
	r.tick(50 * time.Millisecond)
	if a := r.runNow(mkJob("f", 1, 1, 1, 1, 1)); a.Reason != protocol.ReasonPressureNotIdle {
		t.Errorf("%+v", a)
	}
}

func TestSetConfigVersions(t *testing.T) {
	r := newRig(t) // holds v1
	if a := r.cmd(protocol.Cmd{Type: protocol.CmdSetConfig, DeviceConfig: testConfig(1)}); !a.OK {
		t.Fatalf("equal version must ack ok: %+v", a)
	}
	if a := r.cmd(protocol.Cmd{Type: protocol.CmdSetConfig, DeviceConfig: testConfig(0)}); a.OK || a.Reason != protocol.ReasonStaleVersion {
		t.Fatalf("older: %+v", a)
	}
	if a := r.cmd(protocol.Cmd{Type: protocol.CmdSetConfig}); a.Reason != protocol.ReasonBadPayload {
		t.Fatalf("missing config: %+v", a)
	}
	if a := r.cmd(protocol.Cmd{Type: "warp"}); a.Reason != protocol.ReasonUnknownCmd {
		t.Fatalf("unknown: %+v", a)
	}
	if a := r.cmd(protocol.Cmd{Type: protocol.CmdPing}); !a.OK {
		t.Fatalf("ping: %+v", a)
	}
	// persisted
	r.boot(protocol.BootPowerOn)
	if r.c.configVersion() != 1 || r.c.fl.ClaimState != protocol.ClaimAssigned {
		t.Fatal("config not persisted")
	}
}

func TestPendingDeviceRejectsWork(t *testing.T) {
	r := &rig{t: t, clk: &fakeClock{t0}, io: &fakeIO{}, link: &fakeLink{up: true}, fl: &memFlash{}, sd: &memSD{}}
	r.io.di[hal.DIAuto] = true
	r.io.ai[hal.AIPress1] = mA(0)
	r.boot(protocol.BootPowerOn)
	r.c.OnConnected()
	var st protocol.Status
	_ = json.Unmarshal(r.link.msgs[len(r.link.msgs)-1].Payload, &st)
	if st.ClaimState != protocol.ClaimPending || !r.link.msgs[len(r.link.msgs)-1].Retained {
		t.Fatalf("status %+v", st)
	}
	if a := r.cmd(protocol.Cmd{Type: protocol.CmdSyncSchedule, ScheduleVersion: 1}); a.Reason != protocol.ReasonNotAssigned {
		t.Fatalf("%+v", a)
	}
	if a := r.runNow(mkJob("j", 1, 1, 1, 1, 1)); a.Reason != protocol.ReasonNotAssigned {
		t.Fatalf("%+v", a)
	}
}

func TestSyncScheduleVersions(t *testing.T) {
	r := newRig(t)
	at := protocol.TP(t0.Add(time.Hour))
	j := mkJob("j1", 1, 1, 1, 1, 1)
	j.StartAt = at
	if a := r.cmd(protocol.Cmd{Type: protocol.CmdSyncSchedule, ScheduleVersion: 5, Jobs: []protocol.ScheduleJob{j}}); !a.OK {
		t.Fatalf("%+v", a)
	}
	if a := r.cmd(protocol.Cmd{Type: protocol.CmdSyncSchedule, ScheduleVersion: 5, Jobs: nil}); !a.OK || len(r.c.fl.Schedule) != 1 {
		t.Fatalf("equal version must not replace: %+v", a)
	}
	if a := r.cmd(protocol.Cmd{Type: protocol.CmdSyncSchedule, ScheduleVersion: 4}); a.Reason != protocol.ReasonStaleVersion {
		t.Fatalf("%+v", a)
	}
}

func TestScheduleRunner(t *testing.T) {
	r := newRig(t)
	due := mkJob("j-sched", 1, 1, 1, 2, 1)
	due.StartAt = protocol.TP(r.clk.t.Add(10 * time.Second))
	past := mkJob("j-past", 2, 1, 1, 2, 1)
	past.StartAt = protocol.TP(t0.Add(-time.Minute)) // came due before boot
	r.cmd(protocol.Cmd{Type: protocol.CmdSyncSchedule, ScheduleVersion: 1, Jobs: []protocol.ScheduleJob{past, due}})
	r.tick(9 * time.Second)
	if r.c.job != nil {
		t.Fatalf("started early or started the past job: %s", r.c.job.JobID)
	}
	r.tick(1100 * time.Millisecond)
	if r.c.job == nil || r.c.job.JobID != "j-sched" {
		t.Fatal("scheduled job did not start on time")
	}
	r.until(func() bool { return r.c.job == nil }, 30*time.Second, "done")
	r.tick(5 * time.Second)
	if n := len(r.events(protocol.EvJobDone)); n != 1 {
		t.Fatalf("job_done count %d (must not rerun or start the past job)", n)
	}
}

func TestScheduledJobWaitsWhileBusyThenFails(t *testing.T) {
	r := newRig(t)
	j := mkJob("j-s", 1, 1, 1, 1, 1)
	j.StartAt = protocol.TP(r.clk.t.Add(time.Second))
	r.cmd(protocol.Cmd{Type: protocol.CmdSyncSchedule, ScheduleVersion: 1, Jobs: []protocol.ScheduleJob{j}})
	r.io.di[hal.DIAuto] = false // manual: terminal reason → fails at once
	r.tick(2 * time.Second)
	d := r.lastJobDone()
	if d.Result != protocol.JobFailed || d.FaultCode != protocol.ReasonManualMode {
		t.Fatalf("%+v", d)
	}
}

func TestStopCancels(t *testing.T) {
	r := newRig(t)
	r.runNow(mkJob("j1", 1, 1, 1, 60, 5))
	r.untilState(protocol.StateDosing, 10*time.Second)
	if a := r.cmd(protocol.Cmd{Type: protocol.CmdStop}); !a.OK {
		t.Fatalf("%+v", a)
	}
	if r.io.e8[0] || r.io.b8[hal.B8Pump] || !r.io.b8[0] {
		t.Fatalf("stop must cut pair and pump but keep the zone open: b8=%v e8=%v", r.io.b8, r.io.e8)
	}
	r.until(func() bool { return r.c.job == nil }, 15*time.Second, "end")
	if d := r.lastJobDone(); d.Result != protocol.JobCancelled {
		t.Fatalf("%+v", d)
	}
	if a := r.cmd(protocol.Cmd{Type: protocol.CmdStop}); a.Reason != protocol.ReasonNoJob {
		t.Fatalf("%+v", a)
	}
}

func TestFaultSequenceAndReset(t *testing.T) {
	r := newRig(t)
	r.runNow(mkJob("j1", 4, 1, 30, 10, 5))
	r.untilState(protocol.StatePreWater, 10*time.Second)
	r.io.di[hal.DIEStop] = true
	r.tick(50 * time.Millisecond)
	r.mustFault(protocol.AlarmEStop)
	if !r.io.b8[3] {
		t.Fatal("zone must stay open for relief")
	}
	if a := r.cmd(protocol.Cmd{Type: protocol.CmdResetFault}); a.Reason != protocol.ReasonSafetyInput {
		t.Fatalf("reset with e-stop pressed: %+v", a)
	}
	r.tick(4800 * time.Millisecond)
	if !r.io.b8[3] {
		t.Fatal("zone closed before t_relief")
	}
	r.tick(400 * time.Millisecond)
	if r.io.b8[3] {
		t.Fatal("zone not closed after t_relief")
	}
	if a := r.runNow(mkJob("j2", 1, 1, 1, 1, 1)); a.Reason != protocol.ReasonFaultLatched {
		t.Fatalf("latched device must refuse: %+v", a)
	}
	r.io.di[hal.DIEStop] = false
	r.tick(50 * time.Millisecond)
	if a := r.cmd(protocol.Cmd{Type: protocol.CmdResetFault}); !a.OK {
		t.Fatalf("%+v", a)
	}
	if r.c.fault != nil || r.io.b8[hal.B8Alarm] || r.c.state != protocol.StateIdle {
		t.Fatal("reset did not clear")
	}
	if err := r.c.ResetFault(); rejectReason(err) != protocol.ReasonNoFault {
		t.Fatalf("%v", err)
	}
}

func TestManualModeEndsJob(t *testing.T) {
	r := newRig(t)
	r.runNow(mkJob("j1", 1, 1, 30, 10, 5))
	r.untilState(protocol.StatePreWater, 10*time.Second)
	r.io.di[hal.DIAuto] = false
	r.tick(50 * time.Millisecond)
	if d := r.lastJobDone(); d.Result != protocol.JobFailed || d.FaultCode != codeManualOvr {
		t.Fatalf("%+v", d)
	}
	if r.c.fault != nil || r.c.mode != protocol.ModeManual || len(r.events(protocol.EvModeChanged)) != 1 {
		t.Fatal("manual transition wrong")
	}
	if err := r.c.RequestRelay(hal.BoardB8, 1, true); rejectReason(err) != protocol.ReasonManualMode {
		t.Fatalf("%v", err)
	}
}

func TestOfflineBufferReplay(t *testing.T) {
	r := newRig(t)
	r.runNow(mkJob("j1", 1, 1, 2, 20, 2))
	r.untilState(protocol.StatePreWater, 10*time.Second)
	r.link.up = false
	r.tick(15 * time.Second) // job continues offline
	if r.sd.Len() == 0 {
		t.Fatal("nothing buffered while offline")
	}
	if r.c.state != protocol.StateDosing {
		t.Fatalf("job must keep running offline, state %s", r.c.state)
	}
	n := r.sd.Len()
	before := len(r.link.msgs)
	r.link.up = true
	r.c.OnConnected()
	r.until(func() bool { return r.sd.Len() == 0 }, 5*time.Second, "drain")
	r.tick(100 * time.Millisecond)

	var seqs []int64
	replayed := 0
	for _, m := range r.link.msgs[before:] {
		if strings.HasSuffix(m.Topic, "/status") {
			continue
		}
		var x struct {
			Seq      int64 `json:"seq"`
			Replayed bool  `json:"replayed"`
		}
		_ = json.Unmarshal(m.Payload, &x)
		seqs = append(seqs, x.Seq)
		if x.Replayed {
			replayed++
			if m.QoS != 1 {
				t.Fatal("replay must be QoS1")
			}
		}
	}
	if !slices.IsSorted(seqs) || len(slices.Compact(slices.Clone(seqs))) != len(seqs) {
		t.Fatalf("seq not strictly increasing: %v", seqs)
	}
	if replayed < n-1 { // the last queued line may be a live message queued behind the buffer
		t.Fatalf("replayed %d of %d", replayed, n)
	}
	if ev := r.events(protocol.EvBufferReplayed); len(ev) != 1 {
		t.Fatalf("buffer_replayed events: %d", len(ev))
	}
	r.until(func() bool { return r.c.job == nil }, 30*time.Second, "job end")
	if d := r.lastJobDone(); d.Result != protocol.JobDone {
		t.Fatalf("%+v", d)
	}
}

func TestPowerLossBoot(t *testing.T) {
	r := newRig(t)
	r.runNow(mkJob("j1", 1, 1, 30, 10, 5))
	r.untilState(protocol.StatePreWater, 10*time.Second)
	// Power cut: the controller loses everything but flash and SD; relays drop.
	r.io.b8, r.io.e8 = [8]bool{}, [8]bool{}
	r.link.msgs = nil
	r.clk.t = r.clk.t.Add(10 * time.Second)
	r.boot(protocol.BootPowerOn)
	r.c.OnConnected()
	r.tick(time.Second)
	for i, on := range r.io.b8 {
		if on {
			t.Fatalf("relay B8 R%d on after boot", i+1)
		}
	}
	var b protocol.BootData
	_ = json.Unmarshal(r.events(protocol.EvBoot)[0].Data, &b)
	if b.Reason != protocol.BootPowerLoss || b.InterruptedJobID != "j1" {
		t.Fatalf("boot %+v", b)
	}
	if d := r.lastJobDone(); d.Result != protocol.JobInterrupted {
		t.Fatalf("%+v", d)
	}
	if !slices.Contains(r.alarms(false), protocol.AlarmJobInterrupted) {
		t.Fatal("no job_interrupted alarm")
	}
	if r.c.job != nil {
		t.Fatal("job resumed after power loss")
	}
}

func TestWatchdogBoot(t *testing.T) {
	r := newRig(t)
	r.link.msgs = nil
	r.boot(protocol.BootWatchdog)
	r.c.OnConnected()
	r.tick(100 * time.Millisecond)
	var b protocol.BootData
	_ = json.Unmarshal(r.events(protocol.EvBoot)[0].Data, &b)
	if b.Reason != protocol.BootWatchdog || !slices.Contains(r.alarms(false), protocol.AlarmWatchdog) {
		t.Fatalf("boot %+v", b)
	}
}

func TestSeqPersistsAcrossReboot(t *testing.T) {
	r := newRig(t)
	r.tick(time.Second)
	before := r.c.seq
	r.boot(protocol.BootPowerOn)
	if r.c.seq < before {
		t.Fatalf("seq went back: %d < %d", r.c.seq, before)
	}
	// Burn through a whole block: the high-water mark must move with it.
	for range 2 * seqBlock {
		r.c.nextSeq()
	}
	last := r.c.seq
	r.boot(protocol.BootPowerOn)
	if r.c.seq < last {
		t.Fatalf("seq reuse after block: %d < %d", r.c.seq, last)
	}
}

func TestTelemetryPolicy(t *testing.T) {
	r := newRig(t)
	tel := func() []protocol.Telemetry {
		var out []protocol.Telemetry
		for _, m := range r.link.msgs {
			if strings.HasSuffix(m.Topic, "/telemetry") {
				var x protocol.Telemetry
				_ = json.Unmarshal(m.Payload, &x)
				out = append(out, x)
			}
		}
		return out
	}
	r.tick(5 * time.Second)
	n := len(tel())
	r.tick(50 * time.Second)
	if len(tel()) != n {
		t.Fatal("idle telemetry sent before idle_ms")
	}
	// Override-like jump past the deadband → sent at once.
	r.pressure = func() float64 { return 1.0 }
	r.tick(50 * time.Millisecond)
	got := tel()
	if len(got) != n+1 || got[len(got)-1].PressureBar == nil || *got[len(got)-1].PressureBar != 1.0 {
		t.Fatalf("deadband send missing: %d → %d", n, len(got))
	}
	// Rapid changes are limited to ≥ 200 ms apart.
	v := 1.0
	r.pressure = func() float64 { v += 0.1; return v }
	r.tick(time.Second)
	if c := len(tel()) - (n + 1); c > 5 || c < 4 {
		t.Fatalf("%d messages in 1 s, want 4..5", c)
	}
	// Broken transmitter → null reading.
	r.pressure = nil
	r.io.ai[hal.AIPress1] = 0
	r.tick(300 * time.Millisecond)
	if last := tel()[len(tel())-1]; last.PressureBar != nil || last.AImA[2] != 0 {
		t.Fatalf("broken sensor must be null: %+v", last)
	}
}

func TestRequestRelayAutoIdle(t *testing.T) {
	r := newRig(t)
	if err := r.c.RequestRelay(hal.BoardB8, 7, true); rejectReason(err) != protocol.ReasonInterlock {
		t.Fatalf("R7 is fw-owned: %v", err)
	}
	if err := r.c.RequestRelay(hal.BoardB8, 8, true); err != nil || !r.io.b8[7] {
		t.Fatalf("spare R8: %v", err)
	}
	if err := r.c.RequestRelay(hal.BoardB8, 9, true); rejectReason(err) != protocol.ReasonBadPayload {
		t.Fatalf("%v", err)
	}
}

// The backend omits "jobs" when the schedule is empty: that must clear it.
func TestSyncScheduleMissingJobsMeansEmpty(t *testing.T) {
	r := newRig(t)
	j := mkJob("j1", 1, 1, 1, 1, 1)
	j.StartAt = protocol.TP(t0.Add(time.Hour))
	r.cmd(protocol.Cmd{Type: protocol.CmdSyncSchedule, ScheduleVersion: 1, Jobs: []protocol.ScheduleJob{j}})
	r.cmdN++
	r.c.OnMessage(protocol.Topic("sim-001", protocol.TopicCmd), []byte(`{"cmd_id":"c-x","type":"sync_schedule","schedule_version":2}`))
	if len(r.c.fl.Schedule) != 0 || r.c.fl.ScheduleVersion != 2 {
		t.Fatalf("schedule %v v%d", r.c.fl.Schedule, r.c.fl.ScheduleVersion)
	}
	if s := r.c.Snapshot().Schedule; s == nil || len(s) != 0 {
		t.Fatalf("snapshot schedule must be [] not %v", s)
	}
}

func TestSnapshotReadings(t *testing.T) {
	r := newRig(t)
	r.pressure = func() float64 { return 1.5 }
	r.tick(100 * time.Millisecond)
	rd := r.c.Snapshot().Readings
	if rd.PressureBar == nil || *rd.PressureBar != 1.5 || rd.EC == nil || *rd.EC != 0.3 {
		t.Fatalf("%+v", rd)
	}
	r.io.probeErr = true
	r.pressure = nil
	r.io.ai[hal.AIPress1] = 0
	r.tick(50 * time.Millisecond)
	if rd := r.c.Snapshot().Readings; rd.PressureBar != nil || rd.EC != nil || rd.PH != nil {
		t.Fatalf("faulted sensors must be nil: %+v", rd)
	}
}

// Host sleep / clock jump: a job 15 min overdue must never start.
func TestScheduleLateStartAfterClockJump(t *testing.T) {
	r := newRig(t)
	j := mkJob("j-late", 1, 1, 1, 2, 1)
	j.StartAt = protocol.TP(r.clk.t.Add(10 * time.Second))
	r.cmd(protocol.Cmd{Type: protocol.CmdSyncSchedule, ScheduleVersion: 1, Jobs: []protocol.ScheduleJob{j}})
	r.clk.t = j.StartAt.Add(15 * time.Minute) // no ticks in between
	r.tick(5 * time.Second)
	for i, on := range r.io.b8[:hal.B8Alarm] {
		if on {
			t.Fatalf("relay B8 R%d turned on", i+1)
		}
	}
	if r.c.job != nil {
		t.Fatal("late job started")
	}
	if d := r.lastJobDone(); d.Result != protocol.JobFailed || d.FaultCode != reasonLateStart {
		t.Fatalf("%+v", d)
	}
}

// Greenhouses of one run follow each other as each really ends: earliest_at lets the
// next one start when the pump frees up, long before the server's estimated start_at.
func TestScheduleChainsOnEarliestAt(t *testing.T) {
	r := newRig(t)
	run := r.clk.t.Add(10 * time.Second)
	j1 := mkJob("j-g1", 1, 1, 1, 2, 1)
	j1.StartAt = protocol.TP(run)
	j2 := mkJob("j-g2", 2, 1, 1, 2, 1)
	j2.StartAt, j2.EarliestAt = protocol.TP(run.Add(3*time.Minute)), protocol.TP(run)
	r.cmd(protocol.Cmd{Type: protocol.CmdSyncSchedule, ScheduleVersion: 1, Jobs: []protocol.ScheduleJob{j1, j2}})
	r.tick(9 * time.Second)
	if r.c.job != nil {
		t.Fatalf("started before the run's time: %s", r.c.job.JobID)
	}
	r.until(func() bool { return r.c.job != nil }, 2*time.Second, "first greenhouse")
	if r.c.job.JobID != "j-g1" {
		t.Fatalf("list order broken: %s first", r.c.job.JobID)
	}
	r.until(func() bool { return r.c.job != nil && r.c.job.JobID == "j-g2" }, time.Minute, "second greenhouse right after the first")
	if !r.clk.t.Before(j2.StartAt.Time) {
		t.Fatal("second greenhouse waited for its estimate")
	}
	if d := r.lastJobDone(); d.Result != protocol.JobDone {
		t.Fatalf("first greenhouse: %+v", d)
	}
}

// An earliest_at that came while unpowered is ignored: the job keeps its start_at.
func TestEarliestAtBeforeBootKeepsStartAt(t *testing.T) {
	r := newRig(t)
	j := mkJob("j-g2", 2, 1, 1, 2, 1)
	j.StartAt, j.EarliestAt = protocol.TP(r.clk.t.Add(20*time.Second)), protocol.TP(t0.Add(-time.Minute))
	r.cmd(protocol.Cmd{Type: protocol.CmdSyncSchedule, ScheduleVersion: 1, Jobs: []protocol.ScheduleJob{j}})
	r.tick(19 * time.Second)
	if r.c.job != nil {
		t.Fatal("started at boot on an earliest_at from before boot")
	}
	r.tick(1100 * time.Millisecond)
	if r.c.job == nil {
		t.Fatal("did not start at start_at")
	}
}

// A transient wait (busy) is capped at start_at + 5 min: no start after that.
func TestScheduleTransientWaitCapped(t *testing.T) {
	r := newRig(t)
	r.runNow(mkJob("j-long", 2, 1, 10, 400, 10)) // keeps the rig busy > 5 min
	j := mkJob("j-sched", 1, 1, 1, 2, 1)
	j.StartAt = protocol.TP(r.clk.t.Add(10 * time.Second))
	r.cmd(protocol.Cmd{Type: protocol.CmdSyncSchedule, ScheduleVersion: 1, Jobs: []protocol.ScheduleJob{j}})
	r.tick(5*time.Minute + 15*time.Second)
	if d := r.lastJobDone(); d.Result != protocol.JobFailed || d.FaultCode != reasonLateStart {
		t.Fatalf("%+v", d)
	}
	r.until(func() bool { return r.c.job == nil }, 10*time.Minute, "long job end")
	r.tick(10 * time.Second)
	if r.c.job != nil || r.io.b8[0] {
		t.Fatal("capped job started after the busy one ended")
	}
}

func TestResetDuringRelief(t *testing.T) {
	r := newRig(t)
	r.runNow(mkJob("j1", 1, 1, 30, 10, 5))
	r.untilState(protocol.StatePreWater, 10*time.Second)
	r.io.di[hal.DIThermal] = true
	r.tick(50 * time.Millisecond)
	r.io.di[hal.DIThermal] = false
	r.tick(time.Second)
	if a := r.cmd(protocol.Cmd{Type: protocol.CmdResetFault}); a.Reason != reasonReliefInProgress {
		t.Fatalf("%+v", a)
	}
	r.tick(5 * time.Second)
	if a := r.cmd(protocol.Cmd{Type: protocol.CmdResetFault}); !a.OK {
		t.Fatalf("after relief: %+v", a)
	}
}

func TestCirculationRotates(t *testing.T) {
	r := newRig(t)
	cfg := testConfig(2)
	cfg.Greenhouses[1].Enabled = false // not connected: skipped
	rc := mkJob("", 0, 2, 10, 30, 10)  // 50 s of pump, ~53 s a run
	cfg.Circulation = protocol.CirculationCfg{Enabled: true, Job: &rc, RestS: 120}
	if a := r.cmd(protocol.Cmd{Type: protocol.CmdSetConfig, DeviceConfig: cfg}); !a.OK {
		t.Fatalf("set_config: %+v", a)
	}
	r.tick(110 * time.Second)
	if r.c.job != nil {
		t.Fatal("circulation started within rest_s of boot")
	}
	r.tick(270 * time.Second) // g1 at +120 s, g3 g4 g5 back to back (~53 s each), g1 again at ~+333 s, g3 not before ~+386 s
	var order []int
	for _, e := range r.events(protocol.EvJobStep) {
		var d protocol.JobStepData
		_ = json.Unmarshal(e.Data, &d)
		if d.Step == protocol.StateDosing && d.DosingPair != 2 {
			t.Fatalf("dosed pair %d, want the recipe's 2", d.DosingPair)
		}
		if d.Step == protocol.StatePrecheck {
			order = append(order, d.Greenhouse)
		}
	}
	if !slices.Equal(order, []int{1, 3, 4, 5, 1}) {
		t.Fatalf("order %v", order)
	}
	if len(r.c.fl.Done) != 0 {
		t.Fatalf("circulation ids leaked into Done: %v", r.c.fl.Done)
	}
}

func TestCirculationPerGreenhouse(t *testing.T) {
	r := newRig(t)
	cfg := testConfig(2)
	rc := mkJob("", 0, 2, 10, 30, 10) // ~53 s a run
	cfg.Circulation = protocol.CirculationCfg{Enabled: true, Job: &rc, RestS: 60, UTCOffsetS: 7 * 3600, Greenhouses: []protocol.CircGreenhouse{
		{No: 1, Off: true},
		{No: 3, RestS: 60, FromMin: 7 * 60, ToMin: 16 * 60}, // t0 is 06:00: outside
		{No: 4, RestS: 600}, // all day, rests longer
	}}
	if a := r.cmd(protocol.Cmd{Type: protocol.CmdSetConfig, DeviceConfig: cfg}); !a.OK {
		t.Fatalf("set_config: %+v", a)
	}
	ran := func() map[int]int {
		n := map[int]int{}
		for _, e := range r.events(protocol.EvJobStep) {
			var d protocol.JobStepData
			_ = json.Unmarshal(e.Data, &d)
			if d.Step == protocol.StatePrecheck {
				n[d.Greenhouse]++
			}
		}
		return n
	}
	r.tick(580 * time.Second)
	if n := ran(); n[2] < 2 || n[5] < 2 || n[1]+n[3]+n[4] != 0 {
		t.Fatalf("before g4's rest: %v", n)
	}
	r.until(func() bool { return ran()[4] > 0 }, 120*time.Second, "g4 after its own rest_s")
	if n := ran(); n[1]+n[3] != 0 {
		t.Fatalf("off / out-of-window greenhouse ran: %v", n)
	}
}

func TestCirculationYieldsToScheduleAndStop(t *testing.T) {
	r := newRig(t)
	cfg := testConfig(2)
	rc := mkJob("", 0, 1, 20, 20, 20)
	cfg.Circulation = protocol.CirculationCfg{Enabled: true, Job: &rc, RestS: 30}
	r.cmd(protocol.Cmd{Type: protocol.CmdSetConfig, DeviceConfig: cfg})
	j := mkJob("j-s", 2, 1, 1, 2, 1)
	j.StartAt = protocol.TP(t0.Add(60 * time.Second)) // due before a circulation run would end
	r.cmd(protocol.Cmd{Type: protocol.CmdSyncSchedule, ScheduleVersion: 1, Jobs: []protocol.ScheduleJob{j}})
	r.tick(59 * time.Second)
	if r.c.job != nil {
		t.Fatalf("%s started while a scheduled job was due", r.c.job.JobID)
	}
	r.until(func() bool { return r.c.job != nil && r.c.job.JobID == "j-s" }, 2*time.Second, "scheduled job")
	r.until(func() bool { return r.c.job != nil && isCirc(r.c.job.JobID) }, 30*time.Second, "circulation resumes")
	if a := r.cmd(protocol.Cmd{Type: protocol.CmdStop}); !a.OK {
		t.Fatalf("stop: %+v", a)
	}
	r.until(func() bool { return r.c.job == nil }, 15*time.Second, "stopped")
	r.tick(25 * time.Second)
	if r.c.job != nil {
		t.Fatal("circulation restarted right after a manual stop")
	}
	r.until(func() bool { return r.c.job != nil }, 10*time.Second, "circulation after rest_s")
}
