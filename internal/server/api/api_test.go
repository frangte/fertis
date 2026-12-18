package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"ferti/internal/server/model"
	"ferti/internal/server/provision"
	"ferti/pkg/protocol"
)

func testServer() *Server {
	return &Server{Auth: Auth{SessionSecret: []byte("secret")},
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
	other := &Server{Auth: Auth{SessionSecret: []byte("other")}}
	if _, ok := other.sessionUser(v); ok {
		t.Fatal("cookie signed with another secret accepted")
	}
}

// Login and the DB principal lookup are covered by scripts/e2e.sh; this checks the pure scope rules.
func TestScopeAndRoles(t *testing.T) {
	s := testServer()
	if w := httptest.NewRecorder(); func() int {
		s.requireAuth(http.NotFoundHandler()).ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/me", nil))
		return w.Code
	}() != 401 {
		t.Fatal("no cookie must be 401")
	}
	farm := int64(2)
	as := func(p principal) context.Context { return context.WithValue(context.Background(), ctxKey{}, p) }
	super := as(principal{Role: roleSuper})
	member := as(principal{Role: roleMember, FarmID: &farm})
	if inFarm(super, 99) != nil || inFarm(member, 2) != nil {
		t.Fatal("in-scope farm refused")
	}
	if err := inFarm(member, 3); err == nil || err.(*model.Error).Status != 404 {
		t.Fatalf("another farm must be 404, got %v", err)
	}
	if inFarm(as(principal{}), 1) == nil {
		t.Fatal("no principal must see nothing")
	}
	h := s.allow(roleSuper, roleAdmin)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }))
	for ctx, want := range map[context.Context]int{super: 204, member: 403, as(principal{Role: roleAdmin}): 204} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("POST", "/", nil).WithContext(ctx))
		if w.Code != want {
			t.Errorf("allow: got %d want %d", w.Code, want)
		}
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
		`{"circulation":{"greenhouses":[{"no":3,"off":true}]}}`, // not in this cluster
		`{"circulation":{"greenhouses":[{"no":1,"off":true},{"no":1,"rest_s":60}]}}`,
		`{"circulation":{"greenhouses":[{"no":2,"from_min":1500}]}}`,
		`{"circulation":{"greenhouses":[{"no":2,"rest_s":-1}]}}`,
	} {
		c := base()
		if _, err := applyPatch(&c, "n", patch(bad)); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}

	cfg = base()
	if _, err := applyPatch(&cfg, "n", patch(`{"circulation":{"rest_s":60,"greenhouses":[{"no":1,"off":true},{"no":2,"rest_s":1500,"from_min":360,"to_min":960}]}}`)); err != nil {
		t.Fatal(err)
	}
	if g, on := cfg.Circulation.For(2); !on || g.RestS != 1500 || g.FromMin != 360 {
		t.Fatalf("override not stored: %+v", cfg.Circulation)
	}
}

func TestValidateRecipe(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	ok := model.Recipe{Name: " Rau ", DosingPair: 3, PreS: 5, DoseS: 40, FlushS: 15, ECMin: f(0.4), ECMax: f(3.5)}
	if err := validateRecipe(&ok); err != nil || ok.Name != "Rau" {
		t.Fatal(err, ok.Name)
	}
	water := model.Recipe{Name: "Nước", DosingPair: 0, PreS: 600, DoseS: 40, FlushS: 15, ECMin: f(1), StopOnEC: true}
	if err := validateRecipe(&water); err != nil || water.DoseS != 0 || water.FlushS != 0 || water.ECMin != nil || water.StopOnEC {
		t.Fatalf("plain water not normalized: %v %+v", err, water)
	}
	for _, bad := range []model.Recipe{
		{Name: "", DosingPair: 1, DoseS: 1},
		{Name: "x", DosingPair: 6, DoseS: 1},
		{Name: "x", DosingPair: -1, DoseS: 1},
		{Name: "x", DosingPair: 0, PreS: 0},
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

func TestValidateProduct(t *testing.T) {
	s := func(v string) *string { return &v }
	b := productBody{Code: s(" K1 "), Name: s("Kit"), Components: &[]component{{Name: " B8 ", Qty: 1}, {Name: "EC", Qty: 2}}}
	raw, err := b.validate()
	if err != nil || *b.Code != "K1" || string(raw) != `[{"name":"B8","qty":1},{"name":"EC","qty":2}]` {
		t.Fatalf("valid product: %s %v", raw, err)
	}
	for _, bad := range []productBody{
		{Code: s("  ")},
		{Name: s("")},
		{Components: &[]component{{Name: "x", Qty: 0}}},
		{Components: &[]component{{Name: " ", Qty: 1}}},
	} {
		if _, err := bad.validate(); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	if raw, err := (&productBody{}).validate(); raw != nil || err != nil {
		t.Fatal("unset components must stay unset (patch keeps the old value)")
	}
}
