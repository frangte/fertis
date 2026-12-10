package api

import (
	"net/http"
	"strings"
	"time"

	"ferti/internal/server/live"
	"ferti/internal/server/model"
	"ferti/internal/server/store"
)

type farmBody struct {
	Name               *string `json:"name"`
	Address            *string `json:"address"`
	MaxConcurrentPumps *int32  `json:"max_concurrent_pumps"`
	Timezone           *string `json:"timezone"`
	TenantID           *int64  `json:"tenant_id"`
}

func (b *farmBody) validate() error {
	bad := func(m string) error { return model.Err(http.StatusBadRequest, "bad_request", m) }
	if b.Name != nil {
		if *b.Name = strings.TrimSpace(*b.Name); *b.Name == "" || len(*b.Name) > 120 {
			return bad("name required (≤ 120 chars)")
		}
	}
	if b.MaxConcurrentPumps != nil && (*b.MaxConcurrentPumps < 1 || *b.MaxConcurrentPumps > 100) {
		return bad("max_concurrent_pumps must be 1..100")
	}
	if b.Timezone != nil {
		if _, err := time.LoadLocation(*b.Timezone); err != nil || *b.Timezone == "" {
			return bad("unknown timezone")
		}
	}
	if b.Address != nil && len(*b.Address) > 500 {
		return bad("address too long")
	}
	return nil
}

func (s *Server) listFarms(w http.ResponseWriter, r *http.Request) {
	rows, err := s.Q.ListFarms(r.Context())
	if err != nil {
		s.writeErr(w, err)
		return
	}
	out := model.Items[model.Farm]{Items: make([]model.Farm, 0, len(rows))}
	for _, f := range rows {
		if inFarm(r.Context(), f.ID) == nil {
			out.Items = append(out.Items, model.FarmFrom(f))
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) createFarm(w http.ResponseWriter, r *http.Request) {
	var b farmBody
	if err := decode(w, r, &b); err != nil {
		s.writeErr(w, err)
		return
	}
	if b.Name == nil {
		b.Name = new(string)
	}
	if err := b.validate(); err != nil {
		s.writeErr(w, err)
		return
	}
	p := store.CreateFarmParams{Name: *b.Name, MaxConcurrentPumps: 2, Timezone: "Asia/Ho_Chi_Minh"}
	if b.Address != nil {
		p.Address = *b.Address
	}
	if b.MaxConcurrentPumps != nil {
		p.MaxConcurrentPumps = *b.MaxConcurrentPumps
	}
	if b.Timezone != nil {
		p.Timezone = *b.Timezone
	}
	f, err := s.Q.CreateFarm(r.Context(), p)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, model.FarmFrom(f))
}

func (s *Server) updateFarm(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	var b farmBody
	if err := decode(w, r, &b); err != nil {
		s.writeErr(w, err)
		return
	}
	if err := b.validate(); err != nil {
		s.writeErr(w, err)
		return
	}
	f, err := s.Q.UpdateFarm(r.Context(), store.UpdateFarmParams{ID: id, Name: b.Name, Address: b.Address,
		MaxConcurrentPumps: b.MaxConcurrentPumps, Timezone: b.Timezone, TenantID: b.TenantID})
	if err != nil {
		s.writeErr(w, err)
		return
	}
	s.Sched.Trigger() // pump limit / timezone may move jobs
	writeJSON(w, http.StatusOK, model.FarmFrom(f))
}

type overviewCluster struct {
	Cluster            model.Cluster `json:"cluster"`
	Live               live.State    `json:"live"`
	OpenAlarms         int           `json:"open_alarms"`
	ActiveGreenhouseNo *int          `json:"active_greenhouse_no"`
}

func (s *Server) liveFor(deviceID string) live.State {
	st, ok := s.Live.Get(deviceID)
	if !ok {
		st = live.State{DeviceID: deviceID}
	}
	return st
}

// activeGreenhouse is the zone valve that is energized (B8 R1..R5), if any.
func activeGreenhouse(st live.State) *int {
	if st.Telemetry == nil {
		return nil
	}
	for i := 0; i < 5 && i < len(st.Telemetry.B8Relays); i++ {
		if st.Telemetry.B8Relays[i] == '1' {
			no := i + 1
			return &no
		}
	}
	return nil
}

func (s *Server) overview(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	ctx := r.Context()
	if err := inFarm(ctx, id); err != nil {
		s.writeErr(w, err)
		return
	}
	farm, err := s.Q.GetFarm(ctx, id)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	clusters, err := s.Q.ListClustersByFarm(ctx, id)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	ghs, err := s.Q.ListGreenhousesByFarm(ctx, id)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	counts, err := s.Q.CountOpenAlarmsByFarm(ctx, id)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	open := map[int64]int{}
	for _, c := range counts {
		if c.ClusterID != nil {
			open[*c.ClusterID] = int(c.N)
		}
	}
	out := make([]overviewCluster, 0, len(clusters))
	for _, c := range clusters {
		st := s.liveFor(c.DeviceID)
		out = append(out, overviewCluster{Cluster: model.ClusterFrom(c, ghs), Live: st, OpenAlarms: open[c.ID], ActiveGreenhouseNo: activeGreenhouse(st)})
	}
	writeJSON(w, http.StatusOK, map[string]any{"farm": model.FarmFrom(farm), "clusters": out})
}
