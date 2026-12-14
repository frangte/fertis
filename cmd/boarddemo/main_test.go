package main

import (
	"encoding/json"
	"testing"
	"time"

	"ferti/pkg/protocol"
)

func TestTelemetry(t *testing.T) {
	b := defaultBoard()
	b.P1, b.P2 = 10, 0
	b.B8[0], b.B8[5], b.DI[3] = true, true, true
	tel := b.telemetry(7, time.Now())
	if tel.AImA[2] != 20 || tel.AImA[3] != 4 {
		t.Fatalf("mA: %v", tel.AImA)
	}
	if tel.B8Relays != "10000100" || tel.DI != "00010000" || tel.Mode != protocol.ModeAuto {
		t.Fatalf("bits/mode: %+v", tel)
	}
	if tel.EC == nil || *tel.EC != 1.2 || tel.State == "" || tel.TS.IsZero() {
		t.Fatalf("readings: %+v", tel)
	}

	b.Probe = false
	tel = b.telemetry(8, time.Now())
	if tel.EC != nil || tel.PH != nil || tel.WaterTempC != nil || tel.RS485.Probe {
		t.Fatalf("probe offline must drop EC/pH/temp: %+v", tel)
	}
	if raw, _ := json.Marshal(tel); !json.Valid(raw) {
		t.Fatal("telemetry must marshal")
	}
}

func TestClamp(t *testing.T) {
	b := board{P1: -3, P2: 99, PH: 20}
	b.clamp()
	if b.P1 != 0 || b.P2 != 10 || b.PH != 14 {
		t.Fatalf("clamp: %+v", b)
	}
}

func TestHandle(t *testing.T) {
	d := &demo{b: defaultBoard()}
	if ok, r := d.handle(protocol.Cmd{Type: protocol.CmdRunNow}); ok || r != protocol.ReasonManualMode {
		t.Fatal("run_now in manual must be refused with manual_mode", ok, r)
	}
	if ok, _ := d.handle(protocol.Cmd{Type: protocol.CmdSetConfig, DeviceConfig: &protocol.DeviceConfig{ConfigVersion: 3}}); !ok || d.cfgV != 3 {
		t.Fatal("set_config must be acked and its version kept", ok, d.cfgV)
	}
	if ok, _ := d.handle(protocol.Cmd{Type: protocol.CmdSyncSchedule, ScheduleVersion: 5}); !ok || d.schV != 5 {
		t.Fatal("sync_schedule must be acked and its version kept", ok, d.schV)
	}
	if ok, r := d.handle(protocol.Cmd{Type: "nope"}); ok || r != protocol.ReasonUnknownCmd {
		t.Fatal(ok, r)
	}
}
