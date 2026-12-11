// Package alert stores alarms, applies server-side alarm rules and fans every
// change out through Notifiers. Phase 1 wires only the in-UI notifier (WS);
// Telegram/Zalo/SMS are stubs, so phase 2 adds channels without touching the core.
package alert

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"

	"ferti/internal/server/live"
	"ferti/internal/server/model"
	"ferti/internal/server/store"
	"ferti/internal/server/ws"
	"ferti/pkg/protocol"
)

// OfflineAfter is how long an assigned device may be silent before device_offline (spec §9.6).
const OfflineAfter = 5 * time.Minute

// Change says what happened to an alarm.
type Change string

const (
	Raised  Change = "raised"
	Cleared Change = "cleared"
	Acked   Change = "acked"
)

// Notifier delivers alarm changes to one channel. External channels may ignore Cleared/Acked.
type Notifier interface {
	Notify(ctx context.Context, a model.Alarm, c Change) error
}

// Alert is a request to raise an alarm.
type Alert struct {
	ClusterID *int64 // nil: looked up from the device
	DeviceID  string
	JobID     string
	Code      string
	Severity  protocol.Severity // "": protocol.DefaultSeverity
	Source    string            // device | server
	Latched   bool
	Message   string
}

type Service struct {
	Q         *store.Queries
	Live      *live.Store
	Notifiers []Notifier
	Log       *slog.Logger
	Now       func() time.Time
}

func validSeverity(s protocol.Severity) bool {
	switch s {
	case protocol.SevCritical, protocol.SevHigh, protocol.SevMedium, protocol.SevLow:
		return true
	}
	return false
}

func strPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// Raise stores a new alarm unless one is already open (not cleared) for the
// same device + code + job. It returns the alarm and whether it is new.
func (s *Service) Raise(ctx context.Context, a Alert) (model.Alarm, bool, error) {
	existing, err := s.Q.FindOpenAlarm(ctx, store.FindOpenAlarmParams{DeviceID: a.DeviceID, Code: a.Code, JobID: strPtr(a.JobID)})
	if err == nil {
		return existing, false, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return model.Alarm{}, false, err
	}
	if !validSeverity(a.Severity) {
		a.Severity = protocol.DefaultSeverity[a.Code]
		if a.Severity == "" {
			a.Severity = protocol.SevMedium
		}
	}
	if a.ClusterID == nil {
		if st, ok := s.Live.Get(a.DeviceID); ok {
			a.ClusterID = st.ClusterID
		}
	}
	row, err := s.Q.InsertAlarm(ctx, store.InsertAlarmParams{ClusterID: a.ClusterID, DeviceID: a.DeviceID, JobID: strPtr(a.JobID),
		Code: a.Code, Severity: string(a.Severity), Source: a.Source, Latched: a.Latched, Message: a.Message})
	if err != nil {
		return model.Alarm{}, false, err
	}
	s.notify(ctx, row, Raised)
	return row, true, nil
}

// Clear closes every open alarm with this device + code.
func (s *Service) Clear(ctx context.Context, deviceID, code string) error {
	rows, err := s.Q.ClearAlarmsByCode(ctx, store.ClearAlarmsByCodeParams{DeviceID: deviceID, Code: code})
	for _, r := range rows {
		s.notify(ctx, r, Cleared)
	}
	return err
}

// ClearLatched closes the device's latched alarms (after a successful reset_fault).
func (s *Service) ClearLatched(ctx context.Context, deviceID string) error {
	rows, err := s.Q.ClearLatchedAlarms(ctx, deviceID)
	for _, r := range rows {
		s.notify(ctx, r, Cleared)
	}
	return err
}

// Ack acknowledges an alarm; a non-nil tenant limits it to that tenant's alarms (else ErrNoRows).
func (s *Service) Ack(ctx context.Context, id int64, note string, tenant *int64) (model.Alarm, error) {
	row, err := s.Q.AckAlarm(ctx, store.AckAlarmParams{ID: id, AckNote: note, TenantID: tenant})
	if err != nil {
		return row, err
	}
	s.notify(ctx, row, Acked)
	return row, nil
}

func (s *Service) notify(ctx context.Context, a model.Alarm, c Change) {
	for _, n := range s.Notifiers {
		if err := n.Notify(ctx, a, c); err != nil {
			s.Log.Error("alarm notify", "alarm", a.ID, "change", c, "err", err)
		}
	}
}

// HandleEvent is an ingest event hook for alarm_raised / alarm_cleared.
func (s *Service) HandleEvent(ctx context.Context, deviceID string, ev protocol.Event, _ time.Time) {
	switch ev.Type {
	case protocol.EvAlarmRaised:
		var d protocol.AlarmData
		if err := json.Unmarshal(ev.Data, &d); err != nil || d.Code == "" {
			s.Log.Warn("bad alarm_raised", "device", deviceID, "err", err)
			return
		}
		if _, _, err := s.Raise(ctx, Alert{DeviceID: deviceID, JobID: ev.JobID, Code: d.Code, Severity: d.Severity,
			Source: "device", Latched: d.Latched, Message: d.Message}); err != nil {
			s.Log.Error("raise device alarm", "device", deviceID, "code", d.Code, "err", err)
		}
	case protocol.EvAlarmCleared:
		var d protocol.AlarmClearedData
		if err := json.Unmarshal(ev.Data, &d); err != nil || d.Code == "" {
			return
		}
		if err := s.Clear(ctx, deviceID, d.Code); err != nil {
			s.Log.Error("clear device alarm", "device", deviceID, "code", d.Code, "err", err)
		}
	}
}

// OnAck clears latched alarms once reset_fault is acked ok.
func (s *Service) OnAck(ctx context.Context, cmd model.Command, ack protocol.Ack) {
	if cmd.Type == protocol.CmdResetFault && ack.OK {
		if err := s.ClearLatched(ctx, cmd.DeviceID); err != nil {
			s.Log.Error("clear latched alarms", "device", cmd.DeviceID, "err", err)
		}
	}
}

// OnNoAck raises cmd_no_ack (command bus hook, runs on a timer goroutine).
func (s *Service) OnNoAck(cmd model.Command) {
	_, _, err := s.Raise(context.Background(), Alert{DeviceID: cmd.DeviceID, Code: protocol.AlarmCmdNoAck, Source: "server",
		Message: fmt.Sprintf("no ack for %s (%s) after %s", cmd.Type, cmd.CmdID, "30s")})
	if err != nil {
		s.Log.Error("raise cmd_no_ack", "device", cmd.DeviceID, "err", err)
	}
}

// CheckOffline raises device_offline for assigned devices silent > OfflineAfter and clears it when they are back.
func (s *Service) CheckOffline(ctx context.Context) error {
	open, err := s.Q.ListOpenAlarmsByCode(ctx, protocol.AlarmDeviceOffline)
	if err != nil {
		return err
	}
	isOpen := map[string]bool{}
	for _, a := range open {
		isOpen[a.DeviceID] = true
	}
	now := s.Now()
	for _, st := range s.Live.All() {
		switch {
		case st.ClusterID == nil:
		case st.Online && isOpen[st.DeviceID]:
			if err := s.Clear(ctx, st.DeviceID, protocol.AlarmDeviceOffline); err != nil {
				return err
			}
		case !st.Online && !isOpen[st.DeviceID] && st.LastSeen != nil && now.Sub(*st.LastSeen) > OfflineAfter:
			if _, _, err := s.Raise(ctx, Alert{ClusterID: st.ClusterID, DeviceID: st.DeviceID, Code: protocol.AlarmDeviceOffline,
				Source: "server", Message: "offline since " + st.LastSeen.Format(time.RFC3339)}); err != nil {
				return err
			}
		}
	}
	return nil
}

// Run applies the periodic server rules until ctx ends.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := s.CheckOffline(ctx); err != nil {
				s.Log.Error("offline rule", "err", err)
			}
		}
	}
}

// ---------- notifiers ----------

// UINotifier pushes `alarm` WS messages (phase 1's only channel).
type UINotifier struct {
	Hub  *ws.Hub
	Live *live.Store
}

func (n UINotifier) Notify(_ context.Context, a model.Alarm, _ Change) error {
	var farm *int64
	if st, ok := n.Live.Get(a.DeviceID); ok {
		farm = st.FarmID
	}
	n.Hub.Publish(ws.Msg{Type: ws.TypeAlarm, FarmID: farm, ClusterID: a.ClusterID, DeviceID: a.DeviceID, Data: a})
	return nil
}

// Phase-2 channels: no-op stubs so wiring them in later needs no core change.
type (
	TelegramNotifier struct{}
	ZaloNotifier     struct{}
	SMSNotifier      struct{}
)

func (TelegramNotifier) Notify(context.Context, model.Alarm, Change) error { return nil }
func (ZaloNotifier) Notify(context.Context, model.Alarm, Change) error     { return nil }
func (SMSNotifier) Notify(context.Context, model.Alarm, Change) error      { return nil }
