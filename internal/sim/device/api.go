package device

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"time"

	"ferti/internal/sim/simapi"
	"ferti/pkg/protocol"
)

var jar, _ = cookiejar.New(nil)
var httpClient = &http.Client{Timeout: 5 * time.Second, Jar: jar}

// apiDo calls the backend. A nil body sends no payload; out may be nil.
// auth logs in as the superadmin first when the cookie jar has no session yet.
func (d *Device) apiDo(ctx context.Context, method, path string, body, out any, auth bool) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(d.cfg.API, "/")+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if auth && len(jar.Cookies(req.URL)) == 0 {
		login := map[string]string{"username": d.cfg.AdminUser, "password": d.cfg.AdminPass}
		if err := d.apiDo(ctx, http.MethodPost, "/api/v1/auth/login", login, nil, false); err != nil {
			return err
		}
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("%s %s: %d %s", method, path, resp.StatusCode, strings.TrimSpace(string(data)))
	}
	if out == nil {
		return nil
	}
	if raw, ok := out.(*json.RawMessage); ok {
		*raw = data
		return nil
	}
	return json.Unmarshal(data, out)
}

// credsFor returns MQTT credentials, provisioning via hello when there are none
// or the broker rejected the current ones. Called by the link loop.
func (d *Device) credsFor(ctx context.Context, rejected bool) (*Creds, string, error) {
	d.credMu.Lock()
	defer d.credMu.Unlock()
	if d.creds == nil || rejected {
		if rejected {
			d.note("warn", "device", "broker rejected credentials → hello again")
		}
		var resp protocol.HelloResponse
		req := protocol.HelloRequest{ID: d.cfg.ID, ClaimKey: d.cfg.ClaimKey, Model: Model, FWVersion: FWVersion, Greenhouses: d.cfg.Greenhouses}
		if err := d.apiDo(ctx, http.MethodPost, "/api/v1/devices/hello", req, &resp, false); err != nil {
			d.log.Warn("hello failed", "err", err)
			return nil, "", err
		}
		c := Creds{MQTTURL: resp.MQTTURL, MQTTUsername: resp.MQTTUsername, MQTTPassword: resp.MQTTPassword, ClaimState: string(resp.ClaimState)}
		if err := saveCreds(d.dir, c); err != nil {
			return nil, "", err
		}
		d.creds = &c
		d.broker.Store(c.MQTTURL)
		d.note("info", "device", fmt.Sprintf("provisioned (claim_state=%s)", c.ClaimState))
	}
	broker := d.cfg.Broker
	if broker == "" {
		broker = d.creds.MQTTURL
	}
	return d.creds, broker, nil
}

// serverState mirrors GET /api/v1/devices/{id}/server-state (docs/api.md).
type serverState struct {
	ClusterID       *int64              `json:"cluster_id"`
	Online          bool                `json:"online"`
	Status          *protocol.Status    `json:"status"`
	Telemetry       *protocol.Telemetry `json:"telemetry"`
	ReceivedAt      *time.Time          `json:"received_at"`
	LastPingRTTms   *int64              `json:"last_ping_rtt_ms"`
	ConfigVersion   int64               `json:"config_version"`
	ScheduleVersion int64               `json:"schedule_version"`
}

func (d *Device) fetchServerState(ctx context.Context) (*serverState, error) {
	var ss serverState
	if err := d.apiDo(ctx, http.MethodGet, "/api/v1/devices/"+d.cfg.ID+"/server-state", nil, &ss, true); err != nil {
		return nil, err
	}
	if ss.ClusterID != nil {
		d.cluster.Store(*ss.ClusterID)
	}
	if ss.LastPingRTTms != nil {
		d.pingRTT.Store(*ss.LastPingRTTms)
	}
	return &ss, nil
}

func (d *Device) comparePoller(ctx context.Context) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		now := d.clock.Now()
		if d.cfg.AdminUser == "" {
			d.compare.Store(&simapi.Compare{Error: "no ADMIN_USER", CheckedAt: protocol.T(now)})
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, 900*time.Millisecond)
		ss, err := d.fetchServerState(cctx)
		cancel()
		if err != nil {
			d.compare.Store(&simapi.Compare{Error: err.Error(), CheckedAt: protocol.T(now)})
			continue
		}
		snap := d.Snapshot()
		d.compare.Store(compareState(now, &snap, d.lastTel.Load(), ss))
	}
}

// compareState builds the "So sánh với server" panel (docs/hub-protocol.md).
// Device numbers are the last telemetry the device produced (what it measured
// and reported); state, mode and IO bits are the live controller view.
func compareState(now time.Time, s *simapi.Snapshot, dev *protocol.Telemetry, ss *serverState) *simapi.Compare {
	c := &simapi.Compare{CheckedAt: protocol.T(now), LagMs: -1}
	srv := ss.Telemetry
	var srvState protocol.State
	var srvMode protocol.Mode
	switch {
	case ss.Status != nil && ss.Status.State != "":
		srvState, srvMode = ss.Status.State, ss.Status.Mode
	case srv != nil:
		srvState, srvMode = srv.State, srv.Mode
	}
	add := func(name string, dv, sv any, match bool) {
		c.Fields = append(c.Fields, simapi.CompareField{Name: name, Device: dv, Server: sv, Match: match})
	}
	add("state", s.FW.State, srvState, s.FW.State == srvState)
	add("mode", s.FW.Mode, srvMode, s.FW.Mode == srvMode)
	num := func(name string, dv, sv func(*protocol.Telemetry) *float64, band float64) {
		var a, b *float64
		if dev != nil {
			a = dv(dev)
		}
		if srv != nil {
			b = sv(srv)
		}
		add(name, a, b, (a == nil && b == nil) || (a != nil && b != nil && math.Abs(*a-*b) <= band+1e-9))
	}
	num("pressure_bar", func(t *protocol.Telemetry) *float64 { return t.PressureBar }, func(t *protocol.Telemetry) *float64 { return t.PressureBar }, protocol.DeadbandPressure)
	num("ec", func(t *protocol.Telemetry) *float64 { return t.EC }, func(t *protocol.Telemetry) *float64 { return t.EC }, protocol.DeadbandEC)
	num("ph", func(t *protocol.Telemetry) *float64 { return t.PH }, func(t *protocol.Telemetry) *float64 { return t.PH }, protocol.DeadbandPH)
	bits := func(name string, dv [8]bool, sv func(*protocol.Telemetry) string) {
		var b string
		if srv != nil {
			b = sv(srv)
		}
		add(name, protocol.Bits(dv), b, protocol.Bits(dv) == b)
	}
	bits("b8_relays", s.IO.B8, func(t *protocol.Telemetry) string { return t.B8Relays })
	bits("e8_relays", s.IO.E8, func(t *protocol.Telemetry) string { return t.E8Relays })
	bits("di", s.IO.DI, func(t *protocol.Telemetry) string { return t.DI })
	add("config_version", s.FW.ConfigVersion, ss.ConfigVersion, s.FW.ConfigVersion == ss.ConfigVersion)
	add("schedule_version", s.FW.ScheduleVersion, ss.ScheduleVersion, s.FW.ScheduleVersion == ss.ScheduleVersion)

	if srv != nil && ss.ReceivedAt != nil {
		c.LagMs = ss.ReceivedAt.Sub(srv.TS.Time).Milliseconds()
		if dev != nil && dev.Seq > srv.Seq { // server is missing what the device already produced
			c.LagMs = max(c.LagMs, now.Sub(dev.TS.Time).Milliseconds())
		}
	}
	c.OK = srv != nil && c.LagMs >= 0 && c.LagMs < 2000
	for _, f := range c.Fields {
		c.OK = c.OK && f.Match
	}
	return c
}

// runNowServer proves the full loop UI → server → MQTT → device: it asks the
// backend to run a job on this device's cluster.
func (d *Device) runNowServer(req simapi.RunNowServerReq) simapi.Result {
	if req.GreenhouseNo < 1 || req.GreenhouseNo > 5 {
		return fail(protocol.ReasonInvalidGreenhouse)
	}
	if d.cfg.AdminUser == "" {
		return fail("no ADMIN_USER")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	cid := d.cluster.Load()
	if cid == 0 {
		if _, err := d.fetchServerState(ctx); err != nil {
			return fail(err.Error())
		}
		if cid = d.cluster.Load(); cid == 0 {
			return fail(protocol.ReasonNotAssigned)
		}
	}
	if req.RecipeID == 0 {
		var cl struct {
			Cluster struct {
				FarmID int64 `json:"farm_id"`
			} `json:"cluster"`
		}
		if err := d.apiDo(ctx, http.MethodGet, fmt.Sprintf("/api/v1/clusters/%d", cid), nil, &cl, true); err != nil {
			return fail(err.Error())
		}
		var recipes struct {
			Items []struct {
				ID int64 `json:"id"`
			} `json:"items"`
		}
		if err := d.apiDo(ctx, http.MethodGet, fmt.Sprintf("/api/v1/recipes?farm_id=%d", cl.Cluster.FarmID), nil, &recipes, true); err != nil {
			return fail(err.Error())
		}
		if len(recipes.Items) == 0 {
			return fail("no_recipe")
		}
		req.RecipeID = recipes.Items[0].ID
	}
	var raw json.RawMessage
	body := map[string]any{"greenhouse_no": req.GreenhouseNo, "recipe_id": req.RecipeID}
	if err := d.apiDo(ctx, http.MethodPost, fmt.Sprintf("/api/v1/clusters/%d/run-now", cid), body, &raw, true); err != nil {
		return fail(err.Error())
	}
	var cr struct {
		Ack *struct {
			OK     bool   `json:"ok"`
			Reason string `json:"reason"`
		} `json:"ack"`
	}
	_ = json.Unmarshal(raw, &cr)
	res := simapi.Result{OK: cr.Ack != nil && cr.Ack.OK, Data: raw}
	switch {
	case cr.Ack == nil:
		res.Reason = "no_ack"
	case !cr.Ack.OK:
		res.Reason = cr.Ack.Reason
	}
	d.note("info", "hub", fmt.Sprintf("server run-now greenhouse %d recipe %d → ok=%v %s", req.GreenhouseNo, req.RecipeID, res.OK, res.Reason))
	return res
}
