-- name: GetPrincipal :one
-- The logged-in user plus the farms of its tenant (empty for superadmins, who see every farm).
SELECT u.id, u.username, u.password_hash, u.role, u.tenant_id, COALESCE(t.name, '')::text AS tenant_name,
       COALESCE((SELECT array_agg(f.id) FROM farms f WHERE f.tenant_id = u.tenant_id), '{}')::bigint[] AS farm_ids
FROM users u
LEFT JOIN tenants t ON t.id = u.tenant_id
WHERE u.username = $1;

-- name: ListUsers :many
SELECT id, username, role, tenant_id, created_at FROM users
WHERE sqlc.narg(tenant_id)::bigint IS NULL OR tenant_id = sqlc.narg(tenant_id)
ORDER BY id;

-- name: CreateUser :one
INSERT INTO users (username, password_hash, role, tenant_id) VALUES ($1, $2, $3, $4)
RETURNING id, username, role, tenant_id, created_at;

-- name: UpsertUser :exec
INSERT INTO users (username, password_hash, role, tenant_id) VALUES ($1, $2, $3, $4)
ON CONFLICT (username) DO UPDATE
SET password_hash = excluded.password_hash, role = excluded.role, tenant_id = excluded.tenant_id;

-- name: SetUserPassword :execrows
UPDATE users SET password_hash = sqlc.arg(password_hash)
WHERE id = sqlc.arg(id) AND (sqlc.narg(tenant_id)::bigint IS NULL OR tenant_id = sqlc.narg(tenant_id));

-- name: DeleteUser :execrows
DELETE FROM users
WHERE id = sqlc.arg(id) AND (sqlc.narg(tenant_id)::bigint IS NULL OR tenant_id = sqlc.narg(tenant_id));

-- name: ListTenants :many
SELECT * FROM tenants ORDER BY id;

-- name: CreateTenant :one
INSERT INTO tenants (name) VALUES ($1) RETURNING *;
