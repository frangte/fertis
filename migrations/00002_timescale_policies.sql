-- Continuous aggregates cannot be created inside a transaction.
-- +goose NO TRANSACTION
-- +goose Up
SELECT add_retention_policy('telemetry', INTERVAL '90 days', if_not_exists => true);

CREATE MATERIALIZED VIEW telemetry_1m WITH (timescaledb.continuous) AS
SELECT device_id,
       time_bucket(INTERVAL '1 minute', ts) AS bucket,
       avg(pressure_bar)                    AS pressure_bar,
       max(pressure_bar)                    AS pressure_max,
       avg(pressure2_bar)                   AS pressure2_bar,
       avg(ec)                              AS ec,
       avg(ph)                              AS ph,
       avg(water_temp_c)                    AS water_temp_c,
       count(*)                             AS samples
FROM telemetry
GROUP BY device_id, bucket
WITH NO DATA;

-- start_offset covers late (replayed) data from multi-day outages.
SELECT add_continuous_aggregate_policy('telemetry_1m',
    start_offset => INTERVAL '3 days', end_offset => INTERVAL '1 minute',
    schedule_interval => INTERVAL '1 minute', if_not_exists => true);
SELECT add_retention_policy('telemetry_1m', INTERVAL '2 years', if_not_exists => true);

-- +goose Down
DROP MATERIALIZED VIEW IF EXISTS telemetry_1m;
SELECT remove_retention_policy('telemetry', if_exists => true);
