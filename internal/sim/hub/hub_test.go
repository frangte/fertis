package hub

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"ferti/internal/sim/simapi"
	"ferti/pkg/protocol"
)

type fakeDev struct {
	id   string
	mu   sync.Mutex
	sink func(simapi.Msg)
}

func (f *fakeDev) ID() string { return f.id }
func (f *fakeDev) Snapshot() simapi.Snapshot {
	return simapi.Snapshot{DeviceID: f.id, FW: simapi.FWState{State: protocol.StateIdle}, Conn: simapi.Conn{MQTT: "connected"}}
}
func (f *fakeDev) Handle(method string, _ json.RawMessage) simapi.Result {
	return simapi.Result{OK: true, Reason: f.id + ":" + method}
}
func (f *fakeDev) SetSink(s func(simapi.Msg)) { f.mu.Lock(); f.sink = s; f.mu.Unlock() }
func (f *fakeDev) History() []simapi.Msg {
	return []simapi.Msg{{Type: "log", DeviceID: f.id, Data: json.RawMessage(`{"msg":"boot"}`)}}
}

func freeAddr(t *testing.T) string {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().String()
}

func getJSON(addr, path string, v any) error {
	resp, err := http.Get("http://" + addr + path)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return json.NewDecoder(resp.Body).Decode(v)
}

func post(t *testing.T, addr, path, body string) (int, simapi.Result) {
	t.Helper()
	resp, err := http.Post("http://"+addr+path, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var r simapi.Result
	b, _ := io.ReadAll(resp.Body)
	json.Unmarshal(b, &r)
	return resp.StatusCode, r
}

func waitDevices(t *testing.T, addr string, within time.Duration, ok func([]simapi.DeviceSummary) bool) []simapi.DeviceSummary {
	t.Helper()
	var list []simapi.DeviceSummary
	for deadline := time.Now().Add(within); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		list = nil
		if getJSON(addr, "/api/devices", &list) == nil && ok(list) {
			return list
		}
	}
	t.Fatalf("devices never matched; last %+v", list)
	return nil
}

func TestHubPeerRoutingAndTakeover(t *testing.T) {
	addr := freeAddr(t)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	a, b := &fakeDev{id: "sim-a"}, &fakeDev{id: "sim-b"}
	ctxA, cancelA := context.WithCancel(context.Background())
	ctxB, cancelB := context.WithCancel(context.Background())
	defer cancelB()
	doneA := make(chan struct{})
	go func() { Run(ctxA, addr, a, nil, log); close(doneA) }()
	waitDevices(t, addr, 3*time.Second, func(l []simapi.DeviceSummary) bool { return len(l) == 1 })
	go Run(ctxB, addr, b, nil, log)
	list := waitDevices(t, addr, 3*time.Second, func(l []simapi.DeviceSummary) bool { return len(l) == 2 && l[1].ID == "sim-b" && l[1].State != "" })
	if !list[0].IsHub || list[1].IsHub {
		t.Fatalf("hub flags wrong: %+v", list)
	}

	// requests reach the right process
	if code, r := post(t, addr, "/api/devices/sim-b/override", `{"point":"pressure","value":3.2}`); code != 200 || r.Reason != "sim-b:override" {
		t.Fatalf("peer route: %d %+v", code, r)
	}
	if code, r := post(t, addr, "/api/devices/sim-a/run-now-server", `{"greenhouse_no":1}`); code != 200 || r.Reason != "sim-a:run_now_server" {
		t.Fatalf("local route: %d %+v", code, r)
	}
	if code, _ := post(t, addr, "/api/devices/nope/fault", `{}`); code != 404 {
		t.Fatal("unknown device must 404", code)
	}
	if code, _ := post(t, addr, "/api/devices/sim-a/fault", `{bad`); code != 400 {
		t.Fatal("bad json must 400", code)
	}
	var snap simapi.Snapshot
	if err := getJSON(addr, "/api/devices/sim-b/state", &snap); err != nil || snap.DeviceID != "sim-b" {
		t.Fatal(snap, err)
	}

	// UI stream: devices first, then history including the peer's log line
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws://"+addr+"/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	seen := map[string]bool{}
	for i := 0; i < 20 && !(seen["devices"] && seen["log:sim-b"] && seen["snapshot:sim-b"]); i++ {
		_, data, err := c.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var m simapi.Msg
		json.Unmarshal(data, &m)
		if i == 0 && m.Type != "devices" {
			t.Fatalf("first message %q", m.Type)
		}
		seen[m.Type] = true
		seen[m.Type+":"+m.DeviceID] = true
	}
	if !seen["log:sim-b"] || !seen["snapshot:sim-b"] {
		t.Fatalf("missing stream messages: %v", seen)
	}

	// kill the hub: the peer must take over the port
	cancelA()
	<-doneA
	start := time.Now()
	list = waitDevices(t, addr, 8*time.Second, func(l []simapi.DeviceSummary) bool { return len(l) == 1 && l[0].ID == "sim-b" && l[0].IsHub })
	t.Logf("takeover after %v", time.Since(start).Round(time.Millisecond))
	if time.Since(start) > 5*time.Second {
		t.Fatalf("takeover too slow: %v", time.Since(start))
	}
}
