// Package provision handles device registration (before shipping) and hello (MQTT credential issue).
package provision

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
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

type Service struct {
	Pool          *pgxpool.Pool
	Q             *store.Queries
	Live          *live.Store
	Hub           *ws.Hub
	Syncer        *scheduler.Syncer
	ClaimKey      string
	MQTTPublicURL string
	Log           *slog.Logger
}

func badReq(msg string) error { return model.Err(http.StatusBadRequest, "bad_request", msg) }

// ValidateHello checks a hello request without touching the DB; it normalizes greenhouses (0 → 5).
func (s *Service) ValidateHello(req *protocol.HelloRequest) error {
	if !protocol.ValidDeviceID(req.ID) {
		return badReq("invalid device id")
	}
	if s.ClaimKey == "" || subtle.ConstantTimeCompare([]byte(req.ClaimKey), []byte(s.ClaimKey)) != 1 {
		return model.Err(http.StatusUnauthorized, "unauthorized", "invalid claim key")
	}
	if req.Greenhouses == 0 {
		req.Greenhouses = 5
	}
	if req.Greenhouses < 1 || req.Greenhouses > 5 {
		return badReq("greenhouses must be 1..5")
	}
	if len(req.Model) > 64 || len(req.FWVersion) > 32 {
		return badReq("model/fw_version too long")
	}
	return nil
}

// Hello rotates the MQTT password of a registered device; unknown ids are refused.
func (s *Service) Hello(ctx context.Context, req protocol.HelloRequest) (protocol.HelloResponse, error) {
	if err := s.ValidateHello(&req); err != nil {
		return protocol.HelloResponse{}, err
	}
	var raw [18]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return protocol.HelloResponse{}, err
	}
	password := base64.RawURLEncoding.EncodeToString(raw[:])
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return protocol.HelloResponse{}, err
	}
	d, err := s.Q.HelloDevice(ctx, store.HelloDeviceParams{ID: req.ID, Model: req.Model, FwVersion: req.FWVersion, MqttPasswordHash: string(hash)})
	if errors.Is(err, pgx.ErrNoRows) {
		s.Log.Warn("hello from unregistered device", "device", req.ID)
		return protocol.HelloResponse{}, model.Err(http.StatusForbidden, "forbidden", "device not registered")
	} else if err != nil {
		return protocol.HelloResponse{}, err
	}
	s.Live.Update(d.ID, true, func(x *live.State) {
		if x.ClaimState == "" {
			x.ClaimState = d.ClaimState
		}
		x.FWVersion = d.FwVersion
	})
	s.Log.Info("device hello", "device", d.ID, "claim_state", d.ClaimState)
	return protocol.HelloResponse{MQTTURL: s.MQTTPublicURL, MQTTUsername: d.ID, MQTTPassword: password,
		ClaimState: protocol.ClaimState(d.ClaimState)}, nil
}

type RegisterReq struct {
	ID          string `json:"id"`
	ProductID   int64  `json:"product_id"`
	FarmID      int64  `json:"farm_id"`
	Greenhouses int    `json:"greenhouses"` // 0 → 5
	Name        string `json:"name"`        // cluster name; "" → the device id
}

// DefaultConfig is config v1 for a newly registered cluster.
func DefaultConfig(names []string) protocol.DeviceConfig {
	cfg := protocol.DeviceConfig{ConfigVersion: 1, Floats: map[string]int{},
		Thresholds: protocol.DefaultThresholds(), Telemetry: protocol.TelemetryCfg{RunningMS: 2000, IdleMS: 60000}}
	for i, n := range names {
		cfg.Greenhouses = append(cfg.Greenhouses, protocol.GreenhouseCfg{No: i + 1, Name: n, Enabled: true})
	}
	for k := 1; k <= 5; k++ {
		cfg.DosingPairs = append(cfg.DosingPairs, protocol.DosingPairCfg{No: k, Name: fmt.Sprintf("Cặp %d", k), Enabled: true})
	}
	return cfg
}

// Register pre-registers a device before shipping: the device row, its cluster (named after the
// id, greenhouses "Nhà 1..N") and config v1 in one transaction. The farm admin renames them later.
// The device gets set_config at its first status (ingest resends while config_version < desired).
func (s *Service) Register(ctx context.Context, req RegisterReq) (model.Cluster, error) {
	if !protocol.ValidDeviceID(req.ID) {
		return model.Cluster{}, badReq("invalid device id")
	}
	if req.Greenhouses == 0 {
		req.Greenhouses = 5
	}
	if req.Greenhouses < 1 || req.Greenhouses > 5 {
		return model.Cluster{}, badReq("greenhouses must be 1..5")
	}
	if req.Name = strings.TrimSpace(req.Name); utf8.RuneCountInString(req.Name) > 80 {
		return model.Cluster{}, badReq("name must be at most 80 chars")
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return model.Cluster{}, err
	}
	defer tx.Rollback(ctx)
	q := s.Q.WithTx(tx)

	farm, err := q.GetFarm(ctx, req.FarmID)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.Cluster{}, badReq("farm not found")
	} else if err != nil {
		return model.Cluster{}, err
	}
	dev, err := q.RegisterDevice(ctx, store.RegisterDeviceParams{ID: req.ID, ProductID: &req.ProductID, Greenhouses: int16(req.Greenhouses)})
	var pgErr *pgconn.PgError
	switch {
	case errors.Is(err, pgx.ErrNoRows): // the id exists and is not a leftover pending device
		return model.Cluster{}, model.Err(http.StatusConflict, "conflict", "device already registered")
	case errors.As(err, &pgErr) && pgErr.Code == "23503":
		return model.Cluster{}, badReq("product not found")
	case err != nil:
		return model.Cluster{}, err
	}

	names := make([]string, req.Greenhouses)
	for i := range names {
		names[i] = fmt.Sprintf("Nhà %d", i+1)
	}
	cfgJSON, _ := json.Marshal(DefaultConfig(names))
	if req.Name == "" {
		req.Name = dev.ID
	}
	c, err := q.CreateCluster(ctx, store.CreateClusterParams{FarmID: farm.ID, DeviceID: dev.ID, Name: req.Name,
		ConfigVersion: 1, Config: cfgJSON, ScheduleVersion: 1})
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return model.Cluster{}, model.Err(http.StatusConflict, "conflict", "device already registered")
	} else if err != nil {
		return model.Cluster{}, err
	}
	ghs := make([]store.Greenhouse, 0, len(names))
	for i, n := range names {
		g, err := q.CreateGreenhouse(ctx, store.CreateGreenhouseParams{ClusterID: c.ID, No: int16(i + 1), Name: n, Enabled: true})
		if err != nil {
			return model.Cluster{}, err
		}
		ghs = append(ghs, g)
	}
	if err := tx.Commit(ctx); err != nil {
		return model.Cluster{}, err
	}

	st, _ := s.Live.Update(dev.ID, true, func(x *live.State) {
		x.ClusterID, x.FarmID, x.ClaimState = &c.ID, &farm.ID, dev.ClaimState
		x.DesiredConfig, x.DesiredSchedule = c.ConfigVersion, c.ScheduleVersion
	})
	s.Hub.Publish(ws.Msg{Type: ws.TypeClusterState, FarmID: st.FarmID, ClusterID: st.ClusterID, DeviceID: dev.ID, Data: st})
	if st.Online { // a leftover pending device already connected: push config now
		go func() {
			bg, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if _, err := s.Syncer.SendConfig(bg, dev.ID, command.DefaultWait); err != nil {
				s.Log.Error("register: send config", "device", dev.ID, "err", err)
			}
		}()
	}
	return model.ClusterFrom(c, ghs), nil
}
