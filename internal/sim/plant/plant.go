// Package plant is the physics model of one fertigation rig (docs/SPEC.md §5.2),
// including the hardware safety chain (e-stop → pressure switch → thermal → R6)
// that works even when the firmware hangs. Deterministic given (Config, seed,
// dt sequence). Methods are safe for concurrent use (one mutex).
package plant

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/rand"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"ferti/internal/sim/hal"
	"ferti/internal/sim/simapi"
	"ferti/pkg/protocol"
)

// Config holds every physical parameter. All values are simulation
// assumptions (docs/SPEC.md §5.2); real values come after the site survey.
type Config struct {
	PumpFlowLpm         float64     `json:"pump_flow_lpm"`         // main flow at full speed, clean filter
	PumpRampS           float64     `json:"pump_ramp_s"`           // 0 → full speed (and back) time
	WeakFactor          float64     `json:"weak_factor"`           // pump.weak scales head and flow
	OperatingBar        float64     `json:"operating_bar"`         // one zone open
	OperatingTauS       float64     `json:"operating_tau_s"`       // pressure response with outlet open
	DeadheadBar         float64     `json:"deadhead_bar"`          // shut-off head, no zone open
	DeadheadTauS        float64     `json:"deadhead_tau_s"`        // spec: 0.8 s
	DecayTauS           float64     `json:"decay_tau_s"`           // pump off, outlet open (≈2 s to zero)
	LeakTauS            float64     `json:"leak_tau_s"`            // pump off, outlet closed: holds, slow leak
	NoiseBar            float64     `json:"noise_bar"`             // ± uniform noise on the pressure reading while pumping
	PSwitchTripBar      float64     `json:"pswitch_trip_bar"`      // mechanical switch opens at ≥
	PSwitchResetBar     float64     `json:"pswitch_reset_bar"`     // and closes again at <
	FilterDropBar       float64     `json:"filter_drop_bar"`       // A3→A4 drop at full flow, clean filter
	FilterClogDropBar   float64     `json:"filter_clog_drop_bar"`  // extra drop at 100 % clog
	VenturiMinLpm       float64     `json:"venturi_min_lpm"`       // no suction below this main flow
	VenturiFullBar      float64     `json:"venturi_full_bar"`      // suction scales down linearly below this pressure
	FlowmeterDefaultLpm float64     `json:"flowmeter_default_lpm"` // hand-knob setpoint per line
	FlowmeterMaxLpm     float64     `json:"flowmeter_max_lpm"`
	TankCapacityL       float64     `json:"tank_capacity_l"`
	TankLowL            float64     `json:"tank_low_l"` // float switch level
	BaseEC              float64     `json:"base_ec"`
	BasePH              float64     `json:"base_ph"`
	MixTauS             float64     `json:"mix_tau_s"` // EC/pH first-order response
	WaterTempC          float64     `json:"water_temp_c"`
	WaterTempVarC       float64     `json:"water_temp_var_c"`
	AuxDelayMS          int         `json:"aux_delay_ms"`      // contactor aux contact (DI1) lag
	E8SafeTimeoutS      float64     `json:"e8_safe_timeout_s"` // E8 drops its coils after this long without Modbus traffic
	FloatTanks          [2]int      `json:"float_tanks"`       // tank wired to DI6, DI7 (0 = none)
	Tanks               [10]TankCfg `json:"tanks"`             // a JSON override must list all 10
}

type TankCfg struct {
	ECCoef   float64 `json:"ec_coef"` // EC added per unit (line flow / main flow)
	PHCoef   float64 `json:"ph_coef"` // pH added per unit (line flow / main flow)
	Color    string  `json:"color"`
	InitialL float64 `json:"initial_l"`
}

func DefaultConfig() Config {
	c := Config{
		PumpFlowLpm: 40, PumpRampS: 1, WeakFactor: 0.5,
		OperatingBar: 2.5, OperatingTauS: 0.3, DeadheadBar: 6.0, DeadheadTauS: 0.8,
		DecayTauS: 0.5, LeakTauS: 20, NoiseBar: 0.03,
		PSwitchTripBar: 4.5, PSwitchResetBar: 3.5,
		FilterDropBar: 0.15, FilterClogDropBar: 1.0,
		VenturiMinLpm: 20, VenturiFullBar: 2.0,
		FlowmeterDefaultLpm: 3, FlowmeterMaxLpm: 11,
		TankCapacityL: 100, TankLowL: 10,
		BaseEC: 0.3, BasePH: 7.0, MixTauS: 8,
		WaterTempC: 27, WaterTempVarC: 0.5,
		AuxDelayMS: 100, E8SafeTimeoutS: 1, FloatTanks: [2]int{1, 2},
	}
	// Pair k = tanks 2k-1 (chemical 1), 2k (chemical 2). At 3 L/min each into
	// 40 L/min, a pair lands near EC 1.8 / pH 6.1.
	ec := [10]float64{10, 10, 12, 8, 14, 10, 9, 9, 16, 12}
	ph := [10]float64{-4, -8, -3, -9, -5, -7, -4, -6, -6, -8}
	colors := [10]string{"#2e9d4f", "#7cc96b", "#1f6fb2", "#69a8e0", "#c2571a", "#f09a4a", "#7a3fa0", "#b48ad6", "#b8a21b", "#e6d65a"}
	for i := range c.Tanks {
		c.Tanks[i] = TankCfg{ECCoef: ec[i], PHCoef: ph[i], Color: colors[i], InitialL: 100}
	}
	return c
}

// LoadConfig overlays a JSON file on DefaultConfig. Empty path = defaults.
func LoadConfig(path string) (Config, error) {
	c := DefaultConfig()
	if path == "" {
		return c, nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return c, fmt.Errorf("plant config %s: %w", path, err)
	}
	return c, c.validate()
}

func (c Config) validate() error {
	for name, v := range map[string]float64{
		"pump_ramp_s": c.PumpRampS, "operating_tau_s": c.OperatingTauS, "deadhead_tau_s": c.DeadheadTauS,
		"decay_tau_s": c.DecayTauS, "leak_tau_s": c.LeakTauS, "mix_tau_s": c.MixTauS,
		"pump_flow_lpm": c.PumpFlowLpm, "tank_capacity_l": c.TankCapacityL, "venturi_full_bar": c.VenturiFullBar,
	} {
		if v <= 0 {
			return fmt.Errorf("plant config: %s must be > 0", name)
		}
	}
	if c.PSwitchResetBar >= c.PSwitchTripBar {
		return errors.New("plant config: pswitch_reset_bar must be < pswitch_trip_bar")
	}
	return nil
}

type Plant struct {
	mu    sync.Mutex
	cfg   Config
	clock hal.Clock
	rng   *rand.Rand
	gh    int

	// inputs from the controller and the cabinet
	b8     [8]bool
	e8     [8]bool // E8v3 coil state: the board lives on the bus, so the plant owns it
	manual simapi.Manual

	// state
	coil, contactor, aux bool
	auxTimer             time.Duration
	e8DownFor            float64
	speed, flow          float64
	p, p2, noise         float64
	pswitchOpen          bool
	zoneCmd, zoneOpen    [5]bool
	pairCmd, pairOpen    [5]bool
	lineFlow             [10]float64
	air                  [10]bool
	levels               [10]float64
	ec, ph, temp         float64

	overrides map[string]float64
	faults    map[string]simapi.ActiveFault
	validF    map[string]bool
	validP    map[string]bool
}

// New builds a rig with the given number of greenhouses (1..5).
func New(cfg Config, clock hal.Clock, seed int64, greenhouses int) *Plant {
	if greenhouses < 1 || greenhouses > 5 {
		greenhouses = 5
	}
	if clock == nil {
		clock = hal.SystemClock{}
	}
	p := &Plant{
		cfg: cfg, clock: clock, rng: rand.New(rand.NewSource(seed)), gh: greenhouses,
		ec: cfg.BaseEC, ph: cfg.BasePH, temp: cfg.WaterTempC,
		overrides: map[string]float64{}, faults: map[string]simapi.ActiveFault{},
		validF: map[string]bool{}, validP: map[string]bool{},
	}
	for i := range p.levels {
		p.levels[i] = math.Min(cfg.Tanks[i].InitialL, cfg.TankCapacityL)
	}
	for _, f := range []string{simapi.FaultPressureOpenWire, simapi.FaultPressureShort, simapi.FaultPressureOffset,
		simapi.FaultPressure2OpenWire, simapi.FaultPressure2Short, simapi.FaultPressure2Offset,
		simapi.FaultECOffset, simapi.FaultPHOffset, simapi.FaultPumpWeak, simapi.FaultContactorStuckOn,
		simapi.FaultContactorStuckOff, simapi.FaultThermalTrip, simapi.FaultFilterClog, simapi.FaultRS485E8,
		simapi.FaultRS485Probe, simapi.FaultEStop, simapi.FaultModeManual} {
		p.validF[f] = true
	}
	for n := 1; n <= 5; n++ {
		for _, f := range []string{simapi.FaultZoneStuckClosed, simapi.FaultZoneStuckOpen, simapi.FaultPairStuckClosed, simapi.FaultPairStuckOpen} {
			p.validF[fmt.Sprintf(f, n)] = true
		}
	}
	for n := 1; n <= 10; n++ {
		p.validF[fmt.Sprintf(simapi.FaultTankEmpty, n)] = true
		p.validP[fmt.Sprintf(simapi.PointTankFmt, n)] = true
		p.validP[fmt.Sprintf(simapi.PointFlowFmt, n)] = true
	}
	for _, pt := range []string{simapi.PointPressure, simapi.PointPressure2, simapi.PointEC, simapi.PointPH, simapi.PointWaterTemp} {
		p.validP[pt] = true
	}
	return p
}

func (p *Plant) has(name string) bool { _, ok := p.faults[name]; return ok }

func (p *Plant) hasN(format string, n int) bool { return p.has(fmt.Sprintf(format, n)) }

func (p *Plant) param(name, key string) float64 {
	v, _ := num(p.faults[name].Params[key])
	return v
}

func (p *Plant) clog() float64 {
	if !p.has(simapi.FaultFilterClog) {
		return 0
	}
	return clamp(p.param(simapi.FaultFilterClog, "pct")/100, 0, 1)
}

func (p *Plant) auto() bool { return !p.has(simapi.FaultModeManual) }

// Step advances the model by dt (nominally 50 ms).
func (p *Plant) Step(dt time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()
	s := dt.Seconds()
	c := &p.cfg
	auto := p.auto()

	// E8v3 relays drop after a comms timeout (assumed configured watchdog).
	if p.has(simapi.FaultRS485E8) {
		p.e8DownFor += s
		if p.e8DownFor >= c.E8SafeTimeoutS {
			p.e8 = [8]bool{}
		}
	} else {
		p.e8DownFor = 0
	}

	// Hardware safety chain in series with the R6 coil.
	chainOK := !p.has(simapi.FaultEStop) && !p.pswitchOpen && !p.has(simapi.FaultThermalTrip)
	cmdPump := p.b8[hal.B8Pump]
	if !auto {
		cmdPump = p.manual.Pump
	}
	p.coil = cmdPump && chainOK
	p.contactor = p.coil
	if p.has(simapi.FaultContactorStuckOn) {
		p.contactor = true
	}
	if p.has(simapi.FaultContactorStuckOff) {
		p.contactor = false
	}
	if p.aux != p.contactor {
		p.auxTimer += dt
		if p.auxTimer >= time.Duration(c.AuxDelayMS)*time.Millisecond {
			p.aux, p.auxTimer = p.contactor, 0
		}
	} else {
		p.auxTimer = 0
	}

	outletOpen := false
	for i := range 5 {
		cmd := p.b8[hal.B8Zone1+i]
		if !auto {
			cmd = p.manual.Zones[i]
		}
		p.zoneCmd[i] = cmd
		p.zoneOpen[i] = valve(cmd && i < p.gh, p.hasN(simapi.FaultZoneStuckClosed, i+1), p.hasN(simapi.FaultZoneStuckOpen, i+1) && i < p.gh)
		outletOpen = outletOpen || p.zoneOpen[i]
	}
	for k := range 5 {
		cmd := p.e8[hal.E8Pair1+k]
		if !auto {
			cmd = p.manual.Pairs[k]
		}
		p.pairCmd[k] = cmd
		p.pairOpen[k] = valve(cmd, p.hasN(simapi.FaultPairStuckClosed, k+1), p.hasN(simapi.FaultPairStuckOpen, k+1))
	}

	// Pump speed ramps both ways.
	target := 0.0
	if p.contactor {
		target = 1
	}
	p.speed = approach(p.speed, target, s/c.PumpRampS)

	weak := 1.0
	if p.has(simapi.FaultPumpWeak) {
		weak = c.WeakFactor
	}
	clog := p.clog()
	var pt, tau float64
	switch {
	case p.speed > 0 && outletOpen:
		pt, tau = c.OperatingBar*weak*(1-clog)*p.speed, c.OperatingTauS
	case p.speed > 0 && c.DeadheadBar*weak*p.speed > p.p:
		pt, tau = c.DeadheadBar*weak*p.speed, c.DeadheadTauS
	case outletOpen:
		pt, tau = 0, c.DecayTauS
	default:
		pt, tau = 0, c.LeakTauS
	}
	p.p += (pt - p.p) * (1 - math.Exp(-s/tau))
	if p.p < 1e-4 {
		p.p = 0
	}
	if p.p >= c.PSwitchTripBar {
		p.pswitchOpen = true
	} else if p.p < c.PSwitchResetBar {
		p.pswitchOpen = false
	}

	p.flow = 0
	if outletOpen {
		p.flow = c.PumpFlowLpm * weak * (1 - clog) * p.speed
	}
	p.p2 = p.p
	if p.flow > 0 {
		p.p2 = math.Max(0, p.p-(c.FilterDropBar+clog*c.FilterClogDropBar)*p.flow/c.PumpFlowLpm)
	}
	p.noise = 0
	if p.speed > 0 {
		p.noise = (p.rng.Float64()*2 - 1) * c.NoiseBar
	}

	// Venturi suction lines.
	venturi := p.flow >= c.VenturiMinLpm
	suction := clamp(p.p/c.VenturiFullBar, 0, 1)
	var ecAdd, phAdd float64
	for i := range 10 {
		key := fmt.Sprintf(simapi.PointTankFmt, i+1)
		if v, ok := p.overrides[key]; ok {
			p.levels[i] = v
		}
		open := p.pairOpen[i/2]
		empty := p.levels[i] <= 0 || p.hasN(simapi.FaultTankEmpty, i+1)
		p.air[i] = open && venturi && empty
		p.lineFlow[i] = 0
		if open && venturi && !empty {
			p.lineFlow[i] = p.setpoint(i) * suction
		}
		if _, held := p.overrides[key]; !held {
			p.levels[i] = math.Max(0, p.levels[i]-p.lineFlow[i]*s/60)
		}
		if p.flow > 0 {
			ecAdd += p.lineFlow[i] / p.flow * c.Tanks[i].ECCoef
			phAdd += p.lineFlow[i] / p.flow * c.Tanks[i].PHCoef
		}
	}
	if p.flow > 0 { // no flow past the probe: the reading holds
		a := 1 - math.Exp(-s/c.MixTauS)
		p.ec += (c.BaseEC + ecAdd - p.ec) * a
		p.ph += (clamp(c.BasePH+phAdd, 0, 14) - p.ph) * a
	}
	p.temp = clamp(p.temp+(p.rng.Float64()*2-1)*0.01+(c.WaterTempC-p.temp)*0.001, c.WaterTempC-c.WaterTempVarC, c.WaterTempC+c.WaterTempVarC)
}

func (p *Plant) setpoint(i int) float64 {
	if v, ok := p.overrides[fmt.Sprintf(simapi.PointFlowFmt, i+1)]; ok {
		return clamp(v, 0, p.cfg.FlowmeterMaxLpm)
	}
	return p.cfg.FlowmeterDefaultLpm
}

// ---------- controller-facing I/O (used by halsim) ----------

// SetB8 sets the B8 relay outputs as the controller commands them.
func (p *Plant) SetB8(b [8]bool) {
	p.mu.Lock()
	p.b8 = b
	p.mu.Unlock()
}

// ErrE8Timeout is a Modbus timeout to the E8v3 board.
var ErrE8Timeout = errors.New("modbus: E8 timeout")

// WriteE8 writes one E8 coil over RS485 (index 0..7).
func (p *Plant) WriteE8(ch int, on bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.has(simapi.FaultRS485E8) {
		return ErrE8Timeout
	}
	if ch >= 0 && ch < 8 {
		p.e8[ch] = on
	}
	return nil
}

// ResetE8 de-energizes every E8 coil (cabinet power loss).
func (p *Plant) ResetE8() {
	p.mu.Lock()
	p.e8 = [8]bool{}
	p.mu.Unlock()
}

func (p *Plant) E8Coils() [8]bool { p.mu.Lock(); defer p.mu.Unlock(); return p.e8 }
func (p *Plant) E8LinkOK() bool   { p.mu.Lock(); defer p.mu.Unlock(); return !p.has(simapi.FaultRS485E8) }
func (p *Plant) ProbeLinkOK() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return !p.has(simapi.FaultRS485Probe)
}

// DI returns the logical digital inputs (true = condition present).
func (p *Plant) DI() [8]bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	var d [8]bool
	d[hal.DIPumpAux] = p.aux
	d[hal.DIThermal] = p.has(simapi.FaultThermalTrip)
	d[hal.DIEStop] = p.has(simapi.FaultEStop)
	d[hal.DIAuto] = p.auto()
	d[hal.DIPSwitch] = p.pswitchOpen
	d[hal.DIFloat6] = p.tankLow(p.cfg.FloatTanks[0])
	d[hal.DIFloat7] = p.tankLow(p.cfg.FloatTanks[1])
	return d
}

func (p *Plant) tankLow(no int) bool {
	if no < 1 || no > 10 {
		return false
	}
	return p.levels[no-1] < p.cfg.TankLowL || p.hasN(simapi.FaultTankEmpty, no)
}

// AImA returns the analog inputs in mA (A3/A4 pressure transmitters, 4–20 mA ↔ 0–10 bar).
func (p *Plant) AImA() [4]float64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return [4]float64{0, 0,
		p.transmitter(simapi.PointPressure, p.p, simapi.FaultPressureOpenWire, simapi.FaultPressureShort, simapi.FaultPressureOffset),
		p.transmitter(simapi.PointPressure2, p.p2, simapi.FaultPressure2OpenWire, simapi.FaultPressure2Short, simapi.FaultPressure2Offset)}
}

func (p *Plant) transmitter(point string, truth float64, openWire, short, offset string) float64 {
	switch {
	case p.has(openWire):
		return 0
	case p.has(short):
		return 22
	}
	v := truth + p.noise
	if o, ok := p.overrides[point]; ok {
		v = o
	}
	v += p.param(offset, "value")
	return 4 + clamp(v, 0, 10)/10*16
}

// Probe returns the EC/pH/temperature probe reading (link state is separate: ProbeLinkOK).
func (p *Plant) Probe() hal.Probe {
	p.mu.Lock()
	defer p.mu.Unlock()
	pick := func(point string, truth float64) float64 {
		if o, ok := p.overrides[point]; ok {
			return o
		}
		return truth
	}
	return hal.Probe{
		EC:    math.Max(0, pick(simapi.PointEC, p.ec)+p.param(simapi.FaultECOffset, "value")),
		PH:    clamp(pick(simapi.PointPH, p.ph)+p.param(simapi.FaultPHOffset, "value"), 0, 14),
		TempC: pick(simapi.PointWaterTemp, p.temp),
	}
}

// ---------- hub-facing controls ----------

// SetOverride pins a point (simapi.Point*) to v; nil returns it to simulation.
func (p *Plant) SetOverride(point string, v *float64) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.validP[point] {
		return fmt.Errorf("unknown point %q", point)
	}
	if v == nil {
		delete(p.overrides, point)
		return nil
	}
	lo, hi := 0.0, 10.0
	switch {
	case point == simapi.PointEC:
		hi = 20
	case point == simapi.PointPH:
		hi = 14
	case point == simapi.PointWaterTemp:
		hi = 60
	case strings.HasPrefix(point, "tank."):
		hi = p.cfg.TankCapacityL
	case strings.HasPrefix(point, "flowmeter."):
		hi = p.cfg.FlowmeterMaxLpm
	}
	if math.IsNaN(*v) || *v < lo || *v > hi {
		return fmt.Errorf("%s: value %v outside [%v, %v]", point, *v, lo, hi)
	}
	p.overrides[point] = *v
	return nil
}

// SetFault turns a plant-level fault (simapi.Fault*) on/off. net.*/power.*/fw.* are not plant faults.
func (p *Plant) SetFault(name string, on bool, params map[string]any) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.validF[name] {
		return fmt.Errorf("unknown plant fault %q", name)
	}
	if !on {
		delete(p.faults, name)
		return nil
	}
	switch name {
	case simapi.FaultPressureOffset, simapi.FaultPressure2Offset, simapi.FaultECOffset, simapi.FaultPHOffset:
		if _, ok := num(params["value"]); !ok {
			return fmt.Errorf("%s needs params.value", name)
		}
	case simapi.FaultFilterClog:
		if v, ok := num(params["pct"]); !ok || v < 0 || v > 100 {
			return fmt.Errorf("%s needs params.pct in 0..100", name)
		}
	}
	// Mutually exclusive pairs: the newest wins.
	for _, pair := range [][2]string{{"stuck_closed", "stuck_open"}, {"contactor_stuck_closed", "contactor_stuck_open"}} {
		for i := range 2 {
			if strings.HasSuffix(name, pair[i]) {
				delete(p.faults, strings.TrimSuffix(name, pair[i])+pair[1-i])
			}
		}
	}
	p.faults[name] = simapi.ActiveFault{Name: name, Params: params, Since: protocol.T(p.clock.Now())}
	return nil
}

// SetSwitch moves a cabinet hand switch ("pump", "zone.N", "pair.N"); effective only when the selector is at Manual.
func (p *Plant) SetSwitch(name string, on bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if name == "pump" {
		p.manual.Pump = on
		return nil
	}
	kind, nStr, ok := strings.Cut(name, ".")
	n, err := strconv.Atoi(nStr)
	if !ok || err != nil || n < 1 || n > 5 {
		return fmt.Errorf("unknown switch %q", name)
	}
	switch kind {
	case "zone":
		p.manual.Zones[n-1] = on
	case "pair":
		p.manual.Pairs[n-1] = on
	default:
		return fmt.Errorf("unknown switch %q", name)
	}
	return nil
}

func (p *Plant) Snapshot() simapi.PlantState {
	p.mu.Lock()
	defer p.mu.Unlock()
	s := simapi.PlantState{
		Pump: simapi.Pump{Coil: p.coil, Contactor: p.contactor, Aux: p.aux, Running: p.speed > 0, SpeedFrac: p.speed,
			Thermal: p.has(simapi.FaultThermalTrip), SafetyChainOK: !p.has(simapi.FaultEStop) && !p.pswitchOpen && !p.has(simapi.FaultThermalTrip)},
		MainFlowLpm: round(p.flow, 2), PressureBar: round(p.p, 3), Pressure2Bar: round(p.p2, 3),
		PressureSwitchOpen: p.pswitchOpen, EC: round(p.ec, 3), PH: round(p.ph, 3), WaterTempC: round(p.temp, 2),
		FilterClog: p.clog(), EStop: p.has(simapi.FaultEStop), AutoMode: p.auto(), Manual: p.manual,
	}
	stuck := func(format string, n int) string {
		switch {
		case p.hasN(strings.Replace(format, "%s", "stuck_closed", 1), n):
			return "closed"
		case p.hasN(strings.Replace(format, "%s", "stuck_open", 1), n):
			return "open"
		}
		return ""
	}
	for i := range 5 {
		s.Zones[i] = simapi.Valve{Cmd: p.zoneCmd[i], Open: p.zoneOpen[i], Stuck: stuck("zone.%d.%s", i+1)}
		s.Pairs[i] = simapi.Valve{Cmd: p.pairCmd[i], Open: p.pairOpen[i], Stuck: stuck("pair.%d.%s", i+1)}
	}
	for i := range 10 {
		s.Lines[i] = simapi.Line{No: i + 1, Pair: i/2 + 1, Chemical: i%2 + 1, SetpointLpm: p.setpoint(i),
			FlowLpm: round(p.lineFlow[i], 3), ValveOpen: p.pairOpen[i/2], Air: p.air[i]}
		t := p.cfg.Tanks[i]
		s.Tanks[i] = simapi.Tank{No: i + 1, LevelL: round(p.levels[i], 3), CapacityL: p.cfg.TankCapacityL, Color: t.Color,
			ECCoef: t.ECCoef, PHCoef: t.PHCoef, Low: p.tankLow(i + 1)}
	}
	return s
}

func (p *Plant) Overrides() map[string]float64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	m := make(map[string]float64, len(p.overrides))
	for k, v := range p.overrides {
		m[k] = v
	}
	return m
}

func (p *Plant) Faults() map[string]simapi.ActiveFault {
	p.mu.Lock()
	defer p.mu.Unlock()
	m := make(map[string]simapi.ActiveFault, len(p.faults))
	for k, v := range p.faults {
		m[k] = v
	}
	return m
}

// ClearAll removes every override and plant fault (scenario "clear").
func (p *Plant) ClearAll() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.overrides = map[string]float64{}
	p.faults = map[string]simapi.ActiveFault{}
}

// ---------- helpers ----------

func valve(cmd, stuckClosed, stuckOpen bool) bool {
	switch {
	case stuckClosed:
		return false
	case stuckOpen:
		return true
	}
	return cmd
}

func approach(v, target, step float64) float64 {
	if v < target {
		return math.Min(target, v+step)
	}
	return math.Max(target, v-step)
}

func clamp(v, lo, hi float64) float64 { return math.Max(lo, math.Min(hi, v)) }

func round(v float64, d int) float64 { m := math.Pow10(d); return math.Round(v*m) / m }

func num(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int:
		return float64(x), true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	}
	return 0, false
}
