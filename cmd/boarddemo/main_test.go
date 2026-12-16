package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"ferti/internal/sim/device"
	"ferti/internal/sim/simapi"
	"ferti/pkg/protocol"
)

func TestRoutesDriveTheFirmware(t *testing.T) {
	// No backend: hello keeps retrying, the firmware and rig still run.
	dev, err := device.New(device.Config{ID: "board-test", API: "http://127.0.0.1:1", DataDir: t.TempDir(), Greenhouses: 5, Log: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go dev.Run(ctx)
	srv := httptest.NewServer(routes(dev))
	defer srv.Close()

	state := func() (s simapi.Snapshot) {
		r, err := http.Get(srv.URL + "/api/state")
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		json.NewDecoder(r.Body).Decode(&s)
		return
	}
	call := func(method, body string) (res simapi.Result) {
		r, err := http.Post(srv.URL+"/api/"+method, "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		json.NewDecoder(r.Body).Decode(&res)
		return
	}
	waitFor := func(what string, ok func(simapi.Snapshot) bool) {
		for deadline := time.Now().Add(3 * time.Second); !ok(state()); time.Sleep(50 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("timed out waiting for", what)
			}
		}
	}

	waitFor("firmware in auto", func(s simapi.Snapshot) bool { return s.FW.Mode == protocol.ModeAuto })
	if r := call("relay", `{"board":"b8","channel":1,"on":true}`); !r.OK {
		t.Fatal("zone 1 must open", r.Reason)
	}
	if r := call("relay", `{"board":"b8","channel":2,"on":true}`); r.OK || r.Reason != protocol.ReasonInterlock {
		t.Fatal("a second zone must be refused by the interlock", r)
	}
	waitFor("R1 on in the snapshot", func(s simapi.Snapshot) bool { return s.IO.B8[0] && !s.IO.B8[1] })

	if r := call("fault", `{"name":"mode.manual","on":true}`); !r.OK {
		t.Fatal("DI4 key to manual", r.Reason)
	}
	waitFor("manual mode", func(s simapi.Snapshot) bool { return s.FW.Mode == protocol.ModeManual && !s.IO.DI[3] })
	if r := call("relay", `{"board":"b8","channel":1,"on":false}`); r.OK || r.Reason != protocol.ReasonManualMode {
		t.Fatal("relays are the cabinet's in manual", r)
	}

	r, err := http.Get(srv.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(r.Body)
	r.Body.Close()
	if !strings.Contains(string(b), "KinCony B8") {
		t.Fatal("page not served")
	}
}
