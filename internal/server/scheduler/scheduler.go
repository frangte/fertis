package scheduler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"ferti/internal/server/alert"
	"ferti/internal/server/command"
	"ferti/internal/server/live"
	"ferti/internal/server/model"
	"ferti/internal/server/store"
	"ferti/internal/server/ws"
	"ferti/pkg/protocol"
)

const (
	Horizon     = 48 * time.Hour
	MissedAfter = 5 * time.Minute
)

type Scheduler struct {
	Q      *store.Queries
	Pool   *pgxpool.Pool
	Live   *live.Store
	Hub    *ws.Hub
	Syncer *Syncer
	Alerts *alert.Service
	Log    *slog.Logger
	Now    func() time.Time

	trigger chan struct{}
	mu      sync.Mutex
	dirty   map[int64]bool // recipes edited since the last run: their jobs must be re-sent
}

func New(q *store.Queries, pool *pgxpool.Pool, lv *live.Store, hub *ws.Hub, syncer *Syncer, alerts *alert.Service, log *slog.Logger) *Scheduler {
	return &Scheduler{Q: q, Pool: pool, Live: lv, Hub: hub, Syncer: syncer, Alerts: alerts, Log: log, Now: time.Now,
		trigger: make(chan struct{}, 1), dirty: map[int64]bool{}}
}

// Trigger asks for a run as soon as possible (coalesced).
func (s *Scheduler) Trigger() {
	select {
	case s.trigger <- struct{}{}:
	default:
	}
}

// RecipeChanged forces a re-send of every future job using the recipe, then triggers.
func (s *Scheduler) RecipeChanged(id int64) {
	s.mu.Lock()
	s.dirty[id] = true
	s.mu.Unlock()
	s.Trigger()
}

// Run plans every minute and on Trigger until ctx ends.
func (s *Scheduler) Run(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		s.RunOnce(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.trigger:
		}
	}
}

func (s *Scheduler) RunOnce(ctx context.Context) {
	s.mu.Lock()
	dirty := s.dirty
	s.dirty = map[int64]bool{}
	s.mu.Unlock()
	farms, err := s.Q.ListFarms(ctx)
	if err != nil {
		s.Log.Error("scheduler: list farms", "err", err)
		return
	}
	for _, f := range farms {
		if err := s.planFarm(ctx, f, dirty); err != nil {
			s.Log.Error("scheduler: plan farm", "farm", f.ID, "err", err)
		}
	}
	if err := s.markMissed(ctx); err != nil {
		s.Log.Error("scheduler: missed", "err", err)
	}
}

// farmState is everything planning needs for one farm.
type farmState struct {
	loc        *time.Location
	devices    map[int64]string // cluster → device
	input      Input
	old        map[string]store.Job // replaceable: future schedule jobs not started yet
	locked     []model.Job          // jobs in range that planning must not touch
	lockedIDs  map[string]bool
	durationOf func(clusterID int64, pre, dose, flush int32) time.Duration
}

func (s *Scheduler) load(ctx context.Context, f store.Farm, from, to time.Time) (*farmState, error) {
	now := s.Now()
	loc, err := time.LoadLocation(f.Timezone)
	if err != nil {
		loc = time.UTC
	}
	clusters, err := s.Q.ListClustersByFarm(ctx, f.ID)
	if err != nil {
		return nil, err
	}
	th := map[int64]protocol.Thresholds{}
	fs := &farmState{loc: loc, devices: map[int64]string{}, old: map[string]store.Job{}, lockedIDs: map[string]bool{}}
	for _, c := range clusters {
		var cfg protocol.DeviceConfig
		_ = json.Unmarshal(c.Config, &cfg)
		th[c.ID] = cfg.Thresholds
		fs.devices[c.ID] = c.DeviceID
	}
	fs.durationOf = func(cluster int64, pre, dose, flush int32) time.Duration {
		return EstimateDuration(int(pre), int(dose), int(flush), th[cluster])
	}
	scheds, err := s.Q.ListPlanSchedules(ctx, f.ID)
	if err != nil {
		return nil, err
	}
	defs := make([]Def, 0, len(scheds))
	for _, r := range scheds {
		d := Def{ScheduleID: r.ID, ClusterID: r.ClusterID, GreenhouseID: r.GreenhouseID, RecipeID: r.RecipeID,
			GreenhouseNo: int(r.GreenhouseNo), StartTime: time.Duration(r.StartTime.Microseconds) * time.Microsecond,
			Duration: fs.durationOf(r.ClusterID, r.PreS, r.DoseS, r.FlushS)}
		for _, day := range r.DaysOfWeek {
			d.Days = append(d.Days, int(day))
		}
		if r.ValidFrom.Valid {
			d.ValidFrom = &r.ValidFrom.Time
		}
		if r.ValidTo.Valid {
			d.ValidTo = &r.ValidTo.Time
		}
		defs = append(defs, d)
	}
	jobs, err := s.Q.ListFarmJobsForPlan(ctx, store.ListFarmJobsForPlanParams{FarmID: f.ID, FromTs: from, ToTs: to})
	if err != nil {
		return nil, err
	}
	var fixed []Busy
	for _, r := range jobs {
		j := r.Job
		dur := fs.durationOf(j.ClusterID, r.PreS, r.DoseS, r.FlushS)
		replaceable := j.Source == "schedule" && (j.State == "planned" || j.State == "synced") && j.PlannedStartAt.After(now)
		fs.lockedIDs[j.ID] = !replaceable
		switch {
		case replaceable:
			fs.old[j.ID] = j
		case j.State == "running":
			start := j.StartAt
			if j.StartedAt != nil {
				start = *j.StartedAt
			}
			fixed = append(fixed, Busy{JobID: j.ID, ClusterID: j.ClusterID, Start: start, End: start.Add(dur)})
			fs.locked = append(fs.locked, model.JobFrom(j, r.GreenhouseNo))
		case j.State == "planned" || j.State == "synced": // due or overdue, may start any moment
			fixed = append(fixed, Busy{JobID: j.ID, ClusterID: j.ClusterID, Start: j.StartAt, End: j.StartAt.Add(dur)})
			fs.locked = append(fs.locked, model.JobFrom(j, r.GreenhouseNo))
		default:
			fs.locked = append(fs.locked, model.JobFrom(j, r.GreenhouseNo))
		}
	}
	fs.input = Input{From: from, To: to, Loc: loc, MaxPumps: int(f.MaxConcurrentPumps), Defs: defs, Fixed: fixed}
	return fs, nil
}

func (s *Scheduler) planFarm(ctx context.Context, f store.Farm, dirty map[int64]bool) error {
	now := s.Now()
	fs, err := s.load(ctx, f, now, now.Add(Horizon))
	if err != nil {
		return err
	}
	placements := Plan(fs.input)

	byCluster := map[int64][]Placement{}
	newIDs := map[string]bool{}
	changed := map[int64]bool{}
	var resend []string
	for _, p := range placements {
		if fs.lockedIDs[p.JobID] {
			continue // already started or finished under this id; never rewrite it
		}
		byCluster[p.ClusterID] = append(byCluster[p.ClusterID], p)
		newIDs[p.JobID] = true
		o, ok := fs.old[p.JobID]
		switch {
		case !ok || !o.StartAt.Equal(p.Start) || o.RecipeID != p.RecipeID || o.GreenhouseID != p.GreenhouseID:
			changed[p.ClusterID] = true
		case dirty[p.RecipeID]:
			changed[p.ClusterID] = true
			resend = append(resend, p.JobID)
		}
	}
	removed := map[int64][]string{}
	for id, o := range fs.old {
		if !newIDs[id] {
			removed[o.ClusterID] = append(removed[o.ClusterID], id)
			changed[o.ClusterID] = true
		}
	}
	if len(changed) == 0 {
		return nil
	}

	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	q := s.Q.WithTx(tx)
	versions := map[int64]int64{}
	for cid := range changed {
		if ids := removed[cid]; len(ids) > 0 {
			if err := q.DeleteReplaceableJobs(ctx, ids); err != nil {
				return err
			}
		}
		for _, p := range byCluster[cid] {
			sid := p.ScheduleID
			if err := q.UpsertScheduledJob(ctx, store.UpsertScheduledJobParams{ID: p.JobID, ScheduleID: &sid, ClusterID: p.ClusterID,
				GreenhouseID: p.GreenhouseID, RecipeID: p.RecipeID, StartAt: p.Start, PlannedStartAt: p.Planned}); err != nil {
				return err
			}
		}
		if versions[cid], err = q.BumpScheduleVersion(ctx, cid); err != nil {
			return err
		}
	}
	if len(resend) > 0 {
		if err := q.ResetJobsPlanned(ctx, resend); err != nil {
			return err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	for cid, v := range versions {
		dev := fs.devices[cid]
		s.Live.Update(dev, false, func(x *live.State) { x.DesiredSchedule = v })
		s.Log.Info("schedule changed", "cluster", cid, "schedule_version", v, "jobs", len(byCluster[cid]), "removed", len(removed[cid]))
		go func() {
			if _, err := s.Syncer.SendSchedule(context.Background(), dev, command.DefaultWait); err != nil {
				s.Log.Error("send schedule", "device", dev, "err", err)
			}
		}()
	}
	return nil
}

// markMissed: due + MissedAfter passed, still planned/synced (no job_step) → missed + alarm.
func (s *Scheduler) markMissed(ctx context.Context) error {
	rows, err := s.Q.MarkMissedJobs(ctx, s.Now().Add(-MissedAfter))
	if err != nil {
		return err
	}
	for _, j := range rows {
		v := s.pushJob(ctx, j.ID)
		if v == nil {
			continue
		}
		if _, _, err := s.Alerts.Raise(ctx, alert.Alert{ClusterID: &j.ClusterID, DeviceID: v.DeviceID, JobID: j.ID,
			Code: protocol.AlarmJobMissed, Source: "server", Message: "no start event within 5 min of " + j.StartAt.Format(time.RFC3339)}); err != nil {
			s.Log.Error("raise job_missed", "job", j.ID, "err", err)
		}
	}
	return nil
}

// pushJob sends job_update for one job and returns its view (nil if gone).
func (s *Scheduler) pushJob(ctx context.Context, id string) *store.GetJobViewRow {
	v, err := s.Q.GetJobView(ctx, id)
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			s.Log.Error("job view", "job", id, "err", err)
		}
		return nil
	}
	s.Hub.Publish(ws.Msg{Type: ws.TypeJobUpdate, FarmID: &v.FarmID, ClusterID: &v.Job.ClusterID, DeviceID: v.DeviceID,
		Data: model.JobFrom(v.Job, v.GreenhouseNo)})
	return &v
}

// OnAck applies the job side effects of acks: run_now refused → job failed; sync_schedule ok → jobs synced.
func (s *Scheduler) OnAck(ctx context.Context, cmd model.Command, ack protocol.Ack) {
	var c protocol.Cmd
	if err := json.Unmarshal(cmd.Payload, &c); err != nil {
		return
	}
	switch {
	case cmd.Type == protocol.CmdRunNow && !ack.OK && c.Job != nil:
		s.failJob(ctx, c.Job.JobID, ack.Reason)
	case cmd.Type == protocol.CmdSyncSchedule && ack.OK && len(c.Jobs) > 0:
		ids := make([]string, len(c.Jobs))
		for i, j := range c.Jobs {
			ids[i] = j.JobID
		}
		if err := s.Q.MarkJobsSynced(ctx, ids); err != nil {
			s.Log.Error("mark jobs synced", "device", cmd.DeviceID, "err", err)
		}
	}
}

func (s *Scheduler) failJob(ctx context.Context, id, reason string) {
	if _, err := s.Q.FailJob(ctx, store.FailJobParams{ID: id, FaultCode: reason}); err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			s.Log.Error("fail job", "job", id, "err", err)
		}
		return
	}
	s.pushJob(ctx, id)
}

// FailJob marks a not-yet-started job failed (e.g. its run_now could not be published).
func (s *Scheduler) FailJob(ctx context.Context, id, reason string) { s.failJob(ctx, id, reason) }

// PreviewJob is a job as planning would produce it.
type PreviewJob struct {
	model.Job
	Conflict string `json:"conflict,omitempty"`
}

type Warning struct {
	JobID   string `json:"job_id"`
	Kind    string `json:"kind"` // shifted (pump limit) | overlap (same cluster)
	Message string `json:"message"`
}

// Preview runs the same planning as the scheduler for [from, to] without writing anything.
func (s *Scheduler) Preview(ctx context.Context, farmID int64, from, to time.Time) ([]PreviewJob, []Warning, error) {
	f, err := s.Q.GetFarm(ctx, farmID)
	if err != nil {
		return nil, nil, err
	}
	now := s.Now()
	planFrom := from
	if planFrom.Before(now) {
		planFrom = now
	}
	fs, err := s.load(ctx, f, from, to)
	if err != nil {
		return nil, nil, err
	}
	fs.input.From = planFrom
	items := []PreviewJob{}
	warnings := []Warning{}
	for _, j := range fs.locked {
		if !j.StartAt.Before(from) && !j.StartAt.After(to) {
			items = append(items, PreviewJob{Job: j})
		}
	}
	for _, p := range Plan(fs.input) {
		if fs.lockedIDs[p.JobID] {
			continue
		}
		sid := p.ScheduleID
		j := model.Job{ID: p.JobID, ScheduleID: &sid, ClusterID: p.ClusterID, GreenhouseID: p.GreenhouseID, GreenhouseNo: p.GreenhouseNo,
			RecipeID: p.RecipeID, StartAt: p.Start, PlannedStartAt: p.Planned, Shifted: !p.Start.Equal(p.Planned), State: "planned", Source: "schedule"}
		if o, ok := fs.old[p.JobID]; ok && o.StartAt.Equal(p.Start) {
			j.State = o.State // "synced" badge
		}
		items = append(items, PreviewJob{Job: j, Conflict: p.Conflict})
		if p.Conflict != "" {
			kind, why := "shifted", "pump limit"
			if p.Conflict == ConflictCluster {
				kind, why = "overlap", "cluster busy"
			}
			warnings = append(warnings, Warning{JobID: p.JobID, Kind: kind, Message: fmt.Sprintf("%s: %s → %s (%s)", p.JobID,
				p.Planned.In(fs.loc).Format("15:04"), p.Start.In(fs.loc).Format("15:04:05"), why)})
		}
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].StartAt.Before(items[j].StartAt) })
	return items, warnings, nil
}
