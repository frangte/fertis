-- name: ListSchedules :many
SELECT s.* FROM schedules s
JOIN clusters c ON c.id = s.cluster_id
WHERE (sqlc.narg(cluster_id)::bigint IS NULL OR s.cluster_id = sqlc.narg(cluster_id))
  AND (sqlc.narg(farm_id)::bigint IS NULL OR c.farm_id = sqlc.narg(farm_id))
  AND (sqlc.narg(scope_farm_id)::bigint IS NULL OR c.farm_id = sqlc.narg(scope_farm_id))
ORDER BY s.cluster_id, s.start_time, s.id;

-- name: GetSchedule :one
SELECT * FROM schedules WHERE id = $1;

-- name: CreateSchedule :one
INSERT INTO schedules (cluster_id, greenhouse_id, recipe_id, start_time, end_time, runs, days_of_week, valid_from, valid_to, enabled)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
RETURNING *;

-- name: UpdateSchedule :one
UPDATE schedules
SET cluster_id = $2, greenhouse_id = $3, recipe_id = $4, start_time = $5, end_time = $6, runs = $7,
    days_of_week = $8, valid_from = $9, valid_to = $10, enabled = $11
WHERE id = $1
RETURNING *;

-- name: DeleteSchedule :execrows
DELETE FROM schedules WHERE id = $1;

-- name: ListPlanSchedules :many
-- One row per (schedule, greenhouse): greenhouse_id NULL expands to every enabled greenhouse.
SELECT s.id, s.cluster_id, g.id AS greenhouse_id, g.no AS greenhouse_no, s.recipe_id, s.start_time, s.end_time, s.runs,
       s.days_of_week, s.valid_from, s.valid_to, r.pre_s, r.dose_s, r.flush_s
FROM schedules s
JOIN clusters c ON c.id = s.cluster_id
JOIN greenhouses g ON g.cluster_id = s.cluster_id AND (s.greenhouse_id IS NULL OR g.id = s.greenhouse_id)
JOIN recipes r ON r.id = s.recipe_id
WHERE c.farm_id = $1 AND s.enabled AND g.enabled;

-- name: GetGreenhouse :one
SELECT * FROM greenhouses WHERE id = $1;

-- name: GetGreenhouseByNo :one
SELECT * FROM greenhouses WHERE cluster_id = $1 AND no = $2;
