package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
)

// The DB-backed happy paths run in scripts/e2e.sh; here: scope, validation and the 503 gate, all decided before any query.
func TestTelegramEndpointsGuards(t *testing.T) {
	s := testServer()
	farm := int64(2)
	as := func(p principal) context.Context { return context.WithValue(context.Background(), ctxKey{}, p) }
	call := func(h http.HandlerFunc, ctx context.Context, id, body string) int {
		rc := chi.NewRouteContext()
		rc.URLParams.Add("id", id)
		r := httptest.NewRequest("POST", "/", strings.NewReader(body)).WithContext(context.WithValue(ctx, chi.RouteCtxKey, rc))
		w := httptest.NewRecorder()
		h(w, r)
		return w.Code
	}
	admin := as(principal{Role: roleAdmin, FarmID: &farm})
	if c := call(s.setTelegram, admin, "3", `{"chat_id":"1"}`); c != 404 {
		t.Errorf("another farm: %d", c)
	}
	if c := call(s.testTelegram, admin, "3", ``); c != 404 {
		t.Errorf("test another farm: %d", c)
	}
	for _, bad := range []string{"abc", "@ab", "12 34", "-", "1" + strings.Repeat("0", 20), "@a b c d e"} {
		if c := call(s.setTelegram, admin, "2", `{"chat_id":"`+bad+`"}`); c != 400 {
			t.Errorf("chat_id %q: %d", bad, c)
		}
	}
	if c := call(s.testTelegram, admin, "2", ``); c != 503 {
		t.Errorf("no token: %d", c)
	}
}
