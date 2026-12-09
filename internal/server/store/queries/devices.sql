-- name: GetDevice :one
SELECT * FROM devices WHERE id = $1;

-- name: ListDevices :many
SELECT * FROM devices ORDER BY first_seen;

-- name: ListDevicesByClaim :many
SELECT * FROM devices WHERE claim_state = $1 ORDER BY first_seen;

-- name: UpsertDeviceHello :one
INSERT INTO devices (id, model, fw_version, greenhouses, mqtt_password_hash)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (id) DO UPDATE
SET model = excluded.model, fw_version = excluded.fw_version,
    greenhouses = excluded.greenhouses, mqtt_password_hash = excluded.mqtt_password_hash
RETURNING *;

-- name: UpdateDeviceStatus :one
UPDATE devices
SET online = $2, last_seen = now(), fw_version = COALESCE(NULLIF(sqlc.arg(fw_version)::text, ''), fw_version)
WHERE id = $1
RETURNING *;

-- name: TouchDevices :exec
UPDATE devices SET last_seen = now() WHERE id = ANY(sqlc.arg(ids)::text[]);

-- name: SetDeviceClaim :exec
UPDATE devices SET claim_state = $2 WHERE id = $1;

-- name: ListDevicesWithCluster :many
SELECT d.id, d.claim_state, d.fw_version, d.online, d.last_seen,
       c.id AS cluster_id, c.farm_id AS farm_id,
       c.config_version AS cluster_config_version, c.schedule_version AS cluster_schedule_version
FROM devices d
LEFT JOIN clusters c ON c.device_id = d.id;
