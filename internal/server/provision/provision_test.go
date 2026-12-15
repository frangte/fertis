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
func TestRegisterAndHelloDB(t *testing.T) {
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

	tag := time.Now().UnixNano()
	id, legacy := fmt.Sprintf("test-prov-%d", tag), fmt.Sprintf("test-prov-old-%d", tag)
	farm, err := q.CreateFarm(ctx, store.CreateFarmParams{Name: "t", Timezone: "Asia/Ho_Chi_Minh"})
	if err != nil {
		t.Fatal(err)
	}
	prod, err := q.CreateProduct(ctx, store.CreateProductParams{Code: fmt.Sprintf("T-%d", tag), Name: "kit", Components: []byte("[]")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		pool.Exec(ctx, `DELETE FROM clusters WHERE device_id IN ($1, $2)`, id, legacy)
		pool.Exec(ctx, `DELETE FROM devices WHERE id IN ($1, $2)`, id, legacy)
		pool.Exec(ctx, `DELETE FROM products WHERE id=$1`, prod.ID)
		pool.Exec(ctx, `DELETE FROM farms WHERE id=$1`, farm.ID)
	})
	status := func(err error) int {
		var e *model.Error
		if errors.As(err, &e) {
			return e.Status
		}
		return 0
	}

	if _, err := s.Hello(ctx, protocol.HelloRequest{ID: id, ClaimKey: "k"}); status(err) != 403 {
		t.Fatalf("hello before registration must be 403, got %v", err)
	}
	if _, err := s.Register(ctx, RegisterReq{ID: id, ProductID: prod.ID + 1_000_000, FarmID: farm.ID}); status(err) != 400 {
		t.Fatalf("unknown product must be 400, got %v", err)
	}
	c, err := s.Register(ctx, RegisterReq{ID: id, ProductID: prod.ID, FarmID: farm.ID, Greenhouses: 3, Name: " Board B8 - 1 "})
	if err != nil || c.Name != "Board B8 - 1" || c.FarmID != farm.ID || len(c.Greenhouses) != 3 || c.ConfigVersion != 1 || c.Config.Greenhouses[2].Name != "Nhà 3" {
		t.Fatalf("register: %+v %v", c, err)
	}
	if _, err := s.Register(ctx, RegisterReq{ID: id, ProductID: prod.ID, FarmID: farm.ID}); status(err) != 409 {
		t.Fatalf("second register must be 409, got %v", err)
	}
	if st, _ := lv.Get(id); st.ClusterID == nil || *st.ClusterID != c.ID || st.DesiredConfig != 1 || st.DesiredSchedule != 1 {
		t.Fatalf("live not updated: %+v", st)
	}

	r1, err := s.Hello(ctx, protocol.HelloRequest{ID: id, ClaimKey: "k", Greenhouses: 5})
	if err != nil || r1.ClaimState != protocol.ClaimAssigned || r1.MQTTUsername != id || len(r1.MQTTPassword) < 20 {
		t.Fatalf("hello: %+v %v", r1, err)
	}
	r2, _ := s.Hello(ctx, protocol.HelloRequest{ID: id, ClaimKey: "k"})
	d, _ := q.GetDevice(ctx, id)
	if r2.MQTTPassword == r1.MQTTPassword || bcrypt.CompareHashAndPassword([]byte(d.MqttPasswordHash), []byte(r2.MQTTPassword)) != nil {
		t.Fatal("password must rotate and only its hash be stored")
	}
	if d.Greenhouses != 3 || d.ProductID == nil || *d.ProductID != prod.ID {
		t.Fatalf("hello must keep the registered product and greenhouses: %+v", d)
	}

	// A device still pending from a hello before pre-registration existed can be registered.
	if _, err := pool.Exec(ctx, `INSERT INTO devices (id) VALUES ($1)`, legacy); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Register(ctx, RegisterReq{ID: legacy, ProductID: prod.ID, FarmID: farm.ID}); err != nil {
		t.Fatalf("register leftover pending device: %v", err)
	}
	time.Sleep(50 * time.Millisecond)
	if pub.count() != 0 {
		t.Fatalf("offline devices get config at their first status, not now: %v", pub.msgs)
	}
}
