// Package simapi defines the JSON shapes shared by simdevice processes
// (hub ↔ peer), the hub HTTP API, and the 3D web UI. It is the contract
// documented in docs/hub-protocol.md. Unlike pkg/protocol it may carry
// "simulation truth" (tank levels, line flows) that a real device cannot measure.
package simapi

import (
	"encoding/json"

	"ferti/pkg/protocol"
)

// Snapshot is the full state of one simulated cluster, sent 10×/s.
type Snapshot struct {
	DeviceID    string                 `json:"device_id"`
	TS          protocol.Time          `json:"ts"`
	IsHub       bool                   `json:"is_hub"`
	Greenhouses int                    `json:"greenhouses"` // physical outlets (-greenhouses flag)
	Conn        Conn                   `json:"conn"`
	FW          FWState                `json:"fw"`
	IO          IO                     `json:"io"`
	Plant       PlantState             `json:"plant"`
	Overrides   map[string]float64     `json:"overrides"` // active overrides by point
	Faults      map[string]ActiveFault `json:"faults"`    // active injected faults by name
	Scenario    *ScenarioState         `json:"scenario,omitempty"`
	Compare     *Compare               `json:"compare,omitempty"`
}

// Conn is the "Kết nối" panel.
type Conn struct {
	MQTT         string         `json:"mqtt"` // provisioning | connecting | connected | down | net_fault | power_off
	Broker       string         `json:"broker"`
	ClaimState   string         `json:"claim_state"`
	LastSeq      int64          `json:"last_seq"`
	BufferLen    int            `json:"buffer_len"`
	LastTx       *protocol.Time `json:"last_tx,omitempty"`
	LastRx       *protocol.Time `json:"last_rx,omitempty"`
	PingRTTms    *int64         `json:"ping_rtt_ms,omitempty"` // from server-state
	NetDownUntil *protocol.Time `json:"net_down_until,omitempty"`
}

// FWState is what the firmware exposes for display.
type FWState struct {
	Mode            protocol.Mode          `json:"mode"`
	State           protocol.State         `json:"state"`
	ClaimState      protocol.ClaimState    `json:"claim_state"`
	Fault           *protocol.Fault        `json:"fault,omitempty"`
	Job             *JobState              `json:"job,omitempty"`
	ConfigVersion   int64                  `json:"config_version"`
	ScheduleVersion int64                  `json:"schedule_version"`
	Config          *protocol.DeviceConfig `json:"config,omitempty"` // greenhouse names etc.
	Schedule        []protocol.ScheduleJob `json:"schedule"`
	Warnings        []string               `json:"warnings"` // active non-latched alarm codes
	BootReason      protocol.BootReason    `json:"boot_reason"`
	Seq             int64                  `json:"seq"`
	Readings        Readings               `json:"readings"` // what the controller measures now
}

// Readings are the controller's current measured values (nil = sensor faulted/offline).
type Readings struct {
	PressureBar  *float64 `json:"pressure_bar"`
	Pressure2Bar *float64 `json:"pressure2_bar"`
	EC           *float64 `json:"ec"`
	PH           *float64 `json:"ph"`
	WaterTempC   *float64 `json:"water_temp_c"`
}

type JobState struct {
	protocol.ScheduleJob
	Step          protocol.State `json:"step"`
	StartedAt     protocol.Time  `json:"started_at"`
	StepStartedAt protocol.Time  `json:"step_started_at"`
}

// IO mirrors the controller pins (index 0 = channel 1).
type IO struct {
	B8    [8]bool        `json:"b8"`
	E8    [8]bool        `json:"e8"`
	DI    [8]bool        `json:"di"`
	AImA  [4]float64     `json:"ai_ma"`
	RS485 protocol.RS485 `json:"rs485"`
}

// PlantState is the simulation truth.
type PlantState struct {
	Pump               Pump     `json:"pump"`
	MainFlowLpm        float64  `json:"main_flow_lpm"`
	PressureBar        float64  `json:"pressure_bar"`  // true pressure after pump
	Pressure2Bar       float64  `json:"pressure2_bar"` // true pressure after filter
	PressureSwitchOpen bool     `json:"pressure_switch_open"`
	EC                 float64  `json:"ec"`
	PH                 float64  `json:"ph"`
	WaterTempC         float64  `json:"water_temp_c"`
	FilterClog         float64  `json:"filter_clog"` // 0..1
	EStop              bool     `json:"estop"`
	AutoMode           bool     `json:"auto_mode"` // selector position
	Zones              [5]Valve `json:"zones"`
	Pairs              [5]Valve `json:"pairs"`
	Lines              [10]Line `json:"lines"`
	Tanks              [10]Tank `json:"tanks"`
	Manual             Manual   `json:"manual"` // cabinet switches (effective only in Manual)
}

type Pump struct {
	Coil          bool    `json:"coil"`      // contactor coil energized (R6 AND safety chain)
	Contactor     bool    `json:"contactor"` // main contacts closed
	Aux           bool    `json:"aux"`       // DI1
	Running       bool    `json:"running"`
	SpeedFrac     float64 `json:"speed_frac"` // 0..1, for spinning the impeller
	Thermal       bool    `json:"thermal_tripped"`
	SafetyChainOK bool    `json:"safety_chain_ok"`
}

type Valve struct {
	Cmd   bool   `json:"cmd"`             // energized
	Open  bool   `json:"open"`            // actual position
	Stuck string `json:"stuck,omitempty"` // "" | "closed" | "open"
}

// Line is one suction line: tank → hand valve → filter → flowmeter → solenoid → manifold.
// Line i (1..10) draws from tank i; pair k opens lines 2k-1 (chemical 1) and 2k (chemical 2).
type Line struct {
	No          int     `json:"no"`
	Pair        int     `json:"pair"`
	Chemical    int     `json:"chemical"` // 1 or 2 (which venturi/manifold)
	SetpointLpm float64 `json:"setpoint_lpm"`
	FlowLpm     float64 `json:"flow_lpm"`
	ValveOpen   bool    `json:"valve_open"`
	Air         bool    `json:"air"` // tank empty, sucking air
}

type Tank struct {
	No        int     `json:"no"`
	LevelL    float64 `json:"level_l"`
	CapacityL float64 `json:"capacity_l"`
	Color     string  `json:"color"` // CSS hex
	ECCoef    float64 `json:"ec_coef"`
	PHCoef    float64 `json:"ph_coef"`
	Low       bool    `json:"low"` // below float level
}

type Manual struct {
	Pump  bool    `json:"pump"`
	Zones [5]bool `json:"zones"`
	Pairs [5]bool `json:"pairs"`
}

type ActiveFault struct {
	Name   string         `json:"name"`
	Params map[string]any `json:"params,omitempty"`
	Since  protocol.Time  `json:"since"`
}

type ScenarioState struct {
	Name      string        `json:"name"`
	Step      int           `json:"step"`
	Steps     int           `json:"steps"`
	Narration string        `json:"narration"`
	StartedAt protocol.Time `json:"started_at"`
	Done      bool          `json:"done"`
}

// Compare is the "So sánh với server" panel, refreshed 1×/s by the owning process.
type Compare struct {
	OK        bool           `json:"ok"` // all fields match and lag < 2 s
	LagMs     int64          `json:"lag_ms"`
	Fields    []CompareField `json:"fields"`
	Error     string         `json:"error,omitempty"`
	CheckedAt protocol.Time  `json:"checked_at"`
}

type CompareField struct {
	Name   string `json:"name"`
	Device any    `json:"device"`
	Server any    `json:"server"`
	Match  bool   `json:"match"`
}

// ---------- logs ----------

type MQTTLogEntry struct {
	TS       protocol.Time   `json:"ts"`
	Dir      string          `json:"dir"` // tx | rx | buf (written to SD instead of sent)
	Topic    string          `json:"topic"`
	Seq      int64           `json:"seq,omitempty"`
	Size     int             `json:"size"`
	Payload  json.RawMessage `json:"payload"`
	Replayed bool            `json:"replayed,omitempty"`
}

type LogEntry struct {
	TS     protocol.Time `json:"ts"`
	Level  string        `json:"level"`  // info | warn | error
	Source string        `json:"source"` // scenario | fw | device | hub
	Msg    string        `json:"msg"`
}

// ---------- requests (hub REST bodies, forwarded to peers) ----------

type OverrideReq struct {
	Point string   `json:"point"`
	Value *float64 `json:"value"` // null = back to simulated
}

type FaultReq struct {
	Name   string         `json:"name"`
	On     bool           `json:"on"`
	Params map[string]any `json:"params,omitempty"`
}

type ScenarioReq struct {
	Name string `json:"name"`
}

type RelayReq struct {
	Board   string `json:"board"`   // "b8" | "e8"
	Channel int    `json:"channel"` // 1..8
	On      bool   `json:"on"`
}

type SwitchReq struct {
	Name string `json:"name"` // "pump" | "zone.N" | "pair.N"
	On   bool   `json:"on"`
}

type RunNowServerReq struct {
	GreenhouseNo int   `json:"greenhouse_no"`
	RecipeID     int64 `json:"recipe_id,omitempty"` // 0 = first recipe of the farm
}

// Result is the reply to any hub command.
type Result struct {
	OK     bool            `json:"ok"`
	Reason string          `json:"reason,omitempty"`
	Data   json.RawMessage `json:"data,omitempty"`
}

// ---------- names ----------

// Override points. "N" is 1-based. Value units in comments.
const (
	PointPressure  = "pressure"     // bar, reading at A3
	PointPressure2 = "pressure2"    // bar, reading at A4
	PointEC        = "ec"           // mS/cm, probe reading
	PointPH        = "ph"           // probe reading
	PointWaterTemp = "water_temp"   // °C, probe reading
	PointTankFmt   = "tank.%d"      // L, held tank level
	PointFlowFmt   = "flowmeter.%d" // L/min, flowmeter setpoint (hand knob); null = default 3
)

// Fault names. Per-point faults use "N" 1-based. Params in comments.
const (
	FaultPressureOpenWire  = "pressure.open_wire" // → 0 mA
	FaultPressureShort     = "pressure.short"     // → 22 mA
	FaultPressureOffset    = "pressure.offset"    // {value: bar}
	FaultPressure2OpenWire = "pressure2.open_wire"
	FaultPressure2Short    = "pressure2.short"
	FaultPressure2Offset   = "pressure2.offset"
	FaultECOffset          = "ec.offset" // {value}
	FaultPHOffset          = "ph.offset" // {value}
	FaultZoneStuckClosed   = "zone.%d.stuck_closed"
	FaultZoneStuckOpen     = "zone.%d.stuck_open"
	FaultPairStuckClosed   = "pair.%d.stuck_closed"
	FaultPairStuckOpen     = "pair.%d.stuck_open"
	FaultPumpWeak          = "pump.weak"                   // 50% head/flow
	FaultContactorStuckOn  = "pump.contactor_stuck_closed" // contacts welded
	FaultContactorStuckOff = "pump.contactor_stuck_open"   // contacts never close
	FaultThermalTrip       = "pump.thermal_trip"
	FaultTankEmpty         = "tank.%d.empty"
	FaultFilterClog        = "filter.clog" // {pct: 0..100}
	FaultRS485E8           = "rs485.e8"
	FaultRS485Probe        = "rs485.probe"
	FaultEStop             = "estop"       // on = pressed
	FaultModeManual        = "mode.manual" // on = selector at Manual
	FaultNetDown           = "net.down"    // {seconds}; handled by device runtime
	FaultPowerLoss         = "power.loss"  // {seconds, default 3}; handled by device runtime
	FaultFWHang            = "fw.hang"     // {seconds}; stalls the fw tick → watchdog
)

// Scenario names (docs/SPEC.md §8.5, same order).
const (
	ScOverpressure     = "overpressure"
	ScPressureOpenWire = "pressure_open_wire"
	ScTankEmpty        = "tank_empty"
	ScFilterClog       = "filter_clog"
	ScNetLoss          = "net_loss"
	ScPowerLoss        = "power_loss"
	ScContactorStuck   = "contactor_stuck"
	ScThermalTrip      = "thermal_trip"
	ScEStop            = "estop"
	ScECHigh           = "ec_high"
	ScRS485E8Lost      = "rs485_e8_lost"
	ScClear            = "clear" // remove all faults/overrides
)

var Scenarios = []string{ScOverpressure, ScPressureOpenWire, ScTankEmpty, ScFilterClog, ScNetLoss, ScPowerLoss, ScContactorStuck, ScThermalTrip, ScEStop, ScECHigh, ScRS485E8Lost}

// ---------- hub WS envelopes ----------

// Msg is the envelope on /peer and /ws. Types:
//
//	peer→hub: hello{device_id}, snapshot, mqtt, log, reply{req_id, result}
//	hub→peer: request{req_id, method, body}   method: override|fault|scenario|relay|switch|reset|run_now_server
//	hub→ui:   devices([]DeviceSummary), snapshot, mqtt, log
type Msg struct {
	Type     string          `json:"type"`
	DeviceID string          `json:"device_id,omitempty"`
	ReqID    string          `json:"req_id,omitempty"`
	Method   string          `json:"method,omitempty"`
	Data     json.RawMessage `json:"data,omitempty"`
}

type DeviceSummary struct {
	ID         string              `json:"id"`
	IsHub      bool                `json:"is_hub"`
	MQTT       string              `json:"mqtt"`
	ClaimState protocol.ClaimState `json:"claim_state"`
	State      protocol.State      `json:"state"`
	Mode       protocol.Mode       `json:"mode"`
	Fault      string              `json:"fault,omitempty"`
	LastSeen   protocol.Time       `json:"last_seen"`
}
