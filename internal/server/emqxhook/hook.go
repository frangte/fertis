// Package emqxhook implements EMQX HTTP authentication and authorization.
// EMQX only honours 200 + Content-Type: application/json replies, so every
// outcome (including a bad secret or bad body) is a JSON allow/deny.
package emqxhook

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"

	"golang.org/x/crypto/bcrypt"

	"ferti/pkg/protocol"
)

const SecretHeader = "x-ferti-hook-secret"

// HashLookup returns the bcrypt MQTT password hash of a device ("" if none).
type HashLookup func(ctx context.Context, deviceID string) (string, error)

type Hook struct {
	Secret    string
	SuperUser string
	SuperPass string
	Lookup    HashLookup
	Log       *slog.Logger
}

type authReq struct {
	Username string `json:"username"`
	Password string `json:"password"`
	ClientID string `json:"clientid"`
}

type aclReq struct {
	Username string `json:"username"`
	ClientID string `json:"clientid"`
	Topic    string `json:"topic"`
	Action   string `json:"action"`
}

func eq(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(v)
}

var deny = map[string]any{"result": "deny"}

func (h *Hook) secretOK(r *http.Request) bool {
	return h.Secret != "" && eq(r.Header.Get(SecretHeader), h.Secret)
}

func (h *Hook) Auth(w http.ResponseWriter, r *http.Request) {
	var req authReq
	if !h.secretOK(r) || json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req) != nil {
		reply(w, deny)
		return
	}
	if h.SuperUser != "" && eq(req.Username, h.SuperUser) {
		if h.SuperPass != "" && eq(req.Password, h.SuperPass) {
			reply(w, map[string]any{"result": "allow", "is_superuser": true})
		} else {
			reply(w, deny)
		}
		return
	}
	if !protocol.ValidDeviceID(req.Username) || req.ClientID != req.Username || req.Password == "" {
		reply(w, deny)
		return
	}
	hash, err := h.Lookup(r.Context(), req.Username)
	if err != nil || hash == "" || bcrypt.CompareHashAndPassword([]byte(hash), []byte(req.Password)) != nil {
		if err != nil {
			h.Log.Debug("auth lookup", "device", req.Username, "err", err)
		}
		reply(w, deny)
		return
	}
	reply(w, map[string]any{"result": "allow", "is_superuser": false})
}

func (h *Hook) ACL(w http.ResponseWriter, r *http.Request) {
	var req aclReq
	if !h.secretOK(r) || json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req) != nil {
		reply(w, deny)
		return
	}
	if h.SuperUser != "" && eq(req.Username, h.SuperUser) {
		reply(w, map[string]any{"result": "allow"}) // EMQX skips ACL for superusers; kept for safety
		return
	}
	// The prefix is literal (a valid id has no wildcards), so any wildcard stays inside the device's own subtree.
	ok := protocol.ValidDeviceID(req.Username) && req.ClientID == req.Username &&
		strings.HasPrefix(req.Topic, protocol.Prefix+req.Username+"/")
	if !ok {
		reply(w, deny)
		return
	}
	reply(w, map[string]any{"result": "allow"})
}
