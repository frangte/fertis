// Command boarddemo is a hand-driven KinCony B8 + E8v3 board for demos: no
// physics, no firmware. Every switch and slider on its page (127.0.0.1:7008)
// goes out as real telemetry over MQTT, so the dashboard shows it live.
package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"

	"ferti/pkg/protocol"
)

const (
	fwVersion = "0.1.0-board"
	model     = "B8+E8v3-board-demo"
	heartbeat = 2 * time.Second // keeps the chart moving and the device online between changes
)

//go:embed board.html
var page []byte

// board is everything the demo page can set.
type board struct {
	P1     float64 `json:"p1"` // A3 after-pump pressure, bar
	P2     float64 `json:"p2"` // A4 after-filter pressure, bar
	EC     float64 `json:"ec"`
	PH     float64 `json:"ph"`
	TempC  float64 `json:"temp_c"`
	B8     [8]bool `json:"b8"`
	E8     [8]bool `json:"e8"`
	DI     [8]bool `json:"di"`
	Probe  bool    `json:"probe"`   // RS485 EC/pH probe reachable
	E8Link bool    `json:"e8_link"` // RS485 E8 board reachable
}

func defaultBoard() board {
	return board{EC: 1.2, PH: 6.2, TempC: 27, Probe: true, E8Link: true}
}

func (b *board) clamp() {
	c := func(v *float64, lo, hi float64) { *v = min(max(*v, lo), hi) }
	c(&b.P1, 0, 10)
	c(&b.P2, 0, 10)
	c(&b.EC, 0, 5)
	c(&b.PH, 0, 14)
	c(&b.TempC, 0, 50)
}

// mode follows DI4, the auto/manual key switch.
func (b board) mode() protocol.Mode {
	if b.DI[3] {
		return protocol.ModeAuto
	}
	return protocol.ModeManual
}

// mA is the 4–20 mA transmitter signal for 0–10 bar.
func mA(bar float64) float64 { return 4 + 1.6*bar }

func (b board) telemetry(seq int64, now time.Time) protocol.Telemetry {
	t := protocol.Telemetry{
		Seq: seq, TS: protocol.T(now), Mode: b.mode(), State: protocol.StateIdle,
		PressureBar: protocol.F(b.P1), Pressure2Bar: protocol.F(b.P2),
		B8Relays: protocol.Bits(b.B8), E8Relays: protocol.Bits(b.E8), DI: protocol.Bits(b.DI),
		AImA:  [4]float64{0, 0, mA(b.P1), mA(b.P2)},
		RS485: protocol.RS485{E8: b.E8Link, Probe: b.Probe},
	}
	if b.Probe { // probe offline = no EC/pH/temp reading, as on the real device
		t.EC, t.PH, t.WaterTempC = protocol.F(b.EC), protocol.F(b.PH), protocol.F(b.TempC)
	}
	return t
}

type demo struct {
	id    string
	log   *slog.Logger
	kick  chan struct{}
	mu    sync.Mutex
	b     board
	seq   int64
	claim protocol.ClaimState
	cfgV  int64
	schV  int64
	last  string // last command and our answer, shown on the page
	cli   mqtt.Client
}

// handle answers one command; caller holds mu. The board is always idle with
// no fault and runs no jobs, so job commands are refused like the firmware would.
func (d *demo) handle(c protocol.Cmd) (ok bool, reason string) {
	switch c.Type {
	case protocol.CmdPing:
	case protocol.CmdSetConfig:
		if c.DeviceConfig == nil {
			return false, protocol.ReasonBadPayload
		}
		d.cfgV = c.ConfigVersion
	case protocol.CmdSyncSchedule:
		d.schV = c.ScheduleVersion
	case protocol.CmdRunNow:
		if d.b.mode() == protocol.ModeManual {
			return false, protocol.ReasonManualMode
		}
		return false, protocol.ReasonInterlock
	case protocol.CmdStop:
		return false, protocol.ReasonNoJob
	case protocol.CmdResetFault:
		return false, protocol.ReasonNoFault
	default:
		return false, protocol.ReasonUnknownCmd
	}
	return true, ""
}

func (d *demo) onCmd(payload []byte) {
	var c protocol.Cmd
	if err := json.Unmarshal(payload, &c); err != nil || c.CmdID == "" {
		d.log.Warn("bad cmd", "err", err)
		return
	}
	d.mu.Lock()
	ok, reason := d.handle(c)
	d.last = fmt.Sprintf("%s %s → %s", time.Now().Format("15:04:05"), c.Type, map[bool]string{true: "OK", false: reason}[ok])
	d.seq++
	ack := protocol.Ack{Seq: d.seq, CmdID: c.CmdID, OK: ok, Reason: reason, DeviceTS: protocol.T(time.Now())}
	d.mu.Unlock()
	d.log.Info("cmd", "type", c.Type, "ok", ok, "reason", reason)
	d.publish(protocol.TopicCmdAck, 1, false, ack)
	if ok && (c.Type == protocol.CmdSetConfig || c.Type == protocol.CmdSyncSchedule) {
		d.publishStatus() // report the new versions so the server stops re-sending
	}
}

func (d *demo) publish(suffix string, qos byte, retained bool, v any) {
	d.mu.Lock()
	c := d.cli
	d.mu.Unlock()
	if c == nil || !c.IsConnectionOpen() {
		return
	}
	b, _ := json.Marshal(v)
	c.Publish(protocol.Topic(d.id, suffix), qos, retained, b)
}

func (d *demo) publishStatus() {
	d.mu.Lock()
	d.seq++
	s := protocol.Status{Seq: d.seq, TS: protocol.TP(time.Now()), Online: true, FWVersion: fwVersion, Model: model,
		Mode: d.b.mode(), State: protocol.StateIdle, ClaimState: d.claim, ConfigVersion: d.cfgV, ScheduleVersion: d.schV}
	d.mu.Unlock()
	d.publish(protocol.TopicStatus, 1, true, s)
}

func (d *demo) poke() {
	select {
	case d.kick <- struct{}{}:
	default:
	}
}

// sendLoop publishes telemetry on every change (coalesced to the protocol's
// 5 msg/s cap) and on a heartbeat.
func (d *demo) sendLoop(ctx context.Context) {
	tick := time.NewTicker(heartbeat)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-d.kick:
		case <-tick.C:
		}
		d.mu.Lock()
		d.seq++
		t := d.b.telemetry(d.seq, time.Now())
		d.mu.Unlock()
		d.publish(protocol.TopicTelemetry, 0, false, t)
		select {
		case <-ctx.Done():
			return
		case <-time.After(protocol.TelemetryMinGap):
		}
	}
}

type view struct {
	Device string `json:"device"`
	MQTT   bool   `json:"mqtt"`
	Last   string `json:"last_cmd"`
	Board  board  `json:"board"`
}

func (d *demo) view() view {
	d.mu.Lock()
	defer d.mu.Unlock()
	return view{Device: d.id, MQTT: d.cli != nil && d.cli.IsConnectionOpen(), Last: d.last, Board: d.b}
}

func (d *demo) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(page)
	})
	mux.HandleFunc("GET /api/state", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, d.view()) })
	mux.HandleFunc("POST /api/state", func(w http.ResponseWriter, r *http.Request) {
		var b board
		if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&b); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		b.clamp()
		d.mu.Lock()
		modeChanged := b.mode() != d.b.mode()
		d.b = b
		d.mu.Unlock()
		if modeChanged {
			d.publishStatus()
		}
		d.poke()
		writeJSON(w, d.view())
	})
	return mux
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

// subscribeCmd retries until the broker grants the subscription: paho reports a refused
// one (SUBACK 0x80, e.g. the ACL hook is down while the backend restarts) only in Result().
func subscribeCmd(c mqtt.Client, topic string, h mqtt.MessageHandler, log *slog.Logger) {
	for c.IsConnectionOpen() {
		t := c.Subscribe(topic, 1, h)
		if t.WaitTimeout(5*time.Second) && t.Error() == nil && t.(*mqtt.SubscribeToken).Result()[topic] != 0x80 {
			return
		}
		log.Warn("cmd subscribe refused, retrying", "topic", topic, "err", t.Error())
		time.Sleep(3 * time.Second)
	}
}

func hello(ctx context.Context, api string, req protocol.HelloRequest) (protocol.HelloResponse, error) {
	var out protocol.HelloResponse
	body, _ := json.Marshal(req)
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, api+"/api/v1/devices/hello", bytes.NewReader(body))
	if err != nil {
		return out, err
	}
	r.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		return out, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusForbidden {
		return out, errors.New("device not registered: register it on the Devices page (superadmin) first")
	}
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return out, fmt.Errorf("hello: %s: %s", resp.Status, msg)
	}
	return out, json.NewDecoder(resp.Body).Decode(&out)
}

func main() {
	id := flag.String("id", "board-001", "device id (must be registered first)")
	api := flag.String("api", "http://localhost:8080", "backend base URL")
	broker := flag.String("broker", "", "MQTT broker URL; overrides mqtt_url from hello")
	claimKey := flag.String("claim-key", os.Getenv("FERTI_CLAIM_KEY"), "factory claim key (env FERTI_CLAIM_KEY)")
	port := flag.Int("port", 7008, "board page port on 127.0.0.1")
	flag.Parse()
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if !protocol.ValidDeviceID(*id) {
		log.Error("invalid -id", "id", *id)
		os.Exit(2)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	d := &demo{id: *id, log: log, kick: make(chan struct{}, 1), b: defaultBoard()}

	addr := fmt.Sprintf("127.0.0.1:%d", *port)
	srv := &http.Server{Addr: addr, Handler: d.routes()}
	go func() {
		if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			log.Error("board page", "err", err)
			stop()
		}
	}()
	log.Info("board page", "url", "http://"+addr)

	// Retry so the board can be started before it is registered.
	var creds protocol.HelloResponse
	for {
		var err error
		creds, err = hello(ctx, *api, protocol.HelloRequest{ID: *id, ClaimKey: *claimKey, Model: model, FWVersion: fwVersion, Greenhouses: 5})
		if err == nil {
			break
		}
		log.Warn("hello failed, retrying in 5s", "err", err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Second):
		}
	}
	url := creds.MQTTURL
	if *broker != "" {
		url = *broker
	}

	// shortcut: the hello password is reused on reconnect; a second hello for this id
	// (another process) rotates it and this one stays out. Restart it if that happens.
	opts := mqtt.NewClientOptions().AddBroker(url).SetClientID(*id).
		SetUsername(creds.MQTTUsername).SetPassword(creds.MQTTPassword).
		SetCleanSession(true).SetAutoReconnect(true).SetConnectRetry(true).
		SetMaxReconnectInterval(5*time.Second).SetKeepAlive(10*time.Second).
		SetBinaryWill(protocol.Topic(*id, protocol.TopicStatus), protocol.OfflinePayload, 1, true).
		SetOnConnectHandler(func(c mqtt.Client) {
			log.Info("mqtt connected", "broker", url)
			subscribeCmd(c, protocol.Topic(*id, protocol.TopicCmd), func(_ mqtt.Client, m mqtt.Message) { d.onCmd(m.Payload()) }, log)
			d.publishStatus()
			d.poke()
		}).
		SetConnectionLostHandler(func(_ mqtt.Client, err error) { log.Warn("mqtt connection lost", "err", err) })
	cli := mqtt.NewClient(opts)
	d.mu.Lock()
	d.cli, d.claim = cli, creds.ClaimState
	d.mu.Unlock()
	cli.Connect()

	d.sendLoop(ctx)

	// Clean exit: say offline ourselves (a clean DISCONNECT does not fire the LWT).
	if cli.IsConnectionOpen() {
		cli.Publish(protocol.Topic(*id, protocol.TopicStatus), 1, true, protocol.OfflinePayload).WaitTimeout(time.Second)
	}
	cli.Disconnect(250)
	srv.Shutdown(context.Background())
}
