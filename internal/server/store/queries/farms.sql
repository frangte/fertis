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
    timezone             = COALESCE(sqlc.narg(timezone), timezone)
WHERE id = sqlc.arg(id)
RETURNING *;

-- name: SetFarmTelegramChat :one
UPDATE farms SET telegram_chat_id = $2 WHERE id = $1 RETURNING *;

-- name: GetAlarmTelegramTarget :one
SELECT f.telegram_chat_id, f.name AS farm_name, f.timezone, c.name AS cluster_name
FROM clusters c JOIN farms f ON f.id = c.farm_id
WHERE c.id = $1;
