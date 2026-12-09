package ingest

import (
	"fmt"
	"io"
	"log/slog"
	"testing"
	"time"

	"ferti/internal/server/live"
	"ferti/internal/server/ws"
	"ferti/pkg/protocol"
)

func newTestIngest() *Ingest {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	lv := live.New()
	lv.Update("sim-001", true, func(s *live.State) {})
	return New(nil, lv, ws.NewHub(log, nil), nil, nil, NewWriter(nil, log), log)
}

const telJSON = `{"seq":%d,"ts":"2026-12-10T06:02:05.120+07:00","mode":"auto","state":"DOSING","job_id":"j-1",
 "pressure_bar":2.47,"pressure2_bar":null,"ec":1.82,"ph":6.12,"water_temp_c":27.3,
 "b8_relays":"01000100","e8_relays":"00100000","di":"10010000","ai_ma":[0,0,7.95,0],"rs485":{"e8":true,"probe":true}%s}`

func TestTelemetryHotPath(t *testing.T) {
	in := newTestIngest()
	recv := time.Date(2026, 12, 10, 6, 2, 5, 200_000_000, time.FixedZone("ICT", 7*3600))
	in.onTelemetry("sim-001", []byte(fmt.Sprintf(telJSON, 10, "")), recv)

	st, _ := in.Live.Get("sim-001")
	if st.Telemetry == nil || st.Telemetry.Seq != 10 || st.State != "DOSING" || !st.Online || *st.LatencyMS != 80 {
		t.Fatalf("live not updated: %+v", st)
	}
	select {
	case r := <-in.Writer.ch:
		if r.tel == nil || r.tel.Seq != 10 || r.tel.Pressure2Bar != nil || *r.tel.JobID != "j-1" {
			t.Fatalf("bad row %+v", r.tel)
		}
	default:
		t.Fatal("telemetry not queued for DB")
	}

	// An older replayed message is stored but must not overwrite live state.
	in.onTelemetry("sim-001", []byte(fmt.Sprintf(telJSON, 5, `,"replayed":true`)), recv.Add(time.Second))
	if st, _ := in.Live.Get("sim-001"); st.Telemetry.Seq != 10 {
		t.Fatalf("replayed overwrote live: seq %d", st.Telemetry.Seq)
	}
	if len(in.Writer.ch) != 1 {
		t.Fatal("replayed telemetry must still be written")
	}

	// Garbage and unknown devices are dropped.
	in.onTelemetry("sim-001", []byte(`{"seq":1,"b8_relays":"zz"}`), recv)
	in.onTelemetry("nobody", []byte(fmt.Sprintf(telJSON, 11, "")), recv)
	if len(in.Writer.ch) != 1 {
		t.Fatal("invalid/unknown telemetry was queued")
	}
}

func TestStatusAndLWT(t *testing.T) {
	in := newTestIngest()
	ts := protocol.TP(time.Now())
	st, ok := in.applyStatus("sim-001", protocol.Status{TS: ts, Online: true, Mode: protocol.ModeAuto, State: protocol.StateFault,
		ClaimState: protocol.ClaimAssigned, ConfigVersion: 3, Fault: &protocol.Fault{Code: protocol.AlarmOverpressure}}, time.Now())
	if !ok || !st.Online || st.ConfigVersion != 3 || st.Fault.Code != protocol.AlarmOverpressure || st.State != "FAULT" {
		t.Fatalf("status not applied: %+v", st)
	}
	// LWT flips only online.
	st, _ = in.applyStatus("sim-001", protocol.Status{Online: false}, time.Now())
	if st.Online || st.ConfigVersion != 3 || st.Fault == nil {
		t.Fatalf("LWT clobbered state: %+v", st)
	}
}
