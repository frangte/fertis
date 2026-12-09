package emqxhook

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

func newHook(t *testing.T) *Hook {
	hash, _ := bcrypt.GenerateFromPassword([]byte("pw"), bcrypt.MinCost)
	return &Hook{
		Secret: "s3", SuperUser: "ferti-backend", SuperPass: "super",
		Lookup: func(_ context.Context, id string) (string, error) {
			if id == "sim-001" {
				return string(hash), nil
			}
			return "", errors.New("no rows")
		},
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
}

func call(t *testing.T, h http.HandlerFunc, secret string, body any) map[string]any {
	t.Helper()
	b, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(string(b)))
	req.Header.Set(SecretHeader, secret)
	rec := httptest.NewRecorder()
	h(rec, req)
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("EMQX needs 200 + application/json, got %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return out
}

func TestAuth(t *testing.T) {
	h := newHook(t)
	cases := []struct {
		name, secret, user, pass, client, want string
		super                                  bool
	}{
		{"device ok", "s3", "sim-001", "pw", "sim-001", "allow", false},
		{"device bad pw", "s3", "sim-001", "nope", "sim-001", "deny", false},
		{"clientid mismatch", "s3", "sim-001", "pw", "other", "deny", false},
		{"unknown device", "s3", "sim-999", "pw", "sim-999", "deny", false},
		{"bad secret", "wrong", "sim-001", "pw", "sim-001", "deny", false},
		{"superuser", "s3", "ferti-backend", "super", "any-client", "allow", true},
		{"superuser bad pw", "s3", "ferti-backend", "x", "be", "deny", false},
		{"invalid id", "s3", "a/b", "pw", "a/b", "deny", false},
	}
	for _, c := range cases {
		out := call(t, h.Auth, c.secret, authReq{Username: c.user, Password: c.pass, ClientID: c.client})
		if out["result"] != c.want {
			t.Errorf("%s: result=%v want %s", c.name, out["result"], c.want)
		}
		if c.want == "allow" && out["is_superuser"] != c.super {
			t.Errorf("%s: is_superuser=%v", c.name, out["is_superuser"])
		}
	}
}

func TestACL(t *testing.T) {
	h := newHook(t)
	cases := []struct{ user, client, topic, action, want string }{
		{"sim-001", "sim-001", "ferti/sim-001/telemetry", "publish", "allow"},
		{"sim-001", "sim-001", "ferti/sim-001/cmd", "subscribe", "allow"},
		{"sim-001", "sim-001", "ferti/sim-001/#", "subscribe", "allow"},
		{"sim-001", "sim-001", "ferti/sim-002/status", "publish", "deny"},
		{"sim-001", "sim-001", "ferti/+/status", "subscribe", "deny"},
		{"sim-001", "sim-001", "ferti/#", "subscribe", "deny"},
		{"sim-001", "sim-001", "$share/g/ferti/sim-001/cmd", "subscribe", "deny"},
		{"sim-001", "sim-001", "ferti/sim-0012/x", "publish", "deny"},
		{"sim-001", "other", "ferti/sim-001/status", "publish", "deny"},
	}
	for _, c := range cases {
		out := call(t, h.ACL, "s3", aclReq{Username: c.user, ClientID: c.client, Topic: c.topic, Action: c.action})
		if out["result"] != c.want {
			t.Errorf("%s %s by %s: %v want %s", c.action, c.topic, c.user, out["result"], c.want)
		}
	}
	if out := call(t, h.ACL, "bad", aclReq{Username: "sim-001", ClientID: "sim-001", Topic: "ferti/sim-001/x"}); out["result"] != "deny" {
		t.Error("bad secret must deny")
	}
}
