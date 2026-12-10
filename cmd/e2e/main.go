// Command e2e checks the acceptance criteria (docs/SPEC.md §13) against a running
// stack (make up, or make infra + make server). It starts its own simulators with
// run-unique ids on a dedicated hub port, creates its own farm, and prints PASS/FAIL
// per criterion. Run it through scripts/e2e.sh.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/coder/websocket"

	"ferti/internal/sim/simapi"
	"ferti/pkg/protocol"
)

var (
	apiBase = flag.String("api", envOr("E2E_API", "http://127.0.0.1:8080"), "backend base URL")
	port    = flag.Int("port", 7077, "hub port for the e2e simulators (not 7007, to avoid dev sims)")
	simBin  = flag.String("sim", "bin/simdevice", "simdevice binary")
	skipGo  = flag.Bool("skip-gotest", false, "skip criterion 11 (go test ./...)")
	only    = flag.String("only", "", "comma-separated criteria to run (default all), e.g. 1,2,3")
)

func envOr(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

// ---------- results ----------

type result struct {
	n    int
	ok   bool
	note string
}

var results []result

func report(n int, ok bool, format string, a ...any) {
	note := fmt.Sprintf(format, a...)
	results = append(results, result{n, ok, note})
	tag := "\033[32mPASS\033[0m"
	if !ok {
		tag = "\033[31mFAIL\033[0m"
	}
	fmt.Printf("%s  criterion %-2d %s\n", tag, n, note)
}

func step(format string, a ...any) { fmt.Printf("      · "+format+"\n", a...) }

// ---------- HTTP ----------

func call(method, url string, body, out any) (int, error) {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, url, rd)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if out != nil && len(b) > 0 {
		if err := json.Unmarshal(b, out); err != nil {
			return resp.StatusCode, fmt.Errorf("decode %s %s: %w (%s)", method, url, err, truncate(b))
		}
	}
	return resp.StatusCode, nil
}

func api(method, path string, body, out any) (int, error) {
	return call(method, *apiBase+"/api/v1"+path, body, out)
}
func hub(method, path string, body, out any) (int, error) {
	return call(method, fmt.Sprintf("http://127.0.0.1:%d%s", *port, path), body, out)
}

func truncate(b []byte) string {
	if len(b) > 300 {
		return string(b[:300]) + "…"
	}
	return string(b)
}

// ---------- backend API shapes (docs/api.md) ----------

type greenhouse struct {
	ID int64 `json:"id"`
	No int   `json:"no"`
}
type cluster struct {
	ID          int64        `json:"id"`
	DeviceID    string       `json:"device_id"`
	Greenhouses []greenhouse `json:"greenhouses"`
}
type command struct {
	Type   string `json:"type"`
	OK     *bool  `json:"ok"`
	Reason string `json:"reason"`
	RTTms  *int   `json:"rtt_ms"`
}
type cmdResult struct {
	Command command `json:"command"`
	Ack     *struct {
		OK     bool   `json:"ok"`
		Reason string `json:"reason"`
		RTTms  int    `json:"rtt_ms"`
	} `json:"ack"`
	JobID string `json:"job_id"`
}
type job struct {
	ID             string     `json:"id"`
	ScheduleID     *int64     `json:"schedule_id"`
	State          string     `json:"state"`
	StartAt        time.Time  `json:"start_at"`
	PlannedStartAt time.Time  `json:"planned_start_at"`
	Shifted        bool       `json:"shifted"`
	StartedAt      *time.Time `json:"started_at"`
	EndedAt        *time.Time `json:"ended_at"`
	FaultCode      string     `json:"fault_code"`
}
type point struct {
	TS       time.Time `json:"ts"`
	Seq      *int64    `json:"seq"`
	Replayed bool      `json:"replayed"`
}

// ---------- hub snapshot stream ----------

type hubStream struct {
	mu   sync.Mutex
	last map[string]simapi.Snapshot
	subs []chan simapi.Snapshot
}

func (h *hubStream) run(ctx context.Context) {
	for ctx.Err() == nil {
		c, _, err := websocket.Dial(ctx, fmt.Sprintf("ws://127.0.0.1:%d/ws", *port), nil)
		if err != nil {
			time.Sleep(200 * time.Millisecond)
			continue
		}
		c.SetReadLimit(1 << 22)
		for {
			_, b, err := c.Read(ctx)
			if err != nil {
				break
			}
			var m simapi.Msg
			if json.Unmarshal(b, &m) != nil || m.Type != "snapshot" {
				continue
			}
			var s simapi.Snapshot
			if json.Unmarshal(m.Data, &s) != nil {
				continue
			}
			h.mu.Lock()
			h.last[s.DeviceID] = s
			for _, ch := range h.subs {
				select {
				case ch <- s:
				default:
				}
			}
			h.mu.Unlock()
		}
		c.CloseNow()
	}
}

func (h *hubStream) get(id string) (simapi.Snapshot, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	s, ok := h.last[id]
	return s, ok
}

func (h *hubStream) subscribe() (chan simapi.Snapshot, func()) {
	ch := make(chan simapi.Snapshot, 256)
	h.mu.Lock()
	h.subs = append(h.subs, ch)
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		for i, c := range h.subs {
			if c == ch {
				h.subs = append(h.subs[:i], h.subs[i+1:]...)
				break
			}
		}
	}
}

// ---------- backend WS stream ----------

type wsMsg struct {
	Type       string          `json:"type"`
	DeviceID   string          `json:"device_id"`
	ReceivedAt time.Time       `json:"received_at"`
	Data       json.RawMessage `json:"data"`
	at         time.Time
}

type backendStream struct {
	mu   sync.Mutex
	subs []chan wsMsg
}

func (b *backendStream) run(ctx context.Context, farmID int64) {
	u := strings.Replace(*apiBase, "http", "ws", 1) + "/api/v1/ws"
	for ctx.Err() == nil {
		c, _, err := websocket.Dial(ctx, u, &websocket.DialOptions{HTTPClient: http.DefaultClient, HTTPHeader: http.Header{"Origin": {*apiBase}}})
		if err != nil {
			time.Sleep(300 * time.Millisecond)
			continue
		}
		c.SetReadLimit(1 << 22)
		sub, _ := json.Marshal(map[string]any{"op": "subscribe", "farm_id": farmID})
		_ = c.Write(ctx, websocket.MessageText, sub)
		for {
			_, raw, err := c.Read(ctx)
			if err != nil {
				break
			}
			var m wsMsg
			if json.Unmarshal(raw, &m) != nil {
				continue
			}
			m.at = time.Now()
			b.mu.Lock()
			for _, ch := range b.subs {
				select {
				case ch <- m:
				default:
				}
			}
			b.mu.Unlock()
		}
		c.CloseNow()
	}
}

func (b *backendStream) subscribe() (chan wsMsg, func()) {
	ch := make(chan wsMsg, 1024)
	b.mu.Lock()
	b.subs = append(b.subs, ch)
	b.mu.Unlock()
	return ch, func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		for i, c := range b.subs {
			if c == ch {
				b.subs = append(b.subs[:i], b.subs[i+1:]...)
				break
			}
		}
	}
}

// ---------- helpers ----------

func waitFor(timeout time.Duration, cond func() bool) bool {
	end := time.Now().Add(timeout)
	for time.Now().Before(end) {
		if cond() {
			return true
		}
		time.Sleep(25 * time.Millisecond)
	}
	return cond()
}

type sim struct {
	id  string
	cmd *exec.Cmd
}

func startSim(id, dataDir string, seed int) (*sim, error) {
	logf, err := os.Create(filepath.Join(dataDir, id+".log"))
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(*simBin, "-id", id, "-api", *apiBase, "-port", fmt.Sprint(*port), "-data", dataDir, "-seed", fmt.Sprint(seed))
	cmd.Stdout, cmd.Stderr = logf, logf
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &sim{id: id, cmd: cmd}, nil
}

func (s *sim) kill() {
	if s.cmd.Process != nil {
		_ = syscall.Kill(-s.cmd.Process.Pid, syscall.SIGKILL)
		_, _ = s.cmd.Process.Wait()
	}
}

func runNow(clusterID int64, ghNo int, recipeID int64) (cmdResult, error) {
	var r cmdResult
	code, err := api("POST", fmt.Sprintf("/clusters/%d/run-now", clusterID), map[string]any{"greenhouse_no": ghNo, "recipe_id": recipeID}, &r)
	if err == nil && code >= 300 {
		err = fmt.Errorf("run-now HTTP %d", code)
	}
	return r, err
}

func getJob(id string) (job, []point) {
	var r struct {
		Job       job     `json:"job"`
		Telemetry []point `json:"telemetry"`
	}
	_, _ = api("GET", "/jobs/"+id, nil, &r)
	return r.Job, r.Telemetry
}

func waitJobState(id string, timeout time.Duration, states ...string) (job, bool) {
	var j job
	ok := waitFor(timeout, func() bool {
		j, _ = getJob(id)
		for _, s := range states {
			if j.State == s {
				return true
			}
		}
		return false
	})
	return j, ok
}

func waitState(hs *hubStream, id string, timeout time.Duration, states ...protocol.State) bool {
	return waitFor(timeout, func() bool {
		s, ok := hs.get(id)
		if !ok {
			return false
		}
		for _, st := range states {
			if s.FW.State == st {
				return true
			}
		}
		return false
	})
}

func waitIdle(hs *hubStream, id string) bool {
	return waitState(hs, id, 90*time.Second, protocol.StateIdle)
}

func want(n int) bool {
	if *only == "" {
		return true
	}
	for _, s := range strings.Split(*only, ",") {
		if strings.TrimSpace(s) == fmt.Sprint(n) {
			return true
		}
	}
	return false
}

// ---------- main ----------

func main() {
	flag.Parse()
	http.DefaultClient.Jar, _ = cookiejar.New(nil) // the session cookie authenticates REST and WS
	if code, err := call("GET", *apiBase+"/healthz", nil, nil); err != nil || code != 200 {
		fmt.Printf("backend not healthy at %s (%v); run `make up` first\n", *apiBase, err)
		os.Exit(2)
	}
	login := map[string]string{"username": os.Getenv("ADMIN_USER"), "password": os.Getenv("ADMIN_PASS")}
	if code, err := api("POST", "/auth/login", login, nil); err != nil || code != 200 {
		fmt.Printf("superadmin login failed (%d %v); scripts/e2e.sh creates ADMIN_USER from .env\n", code, err)
		os.Exit(2)
	}
	if l, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", *port)); err != nil {
		fmt.Printf("port %d is busy; stop whatever runs there or pass -port\n", *port)
		os.Exit(2)
	} else {
		l.Close()
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dataDir, _ := os.MkdirTemp("", "ferti-e2e-")
	run := time.Now().Format("150405")
	ids := []string{"e2e" + run + "-1", "e2e" + run + "-2", "e2e" + run + "-3"}
	var sims []*sim
	cleanup := func() {
		for _, s := range sims {
			s.kill()
		}
	}
	defer cleanup()
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	go func() { <-sig; cleanup(); os.Exit(130) }()

	fmt.Printf("e2e run %s — sims %v, hub :%d, data %s\n", run, ids, *port, dataDir)
	hs := &hubStream{last: map[string]simapi.Snapshot{}}
	go hs.run(ctx)

	// ---- 1: pending within 5 s
	var lastStart time.Time
	for i, id := range ids {
		s, err := startSim(id, dataDir, i+1)
		if err != nil {
			fmt.Println("start sim:", err)
			os.Exit(1)
		}
		sims = append(sims, s)
		lastStart = time.Now()
		time.Sleep(300 * time.Millisecond) // the first one should win the hub port
	}
	pendingOK := waitFor(5*time.Second, func() bool {
		var r struct {
			Items []struct {
				ID string `json:"id"`
			} `json:"items"`
		}
		_, _ = api("GET", "/devices?claim_state=pending", nil, &r)
		n := 0
		for _, d := range r.Items {
			for _, id := range ids {
				if d.ID == id {
					n++
				}
			}
		}
		return n == 3
	})
	report(1, pendingOK, "3 devices pending %.1fs after the last sim started", time.Since(lastStart).Seconds())
	if !pendingOK {
		fmt.Println("cannot continue without devices; see sim logs in", dataDir)
		os.Exit(1)
	}

	// ---- 2: assign → set_config ack ≤ 2 s; names visible in the 3D UI snapshot
	var farm struct {
		ID int64 `json:"id"`
	}
	_, _ = api("POST", "/farms", map[string]any{"name": "E2E " + run, "max_concurrent_pumps": 2}, &farm)
	bs := &backendStream{}
	go bs.run(ctx, farm.ID)
	clusters := make([]cluster, 3)
	ok2, worst := true, time.Duration(0)
	for i, id := range ids {
		names := make([]string, 5)
		for g := range names {
			names[g] = fmt.Sprintf("E2E %d-%d", i+1, g+1)
		}
		t0 := time.Now()
		code, err := api("POST", "/devices/"+id+"/assign", map[string]any{"farm_id": farm.ID, "cluster_name": fmt.Sprintf("E2E cụm %d", i+1), "greenhouse_names": names}, &clusters[i])
		if err != nil || code >= 300 {
			ok2 = false
			step("assign %s: HTTP %d %v", id, code, err)
			continue
		}
		acked := waitFor(2*time.Second, func() bool {
			var r struct {
				Items []command `json:"items"`
			}
			_, _ = api("GET", fmt.Sprintf("/clusters/%d/commands", clusters[i].ID), nil, &r)
			for _, c := range r.Items {
				if c.Type == protocol.CmdSetConfig && c.OK != nil && *c.OK {
					return true
				}
			}
			return false
		})
		if d := time.Since(t0); d > worst {
			worst = d
		}
		named := waitFor(3*time.Second, func() bool {
			s, ok := hs.get(id)
			return ok && s.FW.Config != nil && len(s.FW.Config.Greenhouses) > 0 && s.FW.Config.Greenhouses[0].Name == names[0]
		})
		ok2 = ok2 && acked && named
		if !acked || !named {
			step("%s: set_config acked=%v, names in hub snapshot=%v", id, acked, named)
		}
	}
	report(2, ok2, "set_config acked for all 3 (slowest %.0f ms incl. polling); new greenhouse names in hub snapshots", float64(worst.Milliseconds()))

	recipe := func(name string, pair, pre, dose, flush int) int64 {
		var r struct {
			ID int64 `json:"id"`
		}
		_, _ = api("POST", "/recipes", map[string]any{"farm_id": farm.ID, "name": name, "dosing_pair": pair, "pre_s": pre, "dose_s": dose, "flush_s": flush,
			"ec_min": 0.1, "ec_max": 6.0, "ph_min": 3.0, "ph_max": 9.0, "stop_on_ec": false}, &r)
		return r.ID
	}
	quick := recipe("E2E nhanh "+run, 2, 5, 30, 10)
	long := recipe("E2E dài "+run, 3, 5, 100, 10)
	waitFor(5*time.Second, func() bool { s, ok := hs.get(ids[2]); return ok && s.FW.ScheduleVersion > 0 })

	// ---- 3: pressure override → UI WS push ≤ 1 s; compare panel green
	if want(3) {
		ch, unsub := bs.subscribe()
		target := 3.15
		t0 := time.Now()
		_, _ = hub("POST", "/api/devices/"+ids[1]+"/override", simapi.OverrideReq{Point: simapi.PointPressure, Value: &target}, nil)
		var lat time.Duration
		got := false
		deadline := time.After(1500 * time.Millisecond)
	loop3:
		for {
			select {
			case m := <-ch:
				if m.Type != "telemetry" || m.DeviceID != ids[1] {
					continue
				}
				var t protocol.Telemetry
				if json.Unmarshal(m.Data, &t) == nil && t.PressureBar != nil && math.Abs(*t.PressureBar-target) < 0.06 {
					lat, got = m.at.Sub(t0), true
					break loop3
				}
			case <-deadline:
				break loop3
			}
		}
		unsub()
		green := waitFor(4*time.Second, func() bool { s, ok := hs.get(ids[1]); return ok && s.Compare != nil && s.Compare.OK })
		_, _ = hub("POST", "/api/devices/"+ids[1]+"/override", simapi.OverrideReq{Point: simapi.PointPressure, Value: nil}, nil)
		report(3, got && lat <= time.Second && green, "override → backend WS telemetry in %d ms (peer device); compare panel green=%v", lat.Milliseconds(), green)
	}

	// ---- 4: run-now → correct actuator order in the hub snapshots; job done with a chart
	if want(4) {
		dev, gh, pair := ids[0], 1, 2
		ch, unsub := hs.subscribe()
		base, _ := hs.get(dev)
		r, err := runNow(clusters[0].ID, gh, quick)
		order := []string{"zone open", "pump running", "pressure up", "pair open", "floats up", "EC up", "flush (pair off)", "pump off", "zone closed"}
		seen := map[string]time.Time{}
		mark := func(k string) {
			if _, ok := seen[k]; !ok {
				seen[k] = time.Now()
			}
		}
		if err == nil && r.Ack != nil && r.Ack.OK {
			deadline := time.After(120 * time.Second)
		loop4:
			for {
				select {
				case s := <-ch:
					if s.DeviceID != dev {
						continue
					}
					p := s.Plant
					if s.IO.B8[gh-1] {
						mark("zone open")
					}
					if p.Pump.Running {
						mark("pump running")
					}
					if p.PressureBar >= 1.0 {
						mark("pressure up")
					}
					if s.IO.E8[pair-1] {
						mark("pair open")
					}
					if p.Lines[2*pair-2].FlowLpm > 0.5 && p.Lines[2*pair-1].FlowLpm > 0.5 {
						mark("floats up")
					}
					if p.EC >= base.Plant.EC+0.3 {
						mark("EC up")
					}
					_, pairWas := seen["pair open"]
					if pairWas && !s.IO.E8[pair-1] && s.IO.B8[5] {
						mark("flush (pair off)")
					}
					if _, f := seen["flush (pair off)"]; f && !s.IO.B8[5] {
						mark("pump off")
					}
					if _, po := seen["pump off"]; po && !s.IO.B8[gh-1] {
						mark("zone closed")
						break loop4
					}
				case <-deadline:
					break loop4
				}
			}
		}
		unsub()
		inOrder, missing := true, []string{}
		for i, k := range order {
			t, ok := seen[k]
			if !ok {
				missing = append(missing, k)
				inOrder = false
				continue
			}
			if i > 0 {
				if prev, ok := seen[order[i-1]]; ok && t.Before(prev) {
					inOrder = false
					step("%q before %q", k, order[i-1])
				}
			}
		}
		j, _ := waitJobState(r.JobID, 15*time.Second, "done", "failed", "cancelled", "interrupted")
		_, pts := getJob(r.JobID)
		report(4, err == nil && inOrder && j.State == "done" && len(pts) > 5, "job %s: order ok=%v missing=%v; state=%s; %d chart points", r.JobID, inOrder, missing, j.State, len(pts))
	}

	// ---- 9: run-now while running → busy; closing the zone while the pump runs → refused
	if want(9) {
		dev := ids[0]
		waitIdle(hs, dev)
		r1, err := runNow(clusters[0].ID, 2, quick)
		running := err == nil && r1.Ack != nil && r1.Ack.OK && waitState(hs, dev, 30*time.Second, protocol.StatePreWater, protocol.StateDosing)
		r2, _ := runNow(clusters[0].ID, 3, quick)
		busy := r2.Ack != nil && !r2.Ack.OK && r2.Ack.Reason == protocol.ReasonBusy
		var rel simapi.Result
		_, _ = hub("POST", "/api/devices/"+dev+"/relay", simapi.RelayReq{Board: "b8", Channel: 2, On: false}, &rel)
		refused := !rel.OK && rel.Reason == protocol.ReasonPumpRunning
		_, _ = api("POST", fmt.Sprintf("/clusters/%d/stop", clusters[0].ID), nil, nil)
		reason := ""
		if r2.Ack != nil {
			reason = r2.Ack.Reason
		}
		report(9, running && busy && refused, "second run-now ack ok=false reason=%q; close zone while pumping → ok=%v reason=%q", reason, rel.OK, rel.Reason)
		waitIdle(hs, dev)
	}

	// ---- 6: overpressure scenario → pump off ≤ 1 s, critical alarm ≤ 2 s, locked until reset
	if want(6) {
		dev, cl := ids[1], clusters[1]
		waitIdle(hs, dev)
		wch, wunsub := bs.subscribe()
		sch, sunsub := hs.subscribe()
		_, _ = hub("POST", "/api/devices/"+dev+"/scenario", simapi.ScenarioReq{Name: simapi.ScOverpressure}, nil)
		r, err := runNow(cl.ID, 1, long)
		var tOver, tOff, tAlarm time.Time
		alarmCode := ""
		deadline := time.After(60 * time.Second)
	loop6:
		for (tOff.IsZero() || tAlarm.IsZero()) && err == nil {
			select {
			case s := <-sch:
				if s.DeviceID != dev {
					continue
				}
				if tOver.IsZero() && s.Plant.PressureBar > 4.0 {
					tOver = time.Now()
				}
				if !tOver.IsZero() && tOff.IsZero() && !s.Plant.Pump.Coil && !s.Plant.Pump.Contactor {
					tOff = time.Now()
				}
			case m := <-wch:
				var a struct {
					Code     string  `json:"code"`
					Severity string  `json:"severity"`
					Cleared  *string `json:"cleared_at"`
				}
				if m.Type == "alarm" && m.DeviceID == dev && json.Unmarshal(m.Data, &a) == nil && a.Severity == "critical" && a.Cleared == nil && tAlarm.IsZero() {
					tAlarm, alarmCode = m.at, a.Code
				}
			case <-deadline:
				break loop6
			}
		}
		wunsub()
		sunsub()
		r2, _ := runNow(cl.ID, 2, quick)
		locked := r2.Ack != nil && !r2.Ack.OK && r2.Ack.Reason == protocol.ReasonFaultLatched
		_, _ = hub("POST", "/api/devices/"+dev+"/scenario", simapi.ScenarioReq{Name: simapi.ScClear}, nil)
		reset := waitFor(40*time.Second, func() bool { // trapped deadhead pressure bleeds off (τ≈20 s) before the pressure switch re-closes
			var rr cmdResult
			_, _ = api("POST", fmt.Sprintf("/clusters/%d/reset-fault", cl.ID), nil, &rr)
			if rr.Ack != nil && rr.Ack.OK {
				return true
			}
			time.Sleep(time.Second)
			return false
		})
		offMs, alarmMs := tOff.Sub(tOver).Milliseconds(), tAlarm.Sub(tOver).Milliseconds()
		ok := err == nil && r.Ack != nil && !tOver.IsZero() && !tOff.IsZero() && !tAlarm.IsZero() && offMs <= 1000 && alarmMs <= 2000 && locked && reset
		report(6, ok, "pump off %d ms and critical alarm %q %d ms after pressure > 4 bar; run-now while latched refused=%v; reset ok=%v", offMs, alarmCode, alarmMs, locked, reset)
	}

	// ---- 8: power loss mid-job → interrupted, relays OFF after boot, no auto restart
	if want(8) {
		dev, cl := ids[2], clusters[2]
		waitIdle(hs, dev)
		r, err := runNow(cl.ID, 1, quick)
		dosing := err == nil && waitState(hs, dev, 40*time.Second, protocol.StateDosing)
		_, _ = hub("POST", "/api/devices/"+dev+"/fault", simapi.FaultReq{Name: simapi.FaultPowerLoss, On: true, Params: map[string]any{"seconds": 3}}, nil)
		j, interrupted := waitJobState(r.JobID, 30*time.Second, "interrupted")
		booted := waitFor(20*time.Second, func() bool {
			s, ok := hs.get(dev)
			return ok && s.FW.BootReason == protocol.BootPowerLoss && s.Conn.MQTT == "connected"
		})
		s, _ := hs.get(dev)
		relaysOff := true
		for i := 0; i < 6; i++ {
			relaysOff = relaysOff && !s.IO.B8[i]
		}
		for i := 0; i < 5; i++ {
			relaysOff = relaysOff && !s.IO.E8[i]
		}
		time.Sleep(8 * time.Second)
		s2, _ := hs.get(dev)
		j2, _ := getJob(r.JobID)
		noRestart := s2.FW.Job == nil && s2.FW.State == protocol.StateIdle && j2.State == "interrupted"
		report(8, dosing && interrupted && booted && relaysOff && noRestart, "job state=%s; boot=%s; relays off after boot=%v; not restarted=%v", j.State, s.FW.BootReason, relaysOff, noRestart)
	}

	// ---- 7: 60 s network loss mid-job → job completes; replay fills the chart; no duplicate seq
	if want(7) {
		dev, cl := ids[1], clusters[1]
		waitIdle(hs, dev)
		r, err := runNow(cl.ID, 2, long)
		dosing := err == nil && waitState(hs, dev, 40*time.Second, protocol.StateDosing)
		_, _ = hub("POST", "/api/devices/"+dev+"/fault", simapi.FaultReq{Name: simapi.FaultNetDown, On: true, Params: map[string]any{"seconds": 60}}, nil)
		step("network down 60 s on %s (job %s)…", dev, r.JobID)
		maxBuf := 0
		waitFor(70*time.Second, func() bool {
			if s, ok := hs.get(dev); ok && s.Conn.BufferLen > maxBuf {
				maxBuf = s.Conn.BufferLen
			}
			s, _ := hs.get(dev)
			return s.Conn.MQTT == "connected" && maxBuf > 0 && s.Conn.BufferLen == 0
		})
		j, done := waitJobState(r.JobID, 150*time.Second, "done", "failed", "cancelled", "interrupted")
		_, pts := getJob(r.JobID)
		seqs, dup, replayed := map[int64]bool{}, 0, 0
		var inJob []point
		for _, p := range pts {
			if p.Seq != nil {
				if seqs[*p.Seq] {
					dup++
				}
				seqs[*p.Seq] = true
			}
			if p.Replayed {
				replayed++
			}
			if j.StartedAt != nil && j.EndedAt != nil && !p.TS.Before(*j.StartedAt) && !p.TS.After(*j.EndedAt) {
				inJob = append(inJob, p)
			}
		}
		sort.Slice(inJob, func(a, b int) bool { return inJob[a].TS.Before(inJob[b].TS) })
		maxGap := time.Duration(0)
		for i := 1; i < len(inJob); i++ {
			if g := inJob[i].TS.Sub(inJob[i-1].TS); g > maxGap {
				maxGap = g
			}
		}
		ok := dosing && done && j.State == "done" && dup == 0 && replayed > 0 && maxGap <= 3*time.Second
		report(7, ok, "job %s; buffer peaked at %d and drained; %d replayed points; %d duplicate seq; max gap in job %.1fs", j.State, maxBuf, replayed, dup, maxGap.Seconds())
	}

	// ---- 5: 3 clusters same time, limit 2 → third shifted, visible in the preview
	if want(5) {
		loc, _ := time.LoadLocation("Asia/Ho_Chi_Minh")
		at := time.Now().In(loc).Add(20 * time.Minute)
		hhmm := at.Format("15:04")
		var schedIDs []int64
		for _, c := range clusters {
			var s struct {
				ID int64 `json:"id"`
			}
			_, _ = api("POST", "/schedules", map[string]any{"cluster_id": c.ID, "greenhouse_id": c.Greenhouses[0].ID, "recipe_id": quick,
				"start_time": hhmm, "days_of_week": []int{1, 2, 3, 4, 5, 6, 7}, "enabled": true}, &s)
			schedIDs = append(schedIDs, s.ID)
		}
		var pv struct {
			Items    []job `json:"items"`
			Warnings []struct {
				JobID string `json:"job_id"`
				Kind  string `json:"kind"`
			} `json:"warnings"`
		}
		_, _ = api("GET", fmt.Sprintf("/schedules/preview?farm_id=%d", farm.ID), nil, &pv)
		ours := map[int64]bool{schedIDs[0]: true, schedIDs[1]: true, schedIDs[2]: true}
		first, shifted := 0, 0
		for _, j := range pv.Items {
			if j.ScheduleID == nil || !ours[*j.ScheduleID] || j.PlannedStartAt.In(loc).Format("15:04") != hhmm || j.PlannedStartAt.Sub(at) > 12*time.Hour /* only the next occurrence */ {
				continue
			}
			first++
			if j.Shifted && j.StartAt.After(j.PlannedStartAt) {
				shifted++
			}
		}
		warn := 0
		for _, w := range pv.Warnings {
			if w.Kind == "shifted" {
				warn++
			}
		}
		for _, id := range schedIDs {
			_, _ = api("DELETE", fmt.Sprintf("/schedules/%d", id), nil, nil)
		}
		report(5, first == 3 && shifted == 1 && warn >= 1, "%d jobs at %s, %d shifted by the 2-pump limit, %d 'shifted' warnings in the preview", first, hhmm, shifted, warn)
	}

	// ---- 10: kill the hub → another process takes over; the UI endpoint is back ≤ 5 s
	if want(10) {
		var hubSim *sim
		for _, s := range sims {
			if snap, ok := hs.get(s.id); ok && snap.IsHub {
				hubSim = s
			}
		}
		if hubSim == nil {
			report(10, false, "no process reports is_hub")
		} else {
			t0 := time.Now()
			hubSim.kill()
			var newHub string
			back := waitFor(5*time.Second, func() bool {
				var ds []simapi.DeviceSummary
				if code, err := hub("GET", "/api/devices", nil, &ds); err != nil || code != 200 {
					return false
				}
				n := 0
				for _, d := range ds {
					if d.ID != hubSim.id {
						n++
						if d.IsHub {
							newHub = d.ID
						}
					}
				}
				return n == 2 && newHub != ""
			})
			report(10, back, "killed hub %s; %s is the new hub after %.2fs", hubSim.id, newHub, time.Since(t0).Seconds())
		}
	}

	// ---- 11: go test ./...
	if want(11) && !*skipGo {
		out, err := exec.Command("go", "test", "-count=1", "./...").CombinedOutput()
		interlocks, _ := exec.Command("go", "test", "-count=1", "-run", "TestInterlock_", "-v", "./internal/sim/fw/").CombinedOutput()
		n := strings.Count(string(interlocks), "--- PASS: TestInterlock_")
		report(11, err == nil && n >= 15, "go test ./... ok=%v; %d interlock tests pass", err == nil, n)
		if err != nil {
			fmt.Println(string(out))
		}
	}

	failed := 0
	for _, r := range results {
		if !r.ok {
			failed++
		}
	}
	fmt.Printf("\n%d/%d criteria passed\n", len(results)-failed, len(results))
	if failed > 0 {
		fmt.Println("sim logs:", dataDir)
		cleanup()
		os.Exit(1)
	}
}
