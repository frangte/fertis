-- name: InsertCommand :one
INSERT INTO commands (cmd_id, device_id, type, payload, sent_at)
VALUES ($1, $2, $3, $4, $5)
RETURNING *;

-- name: AckCommand :one
UPDATE commands
SET ack_at = sqlc.arg(ack_at), ok = sqlc.arg(ok), reason = sqlc.arg(reason),
    rtt_ms = (EXTRACT(EPOCH FROM (sqlc.arg(ack_at)::timestamptz - sent_at)) * 1000)::int
WHERE cmd_id = sqlc.arg(cmd_id) AND device_id = sqlc.arg(device_id) AND ack_at IS NULL
RETURNING *;

-- name: ListCommandsByDevice :many
SELECT * FROM commands WHERE device_id = $1 ORDER BY sent_at DESC LIMIT $2;
