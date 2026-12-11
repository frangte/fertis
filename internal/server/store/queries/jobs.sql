-- name: ListJobsForSync :many
SELECT j.id, j.start_at, j.state, g.no AS greenhouse_no, r.dosing_pair, r.pre_s, r.dose_s, r.flush_s,
       r.ec_min, r.ec_max, r.ph_min, r.ph_max, r.stop_on_ec
FROM jobs j
JOIN greenhouses g ON g.id = j.greenhouse_id
JOIN recipes r ON r.id = j.recipe_id
WHERE j.cluster_id = $1
  AND j.source = 'schedule'
  AND j.state IN ('planned', 'synced')
  AND j.start_at > now() - INTERVAL '5 minutes'
  AND j.start_at < now() + INTERVAL '48 hours'
ORDER BY j.start_at;

-- name: MarkJobsSynced :exec
UPDATE jobs SET state = 'synced', updated_at = now()
WHERE id = ANY(sqlc.arg(ids)::text[]) AND state = 'planned';

-- name: InsertJob :one
INSERT INTO jobs (id, schedule_id, cluster_id, greenhouse_id, recipe_id, start_at, planned_start_at, state, source)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
RETURNING *;

-- name: GetJobView :one
SELECT sqlc.embed(j), g.no AS greenhouse_no, c.farm_id, c.device_id
FROM jobs j
JOIN greenhouses g ON g.id = j.greenhouse_id
JOIN clusters c ON c.id = j.cluster_id
WHERE j.id = $1;

-- name: ListJobs :many
SELECT sqlc.embed(j), g.no AS greenhouse_no
FROM jobs j
JOIN greenhouses g ON g.id = j.greenhouse_id
WHERE (sqlc.narg(cluster_id)::bigint IS NULL OR j.cluster_id = sqlc.narg(cluster_id))
  AND (sqlc.narg(greenhouse_id)::bigint IS NULL OR j.greenhouse_id = sqlc.narg(greenhouse_id))
  AND (sqlc.narg(state)::text IS NULL OR j.state = sqlc.narg(state))
  AND (sqlc.narg(from_ts)::timestamptz IS NULL OR j.start_at >= sqlc.narg(from_ts))
  AND (sqlc.narg(to_ts)::timestamptz IS NULL OR j.start_at <= sqlc.narg(to_ts))
  AND (sqlc.narg(farm_id)::bigint IS NULL OR j.cluster_id IN (SELECT id FROM clusters WHERE farm_id = sqlc.narg(farm_id)))
  AND (sqlc.narg(tenant_id)::bigint IS NULL OR j.cluster_id IN (SELECT c.id FROM clusters c JOIN farms f ON f.id = c.farm_id WHERE f.tenant_id = sqlc.narg(tenant_id)))
ORDER BY j.start_at DESC
LIMIT sqlc.arg(lim);

-- name: ListFarmJobsForPlan :many
SELECT sqlc.embed(j), g.no AS greenhouse_no, r.pre_s, r.dose_s, r.flush_s
FROM jobs j
JOIN clusters c ON c.id = j.cluster_id
JOIN greenhouses g ON g.id = j.greenhouse_id
JOIN recipes r ON r.id = j.recipe_id
WHERE c.farm_id = sqlc.arg(farm_id)
  AND (j.state IN ('planned', 'synced', 'running') OR (j.start_at >= sqlc.arg(from_ts) AND j.start_at <= sqlc.arg(to_ts)));

-- name: UpsertScheduledJob :exec
INSERT INTO jobs (id, schedule_id, cluster_id, greenhouse_id, recipe_id, start_at, planned_start_at, state, source)
VALUES ($1, $2, $3, $4, $5, $6, $7, 'planned', 'schedule')
ON CONFLICT (id) DO UPDATE
SET schedule_id      = excluded.schedule_id,
    greenhouse_id    = excluded.greenhouse_id,
    recipe_id        = excluded.recipe_id,
    planned_start_at = excluded.planned_start_at,
    start_at         = excluded.start_at,
    state            = CASE WHEN jobs.start_at <> excluded.start_at OR jobs.recipe_id <> excluded.recipe_id
                                 OR jobs.greenhouse_id <> excluded.greenhouse_id
                            THEN 'planned' ELSE jobs.state END,
    updated_at       = now()
WHERE jobs.state IN ('planned', 'synced');

-- name: DeleteReplaceableJobs :exec
DELETE FROM jobs WHERE id = ANY(sqlc.arg(ids)::text[]) AND state IN ('planned', 'synced');

-- name: ResetJobsPlanned :exec
UPDATE jobs SET state = 'planned', updated_at = now()
WHERE id = ANY(sqlc.arg(ids)::text[]) AND state = 'synced';

-- name: BumpScheduleVersion :one
UPDATE clusters SET schedule_version = schedule_version + 1 WHERE id = $1 RETURNING schedule_version;

-- name: JobStep :one
UPDATE jobs
SET state      = CASE WHEN state IN ('planned', 'synced', 'missed') THEN 'running' ELSE state END,
    step       = CASE WHEN state IN ('planned', 'synced', 'missed', 'running') THEN sqlc.arg(step)::text ELSE step END,
    started_at = COALESCE(started_at, sqlc.arg(ts)::timestamptz),
    updated_at = now()
WHERE jobs.id = sqlc.arg(job_id)::text AND jobs.cluster_id = (SELECT c.id FROM clusters c WHERE c.device_id = sqlc.arg(device_id)::text)
RETURNING *;

-- name: JobDone :one
UPDATE jobs
SET state      = sqlc.arg(state)::text,
    ended_at   = sqlc.arg(ended_at)::timestamptz,
    fault_code = sqlc.arg(fault_code)::text,
    started_at = COALESCE(started_at, sqlc.narg(started_at)::timestamptz),
    updated_at = now()
WHERE jobs.id = sqlc.arg(job_id)::text AND jobs.cluster_id = (SELECT c.id FROM clusters c WHERE c.device_id = sqlc.arg(device_id)::text)
  AND state IN ('planned', 'synced', 'running', 'missed')
RETURNING *;

-- name: FailJob :one
UPDATE jobs SET state = 'failed', fault_code = $2, ended_at = now(), updated_at = now()
WHERE id = $1 AND state IN ('planned', 'synced')
RETURNING *;

-- name: MarkMissedJobs :many
UPDATE jobs SET state = 'missed', updated_at = now()
WHERE state IN ('planned', 'synced') AND start_at < sqlc.arg(cutoff)
RETURNING *;

-- name: ListJobEvents :many
SELECT ts, received_at, seq, type, replayed, payload FROM events WHERE job_id = $1 ORDER BY ts, seq;
