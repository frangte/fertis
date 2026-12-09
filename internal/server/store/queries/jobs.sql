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
