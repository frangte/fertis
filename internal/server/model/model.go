// Package model holds the REST/WS JSON shapes of docs/api.md and their
// conversions from store rows. Store rows are never serialized directly
// (devices carry the MQTT password hash).
package model

import (
	"encoding/json"
	"time"

	"ferti/internal/server/store"
	"ferti/pkg/protocol"
)

type Device struct {
	ID          string     `json:"id"`
	ClaimState  string     `json:"claim_state"`
	Model       string     `json:"model"`
	FWVersion   string     `json:"fw_version"`
	Greenhouses int        `json:"greenhouses"`
	FirstSeen   time.Time  `json:"first_seen"`
	LastSeen    *time.Time `json:"last_seen"`
	Online      bool       `json:"online"`
}

func DeviceFrom(d store.Device) Device {
	return Device{ID: d.ID, ClaimState: d.ClaimState, Model: d.Model, FWVersion: d.FwVersion,
		Greenhouses: int(d.Greenhouses), FirstSeen: d.FirstSeen, LastSeen: d.LastSeen, Online: d.Online}
}

type Farm struct {
	ID                 int64  `json:"id"`
	Name               string `json:"name"`
	Address            string `json:"address"`
	MaxConcurrentPumps int    `json:"max_concurrent_pumps"`
	Timezone           string `json:"timezone"`
}

func FarmFrom(f store.Farm) Farm {
	return Farm{ID: f.ID, Name: f.Name, Address: f.Address, MaxConcurrentPumps: int(f.MaxConcurrentPumps), Timezone: f.Timezone}
}

type Greenhouse struct {
	ID        int64  `json:"id"`
	ClusterID int64  `json:"cluster_id"`
	No        int    `json:"no"`
	Name      string `json:"name"`
	Enabled   bool   `json:"enabled"`
}

func GreenhouseFrom(g store.Greenhouse) Greenhouse {
	return Greenhouse{ID: g.ID, ClusterID: g.ClusterID, No: int(g.No), Name: g.Name, Enabled: g.Enabled}
}

type Cluster struct {
	ID              int64                 `json:"id"`
	FarmID          int64                 `json:"farm_id"`
	DeviceID        string                `json:"device_id"`
	Name            string                `json:"name"`
	ConfigVersion   int64                 `json:"config_version"`
	ScheduleVersion int64                 `json:"schedule_version"`
	Config          protocol.DeviceConfig `json:"config"`
	Greenhouses     []Greenhouse          `json:"greenhouses"`
}

func ClusterFrom(c store.Cluster, ghs []store.Greenhouse) Cluster {
	out := Cluster{ID: c.ID, FarmID: c.FarmID, DeviceID: c.DeviceID, Name: c.Name,
		ConfigVersion: c.ConfigVersion, ScheduleVersion: c.ScheduleVersion, Greenhouses: []Greenhouse{}}
	_ = json.Unmarshal(c.Config, &out.Config) // written only by us; an empty {} decodes to zero config
	for _, g := range ghs {
		if g.ClusterID == c.ID {
			out.Greenhouses = append(out.Greenhouses, GreenhouseFrom(g))
		}
	}
	return out
}

type Command struct {
	CmdID    string          `json:"cmd_id"`
	DeviceID string          `json:"device_id"`
	Type     string          `json:"type"`
	Payload  json.RawMessage `json:"payload"`
	SentAt   time.Time       `json:"sent_at"`
	AckAt    *time.Time      `json:"ack_at"`
	OK       *bool           `json:"ok"`
	Reason   string          `json:"reason"`
	RTTMs    *int32          `json:"rtt_ms"`
}

func CommandFrom(c store.Command) Command {
	return Command{CmdID: c.CmdID, DeviceID: c.DeviceID, Type: c.Type, Payload: c.Payload, SentAt: c.SentAt,
		AckAt: c.AckAt, OK: c.Ok, Reason: c.Reason, RTTMs: c.RttMs}
}

type AckInfo struct {
	OK     bool   `json:"ok"`
	Reason string `json:"reason,omitempty"`
	RTTMs  int64  `json:"rtt_ms"`
}

type CommandResult struct {
	Command Command  `json:"command"`
	Ack     *AckInfo `json:"ack"`
	JobID   string   `json:"job_id,omitempty"`
}

type TelemetryPoint struct {
	TS           time.Time `json:"ts"`
	Seq          *int64    `json:"seq"` // raw points only; null when bucketed
	PressureBar  *float64  `json:"pressure_bar"`
	Pressure2Bar *float64  `json:"pressure2_bar"`
	EC           *float64  `json:"ec"`
	PH           *float64  `json:"ph"`
	WaterTempC   *float64  `json:"water_temp_c"`
	Replayed     bool      `json:"replayed"`
	State        string    `json:"state,omitempty"`
	B8Relays     string    `json:"b8_relays,omitempty"`
	E8Relays     string    `json:"e8_relays,omitempty"`
}

// Items wraps list responses: {"items": [...]}.
type Items[T any] struct {
	Items []T `json:"items"`
}

// Error is a client-facing API error: {"error":{"code","message"}} with Status.
type Error struct {
	Status  int
	Code    string
	Message string
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

func Err(status int, code, msg string) *Error {
	return &Error{Status: status, Code: code, Message: msg}
}
