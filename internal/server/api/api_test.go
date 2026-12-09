package api

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"ferti/internal/server/model"
	"ferti/internal/server/provision"
	"ferti/pkg/protocol"
)

func testServer() *Server {
	return &Server{Auth: Auth{User: "admin", Pass: "pw", Token: "tok", SessionSecret: []byte("secret")},
		Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
}

func TestSessionCookie(t *testing.T) {
	s := testServer()
	v := s.sessionValue("admin", time.Now().Add(time.Hour))
	if u, ok := s.sessionUser(v); !ok || u != "admin" {
		t.Fatal("valid cookie rejected")
	}
	if _, ok := s.sessionUser(s.sessionValue("admin", time.Now().Add(-time.Second))); ok {
		t.Fatal("expired cookie accepted")
	}
	if _, ok := s.sessionUser(v[:len(v)-2] + "xx"); ok {
		t.Fatal("tampered cookie accepted")
	}
	other := &Server{Auth: Auth{User: "admin", SessionSecret: []byte("other")}}
	if _, ok := other.sessionUser(v); ok {
		t.Fatal("cookie signed with another secret accepted")
	}
}

func TestRequireAuthAndLogin(t *testing.T) {
	s := testServer()
	ok := s.requireAuth(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }))
	do := func(path string, mod func(*http.Request)) int {
		r := httptest.NewRequest("GET", path, nil)
		mod(r)
		w := httptest.NewRecorder()
		ok.ServeHTTP(w, r)
		return w.Code
	}
	if c := do("/api/v1/me", func(*http.Request) {}); c != 401 {
		t.Fatalf("no auth: %d", c)
	}
	if c := do("/api/v1/me", func(r *http.Request) { r.Header.Set("Authorization", "Bearer tok") }); c != 204 {
		t.Fatalf("bearer: %d", c)
	}
	if c := do("/api/v1/me", func(r *http.Request) { r.Header.Set("Authorization", "Bearer nope") }); c != 401 {
		t.Fatalf("bad bearer: %d", c)
	}
	if c := do("/api/v1/ws?token=tok", func(*http.Request) {}); c != 204 {
		t.Fatalf("ws query token: %d", c)
	}
	if c := do("/api/v1/me?token=tok", func(*http.Request) {}); c != 401 {
		t.Fatalf("query token must only work on /ws: %d", c)
	}

	// Login sets a cookie that passes requireAuth; wrong password is 401.
	w := httptest.NewRecorder()
	s.login(w, httptest.NewRequest("POST", "/", strings.NewReader(`{"username":"admin","password":"bad"}`)))
	if w.Code != 401 {
		t.Fatalf("bad login: %d", w.Code)
	}
	w = httptest.NewRecorder()
	s.login(w, httptest.NewRequest("POST", "/", strings.NewReader(`{"username":"admin","password":"pw"}`)))
	cookies := w.Result().Cookies()
	if w.Code != 200 || len(cookies) != 1 || !cookies[0].HttpOnly {
		t.Fatalf("login: %d %v", w.Code, cookies)
	}
	if c := do("/api/v1/me", func(r *http.Request) { r.AddCookie(cookies[0]) }); c != 204 {
		t.Fatalf("cookie: %d", c)
	}
}

func TestApplyPatch(t *testing.T) {
	base := func() protocol.DeviceConfig { return provision.DefaultConfig([]string{"A", "B"}) }
	patch := func(js string) configPatch {
		var p configPatch
		if err := json.Unmarshal([]byte(js), &p); err != nil {
			t.Fatal(err)
		}
		return p
	}

	cfg := base()
	name, err := applyPatch(&cfg, "old", patch(`{"name":"New","greenhouses":[{"no":2,"enabled":false}],
		"dosing_pairs":[{"no":3,"name":"Rau lá"}],"thresholds":{"p_trip_bar":4.5},"floats":{"DI6":2},"telemetry":{"running_ms":1000,"idle_ms":30000}}`))
	if err != nil || name != "New" {
		t.Fatal(name, err)
	}
	if cfg.Greenhouses[1].Enabled || cfg.Greenhouses[1].Name != "B" || cfg.DosingPairs[2].Name != "Rau lá" ||
		cfg.Thresholds.PTripBar != 4.5 || cfg.Thresholds.PMinBar != 1.0 || cfg.Floats["DI6"] != 2 || cfg.Telemetry.RunningMS != 1000 {
		t.Fatalf("merge wrong: %+v", cfg)
	}

	for _, bad := range []string{
		`{"greenhouses":[{"no":4,"name":"x"}]}`, // not in this cluster
		`{"name":"  "}`,
		`{"dosing_pairs":[{"no":6}]}`,
		`{"thresholds":{"p_trip_bar":0.8}}`, // below p_min
		`{"thresholds":{"t_rise_s":0}}`,
		`{"floats":{"DI8":1}}`,
		`{"telemetry":{"running_ms":100,"idle_ms":1000}}`,
	} {
		c := base()
		if _, err := applyPatch(&c, "n", patch(bad)); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}

func TestValidateRecipe(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	ok := model.Recipe{Name: " Rau ", DosingPair: 3, PreS: 5, DoseS: 40, FlushS: 15, ECMin: f(0.4), ECMax: f(3.5)}
	if err := validateRecipe(&ok); err != nil || ok.Name != "Rau" {
		t.Fatal(err, ok.Name)
	}
	for _, bad := range []model.Recipe{
		{Name: "", DosingPair: 1, DoseS: 1},
		{Name: "x", DosingPair: 6, DoseS: 1},
		{Name: "x", DosingPair: 1, DoseS: 0},
		{Name: "x", DosingPair: 1, DoseS: 1, PreS: -1},
		{Name: "x", DosingPair: 1, DoseS: 1, ECMin: f(3), ECMax: f(2)},
		{Name: "x", DosingPair: 1, DoseS: 1, PHMax: f(15)},
	} {
		if validateRecipe(&bad) == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}
