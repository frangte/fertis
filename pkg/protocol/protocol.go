// Package protocol is the MQTT contract between devices and the server.
// It is the single source of truth; docs/mqtt-protocol.md documents it.
// Do not rename topics or JSON fields without updating that doc and both sides.
package protocol

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// ---------- Topics ----------

const Prefix = "ferti/"

const (
	TopicStatus    = "status"
	TopicTelemetry = "telemetry"
	TopicEvent     = "event"
	TopicCmd       = "cmd"
	TopicCmdAck    = "cmd/ack"
)

// Topic builds "ferti/{deviceID}/{suffix}".
func Topic(deviceID, suffix string) string { return Prefix + deviceID + "/" + suffix }

// SharedSub is the backend shared-subscription filter for a device→server suffix.
func SharedSub(suffix string) string { return "$share/backend/" + Prefix + "+/" + suffix }

// ParseTopic splits "ferti/{id}/{suffix}"; suffix may contain '/' (cmd/ack).
func ParseTopic(topic string) (deviceID, suffix string, ok bool) {
	rest, ok := strings.CutPrefix(topic, Prefix)
	if !ok {
		return "", "", false
	}
	deviceID, suffix, ok = strings.Cut(rest, "/")
	if !ok || deviceID == "" || suffix == "" {
		return "", "", false
	}
	return deviceID, suffix, true
}

var deviceIDRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{2,63}$`)

// ValidDeviceID reports whether id is safe to embed in a topic and file path.
func ValidDeviceID(id string) bool { return deviceIDRe.MatchString(id) }

// OfflinePayload is the retained LWT published by the broker on the status topic.
var OfflinePayload = []byte(`{"online":false}`)

// ---------- Time ----------

// TimeLayout is RFC3339 with milliseconds.
const TimeLayout = "2006-01-02T15:04:05.000Z07:00"

// Time marshals as RFC3339 with milliseconds; it accepts any RFC3339 on input.
type Time struct{ time.Time }

func T(t time.Time) Time   { return Time{t} }
func TP(t time.Time) *Time { return &Time{t} }
func F(v float64) *float64 { return &v }

func (t Time) MarshalJSON() ([]byte, error) {
	if t.IsZero() {
		return []byte("null"), nil
	}
	return []byte(`"` + t.Format(TimeLayout) + `"`), nil
}

func (t *Time) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		t.Time = time.Time{}
		return nil
	}
	return t.Time.UnmarshalJSON(b)
}

// ---------- Enums ----------

type Mode string

const (
	ModeAuto   Mode = "auto"
	ModeManual Mode = "manual"
)

// State is the firmware state machine state (also the job step).
type State string

const (
	StateIdle      State = "IDLE"
	StatePrecheck  State = "PRECHECK"
	StateOpenZone  State = "OPEN_ZONE"
	StatePumpStart State = "PUMP_START"
	StatePreWater  State = "PRE_WATER"
	StateDosing    State = "DOSING"
	StateFlush     State = "FLUSH"
	StatePumpStop  State = "PUMP_STOP"
	StateCloseZone State = "CLOSE_ZONE"
	StateFault     State = "FAULT"
)

// JobSteps is the ordered happy-path sequence of a job.
var JobSteps = []State{StatePrecheck, StateOpenZone, StatePumpStart, StatePreWater, StateDosing, StateFlush, StatePumpStop, StateCloseZone}

type ClaimState string

const (
	ClaimPending  ClaimState = "pending"
	ClaimAssigned ClaimState = "assigned"
)

type Severity string

const (
	SevCritical Severity = "critical" // Khẩn
	SevHigh     Severity = "high"     // Cao
	SevMedium   Severity = "medium"   // Trung bình
	SevLow      Severity = "low"      // Thấp
)

// ---------- Bit strings ----------

// Bits encodes 8 channels as "01..." where char[0] is channel 1 (R1/DI1).
func Bits(b [8]bool) string {
	var s [8]byte
	for i, on := range b {
		s[i] = '0'
		if on {
			s[i] = '1'
		}
	}
	return string(s[:])
}

// ParseBits is the inverse of Bits.
func ParseBits(s string) ([8]bool, error) {
	var b [8]bool
	if len(s) != 8 {
		return b, fmt.Errorf("bits: want 8 chars, got %q", s)
	}
	for i := range 8 {
		switch s[i] {
		case '1':
			b[i] = true
		case '0':
		default:
			return b, fmt.Errorf("bits: bad char in %q", s)
		}
	}
	return b, nil
}

// ---------- status (device → server, QoS1, retained) ----------

type Fault struct {
	Code    string `json:"code"`
	Message string `json:"message,omitempty"`
	Since   Time   `json:"since"`
	JobID   string `json:"job_id,omitempty"`
}

type Status struct {
	Seq             int64      `json:"seq,omitempty"`
	TS              *Time      `json:"ts,omitempty"`
	Online          bool       `json:"online"`
	FWVersion       string     `json:"fw_version,omitempty"`
	Model           string     `json:"model,omitempty"`
	Mode            Mode       `json:"mode,omitempty"`
	State           State      `json:"state,omitempty"`
	JobID           string     `json:"job_id,omitempty"`
	ClaimState      ClaimState `json:"claim_state,omitempty"`
	Fault           *Fault     `json:"fault,omitempty"` // non-nil = latched FAULT lock
	ConfigVersion   int64      `json:"config_version"`
	ScheduleVersion int64      `json:"schedule_version"`
	BufferLen       int        `json:"buffer_len"`
}

// ---------- telemetry (device → server, QoS0; QoS1 when replayed) ----------

type RS485 struct {
	E8    bool `json:"e8"`
	Probe bool `json:"probe"`
}

// Telemetry carries only what a real device measures. A nil reading means the
// sensor is faulted/unreachable (open wire, short, probe offline).
type Telemetry struct {
	Seq          int64      `json:"seq"`
	TS           Time       `json:"ts"`
	Mode         Mode       `json:"mode"`
	State        State      `json:"state"`
	JobID        string     `json:"job_id,omitempty"`
	PressureBar  *float64   `json:"pressure_bar"`
	Pressure2Bar *float64   `json:"pressure2_bar"`
	EC           *float64   `json:"ec"`
	PH           *float64   `json:"ph"`
	WaterTempC   *float64   `json:"water_temp_c"`
	B8Relays     string     `json:"b8_relays"`
	E8Relays     string     `json:"e8_relays"`
	DI           string     `json:"di"`
	AImA         [4]float64 `json:"ai_ma"`
	RS485        RS485      `json:"rs485"`
	Replayed     bool       `json:"replayed,omitempty"`
}

// Telemetry send policy (device side). Deadbands are also used by the
// simulator's compare panel.
const (
	DeadbandPressure = 0.05
	DeadbandEC       = 0.05
	DeadbandPH       = 0.05
	TelemetryMinGap  = 200 * time.Millisecond // max 5 msg/s
)

// ---------- event (device → server, QoS1) ----------

const (
	EvJobStep        = "job_step"
	EvJobDone        = "job_done"
	EvAlarmRaised    = "alarm_raised"
	EvAlarmCleared   = "alarm_cleared"
	EvModeChanged    = "mode_changed"
	EvBoot           = "boot"
	EvBufferReplayed = "buffer_replayed"
)

type Event struct {
	Seq      int64           `json:"seq"`
	TS       Time            `json:"ts"`
	Type     string          `json:"type"`
	JobID    string          `json:"job_id,omitempty"`
	Replayed bool            `json:"replayed,omitempty"`
	Data     json.RawMessage `json:"data,omitempty"`
}

// NewEvent marshals data into an Event (seq/ts are set by the sender).
func NewEvent(typ, jobID string, data any) Event {
	raw, err := json.Marshal(data)
	if err != nil {
		panic(err) // data types are ours; marshal failure is a programming error
	}
	return Event{Type: typ, JobID: jobID, Data: raw}
}

type JobStepData struct {
	Step       State `json:"step"`
	Prev       State `json:"prev,omitempty"`
	Greenhouse int   `json:"greenhouse"`
	DosingPair int   `json:"dosing_pair"`
}

type JobResult string

const (
	JobDone        JobResult = "done"
	JobFailed      JobResult = "failed"
	JobCancelled   JobResult = "cancelled"
	JobInterrupted JobResult = "interrupted"
)

type JobDoneData struct {
	Result    JobResult `json:"result"`
	FaultCode string    `json:"fault_code,omitempty"` // alarm code or reject reason
	StartedAt *Time     `json:"started_at,omitempty"`
	EndedAt   Time      `json:"ended_at"`
}

type AlarmData struct {
	Code     string   `json:"code"`
	Severity Severity `json:"severity"`
	Latched  bool     `json:"latched"` // true = device entered FAULT lock
	Message  string   `json:"message,omitempty"`
	Value    *float64 `json:"value,omitempty"`
}

type AlarmClearedData struct {
	Code string `json:"code"`
}

type ModeChangedData struct {
	Mode Mode `json:"mode"`
	Prev Mode `json:"prev"`
}

type BootReason string

const (
	BootPowerOn   BootReason = "power_on"   // clean start, no job in progress
	BootPowerLoss BootReason = "power_loss" // a job was in progress when power was lost
	BootWatchdog  BootReason = "watchdog"
)

type BootData struct {
	Reason           BootReason `json:"reason"`
	FWVersion        string     `json:"fw_version"`
	InterruptedJobID string     `json:"interrupted_job_id,omitempty"`
}

type BufferReplayedData struct {
	Count    int   `json:"count"`
	FirstSeq int64 `json:"first_seq"`
	LastSeq  int64 `json:"last_seq"`
}

// Alarm codes. Device codes arrive via alarm_raised; server codes are raised by the backend.
const (
	// device, latched (FAULT)
	AlarmOverpressure   = "overpressure"
	AlarmPressureSwitch = "pressure_switch"
	AlarmEStop          = "estop"
	AlarmThermal        = "thermal"
	AlarmNoPressureRise = "no_pressure_rise"
	AlarmLowPressure    = "low_pressure"
	AlarmContactor      = "contactor_mismatch"
	AlarmPressureSensor = "pressure_sensor_fault"
	AlarmJobTimeout     = "job_timeout"
	// device, warnings (not latched)
	AlarmProbe          = "probe_fault"
	AlarmECOutOfRange   = "ec_out_of_range"
	AlarmPHOutOfRange   = "ph_out_of_range"
	AlarmECNoRise       = "ec_no_rise"
	AlarmTankLow        = "tank_low"
	AlarmRS485E8        = "rs485_e8_lost"
	AlarmJobInterrupted = "job_interrupted"
	AlarmWatchdog       = "watchdog_reset"
	// server
	AlarmDeviceOffline = "device_offline"
	AlarmJobMissed     = "job_missed"
	AlarmCmdNoAck      = "cmd_no_ack"
)

// DefaultSeverity is the agreed severity per alarm code.
var DefaultSeverity = map[string]Severity{
	AlarmOverpressure:   SevCritical,
	AlarmPressureSwitch: SevCritical,
	AlarmEStop:          SevCritical,
	AlarmThermal:        SevHigh,
	AlarmNoPressureRise: SevHigh,
	AlarmLowPressure:    SevHigh,
	AlarmContactor:      SevHigh,
	AlarmPressureSensor: SevHigh,
	AlarmJobTimeout:     SevHigh,
	AlarmProbe:          SevMedium,
	AlarmECOutOfRange:   SevMedium,
	AlarmPHOutOfRange:   SevMedium,
	AlarmECNoRise:       SevMedium,
	AlarmTankLow:        SevMedium,
	AlarmRS485E8:        SevHigh,
	AlarmJobInterrupted: SevHigh,
	AlarmWatchdog:       SevMedium,
	AlarmDeviceOffline:  SevHigh,
	AlarmJobMissed:      SevMedium,
	AlarmCmdNoAck:       SevLow,
}

// ---------- cmd (server → device, QoS1) ----------

const (
	CmdSyncSchedule = "sync_schedule"
	CmdRunNow       = "run_now"
	CmdStop         = "stop"
	CmdResetFault   = "reset_fault"
	CmdSetConfig    = "set_config"
	CmdPing         = "ping"
)

// ScheduleJob is one job as the device stores and runs it. The EC/pH bounds
// are the recipe thresholds the device needs for the EC/pH interlock.
// EarliestAt (optional, before StartAt): the job may start from there as soon as the
// pump is free, in list order; StartAt is then the server's estimate and the 5-min
// start grace still counts from it.
type ScheduleJob struct {
	JobID      string   `json:"job_id"`
	StartAt    *Time    `json:"start_at,omitempty"` // nil for run_now (start immediately)
	EarliestAt *Time    `json:"earliest_at,omitempty"`
	Greenhouse int      `json:"greenhouse"`
	DosingPair int      `json:"dosing_pair"`
	PreS       int      `json:"pre_s"`
	DoseS      int      `json:"dose_s"`
	FlushS     int      `json:"flush_s"`
	ECMin      *float64 `json:"ec_min,omitempty"`
	ECMax      *float64 `json:"ec_max,omitempty"`
	PHMin      *float64 `json:"ph_min,omitempty"`
	PHMax      *float64 `json:"ph_max,omitempty"`
	StopOnEC   bool     `json:"stop_on_ec,omitempty"`
}

type GreenhouseCfg struct {
	No      int    `json:"no"`
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
}

type DosingPairCfg struct {
	No      int    `json:"no"`
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
}

// Thresholds: the first nine fields are from the spec; the rest are extra
// tunables (omitted = default). Always call WithDefaults before use.
type Thresholds struct {
	PTripBar    float64 `json:"p_trip_bar"`
	TTripMS     int     `json:"t_trip_ms"`
	PMinBar     float64 `json:"p_min_bar"`
	TRiseS      int     `json:"t_rise_s"`
	TLowS       int     `json:"t_low_s"`
	TValveS     int     `json:"t_valve_s"`
	TReliefS    int     `json:"t_relief_s"`
	TECS        int     `json:"t_ec_s"`
	TECRiseS    int     `json:"t_ec_rise_s"`
	PIdleBar    float64 `json:"p_idle_bar,omitempty"`    // precheck / pump-stop pressure, 0.3
	TStopS      int     `json:"t_stop_s,omitempty"`      // max wait in PUMP_STOP, 10
	TMismatchMS int     `json:"t_mismatch_ms,omitempty"` // R6 vs DI1 mismatch, 1000
	TOverheadS  int     `json:"t_overhead_s,omitempty"`  // job time ceiling overhead, 120
	ECRiseMin   float64 `json:"ec_rise_min,omitempty"`   // min EC rise in DOSING, 0.1
	SensorLoMA  float64 `json:"sensor_lo_ma,omitempty"`  // 3.6
	SensorHiMA  float64 `json:"sensor_hi_ma,omitempty"`  // 21
}

func DefaultThresholds() Thresholds {
	return Thresholds{
		PTripBar: 4.0, TTripMS: 400, PMinBar: 1.0, TRiseS: 10, TLowS: 5, TValveS: 3,
		TReliefS: 5, TECS: 15, TECRiseS: 30,
		PIdleBar: 0.3, TStopS: 10, TMismatchMS: 1000, TOverheadS: 120, ECRiseMin: 0.1,
		SensorLoMA: 3.6, SensorHiMA: 21,
	}
}

// WithDefaults fills zero fields from DefaultThresholds.
func (t Thresholds) WithDefaults() Thresholds {
	d := DefaultThresholds()
	fill := func(v *float64, def float64) {
		if *v == 0 {
			*v = def
		}
	}
	filli := func(v *int, def int) {
		if *v == 0 {
			*v = def
		}
	}
	fill(&t.PTripBar, d.PTripBar)
	filli(&t.TTripMS, d.TTripMS)
	fill(&t.PMinBar, d.PMinBar)
	filli(&t.TRiseS, d.TRiseS)
	filli(&t.TLowS, d.TLowS)
	filli(&t.TValveS, d.TValveS)
	filli(&t.TReliefS, d.TReliefS)
	filli(&t.TECS, d.TECS)
	filli(&t.TECRiseS, d.TECRiseS)
	fill(&t.PIdleBar, d.PIdleBar)
	filli(&t.TStopS, d.TStopS)
	filli(&t.TMismatchMS, d.TMismatchMS)
	filli(&t.TOverheadS, d.TOverheadS)
	fill(&t.ECRiseMin, d.ECRiseMin)
	fill(&t.SensorLoMA, d.SensorLoMA)
	fill(&t.SensorHiMA, d.SensorHiMA)
	return t
}

type TelemetryCfg struct {
	RunningMS int `json:"running_ms"`
	IdleMS    int `json:"idle_ms"`
}

// DeviceConfig is the payload of set_config (flattened into Cmd) and is what
// the device persists in flash.
type DeviceConfig struct {
	ConfigVersion int64           `json:"config_version"`
	Greenhouses   []GreenhouseCfg `json:"greenhouses"`
	DosingPairs   []DosingPairCfg `json:"dosing_pairs"`
	Floats        map[string]int  `json:"floats,omitempty"` // "DI6" → tank no 1..10
	Thresholds    Thresholds      `json:"thresholds"`
	Telemetry     TelemetryCfg    `json:"telemetry"`
	Circulation   CirculationCfg  `json:"circulation"`
}

// CircJobPrefix marks the device's own circulation runs; they have no row in
// the server's jobs table.
const CircJobPrefix = "circ-"

// CirculationCfg: while idle, the device runs Job (a recipe: pre, dose, flush)
// on its enabled greenhouses in turn; each greenhouse then rests rest_s.
// Scheduled jobs go first.
type CirculationCfg struct {
	Enabled    bool         `json:"enabled"`
	RecipeID   int64        `json:"recipe_id,omitempty"` // server side; the server sends the recipe as Job
	Job        *ScheduleJob `json:"job,omitempty"`       // job_id, start_at and greenhouse unused
	RestS      int          `json:"rest_s"`
	FromMin    int          `json:"from_min"`               // local window start, minutes after midnight
	ToMin      int          `json:"to_min"`                 // window end (exclusive); from_min == to_min = all day
	UTCOffsetS int          `json:"utc_offset_s,omitempty"` // set by the server from the farm timezone
	// Greenhouses overrides rest_s and the window per greenhouse; one entry per no at most.
	Greenhouses []CircGreenhouse `json:"greenhouses,omitempty"`
}

// CircGreenhouse: Off skips the greenhouse; otherwise its rest_s and window replace the cluster's.
type CircGreenhouse struct {
	No      int  `json:"no"`
	Off     bool `json:"off,omitempty"`
	RestS   int  `json:"rest_s"`
	FromMin int  `json:"from_min"`
	ToMin   int  `json:"to_min"`
}

// For returns the settings that apply to greenhouse no, and false if it is excluded.
func (c CirculationCfg) For(no int) (CirculationCfg, bool) {
	for _, g := range c.Greenhouses {
		if g.No == no {
			c.RestS, c.FromMin, c.ToMin = g.RestS, g.FromMin, g.ToMin
			return c, !g.Off
		}
	}
	return c, true
}

// InWindow reports whether t falls in the daily local window (it may wrap midnight).
func (c CirculationCfg) InWindow(t time.Time) bool {
	if c.FromMin == c.ToMin {
		return true
	}
	l := t.UTC().Add(time.Duration(c.UTCOffsetS) * time.Second)
	m := l.Hour()*60 + l.Minute()
	if c.FromMin < c.ToMin {
		return m >= c.FromMin && m < c.ToMin
	}
	return m >= c.FromMin || m < c.ToMin
}

// Cmd is one flat message; which fields are set depends on Type.
type Cmd struct {
	CmdID string `json:"cmd_id"`
	Type  string `json:"type"`
	// sync_schedule
	ScheduleVersion int64         `json:"schedule_version,omitempty"`
	Jobs            []ScheduleJob `json:"jobs,omitempty"`
	// run_now
	Job *ScheduleJob `json:"job,omitempty"`
	// stop (optional: only stop if this job is running)
	JobID string `json:"job_id,omitempty"`
	// set_config
	*DeviceConfig
}

// ---------- cmd/ack (device → server, QoS1) ----------

type Ack struct {
	Seq      int64  `json:"seq"`
	CmdID    string `json:"cmd_id"`
	OK       bool   `json:"ok"`
	Reason   string `json:"reason,omitempty"`
	DeviceTS Time   `json:"device_ts"`
}

// Ack reject reasons (machine-readable; UI translates).
const (
	ReasonBusy               = "busy"         // a job is running
	ReasonNotAssigned        = "not_assigned" // device still pending
	ReasonManualMode         = "manual_mode"
	ReasonFaultLatched       = "fault_latched"
	ReasonStaleVersion       = "stale_version" // version older than held
	ReasonInvalidGreenhouse  = "invalid_greenhouse"
	ReasonGreenhouseDisabled = "greenhouse_disabled"
	ReasonInvalidPair        = "invalid_pair"
	ReasonPairDisabled       = "pair_disabled"
	ReasonPressureNotIdle    = "pressure_not_idle"
	ReasonSensorFault        = "sensor_fault"
	ReasonE8Offline          = "e8_offline"
	ReasonNoJob              = "no_job"
	ReasonNoFault            = "no_fault"
	ReasonSafetyInput        = "safety_input_active" // DI2/DI3/DI5 still asserted
	ReasonPumpRunning        = "pump_running"        // close zone valve refused
	ReasonInterlock          = "interlock"
	ReasonBadPayload         = "bad_payload"
	ReasonUnknownCmd         = "unknown_cmd"
	ReasonLateStart          = "late_start"         // due job not started within 5 min of start_at
	ReasonReliefInProgress   = "relief_in_progress" // reset refused while the FAULT relief valve is open
)

// ---------- provisioning (HTTP) ----------

type HelloRequest struct {
	ID          string `json:"id"`
	ClaimKey    string `json:"claim_key"`
	Model       string `json:"model"`
	FWVersion   string `json:"fw_version"`
	Greenhouses int    `json:"greenhouses"`
}

type HelloResponse struct {
	MQTTURL      string     `json:"mqtt_url"`
	MQTTUsername string     `json:"mqtt_username"`
	MQTTPassword string     `json:"mqtt_password"`
	ClaimState   ClaimState `json:"claim_state"`
}
