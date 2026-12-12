package api

import (
	"net/http"
	"strings"

	"golang.org/x/crypto/bcrypt"

	"ferti/internal/server/model"
	"ferti/internal/server/store"
)

func hashPassword(pw string) (string, error) {
	if len(pw) < 8 || len(pw) > 72 { // bcrypt ignores bytes past 72
		return "", badReq("password must be 8..72 characters")
	}
	h, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.DefaultCost)
	return string(h), err
}

func validUsername(u string) (string, error) {
	if u = strings.TrimSpace(u); len(u) < 3 || len(u) > 64 {
		return "", badReq("username must be 3..64 characters")
	}
	return u, nil
}

// listUsers: superadmins see everyone, farm admins their own farm (FarmID filter).
func (s *Server) listUsers(w http.ResponseWriter, r *http.Request) {
	rows, err := s.Q.ListUsers(r.Context(), who(r.Context()).FarmID)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, model.Items[store.ListUsersRow]{Items: rows})
}

func (s *Server) createUser(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Role     string `json:"role"`
		FarmID   *int64 `json:"farm_id"`
	}
	if err := decode(w, r, &req); err != nil {
		s.writeErr(w, err)
		return
	}
	if p := who(r.Context()); p.Role != roleSuper {
		req.FarmID = p.FarmID // farm admins create users only in their own farm
		if req.Role == roleSuper {
			s.writeErr(w, model.Err(http.StatusForbidden, "forbidden", "not allowed for your role"))
			return
		}
	}
	var err error
	if req.Username, err = validUsername(req.Username); err != nil {
		s.writeErr(w, err)
		return
	}
	if req.Role != roleSuper && req.Role != roleAdmin && req.Role != roleMember {
		s.writeErr(w, badReq("role must be superadmin, admin or member"))
		return
	}
	if (req.Role == roleSuper) != (req.FarmID == nil) {
		s.writeErr(w, badReq("superadmin has no farm; admin and member need farm_id"))
		return
	}
	hash, err := hashPassword(req.Password)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	u, err := s.Q.CreateUser(r.Context(), store.CreateUserParams{Username: req.Username, PasswordHash: hash, Role: req.Role, FarmID: req.FarmID})
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, u)
}

// patchUser resets a password; the farm filter keeps farm admins inside their farm.
func (s *Server) patchUser(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	var req struct {
		Password string `json:"password"`
	}
	if err := decode(w, r, &req); err != nil {
		s.writeErr(w, err)
		return
	}
	hash, err := hashPassword(req.Password)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	n, err := s.Q.SetUserPassword(r.Context(), store.SetUserPasswordParams{ID: id, PasswordHash: hash, FarmID: who(r.Context()).FarmID})
	if err == nil && n == 0 {
		err = model.Err(http.StatusNotFound, "not_found", "user not found")
	}
	if err != nil {
		s.writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) deleteUser(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	p := who(r.Context())
	if id == p.ID {
		s.writeErr(w, badReq("you cannot delete your own account"))
		return
	}
	n, err := s.Q.DeleteUser(r.Context(), store.DeleteUserParams{ID: id, FarmID: p.FarmID})
	if err == nil && n == 0 {
		err = model.Err(http.StatusNotFound, "not_found", "user not found")
	}
	if err != nil {
		s.writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
