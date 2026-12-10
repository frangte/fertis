// Package model holds the REST/WS JSON shapes of docs/api.md and their
// conversions from store rows. Store rows are never serialized directly
// (devices carry the MQTT password hash).
package model

import (
	"encoding/json"
	"fmt"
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
	TenantID           *int64 `json:"tenant_id"`
}

func FarmFrom(f store.Farm) Farm {
	return Farm{ID: f.ID, Name: f.Name, Address: f.Address, MaxConcurrentPumps: int(f.MaxConcurrentPumps), Timezone: f.Timezone, TenantID: f.TenantID}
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

type Job struct {
	ID             string     `json:"id"`
	ScheduleID     *int64     `json:"schedule_id"`
	ClusterID      int64      `json:"cluster_id"`
	GreenhouseID   int64      `json:"greenhouse_id"`
	GreenhouseNo   int        `json:"greenhouse_no"`
	RecipeID       int64      `json:"recipe_id"`
	StartAt        time.Time  `json:"start_at"`
	PlannedStartAt time.Time  `json:"planned_start_at"`
	Shifted        bool       `json:"shifted"`
	State          string     `json:"state"`
	Step           string     `json:"step"`
	StartedAt      *time.Time `json:"started_at"`
	EndedAt        *time.Time `json:"ended_at"`
	FaultCode      string     `json:"fault_code"`
	Source         string     `json:"source"`
}

func JobFrom(j store.Job, greenhouseNo int16) Job {
	return Job{ID: j.ID, ScheduleID: j.ScheduleID, ClusterID: j.ClusterID, GreenhouseID: j.GreenhouseID, GreenhouseNo: int(greenhouseNo),
		RecipeID: j.RecipeID, StartAt: j.StartAt, PlannedStartAt: j.PlannedStartAt, Shifted: !j.StartAt.Equal(j.PlannedStartAt),
		State: j.State, Step: j.Step, StartedAt: j.StartedAt, EndedAt: j.EndedAt, FaultCode: j.FaultCode, Source: j.Source}
}

type Recipe struct {
	ID         int64    `json:"id"`
	FarmID     int64    `json:"farm_id"`
	Name       string   `json:"name"`
	DosingPair int      `json:"dosing_pair"`
	PreS       int      `json:"pre_s"`
	DoseS      int      `json:"dose_s"`
	FlushS     int      `json:"flush_s"`
	ECMin      *float64 `json:"ec_min"`
	ECMax      *float64 `json:"ec_max"`
	PHMin      *float64 `json:"ph_min"`
	PHMax      *float64 `json:"ph_max"`
	StopOnEC   bool     `json:"stop_on_ec"`
}

func RecipeFrom(r store.Recipe) Recipe {
	return Recipe{ID: r.ID, FarmID: r.FarmID, Name: r.Name, DosingPair: int(r.DosingPair), PreS: int(r.PreS), DoseS: int(r.DoseS),
		FlushS: int(r.FlushS), ECMin: r.EcMin, ECMax: r.EcMax, PHMin: r.PhMin, PHMax: r.PhMax, StopOnEC: r.StopOnEc}
}

type Schedule struct {
	ID           int64   `json:"id"`
	ClusterID    int64   `json:"cluster_id"`
	GreenhouseID int64   `json:"greenhouse_id"`
	RecipeID     int64   `json:"recipe_id"`
	StartTime    string  `json:"start_time"`   // HH:MM, farm-local
	DaysOfWeek   []int   `json:"days_of_week"` // ISO 1=Mon..7=Sun
	ValidFrom    *string `json:"valid_from"`   // YYYY-MM-DD
	ValidTo      *string `json:"valid_to"`
	Enabled      bool    `json:"enabled"`
}

func ScheduleFrom(s store.Schedule) Schedule {
	out := Schedule{ID: s.ID, ClusterID: s.ClusterID, GreenhouseID: s.GreenhouseID, RecipeID: s.RecipeID,
		StartTime: ClockString(s.StartTime.Microseconds), DaysOfWeek: make([]int, 0, len(s.DaysOfWeek)), Enabled: s.Enabled}
	for _, d := range s.DaysOfWeek {
		out.DaysOfWeek = append(out.DaysOfWeek, int(d))
	}
	out.ValidFrom, out.ValidTo = dateString(s.ValidFrom.Time, s.ValidFrom.Valid), dateString(s.ValidTo.Time, s.ValidTo.Valid)
	return out
}

// ClockString formats microseconds since midnight as HH:MM.
func ClockString(us int64) string {
	m := us / 60_000_000
	return fmt.Sprintf("%02d:%02d", m/60, m%60)
}

func dateString(t time.Time, valid bool) *string {
	if !valid {
		return nil
	}
	s := t.Format(time.DateOnly)
	return &s
}

// Alarm's store row already has exactly the docs/api.md JSON shape.
type Alarm = store.Alarm

type Event struct {
	TS         time.Time       `json:"ts"`
	ReceivedAt time.Time       `json:"received_at"`
	Seq        int64           `json:"seq"`
	Type       string          `json:"type"`
	Replayed   bool            `json:"replayed"`
	Payload    json.RawMessage `json:"payload"` // the full event as sent by the device
}
