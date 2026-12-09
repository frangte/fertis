-- name: InsertTelemetry :batchexec
INSERT INTO telemetry (ts, received_at, device_id, seq, pressure_bar, pressure2_bar, ec, ph, water_temp_c,
                       b8_relays, e8_relays, di, mode, state, job_id, replayed)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16)
ON CONFLICT DO NOTHING;

-- name: InsertEvent :batchexec
INSERT INTO events (ts, received_at, device_id, seq, type, job_id, replayed, payload)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
ON CONFLICT DO NOTHING;

-- name: TelemetryRaw :many
SELECT ts, seq, pressure_bar, pressure2_bar, ec, ph, water_temp_c, replayed, state, b8_relays, e8_relays
FROM telemetry
WHERE device_id = $1 AND ts >= sqlc.arg(from_ts) AND ts <= sqlc.arg(to_ts)
ORDER BY ts
LIMIT 20000;
