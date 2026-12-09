package provision

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"

	"ferti/internal/server/command"
	"ferti/internal/server/live"
	"ferti/internal/server/model"
	"ferti/internal/server/scheduler"
	"ferti/internal/server/store"
	"ferti/internal/server/ws"
	"ferti/pkg/protocol"
)

func TestValidateHello(t *testing.T) {
	s := &Service{ClaimKey: "k"}
	cases := []struct {
		req    protocol.HelloRequest
		status int
	}{
		{protocol.HelloRequest{ID: "sim-001", ClaimKey: "k"}, 0},
		{protocol.HelloRequest{ID: "sim-001", ClaimKey: "bad"}, 401},
		{protocol.HelloRequest{ID: "a/b", ClaimKey: "k"}, 400},
		{protocol.HelloRequest{ID: "sim-001", ClaimKey: "k", Greenhouses: 6}, 400},
	}
	for _, c := range cases {
		err := s.ValidateHello(&c.req)
		var e *model.Error
		if c.status == 0 && err != nil || c.status != 0 && (!errors.As(err, &e) || e.Status != c.status) {
			t.Errorf("%+v: got %v want status %d", c.req, err, c.status)
		}
	}
	req := protocol.HelloRequest{ID: "sim-001", ClaimKey: "k"}
	_ = s.ValidateHello(&req)
	if req.Greenhouses != 5 {
		t.Fatal("greenhouses default must be 5")
	}
	if err := (&Service{}).ValidateHello(&protocol.HelloRequest{ID: "sim-001"}); err == nil {
		t.Fatal("empty server claim key must reject everything")
	}
}

type fakePub struct {
	mu   sync.Mutex
	msgs []string
}

func (f *fakePub) Publish(topic string, _ byte, _ bool, _ []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.msgs = append(f.msgs, topic)
	return nil
}

func (f *fakePub) count() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.msgs) }

// DB-backed: runs only when DATABASE_URL points at a migrated database.
func TestHelloAndAssignDB(t *testing.T) {
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		t.Skip("DATABASE_URL not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil || pool.Ping(ctx) != nil {
		t.Skip("database not reachable")
	}
	t.Cleanup(pool.Close) // registered first so it runs after the data cleanup below
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	q := store.New(pool)
	lv, hub := live.New(), ws.NewHub(log, nil)
	bus := command.NewBus(q, hub, lv, log)
	pub := &fakePub{}
	bus.Pub = pub
	s := &Service{Pool: pool, Q: q, Live: lv, Hub: hub, Syncer: &scheduler.Syncer{Q: q, Bus: bus, Log: log},
		ClaimKey: "k", MQTTPublicURL: "tcp://x:1883", Log: log}

	id := fmt.Sprintf("test-prov-%d", time.Now().UnixNano())
	farm, err := q.CreateFarm(ctx, store.CreateFarmParams{Name: "t", MaxConcurrentPumps: 2, Timezone: "Asia/Ho_Chi_Minh"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		pool.Exec(ctx, `DELETE FROM clusters WHERE device_id=$1`, id)
		pool.Exec(ctx, `DELETE FROM devices WHERE id=$1`, id)
		pool.Exec(ctx, `DELETE FROM farms WHERE id=$1`, farm.ID)
	})

	r1, err := s.Hello(ctx, protocol.HelloRequest{ID: id, ClaimKey: "k", Greenhouses: 3})
	if err != nil || r1.ClaimState != protocol.ClaimPending || r1.MQTTUsername != id || len(r1.MQTTPassword) < 20 {
		t.Fatalf("hello: %+v %v", r1, err)
	}
	r2, _ := s.Hello(ctx, protocol.HelloRequest{ID: id, ClaimKey: "k", Greenhouses: 3})
	d, _ := q.GetDevice(ctx, id)
	if r2.MQTTPassword == r1.MQTTPassword || bcrypt.CompareHashAndPassword([]byte(d.MqttPasswordHash), []byte(r2.MQTTPassword)) != nil {
		t.Fatal("password must rotate and only its hash be stored")
	}

	if _, err := s.Assign(ctx, id, AssignReq{FarmID: farm.ID, ClusterName: "C", GreenhouseNames: []string{"a", "b", "c", "d"}}); err == nil {
		t.Fatal("more names than device greenhouses must fail")
	}
	c, err := s.Assign(ctx, id, AssignReq{FarmID: farm.ID, ClusterName: " Cụm 1 ", GreenhouseNames: []string{"Nhà 1", "Nhà 2"}})
	if err != nil || c.Name != "Cụm 1" || len(c.Greenhouses) != 2 || c.ConfigVersion != 1 || c.Config.Greenhouses[1].Name != "Nhà 2" {
		t.Fatalf("assign: %+v %v", c, err)
	}
	var e *model.Error
	if _, err := s.Assign(ctx, id, AssignReq{FarmID: farm.ID, ClusterName: "C", GreenhouseNames: []string{"x"}}); !errors.As(err, &e) || e.Status != 409 {
		t.Fatalf("second assign: %v", err)
	}
	if st, _ := lv.Get(id); st.ClusterID == nil || *st.ClusterID != c.ID || st.DesiredConfig != 1 || st.DesiredSchedule != 1 {
		t.Fatalf("live not updated: %+v", st)
	}
	for i := 0; i < 50 && pub.count() == 0; i++ {
		time.Sleep(20 * time.Millisecond)
	}
	if pub.count() != 1 || pub.msgs[0] != protocol.Topic(id, protocol.TopicCmd) {
		t.Fatalf("expected one set_config publish, got %v", pub.msgs)
	}
}
