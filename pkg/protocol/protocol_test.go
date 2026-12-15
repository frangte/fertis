package protocol

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// Examples copied from docs/SPEC.md §7 must decode into our structs.
func TestSpecExamplesDecode(t *testing.T) {
	tel := `{"seq":10234,"ts":"2026-12-10T06:02:05.120+07:00","mode":"auto","state":"DOSING","job_id":"j-20261210-0600-c03-g2",
 "pressure_bar":2.47,"pressure2_bar":2.31,"ec":1.82,"ph":6.12,"water_temp_c":27.3,
 "b8_relays":"00000110","e8_relays":"00000010","di":"00001000","ai_ma":[0,0,7.95,7.70],"rs485":{"e8":true,"probe":true}}`
	var m Telemetry
	mustDecode(t, tel, &m)
	if m.Seq != 10234 || *m.PressureBar != 2.47 || m.AImA[2] != 7.95 || !m.RS485.Probe || m.State != StateDosing {
		t.Fatalf("telemetry decoded wrong: %+v", m)
	}
	if m.TS.UnixMilli()%1000 != 120 {
		t.Fatalf("ms lost: %v", m.TS)
	}

	sync := `{"cmd_id":"c-8812","type":"sync_schedule","schedule_version":42,
 "jobs":[{"job_id":"j-20261210-0600-c03-g2","start_at":"2026-12-10T06:00:00+07:00","greenhouse":2,"dosing_pair":3,"pre_s":60,"dose_s":300,"flush_s":120}]}`
	var c Cmd
	mustDecode(t, sync, &c)
	if c.Type != CmdSyncSchedule || c.ScheduleVersion != 42 || len(c.Jobs) != 1 || c.Jobs[0].DoseS != 300 || c.Jobs[0].StartAt == nil {
		t.Fatalf("sync decoded wrong: %+v", c)
	}
	if c.DeviceConfig != nil {
		t.Fatal("sync_schedule must not allocate DeviceConfig")
	}

	cfg := `{"cmd_id":"c-8813","type":"set_config","config_version":3,
 "greenhouses":[{"no":1,"name":"Nhà A1","enabled":true}],
 "dosing_pairs":[{"no":3,"name":"Công thức rau lá","enabled":true}],
 "floats":{"DI6":1,"DI7":2},
 "thresholds":{"p_trip_bar":4.0,"t_trip_ms":400,"p_min_bar":1.0,"t_rise_s":10,"t_low_s":5,"t_valve_s":3,"t_relief_s":5,"t_ec_s":15,"t_ec_rise_s":30},
 "telemetry":{"running_ms":2000,"idle_ms":60000}}`
	var s Cmd
	mustDecode(t, cfg, &s)
	if s.DeviceConfig == nil || s.ConfigVersion != 3 || s.Greenhouses[0].Name != "Nhà A1" || s.Floats["DI7"] != 2 || s.Telemetry.IdleMS != 60000 {
		t.Fatalf("set_config decoded wrong: %+v", s)
	}
	th := s.Thresholds.WithDefaults()
	if th.PTripBar != 4.0 || th.PIdleBar != 0.3 || th.TOverheadS != 120 {
		t.Fatalf("thresholds defaults wrong: %+v", th)
	}
}

func TestSetConfigRoundTripIsFlat(t *testing.T) {
	c := Cmd{CmdID: "c-1", Type: CmdSetConfig, DeviceConfig: &DeviceConfig{ConfigVersion: 1, Thresholds: DefaultThresholds()}}
	b, _ := json.Marshal(c)
	if !strings.Contains(string(b), `"config_version":1`) || strings.Contains(string(b), "DeviceConfig") {
		t.Fatalf("set_config must be flat: %s", b)
	}
}

func TestTimeMillis(t *testing.T) {
	loc := time.FixedZone("ICT", 7*3600)
	b, _ := json.Marshal(T(time.Date(2026, 12, 10, 6, 0, 0, 0, loc)))
	if string(b) != `"2026-12-10T06:00:00.000+07:00"` {
		t.Fatalf("got %s", b)
	}
	b, _ = json.Marshal(Time{})
	if string(b) != "null" {
		t.Fatalf("zero time: %s", b)
	}
}

func TestTopics(t *testing.T) {
	id, suf, ok := ParseTopic(Topic("sim-001", TopicCmdAck))
	if !ok || id != "sim-001" || suf != "cmd/ack" {
		t.Fatal(id, suf, ok)
	}
	if _, _, ok := ParseTopic("other/sim-001/status"); ok {
		t.Fatal("foreign prefix accepted")
	}
	if SharedSub(TopicTelemetry) != "$share/backend/ferti/+/telemetry" {
		t.Fatal(SharedSub(TopicTelemetry))
	}
	for id, want := range map[string]bool{"sim-001": true, "xxx-yyy-zzz": true, "a/b": false, "s+1": false, "#ab": false, "ab": false} {
		if ValidDeviceID(id) != want {
			t.Errorf("ValidDeviceID(%q) != %v", id, want)
		}
	}
}

func TestBits(t *testing.T) {
	b := [8]bool{false, true, false, false, false, true}
	if Bits(b) != "01000100" {
		t.Fatal(Bits(b))
	}
	got, err := ParseBits("01000100")
	if err != nil || got != b {
		t.Fatal(got, err)
	}
	if _, err := ParseBits("0100010"); err == nil {
		t.Fatal("short accepted")
	}
}

func TestEverySeverityDefined(t *testing.T) {
	for _, code := range []string{AlarmOverpressure, AlarmECNoRise, AlarmDeviceOffline, AlarmCmdNoAck, AlarmJobInterrupted} {
		if _, ok := DefaultSeverity[code]; !ok {
			t.Errorf("no severity for %s", code)
		}
	}
}

func mustDecode(t *testing.T, s string, v any) {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(s))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		t.Fatalf("decode: %v", err)
	}
}

func TestCirculationWindow(t *testing.T) {
	local := func(h, m int) time.Time { return time.Date(2026, 12, 10, h, m, 0, 0, time.FixedZone("ICT", 7*3600)) }
	day := CirculationCfg{FromMin: 6 * 60, ToMin: 18 * 60, UTCOffsetS: 7 * 3600}
	night := CirculationCfg{FromMin: 22 * 60, ToMin: 5 * 60, UTCOffsetS: 7 * 3600}
	for _, c := range []struct {
		cfg  CirculationCfg
		t    time.Time
		want bool
	}{
		{day, local(5, 59), false}, {day, local(6, 0), true}, {day, local(17, 59), true}, {day, local(18, 0), false},
		{night, local(23, 0), true}, {night, local(4, 59), true}, {night, local(5, 0), false}, {night, local(12, 0), false},
		{CirculationCfg{}, local(3, 0), true},
	} {
		if got := c.cfg.InWindow(c.t); got != c.want {
			t.Errorf("%+v at %s: got %v", c.cfg, c.t.Format("15:04"), got)
		}
	}
}

func TestCirculationFor(t *testing.T) {
	c := CirculationCfg{RestS: 60, FromMin: 360, ToMin: 960, UTCOffsetS: 7 * 3600, Greenhouses: []CircGreenhouse{
		{No: 2, Off: true}, {No: 3, RestS: 1500, FromMin: 420, ToMin: 900}}}
	if g, ok := c.For(1); !ok || g.RestS != 60 || g.FromMin != 360 || g.ToMin != 960 {
		t.Errorf("default: %+v %v", g, ok)
	}
	if _, ok := c.For(2); ok {
		t.Error("off greenhouse included")
	}
	if g, ok := c.For(3); !ok || g.RestS != 1500 || g.FromMin != 420 || g.ToMin != 900 || g.UTCOffsetS != 7*3600 {
		t.Errorf("override: %+v %v", g, ok)
	}
}
