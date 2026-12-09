// Package command sends server→device commands: it records the commands
// row, publishes on ferti/{id}/cmd and lets callers wait for the cmd/ack.
package command

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"ferti/internal/server/live"
	"ferti/internal/server/model"
	"ferti/internal/server/store"
	"ferti/internal/server/ws"
	"ferti/pkg/protocol"
)

// NoAckAfter is when a command without ack is considered lost (spec §9.6).
const NoAckAfter = 30 * time.Second

// DefaultWait is how long REST endpoints wait for an ack.
const DefaultWait = 5 * time.Second

type Publisher interface {
	Publish(topic string, qos byte, retained bool, payload []byte) error
}

type Bus struct {
	Q    *store.Queries
	Pub  Publisher // set once the MQTT client exists
	Hub  *ws.Hub
	Live *live.Store
	Log  *slog.Logger
	// OnNoAck, if set, is called for commands with no ack after NoAckAfter.
	OnNoAck func(model.Command)
	// OnAck, if set, runs after an ack is recorded (on the ingest slow worker), also for late acks.
	OnAck func(ctx context.Context, cmd model.Command, ack protocol.Ack)

	mu      sync.Mutex
	pending map[string]*pending
}

type pending struct {
	row  store.Command
	done chan model.CommandResult
}

func NewBus(q *store.Queries, hub *ws.Hub, lv *live.Store, log *slog.Logger) *Bus {
	return &Bus{Q: q, Hub: hub, Live: lv, Log: log, pending: map[string]*pending{}}
}

func NewID() string {
	var b [5]byte
	_, _ = rand.Read(b[:])
	return "c-" + hex.EncodeToString(b[:])
}

// Send records and publishes cmd, then waits up to wait for the ack
// (wait <= 0: don't wait). A missing ack is not an error: Ack is nil.
func (b *Bus) Send(ctx context.Context, deviceID string, cmd protocol.Cmd, wait time.Duration) (model.CommandResult, error) {
	if cmd.CmdID == "" {
		cmd.CmdID = NewID()
	}
	payload, err := json.Marshal(cmd)
	if err != nil {
		return model.CommandResult{}, err
	}
	row, err := b.Q.InsertCommand(ctx, store.InsertCommandParams{
		CmdID: cmd.CmdID, DeviceID: deviceID, Type: cmd.Type, Payload: payload, SentAt: time.Now()})
	if err != nil {
		return model.CommandResult{}, fmt.Errorf("record command: %w", err)
	}
	p := &pending{row: row, done: make(chan model.CommandResult, 1)}
	b.mu.Lock()
	b.pending[cmd.CmdID] = p
	b.mu.Unlock()

	if err := b.Pub.Publish(protocol.Topic(deviceID, protocol.TopicCmd), 1, false, payload); err != nil {
		b.forget(cmd.CmdID)
		return model.CommandResult{Command: model.CommandFrom(row)}, fmt.Errorf("publish: %w", err)
	}
	time.AfterFunc(NoAckAfter, func() {
		if b.forget(cmd.CmdID) && b.OnNoAck != nil {
			b.OnNoAck(model.CommandFrom(row))
		}
	})

	res := model.CommandResult{Command: model.CommandFrom(row)}
	if wait <= 0 {
		return res, nil
	}
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case r := <-p.done:
		return r, nil
	case <-t.C:
	case <-ctx.Done():
	}
	return res, nil
}

// forget removes a pending entry; true if it was still pending (no ack yet).
func (b *Bus) forget(id string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	_, ok := b.pending[id]
	delete(b.pending, id)
	return ok
}

// HandleAck records an ack from cmd/ack, wakes the waiter and pushes cmd_ack.
func (b *Bus) HandleAck(ctx context.Context, deviceID string, ack protocol.Ack, recv time.Time) {
	row, err := b.Q.AckCommand(ctx, store.AckCommandParams{
		AckAt: &recv, Ok: &ack.OK, Reason: ack.Reason, CmdID: ack.CmdID, DeviceID: deviceID})
	if errors.Is(err, pgx.ErrNoRows) {
		b.Log.Debug("ack for unknown or already-acked command", "device", deviceID, "cmd_id", ack.CmdID)
		return
	}
	if err != nil {
		b.Log.Error("record ack", "device", deviceID, "cmd_id", ack.CmdID, "err", err)
		return
	}
	var rtt int64
	if row.RttMs != nil {
		rtt = int64(*row.RttMs)
	}
	res := model.CommandResult{Command: model.CommandFrom(row), Ack: &model.AckInfo{OK: ack.OK, Reason: ack.Reason, RTTMs: rtt}}

	b.mu.Lock()
	if p, ok := b.pending[ack.CmdID]; ok {
		p.done <- res // buffered 1, sent once
		delete(b.pending, ack.CmdID)
	}
	b.mu.Unlock()

	if b.OnAck != nil {
		b.OnAck(ctx, res.Command, ack)
	}
	st, _ := b.Live.Update(deviceID, false, func(s *live.State) {
		if row.Type == protocol.CmdPing && ack.OK {
			s.LastPingRTT = &rtt
		}
	})
	b.Hub.Publish(ws.Msg{Type: ws.TypeCmdAck, FarmID: st.FarmID, ClusterID: st.ClusterID, DeviceID: deviceID,
		DeviceTS: &ack.DeviceTS, ReceivedAt: protocol.T(recv), Data: res.Command})
}
