// Package ingest receives device MQTT traffic. Hot path: decode → live state
// → WS push, all in memory. DB writes go to the batched Writer; other DB work
// (status, acks, event hooks) runs on one serial "slow" worker so ordering is
// kept and the paho router is never blocked.
package ingest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"sync"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"

	"ferti/internal/server/command"
	"ferti/internal/server/live"
	"ferti/internal/server/model"
	"ferti/internal/server/scheduler"
	"ferti/internal/server/store"
	"ferti/internal/server/ws"
	"ferti/pkg/protocol"
)

const resendDebounce = 10 * time.Second

// EventHook handles one decoded device event on the slow worker (Wave 2: jobs, alarms).
type EventHook func(ctx context.Context, deviceID string, ev protocol.Event, recv time.Time)

type Ingest struct {
	Q          *store.Queries
	Live       *live.Store
	Hub        *ws.Hub
	Bus        *command.Bus
	Syncer     *scheduler.Syncer
	Writer     *Writer
	Log        *slog.Logger
	EventHooks []EventHook

	client mqtt.Client
	slow   chan func(context.Context)

	resendMu   sync.Mutex
	lastResend map[string]time.Time
}

type MQTTConfig struct {
	URL, Username, Password string
}

func New(q *store.Queries, lv *live.Store, hub *ws.Hub, bus *command.Bus, syncer *scheduler.Syncer, w *Writer, log *slog.Logger) *Ingest {
	return &Ingest{Q: q, Live: lv, Hub: hub, Bus: bus, Syncer: syncer, Writer: w, Log: log,
		slow: make(chan func(context.Context), 4096), lastResend: map[string]time.Time{}}
}

// Run starts the slow worker and connects to the broker (retrying forever). It returns when ctx ends.
func (in *Ingest) Run(ctx context.Context, cfg MQTTConfig) {
	var b [4]byte
	_, _ = rand.Read(b[:])
	opts := mqtt.NewClientOptions().AddBroker(cfg.URL).
		SetClientID("ferti-backend-" + hex.EncodeToString(b[:])).
		SetUsername(cfg.Username).SetPassword(cfg.Password).
		SetCleanSession(true).SetAutoReconnect(true).
		SetConnectRetry(true).SetConnectRetryInterval(2 * time.Second).SetMaxReconnectInterval(10 * time.Second).
		// paho's default 30 s connect timeout stalls start-up when the first SYN hits a still-booting broker.
		SetConnectTimeout(5 * time.Second).
		SetKeepAlive(30 * time.Second).
		// Subscriptions use nil callbacks so every delivery hits this one handler exactly once.
		SetDefaultPublishHandler(in.route).
		SetOnConnectHandler(in.onConnect).
		SetConnectionLostHandler(func(_ mqtt.Client, err error) { in.Log.Warn("mqtt connection lost", "err", err) })
	in.client = mqtt.NewClient(opts)
	in.client.Connect() // async with retry

	for {
		select {
		case <-ctx.Done():
			in.client.Disconnect(250)
			return
		case fn := <-in.slow:
			fn(ctx)
		}
	}
}

// Publish implements command.Publisher.
func (in *Ingest) Publish(topic string, qos byte, retained bool, payload []byte) error {
	if in.client == nil {
		return errNotConnected
	}
	tok := in.client.Publish(topic, qos, retained, payload)
	if !tok.WaitTimeout(3 * time.Second) {
		return errPublishTimeout
	}
	return tok.Error()
}

func (in *Ingest) onConnect(c mqtt.Client) {
	in.Log.Info("mqtt connected")
	for _, suf := range []string{protocol.TopicStatus, protocol.TopicTelemetry, protocol.TopicEvent, protocol.TopicCmdAck} {
		if tok := c.Subscribe(protocol.SharedSub(suf), 1, nil); tok.WaitTimeout(5*time.Second) && tok.Error() != nil {
			in.Log.Error("subscribe", "topic", suf, "err", tok.Error())
		}
	}
	// Shared subscriptions get no retained messages: read the retained status snapshot once.
	plain := protocol.Prefix + "+/" + protocol.TopicStatus
	c.Subscribe(plain, 1, nil)
	time.AfterFunc(3*time.Second, func() { c.Unsubscribe(plain) })
}

func (in *Ingest) route(_ mqtt.Client, msg mqtt.Message) {
	recv := time.Now()
	id, suf, ok := protocol.ParseTopic(msg.Topic())
	if !ok {
		return
	}
	switch suf {
	case protocol.TopicTelemetry:
		in.onTelemetry(id, msg.Payload(), recv)
	case protocol.TopicStatus:
		in.onStatus(id, msg.Payload(), recv)
	case protocol.TopicEvent:
		in.onEvent(id, msg.Payload(), recv)
	case protocol.TopicCmdAck:
		var ack protocol.Ack
		if err := json.Unmarshal(msg.Payload(), &ack); err != nil || ack.CmdID == "" {
			in.Log.Warn("bad ack", "device", id, "err", err)
			return
		}
		in.enqueueSlow(func(ctx context.Context) { in.Bus.HandleAck(ctx, id, ack, recv) })
	}
}

func (in *Ingest) enqueueSlow(fn func(context.Context)) {
	select {
	case in.slow <- fn:
	default:
		in.Log.Error("ingest slow queue full, dropping work")
	}
}

func validTelemetry(t protocol.Telemetry) bool {
	for _, s := range []string{t.B8Relays, t.E8Relays, t.DI} {
		if _, err := protocol.ParseBits(s); err != nil {
			return false
		}
	}
	return !t.TS.IsZero() && t.State != ""
}

func (in *Ingest) onTelemetry(id string, payload []byte, recv time.Time) {
	var t protocol.Telemetry
	if err := json.Unmarshal(payload, &t); err != nil || !validTelemetry(t) {
		in.Log.Warn("bad telemetry", "device", id, "err", err)
		return
	}
	st, ok := in.applyTelemetry(id, t, recv)
	if !ok {
		in.Log.Debug("telemetry from unknown device", "device", id)
		return
	}
	in.Hub.Publish(ws.Msg{Type: ws.TypeTelemetry, FarmID: st.FarmID, ClusterID: st.ClusterID, DeviceID: id,
		DeviceTS: &t.TS, ReceivedAt: protocol.T(recv), Data: t})
	in.Writer.Telemetry(id, t, recv)
}

// applyTelemetry updates live state; replayed messages older than the current one don't overwrite it.
func (in *Ingest) applyTelemetry(id string, t protocol.Telemetry, recv time.Time) (live.State, bool) {
	return in.Live.Update(id, false, func(s *live.State) {
		s.LastSeen = &recv
		if t.Replayed && s.Telemetry != nil && t.Seq <= s.Telemetry.Seq {
			return
		}
		tc := t
		s.Telemetry, s.ReceivedAt = &tc, &recv
		s.Mode, s.State, s.JobID = string(t.Mode), string(t.State), t.JobID
		if !t.Replayed {
			s.LatencyMS = live.LatencyMS(recv, t.TS.Time)
			s.Online = true
		}
	})
}

func (in *Ingest) onStatus(id string, payload []byte, recv time.Time) {
	var s protocol.Status
	if err := json.Unmarshal(payload, &s); err != nil {
		in.Log.Warn("bad status", "device", id, "err", err)
		return
	}
	st, ok := in.applyStatus(id, s, recv)
	if !ok {
		in.Log.Debug("status from unknown device", "device", id)
		return
	}
	if st.ClusterID != nil {
		in.Hub.Publish(ws.Msg{Type: ws.TypeClusterState, FarmID: st.FarmID, ClusterID: st.ClusterID, DeviceID: id,
			DeviceTS: s.TS, ReceivedAt: protocol.T(recv), Data: st})
	}
	in.enqueueSlow(func(ctx context.Context) {
		row, err := in.Q.UpdateDeviceStatus(ctx, store.UpdateDeviceStatusParams{ID: id, Online: s.Online, FwVersion: s.FWVersion})
		if err != nil {
			in.Log.Error("update device status", "device", id, "err", err)
			return
		}
		if row.ClaimState == string(protocol.ClaimPending) {
			in.Hub.Publish(ws.Msg{Type: ws.TypeDevicePending, DeviceID: id, DeviceTS: s.TS, ReceivedAt: protocol.T(recv), Data: model.DeviceFrom(row)})
		}
		in.maybeResend(st)
	})
}

// applyStatus updates live state. The LWT ({"online":false}, no ts) only flips online.
func (in *Ingest) applyStatus(id string, s protocol.Status, recv time.Time) (live.State, bool) {
	return in.Live.Update(id, false, func(x *live.State) {
		x.Online = s.Online
		if s.TS == nil && !s.Online {
			return
		}
		sc := s
		x.Status, x.LastSeen = &sc, &recv
		x.Mode, x.State, x.JobID = string(s.Mode), string(s.State), s.JobID
		x.ClaimState, x.Fault, x.FWVersion = string(s.ClaimState), s.Fault, s.FWVersion
		x.ConfigVersion, x.ScheduleVersion, x.BufferLen = s.ConfigVersion, s.ScheduleVersion, s.BufferLen
	})
}

// maybeResend re-sends config/schedule when the device reports an older version than the cluster holds.
func (in *Ingest) maybeResend(st live.State) {
	if st.ClusterID == nil || st.Status == nil || !st.Online || in.Syncer == nil {
		return
	}
	id := st.DeviceID
	switch {
	case st.ConfigVersion < st.DesiredConfig && in.debounce(id+"/cfg"):
		go func() {
			if _, err := in.Syncer.SendConfig(context.Background(), id, command.DefaultWait); err != nil {
				in.Log.Error("resend config", "device", id, "err", err)
			}
		}()
	case st.ConfigVersion >= st.DesiredConfig && st.ScheduleVersion < st.DesiredSchedule && in.debounce(id+"/sch"):
		go func() {
			if _, err := in.Syncer.SendSchedule(context.Background(), id, command.DefaultWait); err != nil {
				in.Log.Error("resend schedule", "device", id, "err", err)
			}
		}()
	}
}

func (in *Ingest) debounce(key string) bool {
	in.resendMu.Lock()
	defer in.resendMu.Unlock()
	if time.Since(in.lastResend[key]) < resendDebounce {
		return false
	}
	in.lastResend[key] = time.Now()
	return true
}

func (in *Ingest) onEvent(id string, payload []byte, recv time.Time) {
	var ev protocol.Event
	if err := json.Unmarshal(payload, &ev); err != nil || ev.Type == "" || ev.TS.IsZero() {
		in.Log.Warn("bad event", "device", id, "err", err)
		return
	}
	if _, ok := in.Live.Update(id, false, func(s *live.State) { s.LastSeen = &recv }); !ok {
		return
	}
	in.Writer.Event(id, ev, payload, recv)
	for _, h := range in.EventHooks {
		h := h
		in.enqueueSlow(func(ctx context.Context) { h(ctx, id, ev, recv) })
	}
}
