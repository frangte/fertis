package ws

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

func i64(v int64) *int64 { return &v }

func TestFanOutBySubscription(t *testing.T) {
	h := NewHub(slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	srv := httptest.NewServer(h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	if err := wsjson.Write(ctx, conn, map[string]any{"op": "subscribe", "farm_id": 1}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond) // let the server apply the subscription

	h.Publish(Msg{Type: TypeTelemetry, FarmID: i64(2), ClusterID: i64(20), DeviceID: "other"})
	h.Publish(Msg{Type: TypeTelemetry, FarmID: i64(1), ClusterID: i64(10), DeviceID: "mine", Data: map[string]int{"seq": 7}})
	h.Publish(Msg{Type: TypeDevicePending, DeviceID: "new"})

	var got []Msg
	for len(got) < 2 {
		var m Msg
		if err := wsjson.Read(ctx, conn, &m); err != nil {
			t.Fatal(err)
		}
		got = append(got, m)
	}
	if got[0].DeviceID != "mine" || got[1].Type != TypeDevicePending {
		t.Fatalf("wrong routing: %+v", got)
	}
	if got[0].PushedAt.IsZero() || got[0].ReceivedAt.IsZero() {
		t.Fatal("timestamps not stamped")
	}
	raw, _ := json.Marshal(got[0])
	for _, k := range []string{`"device_ts":null`, `"farm_id":1`, `"cluster_id":10`} {
		if !strings.Contains(string(raw), k) {
			t.Fatalf("envelope missing %s: %s", k, raw)
		}
	}
}

func TestQueueDropsOldestTelemetryOnly(t *testing.T) {
	c := newClient(func() {})
	c.enqueue(outMsg{b: []byte("alarm"), telemetry: false})
	for range queueSoftCap - 1 {
		c.enqueue(outMsg{b: []byte("tel"), telemetry: true})
	}
	c.enqueue(outMsg{b: []byte("tel-new"), telemetry: true})
	q := c.drain()
	if len(q) != queueSoftCap || string(q[0].b) != "alarm" || string(q[len(q)-1].b) != "tel-new" {
		t.Fatalf("len=%d first=%s last=%s", len(q), q[0].b, q[len(q)-1].b)
	}

	// Non-telemetry is never dropped; past the hard cap the client is cut off.
	c = newClient(func() {})
	for i := range queueHardCap {
		if !c.enqueue(outMsg{b: []byte("x")}) {
			t.Fatalf("cut off early at %d", i)
		}
	}
	if c.enqueue(outMsg{b: []byte("x")}) {
		t.Fatal("expected cut-off past hard cap")
	}
}

func TestScopedClientSeesOnlyItsFarms(t *testing.T) {
	h := NewHub(slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { h.Serve(w, r, map[int64]bool{1: true}) }))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	// Subscribing to another tenant's farm must not leak it.
	for _, f := range []int{1, 2} {
		if err := wsjson.Write(ctx, conn, map[string]any{"op": "subscribe", "farm_id": f}); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(100 * time.Millisecond)

	h.Publish(Msg{Type: TypeTelemetry, FarmID: i64(2), ClusterID: i64(20), DeviceID: "other"})
	h.Publish(Msg{Type: TypeDevicePending, DeviceID: "new"})
	h.Publish(Msg{Type: TypeAlarm, DeviceID: "unassigned"})
	h.Publish(Msg{Type: TypeTelemetry, FarmID: i64(1), ClusterID: i64(10), DeviceID: "mine"})

	var m Msg
	if err := wsjson.Read(ctx, conn, &m); err != nil {
		t.Fatal(err)
	}
	if m.DeviceID != "mine" {
		t.Fatalf("scoped client got %+v", m)
	}
}
