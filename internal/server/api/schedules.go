package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"ferti/internal/server/model"
	"ferti/internal/server/scheduler"
	"ferti/internal/server/store"
)

type schedFields struct {
	start    pgtype.Time
	end      pgtype.Time // invalid when runs == 1
	runs     int16
	days     []int16
	from, to pgtype.Date
}

func clock(t time.Time) pgtype.Time {
	return pgtype.Time{Microseconds: int64(t.Hour()*3600+t.Minute()*60) * 1_000_000, Valid: true}
}

// resolveRepeat validates runs/end_time against the start time (runs 0 = 1; a single run has no end_time).
func resolveRepeat(sc *model.Schedule, start time.Time) (end pgtype.Time, runs int16, err error) {
	if sc.Runs == 0 {
		sc.Runs = 1
	}
	if sc.Runs < 1 || sc.Runs > 24 {
		return end, 0, badReq("runs must be 1..24")
	}
	if sc.Runs == 1 {
		sc.EndTime = nil
		return end, 1, nil
	}
	if sc.EndTime == nil {
		return end, 0, badReq("end_time is required when runs > 1")
	}
	e, err := time.Parse("15:04", *sc.EndTime)
	if err != nil {
		if e, err = time.Parse("15:04:05", *sc.EndTime); err != nil {
			return end, 0, badReq("end_time must be HH:MM")
		}
	}
	if !e.After(start) {
		return end, 0, badReq("end_time must be after start_time (same day)")
	}
	if e.Sub(start)/time.Duration(sc.Runs-1) < time.Minute {
		return end, 0, badReq("runs are less than 1 minute apart; lower runs or widen the window")
	}
	es := e.Format("15:04")
	sc.EndTime = &es
	return clock(e), int16(sc.Runs), nil
}

// resolveSchedule validates a schedule body against the DB and converts its fields.
func (s *Server) resolveSchedule(ctx context.Context, sc *model.Schedule) (schedFields, error) {
	var f schedFields
	c, err := s.Q.GetCluster(ctx, sc.ClusterID)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && inFarm(ctx, c.FarmID) != nil) {
		return f, badReq("cluster not found")
	} else if err != nil {
		return f, err
	}
	if sc.GreenhouseID != nil { // nil = every enabled greenhouse
		gh, err := s.Q.GetGreenhouse(ctx, *sc.GreenhouseID)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && gh.ClusterID != c.ID) {
			return f, badReq("greenhouse not found in this cluster")
		} else if err != nil {
			return f, err
		}
	}
	rc, err := s.Q.GetRecipe(ctx, sc.RecipeID)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && rc.FarmID != c.FarmID) {
		return f, badReq("recipe not found in this farm")
	} else if err != nil {
		return f, err
	}
	t, err := time.Parse("15:04", sc.StartTime)
	if err != nil {
		if t, err = time.Parse("15:04:05", sc.StartTime); err != nil {
			return f, badReq("start_time must be HH:MM")
		}
	}
	f.start = clock(t)
	sc.StartTime = t.Format("15:04")
	if f.end, f.runs, err = resolveRepeat(sc, t); err != nil {
		return f, err
	}

	if len(sc.DaysOfWeek) == 0 {
		return f, badReq("days_of_week must not be empty")
	}
	days := slices.Clone(sc.DaysOfWeek)
	slices.Sort(days)
	days = slices.Compact(days)
	for _, d := range days {
		if d < 1 || d > 7 {
			return f, badReq("days_of_week values must be 1..7 (ISO, Monday = 1)")
		}
		f.days = append(f.days, int16(d))
	}
	date := func(p *string) (pgtype.Date, error) {
		if p == nil || *p == "" {
			return pgtype.Date{}, nil
		}
		d, err := time.Parse(time.DateOnly, *p)
		if err != nil {
			return pgtype.Date{}, badReq("dates must be YYYY-MM-DD")
		}
		return pgtype.Date{Time: d, Valid: true}, nil
	}
	if f.from, err = date(sc.ValidFrom); err != nil {
		return f, err
	}
	if f.to, err = date(sc.ValidTo); err != nil {
		return f, err
	}
	if f.from.Valid && f.to.Valid && f.from.Time.After(f.to.Time) {
		return f, badReq("valid_from must be ≤ valid_to")
	}
	return f, nil
}

func (s *Server) listSchedules(w http.ResponseWriter, r *http.Request) {
	cluster, err := queryID(r, "cluster_id")
	if err != nil {
		s.writeErr(w, err)
		return
	}
	farm, err := queryID(r, "farm_id")
	if err != nil {
		s.writeErr(w, err)
		return
	}
	rows, err := s.Q.ListSchedules(r.Context(), store.ListSchedulesParams{ClusterID: cluster, FarmID: farm, ScopeFarmID: who(r.Context()).FarmID})
	if err != nil {
		s.writeErr(w, err)
		return
	}
	out := model.Items[model.Schedule]{Items: make([]model.Schedule, 0, len(rows))}
	for _, sc := range rows {
		out.Items = append(out.Items, model.ScheduleFrom(sc))
	}
	writeJSON(w, http.StatusOK, out)
}

// scheduleParam loads the schedule from the URL; other farms' schedules are 404.
func (s *Server) scheduleParam(r *http.Request) (store.Schedule, error) {
	id, err := idParam(r)
	if err != nil {
		return store.Schedule{}, err
	}
	sc, err := s.Q.GetSchedule(r.Context(), id)
	if err != nil {
		return sc, err
	}
	c, err := s.Q.GetCluster(r.Context(), sc.ClusterID)
	if err != nil {
		return sc, err
	}
	return sc, inFarm(r.Context(), c.FarmID)
}

func (s *Server) getSchedule(w http.ResponseWriter, r *http.Request) {
	sc, err := s.scheduleParam(r)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, model.ScheduleFrom(sc))
}

func (s *Server) createSchedule(w http.ResponseWriter, r *http.Request) {
	sc := model.Schedule{Enabled: true}
	if err := decode(w, r, &sc); err != nil {
		s.writeErr(w, err)
		return
	}
	f, err := s.resolveSchedule(r.Context(), &sc)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	row, err := s.Q.CreateSchedule(r.Context(), store.CreateScheduleParams{ClusterID: sc.ClusterID, GreenhouseID: sc.GreenhouseID,
		RecipeID: sc.RecipeID, StartTime: f.start, EndTime: f.end, Runs: f.runs, DaysOfWeek: f.days, ValidFrom: f.from, ValidTo: f.to, Enabled: sc.Enabled})
	if err != nil {
		s.writeErr(w, err)
		return
	}
	s.Sched.Trigger()
	writeJSON(w, http.StatusCreated, model.ScheduleFrom(row))
}

func (s *Server) patchSchedule(w http.ResponseWriter, r *http.Request) {
	cur, err := s.scheduleParam(r)
	id := cur.ID
	if err != nil {
		s.writeErr(w, err)
		return
	}
	sc := model.ScheduleFrom(cur)
	if err := decode(w, r, &sc); err != nil {
		s.writeErr(w, err)
		return
	}
	sc.ID = id
	f, err := s.resolveSchedule(r.Context(), &sc)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	row, err := s.Q.UpdateSchedule(r.Context(), store.UpdateScheduleParams{ID: id, ClusterID: sc.ClusterID, GreenhouseID: sc.GreenhouseID,
		RecipeID: sc.RecipeID, StartTime: f.start, EndTime: f.end, Runs: f.runs, DaysOfWeek: f.days, ValidFrom: f.from, ValidTo: f.to, Enabled: sc.Enabled})
	if err != nil {
		s.writeErr(w, err)
		return
	}
	s.Sched.Trigger()
	writeJSON(w, http.StatusOK, model.ScheduleFrom(row))
}

func (s *Server) deleteSchedule(w http.ResponseWriter, r *http.Request) {
	cur, err := s.scheduleParam(r)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	n, err := s.Q.DeleteSchedule(r.Context(), cur.ID)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	if n == 0 {
		s.writeErr(w, model.Err(http.StatusNotFound, "not_found", "schedule not found"))
		return
	}
	s.Sched.Trigger() // its future jobs are removed and the devices re-synced
	w.WriteHeader(http.StatusNoContent)
}

// previewRange parses from/to (RFC3339); both default to now → +48 h.
func previewRange(from, to string) (time.Time, time.Time, error) {
	f, t := time.Now(), time.Time{}
	var err error
	if from != "" {
		if f, err = time.Parse(time.RFC3339, from); err != nil {
			return f, t, badReq("from: RFC3339 expected")
		}
	}
	if to != "" {
		if t, err = time.Parse(time.RFC3339, to); err != nil {
			return f, t, badReq("to: RFC3339 expected")
		}
	} else {
		t = f.Add(scheduler.Horizon)
	}
	if !f.Before(t) || t.Sub(f) > 14*24*time.Hour {
		return f, t, badReq("need from < to, range ≤ 14 days")
	}
	return f, t, nil
}

func (s *Server) previewSchedules(w http.ResponseWriter, r *http.Request) {
	farm, err := queryID(r, "farm_id")
	if err != nil || farm == nil {
		s.writeErr(w, badReq("farm_id required"))
		return
	}
	if err := inFarm(r.Context(), *farm); err != nil {
		s.writeErr(w, err)
		return
	}
	from, to, err := previewRange(r.URL.Query().Get("from"), r.URL.Query().Get("to"))
	if err != nil {
		s.writeErr(w, err)
		return
	}
	s.writePreview(w, r.Context(), *farm, from, to, nil)
}

func (s *Server) writePreview(w http.ResponseWriter, ctx context.Context, farm int64, from, to time.Time, draft *scheduler.Draft) {
	items, warnings, err := s.Sched.Preview(ctx, farm, from, to, draft)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "warnings": warnings})
}

// previewDraft plans the farm's schedules plus an unsaved one; nothing is stored.
func (s *Server) previewDraft(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Schedule  model.Schedule `json:"schedule"`
		ReplaceID int64          `json:"replace_id"`
		From      string         `json:"from"`
		To        string         `json:"to"`
	}
	if err := decode(w, r, &body); err != nil {
		s.writeErr(w, err)
		return
	}
	sc := body.Schedule
	f, err := s.resolveSchedule(r.Context(), &sc) // also checks the cluster is in the caller's farm
	if err != nil {
		s.writeErr(w, err)
		return
	}
	if body.From == "" || body.To == "" {
		s.writeErr(w, badReq("from and to required"))
		return
	}
	from, to, err := previewRange(body.From, body.To)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	c, err := s.Q.GetCluster(r.Context(), sc.ClusterID)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	d := &scheduler.Draft{ReplaceID: body.ReplaceID, ClusterID: sc.ClusterID, RecipeID: sc.RecipeID, GreenhouseID: sc.GreenhouseID,
		StartTime: time.Duration(f.start.Microseconds) * time.Microsecond, EndTime: time.Duration(f.end.Microseconds) * time.Microsecond,
		Runs: sc.Runs}
	for _, day := range f.days {
		d.Days = append(d.Days, int(day))
	}
	if f.from.Valid {
		d.ValidFrom = &f.from.Time
	}
	if f.to.Valid {
		d.ValidTo = &f.to.Time
	}
	s.writePreview(w, r.Context(), c.FarmID, from, to, d)
}
