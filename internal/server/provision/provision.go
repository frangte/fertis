// Package provision handles device hello (MQTT credential issue) and assignment to a farm.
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

// Hello registers the device (pending if new) and rotates its MQTT password.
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
	d, err := s.Q.UpsertDeviceHello(ctx, store.UpsertDeviceHelloParams{
		ID: req.ID, Model: req.Model, FwVersion: req.FWVersion, Greenhouses: int16(req.Greenhouses), MqttPasswordHash: string(hash)})
	if err != nil {
		return protocol.HelloResponse{}, err
	}
	s.Live.Update(d.ID, true, func(x *live.State) {
		if x.ClaimState == "" {
			x.ClaimState = d.ClaimState
		}
		x.FWVersion = d.FwVersion
	})
	if d.ClaimState == string(protocol.ClaimPending) {
		s.Hub.Publish(ws.Msg{Type: ws.TypeDevicePending, DeviceID: d.ID, Data: model.DeviceFrom(d)})
	}
	s.Log.Info("device hello", "device", d.ID, "claim_state", d.ClaimState)
	return protocol.HelloResponse{MQTTURL: s.MQTTPublicURL, MQTTUsername: d.ID, MQTTPassword: password,
		ClaimState: protocol.ClaimState(d.ClaimState)}, nil
}

type AssignReq struct {
	FarmID          int64    `json:"farm_id"`
	ClusterName     string   `json:"cluster_name"`
	GreenhouseNames []string `json:"greenhouse_names"`
}

func cleanName(s string) (string, bool) {
	s = strings.TrimSpace(s)
	return s, s != "" && utf8.RuneCountInString(s) <= 80
}

// DefaultConfig is config v1 for a newly assigned cluster.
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

// Assign creates the cluster + greenhouses, marks the device assigned, then
// (in the background) sends set_config v1; sync_schedule v1 follows the device's next status.
func (s *Service) Assign(ctx context.Context, deviceID string, req AssignReq) (model.Cluster, error) {
	name, ok := cleanName(req.ClusterName)
	if !ok {
		return model.Cluster{}, badReq("cluster_name required (≤ 80 chars)")
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return model.Cluster{}, err
	}
	defer tx.Rollback(ctx)
	q := s.Q.WithTx(tx)

	dev, err := q.GetDevice(ctx, deviceID)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.Cluster{}, model.Err(http.StatusNotFound, "not_found", "device not found")
	} else if err != nil {
		return model.Cluster{}, err
	}
	if dev.ClaimState != string(protocol.ClaimPending) {
		return model.Cluster{}, model.Err(http.StatusConflict, "conflict", "device already assigned")
	}
	if len(req.GreenhouseNames) < 1 || len(req.GreenhouseNames) > int(dev.Greenhouses) {
		return model.Cluster{}, badReq(fmt.Sprintf("greenhouse_names must have 1..%d entries", dev.Greenhouses))
	}
	names := make([]string, len(req.GreenhouseNames))
	for i, n := range req.GreenhouseNames {
		if names[i], ok = cleanName(n); !ok {
			return model.Cluster{}, badReq(fmt.Sprintf("greenhouse name %d required (≤ 80 chars)", i+1))
		}
	}
	farm, err := q.GetFarm(ctx, req.FarmID)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.Cluster{}, badReq("farm not found")
	} else if err != nil {
		return model.Cluster{}, err
	}

	cfgJSON, _ := json.Marshal(DefaultConfig(names))
	c, err := q.CreateCluster(ctx, store.CreateClusterParams{FarmID: farm.ID, DeviceID: dev.ID, Name: name,
		ConfigVersion: 1, Config: cfgJSON, ScheduleVersion: 1})
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return model.Cluster{}, model.Err(http.StatusConflict, "conflict", "device already assigned")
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
	if err := q.SetDeviceClaim(ctx, store.SetDeviceClaimParams{ID: dev.ID, ClaimState: string(protocol.ClaimAssigned)}); err != nil {
		return model.Cluster{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return model.Cluster{}, err
	}

	st, _ := s.Live.Update(dev.ID, true, func(x *live.State) {
		x.ClusterID, x.FarmID = &c.ID, &farm.ID
		x.DesiredConfig, x.DesiredSchedule = c.ConfigVersion, c.ScheduleVersion
	})
	dev.ClaimState = string(protocol.ClaimAssigned)
	s.Hub.Publish(ws.Msg{Type: ws.TypeDevicePending, DeviceID: dev.ID, Data: model.DeviceFrom(dev)})
	s.Hub.Publish(ws.Msg{Type: ws.TypeClusterState, FarmID: st.FarmID, ClusterID: st.ClusterID, DeviceID: dev.ID, Data: st})

	// sync_schedule v1 follows from ingest's resend rule once the device's status reports config v1,
	// which keeps config-before-schedule ordering without a second, racing sender.
	go func() {
		bg, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := s.Syncer.SendConfig(bg, dev.ID, command.DefaultWait); err != nil {
			s.Log.Error("assign: send config", "device", dev.ID, "err", err)
		}
	}()
	return model.ClusterFrom(c, ghs), nil
}
