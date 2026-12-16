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
	days     []int16
	from, to pgtype.Date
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
	f.start = pgtype.Time{Microseconds: int64(t.Hour()*3600+t.Minute()*60) * 1_000_000, Valid: true}
	sc.StartTime = t.Format("15:04")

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
		RecipeID: sc.RecipeID, StartTime: f.start, DaysOfWeek: f.days, ValidFrom: f.from, ValidTo: f.to, Enabled: sc.Enabled})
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
		RecipeID: sc.RecipeID, StartTime: f.start, DaysOfWeek: f.days, ValidFrom: f.from, ValidTo: f.to, Enabled: sc.Enabled})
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
	from := time.Now()
	to := from.Add(scheduler.Horizon)
	if v := r.URL.Query().Get("from"); v != "" {
		if from, err = time.Parse(time.RFC3339, v); err != nil {
			s.writeErr(w, badReq("from: RFC3339 expected"))
			return
		}
	}
	if v := r.URL.Query().Get("to"); v != "" {
		if to, err = time.Parse(time.RFC3339, v); err != nil {
			s.writeErr(w, badReq("to: RFC3339 expected"))
			return
		}
	} else if r.URL.Query().Get("from") != "" {
		to = from.Add(scheduler.Horizon)
	}
	if !from.Before(to) || to.Sub(from) > 14*24*time.Hour {
		s.writeErr(w, badReq("need from < to, range ≤ 14 days"))
		return
	}
	items, warnings, err := s.Sched.Preview(r.Context(), *farm, from, to)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "warnings": warnings})
}
