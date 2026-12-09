package ingest

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"ferti/internal/server/store"
	"ferti/pkg/protocol"
)

var (
	errNotConnected   = errors.New("mqtt: not connected")
	errPublishTimeout = errors.New("mqtt: publish timeout")
)

const (
	flushEvery  = 250 * time.Millisecond
	flushAt     = 500    // rows
	maxBuffered = 50_000 // rows kept in memory while the DB is down
)

// Writer batches telemetry and event inserts off the hot path.
// Inserts are idempotent (ON CONFLICT DO NOTHING on device_id, seq, ts).
type Writer struct {
	Q   *store.Queries
	Log *slog.Logger
	ch  chan row
}

type row struct {
	tel *store.InsertTelemetryParams
	ev  *store.InsertEventParams
}

func NewWriter(q *store.Queries, log *slog.Logger) *Writer {
	return &Writer{Q: q, Log: log, ch: make(chan row, 20_000)}
}

func (w *Writer) Telemetry(id string, t protocol.Telemetry, recv time.Time) {
	p := store.InsertTelemetryParams{
		Ts: t.TS.Time, ReceivedAt: recv, DeviceID: id, Seq: t.Seq,
		PressureBar: t.PressureBar, Pressure2Bar: t.Pressure2Bar, Ec: t.EC, Ph: t.PH, WaterTempC: t.WaterTempC,
		B8Relays: t.B8Relays, E8Relays: t.E8Relays, Di: t.DI, Mode: string(t.Mode), State: string(t.State),
		JobID: strPtr(t.JobID), Replayed: t.Replayed,
	}
	w.enqueue(row{tel: &p})
}

func (w *Writer) Event(id string, ev protocol.Event, raw []byte, recv time.Time) {
	p := store.InsertEventParams{Ts: ev.TS.Time, ReceivedAt: recv, DeviceID: id, Seq: ev.Seq, Type: ev.Type,
		JobID: strPtr(ev.JobID), Replayed: ev.Replayed, Payload: json.RawMessage(raw)}
	w.enqueue(row{ev: &p})
}

func (w *Writer) enqueue(r row) {
	select {
	case w.ch <- r:
	default:
		// shortcut: drops on overflow (DB stalled > ~20k msgs); devices keep no copy, upgrade to a disk spool if this ever fires.
		w.Log.Error("writer queue full, dropping row")
	}
}

func strPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// Run flushes every flushEvery or flushAt rows; on ctx end it drains and flushes once more.
func (w *Writer) Run(ctx context.Context) {
	tick := time.NewTicker(flushEvery)
	defer tick.Stop()
	var tel []store.InsertTelemetryParams
	var evs []store.InsertEventParams
	add := func(r row) {
		if r.tel != nil {
			tel = append(tel, *r.tel)
		} else {
			evs = append(evs, *r.ev)
		}
	}
	for {
		select {
		case r := <-w.ch:
			add(r)
			if len(tel)+len(evs) >= flushAt {
				tel, evs = w.flush(ctx, tel, evs)
			}
		case <-tick.C:
			tel, evs = w.flush(ctx, tel, evs)
		case <-ctx.Done():
			for {
				select {
				case r := <-w.ch:
					add(r)
					continue
				default:
				}
				break
			}
			fctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			w.flush(fctx, tel, evs)
			cancel()
			return
		}
	}
}

// flush writes both batches; a batch that fails entirely (DB down) is kept for retry.
func (w *Writer) flush(ctx context.Context, tel []store.InsertTelemetryParams, evs []store.InsertEventParams) ([]store.InsertTelemetryParams, []store.InsertEventParams) {
	if len(tel) == 0 && len(evs) == 0 {
		return tel, evs
	}
	devices := map[string]bool{}
	if len(tel) > 0 {
		failed, err := 0, error(nil)
		w.Q.InsertTelemetry(ctx, tel).Exec(func(i int, e error) {
			if e != nil {
				failed, err = failed+1, e
			}
		})
		if failed == len(tel) {
			w.Log.Error("telemetry batch failed, will retry", "rows", len(tel), "err", err)
			tel = capRows(tel)
		} else {
			if failed > 0 {
				w.Log.Error("telemetry rows dropped", "rows", failed, "err", err)
			}
			for _, t := range tel {
				devices[t.DeviceID] = true
			}
			tel = tel[:0]
		}
	}
	if len(evs) > 0 {
		failed, err := 0, error(nil)
		w.Q.InsertEvent(ctx, evs).Exec(func(i int, e error) {
			if e != nil {
				failed, err = failed+1, e
			}
		})
		if failed == len(evs) {
			w.Log.Error("event batch failed, will retry", "rows", len(evs), "err", err)
			evs = capRows(evs)
		} else {
			if failed > 0 {
				w.Log.Error("event rows dropped", "rows", failed, "err", err)
			}
			for _, e := range evs {
				devices[e.DeviceID] = true
			}
			evs = evs[:0]
		}
	}
	if len(devices) > 0 {
		ids := make([]string, 0, len(devices))
		for id := range devices {
			ids = append(ids, id)
		}
		if err := w.Q.TouchDevices(ctx, ids); err != nil {
			w.Log.Warn("touch devices", "err", err)
		}
	}
	return tel, evs
}

func capRows[T any](rows []T) []T {
	if len(rows) > maxBuffered {
		return rows[len(rows)-maxBuffered:]
	}
	return rows
}
