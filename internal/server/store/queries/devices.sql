-- name: GetDevice :one
SELECT * FROM devices WHERE id = $1;

-- name: ListDeviceRows :many
SELECT d.id, d.claim_state, d.model, d.fw_version, d.greenhouses, d.first_seen, d.last_seen, d.online,
       d.product_id, p.name AS product_name, c.id AS cluster_id, c.name AS cluster_name,
       c.farm_id AS farm_id, f.name AS farm_name
FROM devices d
LEFT JOIN products p ON p.id = d.product_id
LEFT JOIN clusters c ON c.device_id = d.id
LEFT JOIN farms f ON f.id = c.farm_id
ORDER BY d.first_seen;

-- name: RegisterDevice :one
-- Pre-registration before shipping; also claims a device still pending from a hello before pre-registration existed.
INSERT INTO devices (id, product_id, greenhouses, claim_state)
VALUES ($1, $2, $3, 'assigned')
ON CONFLICT (id) DO UPDATE
SET product_id = excluded.product_id, greenhouses = excluded.greenhouses, claim_state = 'assigned'
WHERE devices.claim_state = 'pending'
RETURNING *;

-- name: HelloDevice :one
-- Only registered devices: no row means the id was never registered.
UPDATE devices SET model = $2, fw_version = $3, mqtt_password_hash = $4
WHERE id = $1
RETURNING *;

-- name: UpdateDeviceStatus :one
UPDATE devices
SET online = $2, last_seen = now(), fw_version = COALESCE(NULLIF(sqlc.arg(fw_version)::text, ''), fw_version)
WHERE id = $1
RETURNING *;

-- name: TouchDevices :exec
UPDATE devices SET last_seen = now() WHERE id = ANY(sqlc.arg(ids)::text[]);

-- name: ListDevicesWithCluster :many
SELECT d.id, d.claim_state, d.fw_version, d.online, d.last_seen,
       c.id AS cluster_id, c.farm_id AS farm_id,
       c.config_version AS cluster_config_version, c.schedule_version AS cluster_schedule_version
FROM devices d
LEFT JOIN clusters c ON c.device_id = d.id;
