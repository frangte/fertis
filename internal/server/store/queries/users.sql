-- name: GetPrincipal :one
-- The logged-in user plus its farm (NULL for superadmins, who see every farm).
SELECT u.id, u.username, u.password_hash, u.role, u.farm_id, COALESCE(f.name, '')::text AS farm_name, u.telegram_chat_id
FROM users u
LEFT JOIN farms f ON f.id = u.farm_id
WHERE u.username = $1;

-- name: ListUsers :many
SELECT id, username, role, farm_id, created_at FROM users
WHERE sqlc.narg(farm_id)::bigint IS NULL OR farm_id = sqlc.narg(farm_id)
ORDER BY id;

-- name: CreateUser :one
INSERT INTO users (username, password_hash, role, farm_id) VALUES ($1, $2, $3, $4)
RETURNING id, username, role, farm_id, created_at;

-- name: UpsertUser :exec
INSERT INTO users (username, password_hash, role, farm_id) VALUES ($1, $2, $3, $4)
ON CONFLICT (username) DO UPDATE
SET password_hash = excluded.password_hash, role = excluded.role, farm_id = excluded.farm_id;

-- name: SetUserPassword :execrows
UPDATE users SET password_hash = sqlc.arg(password_hash)
WHERE id = sqlc.arg(id) AND (sqlc.narg(farm_id)::bigint IS NULL OR farm_id = sqlc.narg(farm_id));

-- name: DeleteUser :execrows
DELETE FROM users
WHERE id = sqlc.arg(id) AND (sqlc.narg(farm_id)::bigint IS NULL OR farm_id = sqlc.narg(farm_id));

-- name: SetUserTelegram :one
-- chat_id NULL unlinks.
UPDATE users SET telegram_chat_id = sqlc.narg(chat_id) WHERE id = sqlc.arg(id) RETURNING username;
