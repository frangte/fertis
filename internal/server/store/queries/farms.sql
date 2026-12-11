-- name: ListFarms :many
SELECT * FROM farms ORDER BY id;

-- name: GetFarm :one
SELECT * FROM farms WHERE id = $1;

-- name: CreateFarm :one
INSERT INTO farms (name, address, timezone)
VALUES ($1, $2, $3)
RETURNING *;

-- name: UpdateFarm :one
UPDATE farms
SET name                 = COALESCE(sqlc.narg(name), name),
    address              = COALESCE(sqlc.narg(address), address),
    timezone             = COALESCE(sqlc.narg(timezone), timezone),
    tenant_id            = COALESCE(sqlc.narg(tenant_id), tenant_id)
WHERE id = sqlc.arg(id)
RETURNING *;
