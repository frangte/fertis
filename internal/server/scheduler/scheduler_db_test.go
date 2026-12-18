package scheduler

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"ferti/internal/server/alert"
	"ferti/internal/server/command"
	"ferti/internal/server/live"
	"ferti/internal/server/model"
	"ferti/internal/server/store"
	"ferti/internal/server/ws"
	"ferti/pkg/protocol"
)

type fakePub struct {
	mu     sync.Mutex
	cmds   []protocol.Cmd
	topics []string
}

func (f *fakePub) Publish(topic string, _ byte, _ bool, b []byte) error {
	var c protocol.Cmd
	_ = json.Unmarshal(b, &c)
	f.mu.Lock()
	f.cmds = append(f.cmds, c)
	f.topics = append(f.topics, topic)
	f.mu.Unlock()
	return nil
}

type env struct {
	t        *testing.T
	ctx      context.Context
	q        *store.Queries
	s        *Scheduler
	alerts   *alert.Service
	farm     store.Farm
	clusters []store.Cluster
	ghs      [][]store.Greenhouse
	recipe   store.Recipe
	devices  []string
	pub      *fakePub
}

// newEnv creates an isolated farm with n clusters (2 greenhouses each) and a 60 s recipe.
// DB-backed: skipped unless DATABASE_URL points at a migrated database.
func newEnv(t *testing.T, n int) *env {
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		t.Skip("DATABASE_URL not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil || pool.Ping(ctx) != nil {
		t.Skip("database not reachable")
	}
	t.Cleanup(pool.Close)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	q := store.New(pool)
	lv, hub := live.New(), ws.NewHub(log, nil)
	bus := command.NewBus(q, hub, lv, log)
	pub := &fakePub{}
	bus.Pub = pub
	alerts := &alert.Service{Q: q, Live: lv, Log: log, Now: time.Now}
	e := &env{t: t, ctx: ctx, q: q, alerts: alerts, pub: pub,
		s: New(q, pool, lv, hub, &Syncer{Q: q, Bus: bus, Log: log}, alerts, log)}
	e.farm, err = q.CreateFarm(ctx, store.CreateFarmParams{Name: "sched-test", Timezone: "Asia/Ho_Chi_Minh"})
	must(t, err)
	e.recipe, err = q.CreateRecipe(ctx, store.CreateRecipeParams{FarmID: e.farm.ID, Name: "r", DosingPair: 1, PreS: 10, DoseS: 20, FlushS: 7})
	must(t, err)
	tag := time.Now().UnixNano()
	for i := range n {
		id := fmt.Sprintf("t-sch-%d-%d", tag, i)
		_, err := q.RegisterDevice(ctx, store.RegisterDeviceParams{ID: id, Greenhouses: 2})
		must(t, err)
		cfg, _ := json.Marshal(protocol.DeviceConfig{Thresholds: protocol.DefaultThresholds()})
		c, err := q.CreateCluster(ctx, store.CreateClusterParams{FarmID: e.farm.ID, DeviceID: id, Name: id, ConfigVersion: 1, Config: cfg, ScheduleVersion: 1})
		must(t, err)
		var ghs []store.Greenhouse
		for no := int16(1); no <= 2; no++ {
			g, err := q.CreateGreenhouse(ctx, store.CreateGreenhouseParams{ClusterID: c.ID, No: no, Name: "g", Enabled: true})
			must(t, err)
			ghs = append(ghs, g)
		}
		lv.Update(id, true, func(s *live.State) { s.ClusterID, s.FarmID = &c.ID, &e.farm.ID })
		e.clusters, e.ghs, e.devices = append(e.clusters, c), append(e.ghs, ghs), append(e.devices, id)
	}
	t.Cleanup(func() {
		for _, id := range e.devices {
			pool.Exec(ctx, `DELETE FROM events WHERE device_id = $1`, id)
			pool.Exec(ctx, `DELETE FROM alarms WHERE device_id = $1`, id)
		}
		pool.Exec(ctx, `DELETE FROM farms WHERE id = $1`, e.farm.ID)
		for _, id := range e.devices {
			pool.Exec(ctx, `DELETE FROM devices WHERE id = $1`, id)
		}
	})
	return e
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func (e *env) job(i int, id string, start time.Time) store.Job {
	j, err := e.q.InsertJob(e.ctx, store.InsertJobParams{ID: id, ClusterID: e.clusters[i].ID, GreenhouseID: e.ghs[i][0].ID,
		RecipeID: e.recipe.ID, StartAt: start, PlannedStartAt: start, State: "synced", Source: "manual"})
	must(e.t, err)
	return j
}

func (e *env) get(id string) store.Job {
	v, err := e.q.GetJobView(e.ctx, id)
	must(e.t, err)
	return v.Job
}

func (e *env) event(dev, typ, jobID string, ts time.Time, data any) {
	ev := protocol.NewEvent(typ, jobID, data)
	ev.TS = protocol.T(ts)
	e.s.HandleEvent(e.ctx, dev, ev, ts)
}

func TestJobStateFromEventsDB(t *testing.T) {
	e := newEnv(t, 2)
	now := time.Now().Truncate(time.Millisecond)
	tag := now.UnixNano()
	a := e.job(0, fmt.Sprintf("t-ja-%d", tag), now)
	dev, other := e.devices[0], e.devices[1]

	e.event(other, protocol.EvJobStep, a.ID, now, protocol.JobStepData{Step: protocol.StatePrecheck})
	if j := e.get(a.ID); j.State != "synced" {
		t.Fatalf("another device moved the job: %s", j.State)
	}
	e.event(dev, protocol.EvJobStep, a.ID, now, protocol.JobStepData{Step: protocol.StatePrecheck})
	e.event(dev, protocol.EvJobStep, a.ID, now.Add(3*time.Second), protocol.JobStepData{Step: protocol.StatePumpStart})
	if j := e.get(a.ID); j.State != "running" || j.Step != "PUMP_START" || j.StartedAt == nil || !j.StartedAt.Equal(now) {
		t.Fatalf("after steps: %+v", j)
	}
	e.event(dev, protocol.EvJobDone, a.ID, now.Add(time.Minute), protocol.JobDoneData{Result: protocol.JobDone, EndedAt: protocol.T(now.Add(time.Minute))})
	e.event(dev, protocol.EvJobStep, a.ID, now.Add(2*time.Minute), protocol.JobStepData{Step: protocol.StateFlush}) // late duplicate
	if j := e.get(a.ID); j.State != "done" || j.EndedAt == nil || j.Step != "PUMP_START" {
		t.Fatalf("terminal job moved: %+v", j)
	}

	// job_done with no job_step at all (a scheduled job failing at start).
	b := e.job(0, fmt.Sprintf("t-jb-%d", tag), now)
	e.event(dev, protocol.EvJobDone, b.ID, now, protocol.JobDoneData{Result: protocol.JobFailed, FaultCode: protocol.ReasonPressureNotIdle, EndedAt: protocol.T(now)})
	if j := e.get(b.ID); j.State != "failed" || j.FaultCode != protocol.ReasonPressureNotIdle || j.StartedAt != nil {
		t.Fatalf("job_done without step: %+v", j)
	}
	if al, _ := e.q.FindOpenAlarm(e.ctx, store.FindOpenAlarmParams{DeviceID: dev, Code: protocol.AlarmJobMissed, JobID: &b.ID}); al.ID == 0 {
		t.Fatal("no alarm for a job that failed to start")
	}
	// Failing mid-run: the device raises its fault alarm, the server adds none.
	f := e.job(0, fmt.Sprintf("t-jf-%d", tag), now)
	e.event(dev, protocol.EvJobDone, f.ID, now, protocol.JobDoneData{Result: protocol.JobFailed, FaultCode: protocol.AlarmLowPressure,
		StartedAt: protocol.TP(now.Add(-time.Minute)), EndedAt: protocol.T(now)})
	if al, _ := e.q.FindOpenAlarm(e.ctx, store.FindOpenAlarmParams{DeviceID: dev, Code: protocol.AlarmJobMissed, JobID: &f.ID}); al.ID != 0 {
		t.Fatal("server alarm for a job that failed mid-run")
	}

	// Missed (injected clock), then a late replayed job_step moves it forward.
	c := e.job(1, fmt.Sprintf("t-jc-%d", tag), now.Add(-10*time.Minute))
	e.s.Now = func() time.Time { return now }
	must(t, e.s.markMissed(e.ctx))
	if j := e.get(c.ID); j.State != "missed" {
		t.Fatalf("not missed: %s", j.State)
	}
	open, _ := e.q.FindOpenAlarm(e.ctx, store.FindOpenAlarmParams{DeviceID: other, Code: protocol.AlarmJobMissed, JobID: &c.ID})
	if open.ID == 0 {
		t.Fatal("no job_missed alarm")
	}
	e.event(other, protocol.EvJobStep, c.ID, now.Add(-9*time.Minute), protocol.JobStepData{Step: protocol.StatePrecheck})
	if j := e.get(c.ID); j.State != "running" {
		t.Fatalf("late event did not move missed job: %s", j.State)
	}

	// boot with interrupted_job_id → interrupted + job_interrupted alarm.
	e.event(other, protocol.EvBoot, "", now, protocol.BootData{Reason: protocol.BootPowerLoss, InterruptedJobID: c.ID})
	if j := e.get(c.ID); j.State != "interrupted" || j.FaultCode != "power_loss" {
		t.Fatalf("boot: %+v", j)
	}
	if a, _ := e.q.FindOpenAlarm(e.ctx, store.FindOpenAlarmParams{DeviceID: other, Code: protocol.AlarmJobInterrupted, JobID: &c.ID}); a.ID == 0 {
		t.Fatal("no job_interrupted alarm")
	}

	// run_now refused → failed with the ack reason (via OnAck).
	d := e.job(0, fmt.Sprintf("t-jd-%d", tag), now)
	payload, _ := json.Marshal(protocol.Cmd{Type: protocol.CmdRunNow, Job: &protocol.ScheduleJob{JobID: d.ID}})
	e.s.OnAck(e.ctx, model.Command{Type: protocol.CmdRunNow, DeviceID: dev, Payload: payload}, protocol.Ack{OK: false, Reason: protocol.ReasonBusy})
	if j := e.get(d.ID); j.State != "failed" || j.FaultCode != protocol.ReasonBusy {
		t.Fatalf("refused run_now: %+v", j)
	}
}

func TestAlarmDedupeClearDB(t *testing.T) {
	e := newEnv(t, 1)
	dev := e.devices[0]
	raise := func(code string, latched bool) (model.Alarm, bool) {
		a, isNew, err := e.alerts.Raise(e.ctx, alert.Alert{DeviceID: dev, Code: code, Source: "device", Latched: latched})
		must(t, err)
		return a, isNew
	}
	a1, n1 := raise(protocol.AlarmOverpressure, true)
	a2, n2 := raise(protocol.AlarmOverpressure, true)
	if !n1 || n2 || a1.ID != a2.ID || a1.Severity != "critical" || a1.ClusterID == nil {
		t.Fatalf("dedupe: %+v %v / %+v %v", a1, n1, a2, n2)
	}
	w, _ := raise(protocol.AlarmECNoRise, false)

	// alarm_cleared event clears by code; a new raise is a new row.
	ev := protocol.NewEvent(protocol.EvAlarmCleared, "", protocol.AlarmClearedData{Code: protocol.AlarmECNoRise})
	e.alerts.HandleEvent(e.ctx, dev, ev, time.Now())
	if w2, isNew := raise(protocol.AlarmECNoRise, false); !isNew || w2.ID == w.ID {
		t.Fatal("cleared alarm must not dedupe a new raise")
	}

	// reset_fault acked ok clears only latched alarms.
	e.alerts.OnAck(e.ctx, model.Command{Type: protocol.CmdResetFault, DeviceID: dev}, protocol.Ack{OK: true})
	rows, err := e.q.ListAlarms(e.ctx, store.ListAlarmsParams{ClusterID: &e.clusters[0].ID})
	must(t, err)
	for _, a := range rows {
		if a.Latched != (a.ClearedAt != nil) && a.Code == protocol.AlarmOverpressure {
			t.Fatalf("latched alarm not cleared: %+v", a)
		}
		if a.Code == protocol.AlarmECNoRise && a.ID != w.ID && a.ClearedAt != nil {
			t.Fatal("reset_fault cleared a warning")
		}
	}
	acked, err := e.alerts.Ack(e.ctx, a1.ID, "đã kiểm tra", nil)
	if err != nil || acked.AckedAt == nil || acked.AckNote != "đã kiểm tra" {
		t.Fatalf("ack: %+v %v", acked, err)
	}
	closed, _ := e.q.ListAlarms(e.ctx, store.ListAlarmsParams{State: ptr("closed"), ClusterID: &e.clusters[0].ID})
	if len(closed) != 1 || closed[0].ID != a1.ID {
		t.Fatalf("closed = cleared and acked: %+v", closed)
	}
}

func ptr[T any](v T) *T { return &v }

func TestPlanFarmDB(t *testing.T) {
	e := newEnv(t, 3)
	loc, _ := time.LoadLocation("Asia/Ho_Chi_Minh")
	// Pin "now" to 05:00 local so a 06:00 schedule is always in the window.
	l := time.Now().In(loc)
	now := time.Date(l.Year(), l.Month(), l.Day(), 5, 0, 0, 0, loc)
	e.s.Now = func() time.Time { return now }
	var scheds []store.Schedule
	add := func(c, g int) {
		sc, err := e.q.CreateSchedule(e.ctx, store.CreateScheduleParams{ClusterID: e.clusters[c].ID, GreenhouseID: &e.ghs[c][g].ID, RecipeID: e.recipe.ID,
			StartTime: pgtype.Time{Microseconds: 6 * 3600 * 1e6, Valid: true}, Runs: 1, DaysOfWeek: []int16{1, 2, 3, 4, 5, 6, 7}, Enabled: true})
		must(t, err)
		scheds = append(scheds, sc)
	}
	// All three clusters at 06:00 run together; cluster 0's second greenhouse waits for its first.
	add(0, 0)
	add(1, 0)
	add(2, 0)
	add(0, 1)
	must(t, e.s.planFarm(e.ctx, e.farm, nil))
	jobs, err := e.q.ListJobs(e.ctx, store.ListJobsParams{FarmID: &e.farm.ID, Lim: 100})
	must(t, err)
	if len(jobs) != 8 {
		t.Fatalf("want 2 days × 4 schedules, got %d", len(jobs))
	}
	shifted := 0
	for _, j := range jobs {
		if mj := model.JobFrom(j.Job, j.GreenhouseNo); mj.Shifted {
			shifted++
			if j.Job.GreenhouseID != e.ghs[0][1].ID || mj.StartAt.Sub(mj.PlannedStartAt) != EstimateDuration(10, 20, 7, protocol.Thresholds{}) {
				t.Fatalf("wrong shift: %+v", mj)
			}
		}
	}
	if shifted != 2 {
		t.Fatalf("want cluster 0's second greenhouse shifted each day, got %d shifted", shifted)
	}
	v := func(i int) int64 { c, _ := e.q.GetCluster(e.ctx, e.clusters[i].ID); return c.ScheduleVersion }
	if v(0) != 2 {
		t.Fatalf("schedule_version not bumped: %d", v(0))
	}

	// Idempotent: same inputs → no change, no version bump.
	must(t, e.s.planFarm(e.ctx, e.farm, nil))
	if v(0) != 2 || v(2) != 2 {
		t.Fatal("regeneration bumped versions")
	}

	// Only the pushed-back greenhouse gets earliest_at (its planned time): the device starts it when the pump frees up.
	_, err = e.s.Syncer.SendSchedule(e.ctx, e.devices[0], 0)
	must(t, err)
	var sync protocol.Cmd // planFarm's own sends run in the background: take this device's last one
	e.pub.mu.Lock()
	for i, c := range e.pub.cmds {
		if strings.Contains(e.pub.topics[i], e.devices[0]) && c.Type == protocol.CmdSyncSchedule {
			sync = c
		}
	}
	e.pub.mu.Unlock()
	chained := 0
	for _, j := range sync.Jobs {
		if second := j.Greenhouse == int(e.ghs[0][1].No); (j.EarliestAt != nil) != second {
			t.Fatalf("earliest_at only on the second greenhouse: %+v", j)
		} else if second {
			chained++
			if j.StartAt.Sub(j.EarliestAt.Time) != EstimateDuration(10, 20, 7, protocol.Thresholds{}) {
				t.Fatalf("earliest_at must be the run's planned time: %+v", j)
			}
		}
	}
	if chained == 0 {
		t.Fatalf("no chained job sent: %+v", sync)
	}

	// Preview matches and warns about the overlap.
	items, warns, err := e.s.Preview(e.ctx, e.farm.ID, now, now.Add(Horizon), nil)
	must(t, err)
	if len(items) != 8 || len(warns) != 2 || warns[0].Kind != "overlap" {
		t.Fatalf("preview: %d items, warnings %+v", len(items), warns)
	}

	// A draft for every greenhouse of cluster 1 (twice a day) is planned next to the saved schedules; nothing is stored.
	draft := &Draft{ClusterID: e.clusters[1].ID, RecipeID: e.recipe.ID, StartTime: 9 * time.Hour, EndTime: 15 * time.Hour, Runs: 2, Days: []int{1, 2, 3, 4, 5, 6, 7}}
	items, _, err = e.s.Preview(e.ctx, e.farm.ID, now, now.Add(Horizon), draft)
	must(t, err)
	ghs := map[int64]bool{}
	for _, it := range items {
		if it.Draft {
			ghs[it.GreenhouseID] = true
			if it.ScheduleID != nil || !it.EndAt.After(it.StartAt) {
				t.Fatalf("draft item: %+v", it)
			}
		} else if !it.EndAt.After(it.StartAt) {
			t.Fatalf("saved item without end_at: %+v", it)
		}
	}
	if len(ghs) != len(e.ghs[1]) || len(items) <= 8 {
		t.Fatalf("draft preview: %d items over %d greenhouses", len(items), len(ghs))
	}

	// Removing cluster 0's first schedule removes its jobs, unshifts the second and bumps only cluster 0.
	_, err = e.q.DeleteSchedule(e.ctx, scheds[0].ID)
	must(t, err)
	must(t, e.s.planFarm(e.ctx, e.farm, nil))
	jobs, _ = e.q.ListJobs(e.ctx, store.ListJobsParams{FarmID: &e.farm.ID, Lim: 100})
	for _, j := range jobs {
		if j.Job.GreenhouseID == e.ghs[0][0].ID || !j.Job.StartAt.Equal(j.Job.PlannedStartAt) {
			t.Fatalf("after delete: %+v", j.Job)
		}
	}
	if len(jobs) != 6 || v(0) != 3 || v(1) != 2 || v(2) != 2 {
		t.Fatalf("jobs %d, versions %d %d %d", len(jobs), v(0), v(1), v(2))
	}

	// A recipe edit forces a re-send for clusters using it.
	must(t, e.s.planFarm(e.ctx, e.farm, map[int64]bool{e.recipe.ID: true}))
	if v(1) != 3 {
		t.Fatal("dirty recipe did not bump the version")
	}
}

func TestServerAlarmRulesDB(t *testing.T) {
	e := newEnv(t, 1)
	dev := e.devices[0]
	now := time.Now()
	e.alerts.Now = func() time.Time { return now }
	old := now.Add(-6 * time.Minute)
	e.s.Live.Update(dev, false, func(s *live.State) { s.Online, s.LastSeen = false, &old })
	open := func(code string) bool {
		a, _ := e.q.FindOpenAlarm(e.ctx, store.FindOpenAlarmParams{DeviceID: dev, Code: code})
		return a.ID != 0
	}
	must(t, e.alerts.CheckOffline(e.ctx))
	must(t, e.alerts.CheckOffline(e.ctx)) // idempotent
	rows, _ := e.q.ListAlarms(e.ctx, store.ListAlarmsParams{ClusterID: &e.clusters[0].ID})
	if !open(protocol.AlarmDeviceOffline) || len(rows) != 1 || rows[0].Severity != "high" {
		t.Fatalf("offline > 5 min: %+v", rows)
	}
	e.s.Live.Update(dev, false, func(s *live.State) { s.Online = true })
	must(t, e.alerts.CheckOffline(e.ctx))
	if open(protocol.AlarmDeviceOffline) {
		t.Fatal("device_offline not cleared when back online")
	}

	e.alerts.OnNoAck(model.Command{CmdID: "c-x", DeviceID: dev, Type: protocol.CmdPing})
	if !open(protocol.AlarmCmdNoAck) {
		t.Fatal("no cmd_no_ack alarm")
	}
}
