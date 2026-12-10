-- name: FindOpenAlarm :one
SELECT * FROM alarms
WHERE device_id = $1 AND code = $2 AND job_id IS NOT DISTINCT FROM sqlc.narg(job_id)::text AND cleared_at IS NULL
ORDER BY id DESC
LIMIT 1;

-- name: InsertAlarm :one
INSERT INTO alarms (cluster_id, device_id, job_id, code, severity, source, latched, message)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
RETURNING *;

-- name: ClearAlarmsByCode :many
UPDATE alarms SET cleared_at = now()
WHERE device_id = $1 AND code = $2 AND cleared_at IS NULL
RETURNING *;

-- name: ClearLatchedAlarms :many
UPDATE alarms SET cleared_at = now()
WHERE device_id = $1 AND latched AND cleared_at IS NULL
RETURNING *;

-- name: AckAlarm :one
UPDATE alarms SET acked_at = now(), ack_note = sqlc.arg(ack_note)
WHERE alarms.id = sqlc.arg(id)
  AND (sqlc.narg(tenant_id)::bigint IS NULL OR alarms.cluster_id IN (SELECT c.id FROM clusters c JOIN farms f ON f.id = c.farm_id WHERE f.tenant_id = sqlc.narg(tenant_id)))
RETURNING *;

-- name: ListAlarms :many
SELECT * FROM alarms
WHERE (sqlc.narg(state)::text IS NULL
       OR (sqlc.narg(state)::text = 'open' AND (cleared_at IS NULL OR acked_at IS NULL))
       OR (sqlc.narg(state)::text = 'closed' AND cleared_at IS NOT NULL AND acked_at IS NOT NULL))
  AND (sqlc.narg(severity)::text IS NULL OR severity = sqlc.narg(severity)::text)
  AND (sqlc.narg(cluster_id)::bigint IS NULL OR cluster_id = sqlc.narg(cluster_id)::bigint)
  AND (sqlc.narg(tenant_id)::bigint IS NULL OR cluster_id IN (SELECT c.id FROM clusters c JOIN farms f ON f.id = c.farm_id WHERE f.tenant_id = sqlc.narg(tenant_id)))
ORDER BY raised_at DESC
LIMIT 500;

-- name: ListOpenAlarmsByCode :many
SELECT * FROM alarms WHERE code = $1 AND cleared_at IS NULL;
