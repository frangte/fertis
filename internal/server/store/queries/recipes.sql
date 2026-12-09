-- name: ListRecipes :many
SELECT * FROM recipes WHERE (sqlc.narg(farm_id)::bigint IS NULL OR farm_id = sqlc.narg(farm_id)) ORDER BY id;

-- name: GetRecipe :one
SELECT * FROM recipes WHERE id = $1;

-- name: CreateRecipe :one
INSERT INTO recipes (farm_id, name, dosing_pair, pre_s, dose_s, flush_s, ec_min, ec_max, ph_min, ph_max, stop_on_ec)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
RETURNING *;

-- name: UpdateRecipe :one
UPDATE recipes
SET name = $2, dosing_pair = $3, pre_s = $4, dose_s = $5, flush_s = $6,
    ec_min = $7, ec_max = $8, ph_min = $9, ph_max = $10, stop_on_ec = $11
WHERE id = $1
RETURNING *;

-- name: DeleteRecipe :execrows
DELETE FROM recipes WHERE id = $1;
