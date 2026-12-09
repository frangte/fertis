-- name: GetDevice :one
SELECT * FROM devices WHERE id = $1;

-- name: ListDevicesByClaim :many
SELECT * FROM devices WHERE claim_state = $1 ORDER BY first_seen;
