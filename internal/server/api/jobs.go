package api

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"ferti/internal/server/model"
	"ferti/internal/server/store"
	"ferti/pkg/protocol"
)

var jobStates = map[string]bool{"planned": true, "synced": true, "running": true, "done": true, "failed": true,
	"missed": true, "interrupted": true, "cancelled": true}

func optTime(r *http.Request, key string) (*time.Time, error) {
	v := r.URL.Query().Get(key)
	if v == "" {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339, v)
	if err != nil {
		return nil, badReq("%s: RFC3339 expected", key)
	}
	return &t, nil
}

func (s *Server) listJobs(w http.ResponseWriter, r *http.Request) {
	var p store.ListJobsParams
	var err error
	for key, dst := range map[string]**int64{"cluster_id": &p.ClusterID, "greenhouse_id": &p.GreenhouseID, "farm_id": &p.FarmID} {
		if *dst, err = queryID(r, key); err != nil {
			s.writeErr(w, err)
			return
		}
	}
	if st := r.URL.Query().Get("state"); st != "" {
		if !jobStates[st] {
			s.writeErr(w, badReq("unknown state %q", st))
			return
		}
		p.State = &st
	}
	if p.FromTs, err = optTime(r, "from"); err != nil {
		s.writeErr(w, err)
		return
	}
	if p.ToTs, err = optTime(r, "to"); err != nil {
		s.writeErr(w, err)
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	p.Lim = int32(limit)
	p.ScopeFarmID = who(r.Context()).FarmID
	rows, err := s.Q.ListJobs(r.Context(), p)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	out := model.Items[model.Job]{Items: make([]model.Job, 0, len(rows))}
	for _, j := range rows {
		out.Items = append(out.Items, model.JobFrom(j.Job, j.GreenhouseNo))
	}
	writeJSON(w, http.StatusOK, out)
}

type jobStep struct {
	Step string    `json:"step"`
	TS   time.Time `json:"ts"`
}

func (s *Server) getJob(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v, err := s.Q.GetJobView(ctx, chi.URLParam(r, "id"))
	if err == nil {
		err = inFarm(ctx, v.FarmID)
	}
	if err != nil {
		s.writeErr(w, err)
		return
	}
	evRows, err := s.Q.ListJobEvents(ctx, &v.Job.ID)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	events := make([]model.Event, 0, len(evRows))
	steps := []jobStep{}
	for _, e := range evRows {
		events = append(events, model.Event{TS: e.Ts, ReceivedAt: e.ReceivedAt, Seq: e.Seq, Type: e.Type, Replayed: e.Replayed, Payload: e.Payload})
		if e.Type == protocol.EvJobStep {
			var ev protocol.Event
			var d protocol.JobStepData
			if json.Unmarshal(e.Payload, &ev) == nil && json.Unmarshal(ev.Data, &d) == nil {
				steps = append(steps, jobStep{Step: string(d.Step), TS: e.Ts})
			}
		}
	}
	pts := []model.TelemetryPoint{}
	if v.Job.StartedAt != nil {
		end := time.Now()
		if v.Job.EndedAt != nil {
			end = *v.Job.EndedAt
		}
		rows, err := s.Q.TelemetryRaw(ctx, store.TelemetryRawParams{DeviceID: v.DeviceID,
			FromTs: v.Job.StartedAt.Add(-30 * time.Second), ToTs: end.Add(30 * time.Second)})
		if err != nil {
			s.writeErr(w, err)
			return
		}
		for _, t := range rows {
			pts = append(pts, model.TelemetryPoint{TS: t.Ts, Seq: &t.Seq, PressureBar: t.PressureBar, Pressure2Bar: t.Pressure2Bar, EC: t.Ec,
				PH: t.Ph, WaterTempC: t.WaterTempC, Replayed: t.Replayed, State: t.State, B8Relays: t.B8Relays, E8Relays: t.E8Relays})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"job": model.JobFrom(v.Job, v.GreenhouseNo), "steps": steps, "events": events, "telemetry": pts})
}

func (s *Server) listAlarms(w http.ResponseWriter, r *http.Request) {
	var p store.ListAlarmsParams
	q := r.URL.Query()
	if st := q.Get("state"); st != "" {
		if st != "open" && st != "closed" {
			s.writeErr(w, badReq("state must be open or closed"))
			return
		}
		p.State = &st
	}
	if sev := q.Get("severity"); sev != "" {
		if _, ok := map[string]bool{"critical": true, "high": true, "medium": true, "low": true}[sev]; !ok {
			s.writeErr(w, badReq("unknown severity"))
			return
		}
		p.Severity = &sev
	}
	var err error
	if p.ClusterID, err = queryID(r, "cluster_id"); err != nil {
		s.writeErr(w, err)
		return
	}
	p.ScopeFarmID = who(r.Context()).FarmID
	rows, err := s.Q.ListAlarms(r.Context(), p)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, model.Items[model.Alarm]{Items: rows})
}

func (s *Server) ackAlarm(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	var req struct {
		Note string `json:"note"`
	}
	if err := decode(w, r, &req); err != nil {
		s.writeErr(w, err)
		return
	}
	if req.Note = strings.TrimSpace(req.Note); utf8.RuneCountInString(req.Note) > 1000 {
		s.writeErr(w, badReq("note too long"))
		return
	}
	a, err := s.Alerts.Ack(r.Context(), id, req.Note, who(r.Context()).FarmID)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, a)
}
