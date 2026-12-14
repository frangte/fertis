-- name: ListLabelsByFarm :many
SELECT * FROM labels WHERE farm_id = $1 ORDER BY name;

-- name: GetLabel :one
SELECT * FROM labels WHERE id = $1;

-- name: CreateLabel :one
INSERT INTO labels (farm_id, name) VALUES ($1, $2) RETURNING *;

-- name: RenameLabel :one
UPDATE labels SET name = $2 WHERE id = $1 RETURNING *;

-- name: DeleteLabel :exec
DELETE FROM labels WHERE id = $1;
