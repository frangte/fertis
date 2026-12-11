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

// listUsers: superadmins see everyone, tenant admins their own tenant (TenantID filter).
func (s *Server) listUsers(w http.ResponseWriter, r *http.Request) {
	rows, err := s.Q.ListUsers(r.Context(), who(r.Context()).TenantID)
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
		TenantID *int64 `json:"tenant_id"`
	}
	if err := decode(w, r, &req); err != nil {
		s.writeErr(w, err)
		return
	}
	if p := who(r.Context()); p.Role != roleSuper {
		req.TenantID = p.TenantID // tenant admins create users only in their own tenant
		if req.Role == roleSuper {
			s.writeErr(w, model.Err(http.StatusForbidden, "forbidden", "not allowed for your role"))
			return
		}
	}
	if req.Username = strings.TrimSpace(req.Username); len(req.Username) < 3 || len(req.Username) > 64 {
		s.writeErr(w, badReq("username must be 3..64 characters"))
		return
	}
	if req.Role != roleSuper && req.Role != roleAdmin && req.Role != roleMember {
		s.writeErr(w, badReq("role must be superadmin, admin or member"))
		return
	}
	if (req.Role == roleSuper) != (req.TenantID == nil) {
		s.writeErr(w, badReq("superadmin has no tenant; admin and member need tenant_id"))
		return
	}
	hash, err := hashPassword(req.Password)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	u, err := s.Q.CreateUser(r.Context(), store.CreateUserParams{Username: req.Username, PasswordHash: hash, Role: req.Role, TenantID: req.TenantID})
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, u)
}

// patchUser resets a password; the tenant filter keeps tenant admins inside their tenant.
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
	n, err := s.Q.SetUserPassword(r.Context(), store.SetUserPasswordParams{ID: id, PasswordHash: hash, TenantID: who(r.Context()).TenantID})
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
	n, err := s.Q.DeleteUser(r.Context(), store.DeleteUserParams{ID: id, TenantID: p.TenantID})
	if err == nil && n == 0 {
		err = model.Err(http.StatusNotFound, "not_found", "user not found")
	}
	if err != nil {
		s.writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) listTenants(w http.ResponseWriter, r *http.Request) {
	rows, err := s.Q.ListTenants(r.Context())
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, model.Items[store.Tenant]{Items: rows})
}

func (s *Server) createTenant(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if err := decode(w, r, &req); err != nil {
		s.writeErr(w, err)
		return
	}
	if req.Name = strings.TrimSpace(req.Name); req.Name == "" || len(req.Name) > 120 {
		s.writeErr(w, badReq("name required (≤ 120 chars)"))
		return
	}
	t, err := s.Q.CreateTenant(r.Context(), req.Name)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, t)
}
