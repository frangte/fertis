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

-- name: ListAlarmTelegramChats :many
-- Who gets a cluster's alarms on Telegram: its farm's linked users and every linked superadmin.
SELECT u.telegram_chat_id::bigint AS chat_id, f.name AS farm_name, f.timezone, c.name AS cluster_name
FROM clusters c
JOIN farms f ON f.id = c.farm_id
JOIN users u ON (u.farm_id = c.farm_id OR u.role = 'superadmin') AND u.telegram_chat_id IS NOT NULL
WHERE c.id = $1;
