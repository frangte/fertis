package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"ferti/internal/server/command"
	"ferti/internal/server/live"
	"ferti/internal/server/model"
	"ferti/internal/server/store"
	"ferti/pkg/protocol"
)

func badReq(format string, a ...any) error {
	return model.Err(http.StatusBadRequest, "bad_request", fmt.Sprintf(format, a...))
}

func (s *Server) clusterParam(r *http.Request) (store.Cluster, error) {
	id, err := idParam(r)
	if err != nil {
		return store.Cluster{}, err
	}
	c, err := s.Q.GetCluster(r.Context(), id)
	if err != nil {
		return c, err
	}
	return c, inFarm(r.Context(), c.FarmID)
}

func (s *Server) getCluster(w http.ResponseWriter, r *http.Request) {
	c, err := s.clusterParam(r)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	ghs, err := s.Q.ListGreenhousesByCluster(r.Context(), c.ID)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"cluster": model.ClusterFrom(c, ghs), "live": s.liveFor(c.DeviceID)})
}

type configPatch struct {
	Name        *string `json:"name"`
	Greenhouses []struct {
		No      int     `json:"no"`
		Name    *string `json:"name"`
		Enabled *bool   `json:"enabled"`
	} `json:"greenhouses"`
	DosingPairs []struct {
		No      int     `json:"no"`
		Name    *string `json:"name"`
		Enabled *bool   `json:"enabled"`
	} `json:"dosing_pairs"`
	Thresholds  json.RawMessage          `json:"thresholds"` // Partial<Thresholds>, merged into the current values
	Floats      map[string]int           `json:"floats"`     // nil = unchanged, {} = clear
	Telemetry   *protocol.TelemetryCfg   `json:"telemetry"`
	Circulation *protocol.CirculationCfg `json:"circulation"` // whole value; job and utc_offset_s are filled on send
}

func cleanName(p *string) (string, error) {
	n := strings.TrimSpace(*p)
	if n == "" || utf8.RuneCountInString(n) > 80 {
		return "", badReq("names must be 1..80 chars")
	}
	return n, nil
}

func validateThresholds(t protocol.Thresholds) error {
	for name, v := range map[string]int{"t_trip_ms": t.TTripMS, "t_rise_s": t.TRiseS, "t_low_s": t.TLowS, "t_valve_s": t.TValveS,
		"t_relief_s": t.TReliefS, "t_ec_s": t.TECS, "t_ec_rise_s": t.TECRiseS} {
		if v <= 0 {
			return badReq("%s must be > 0", name)
		}
	}
	d := t.WithDefaults()
	if d.PMinBar <= 0 || d.PTripBar <= d.PMinBar || d.PTripBar > 10 {
		return badReq("need 0 < p_min_bar < p_trip_bar ≤ 10")
	}
	if d.PIdleBar >= d.PMinBar {
		return badReq("p_idle_bar must be < p_min_bar")
	}
	return nil
}

// applyPatch merges p into cfg (and returns the new cluster name); it validates everything.
func applyPatch(cfg *protocol.DeviceConfig, name string, p configPatch) (string, error) {
	if p.Name != nil {
		n, err := cleanName(p.Name)
		if err != nil {
			return "", err
		}
		name = n
	}
	for _, g := range p.Greenhouses {
		i := -1
		for j := range cfg.Greenhouses {
			if cfg.Greenhouses[j].No == g.No {
				i = j
			}
		}
		if i < 0 {
			return "", badReq("greenhouse %d does not exist in this cluster", g.No)
		}
		if g.Name != nil {
			n, err := cleanName(g.Name)
			if err != nil {
				return "", err
			}
			cfg.Greenhouses[i].Name = n
		}
		if g.Enabled != nil {
			cfg.Greenhouses[i].Enabled = *g.Enabled
		}
	}
	for _, d := range p.DosingPairs {
		if d.No < 1 || d.No > 5 {
			return "", badReq("dosing pair must be 1..5")
		}
		i := -1
		for j := range cfg.DosingPairs {
			if cfg.DosingPairs[j].No == d.No {
				i = j
			}
		}
		if i < 0 {
			cfg.DosingPairs = append(cfg.DosingPairs, protocol.DosingPairCfg{No: d.No, Name: fmt.Sprintf("Cặp %d", d.No), Enabled: true})
			i = len(cfg.DosingPairs) - 1
		}
		if d.Name != nil {
			n, err := cleanName(d.Name)
			if err != nil {
				return "", err
			}
			cfg.DosingPairs[i].Name = n
		}
		if d.Enabled != nil {
			cfg.DosingPairs[i].Enabled = *d.Enabled
		}
	}
	if len(p.Thresholds) > 0 {
		if err := json.Unmarshal(p.Thresholds, &cfg.Thresholds); err != nil {
			return "", badReq("thresholds: %v", err)
		}
		if err := validateThresholds(cfg.Thresholds); err != nil {
			return "", err
		}
	}
	if p.Floats != nil {
		for k, v := range p.Floats {
			if (k != "DI6" && k != "DI7") || v < 1 || v > 10 {
				return "", badReq("floats: keys DI6/DI7, tank 1..10")
			}
		}
		cfg.Floats = p.Floats
	}
	if p.Telemetry != nil {
		t := *p.Telemetry
		if t.RunningMS < 200 || t.IdleMS < t.RunningMS || t.IdleMS > 3_600_000 {
			return "", badReq("telemetry: 200 ≤ running_ms ≤ idle_ms ≤ 3600000")
		}
		cfg.Telemetry = t
	}
	if ci := p.Circulation; ci != nil {
		inDay := func(m int) bool { return m >= 0 && m < 1440 }
		okWindow := func(rest, from, to int) bool { return rest >= 0 && rest <= 86400 && inDay(from) && inDay(to) }
		if !okWindow(ci.RestS, ci.FromMin, ci.ToMin) || (ci.Enabled && ci.RecipeID <= 0) {
			return "", badReq("circulation: recipe_id required when enabled, 0 ≤ rest_s ≤ 86400, from_min/to_min 0..1439")
		}
		seen := map[int]bool{}
		for _, g := range ci.Greenhouses {
			if seen[g.No] || !slices.ContainsFunc(cfg.Greenhouses, func(c protocol.GreenhouseCfg) bool { return c.No == g.No }) {
				return "", badReq("circulation: greenhouse %d is not in this cluster or is listed twice", g.No)
			}
			if !okWindow(g.RestS, g.FromMin, g.ToMin) {
				return "", badReq("circulation: greenhouse %d: 0 ≤ rest_s ≤ 86400, from_min/to_min 0..1439", g.No)
			}
			seen[g.No] = true
		}
		ci.Job, ci.UTCOffsetS = nil, 0
		cfg.Circulation = *ci
	}
	return name, nil
}

func (s *Server) patchConfig(w http.ResponseWriter, r *http.Request) {
	cur, err := s.clusterParam(r)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	var p configPatch
	if err := decode(w, r, &p); err != nil {
		s.writeErr(w, err)
		return
	}
	c, err := s.updateConfig(r.Context(), cur.ID, p)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	s.Live.Update(c.DeviceID, false, func(x *live.State) { x.DesiredConfig = c.ConfigVersion })
	s.Sched.Trigger() // thresholds change job durations; disabled greenhouses drop their jobs
	res, err := s.Syncer.SendConfig(r.Context(), c.DeviceID, command.DefaultWait)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) updateConfig(ctx context.Context, id int64, p configPatch) (store.Cluster, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return store.Cluster{}, err
	}
	defer tx.Rollback(ctx)
	q := s.Q.WithTx(tx)
	c, err := q.GetClusterForUpdate(ctx, id)
	if err != nil {
		return store.Cluster{}, err
	}
	var cfg protocol.DeviceConfig
	if err := json.Unmarshal(c.Config, &cfg); err != nil {
		return store.Cluster{}, err
	}
	name, err := applyPatch(&cfg, c.Name, p)
	if err != nil {
		return store.Cluster{}, err
	}
	if id := cfg.Circulation.RecipeID; p.Circulation != nil && id > 0 {
		if rc, err := q.GetRecipe(ctx, id); err != nil || rc.FarmID != c.FarmID {
			return store.Cluster{}, badReq("circulation: recipe not found in this farm")
		}
	}
	for _, g := range cfg.Greenhouses {
		if err := q.UpdateGreenhouse(ctx, store.UpdateGreenhouseParams{ClusterID: c.ID, No: int16(g.No), Name: g.Name, Enabled: g.Enabled}); err != nil {
			return store.Cluster{}, err
		}
	}
	cfg.ConfigVersion = c.ConfigVersion + 1
	raw, _ := json.Marshal(cfg)
	c, err = q.UpdateClusterConfig(ctx, store.UpdateClusterConfigParams{ID: c.ID, Name: name, Config: raw, ConfigVersion: cfg.ConfigVersion})
	if err != nil {
		return store.Cluster{}, err
	}
	return c, tx.Commit(ctx)
}

func (s *Server) ping(w http.ResponseWriter, r *http.Request) {
	c, err := s.clusterParam(r)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	if st := s.liveFor(c.DeviceID); !st.Online {
		s.writeErr(w, model.Err(http.StatusConflict, "device_offline", "device is offline"))
		return
	}
	res, err := s.Bus.Send(r.Context(), c.DeviceID, protocol.Cmd{Type: protocol.CmdPing}, command.DefaultWait)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) commands(w http.ResponseWriter, r *http.Request) {
	c, err := s.clusterParam(r)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	rows, err := s.Q.ListCommandsByDevice(r.Context(), store.ListCommandsByDeviceParams{DeviceID: c.DeviceID, Limit: int32(limit)})
	if err != nil {
		s.writeErr(w, err)
		return
	}
	out := model.Items[model.Command]{Items: make([]model.Command, 0, len(rows))}
	for _, c := range rows {
		out.Items = append(out.Items, model.CommandFrom(c))
	}
	writeJSON(w, http.StatusOK, out)
}

func parseRange(r *http.Request) (from, to time.Time, err error) {
	to = time.Now()
	if v := r.URL.Query().Get("to"); v != "" {
		if to, err = time.Parse(time.RFC3339, v); err != nil {
			return from, to, badReq("to: RFC3339 expected")
		}
	}
	from = to.Add(-15 * time.Minute)
	if v := r.URL.Query().Get("from"); v != "" {
		if from, err = time.Parse(time.RFC3339, v); err != nil {
			return from, to, badReq("from: RFC3339 expected")
		}
	}
	if !from.Before(to) || to.Sub(from) > 800*24*time.Hour {
		return from, to, badReq("need from < to, range ≤ 800 days")
	}
	return from, to, nil
}

func (s *Server) telemetry(w http.ResponseWriter, r *http.Request) {
	c, err := s.clusterParam(r)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	from, to, err := parseRange(r)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	bucket := r.URL.Query().Get("bucket")
	if bucket == "" {
		switch span := to.Sub(from); {
		case span <= 2*time.Hour:
			bucket = "raw"
		case span <= 3*24*time.Hour:
			bucket = "1m"
		default:
			bucket = "1h"
		}
	}
	ctx := r.Context()
	var pts []model.TelemetryPoint
	switch bucket {
	case "raw":
		var rows []store.TelemetryRawRow
		rows, err = s.Q.TelemetryRaw(ctx, store.TelemetryRawParams{DeviceID: c.DeviceID, FromTs: from, ToTs: to})
		for _, t := range rows {
			pts = append(pts, model.TelemetryPoint{TS: t.Ts, Seq: &t.Seq, PressureBar: t.PressureBar, Pressure2Bar: t.Pressure2Bar, EC: t.Ec,
				PH: t.Ph, WaterTempC: t.WaterTempC, Replayed: t.Replayed, State: t.State, B8Relays: t.B8Relays, E8Relays: t.E8Relays})
		}
	case "10s":
		pts, err = s.bucketed(ctx, c.DeviceID, from, to, 10)
	case "1h":
		pts, err = s.bucketed(ctx, c.DeviceID, from, to, 3600)
	case "1m":
		pts, err = s.minuteAgg(ctx, c.DeviceID, from, to)
	default:
		err = badReq("bucket must be raw, 10s, 1m or 1h")
	}
	if err != nil {
		s.writeErr(w, err)
		return
	}
	if pts == nil {
		pts = []model.TelemetryPoint{}
	}
	writeJSON(w, http.StatusOK, model.Items[model.TelemetryPoint]{Items: pts})
}

// bucketed averages raw telemetry (plain pgx: sqlc mistypes avg() as non-null).
func (s *Server) bucketed(ctx context.Context, deviceID string, from, to time.Time, secs float64) ([]model.TelemetryPoint, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT date_bin(make_interval(secs => $1), ts, TIMESTAMPTZ '2000-01-01') AS b,
		       avg(pressure_bar), avg(pressure2_bar), avg(ec), avg(ph), avg(water_temp_c), bool_or(replayed)
		FROM telemetry WHERE device_id = $2 AND ts >= $3 AND ts <= $4
		GROUP BY 1 ORDER BY 1 LIMIT 20000`, secs, deviceID, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.TelemetryPoint
	for rows.Next() {
		var p model.TelemetryPoint
		if err := rows.Scan(&p.TS, &p.PressureBar, &p.Pressure2Bar, &p.EC, &p.PH, &p.WaterTempC, &p.Replayed); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// minuteAgg reads the telemetry_1m continuous aggregate (materialized up to ~1 min ago).
func (s *Server) minuteAgg(ctx context.Context, deviceID string, from, to time.Time) ([]model.TelemetryPoint, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT bucket, pressure_bar, pressure2_bar, ec, ph, water_temp_c
		FROM telemetry_1m WHERE device_id = $1 AND bucket >= $2 AND bucket <= $3
		ORDER BY bucket LIMIT 20000`, deviceID, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.TelemetryPoint
	for rows.Next() {
		var p model.TelemetryPoint
		if err := rows.Scan(&p.TS, &p.PressureBar, &p.Pressure2Bar, &p.EC, &p.PH, &p.WaterTempC); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
