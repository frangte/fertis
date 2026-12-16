-- name: CreateCluster :one
INSERT INTO clusters (farm_id, device_id, name, config_version, config, schedule_version)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING *;

-- name: GetCluster :one
SELECT * FROM clusters WHERE id = $1;

-- name: GetClusterForUpdate :one
SELECT * FROM clusters WHERE id = $1 FOR UPDATE;

-- name: GetClusterByDevice :one
SELECT * FROM clusters WHERE device_id = $1;

-- name: ListClustersByFarm :many
SELECT * FROM clusters WHERE farm_id = $1 ORDER BY id;

-- name: SetClusterLabel :one
UPDATE clusters SET label_id = $2 WHERE id = $1 RETURNING *;

-- name: UpdateClusterConfig :one
UPDATE clusters SET name = $2, config = $3, config_version = $4
WHERE id = $1
RETURNING *;

-- name: CreateGreenhouse :one
INSERT INTO greenhouses (cluster_id, no, name, enabled)
VALUES ($1, $2, $3, $4)
RETURNING *;

-- name: ListGreenhousesByCluster :many
SELECT * FROM greenhouses WHERE cluster_id = $1 ORDER BY no;

-- name: ListGreenhousesByFarm :many
SELECT g.* FROM greenhouses g
JOIN clusters c ON c.id = g.cluster_id
WHERE c.farm_id = $1
ORDER BY g.cluster_id, g.no;

-- name: UpdateGreenhouse :exec
UPDATE greenhouses SET name = $3, enabled = $4 WHERE cluster_id = $1 AND no = $2;

-- name: CountOpenAlarmsByFarm :many
SELECT a.cluster_id, count(*)::int AS n
FROM alarms a
JOIN clusters c ON c.id = a.cluster_id
WHERE c.farm_id = $1 AND (a.cleared_at IS NULL OR a.acked_at IS NULL)
GROUP BY a.cluster_id;

-- name: CountOpenAlarmsByCluster :one
SELECT count(*)::int FROM alarms
WHERE cluster_id = $1 AND (cleared_at IS NULL OR acked_at IS NULL);

-- name: BumpConfigForRecipe :many
-- Clusters whose circulation runs this recipe must get it again (set_config).
UPDATE clusters SET config_version = config_version + 1
WHERE (config -> 'circulation' ->> 'enabled') = 'true'
  AND (config -> 'circulation' ->> 'recipe_id')::bigint = sqlc.arg(recipe_id)::bigint
RETURNING device_id, config_version;

-- name: RecipeInCirculation :one
SELECT EXISTS (SELECT 1 FROM clusters WHERE (config -> 'circulation' ->> 'enabled') = 'true'
  AND (config -> 'circulation' ->> 'recipe_id')::bigint = sqlc.arg(recipe_id)::bigint);
