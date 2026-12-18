-- +goose Up
-- Alarms go to one shared Ferti Telegram bot (token in env); each farm sets where they land.
ALTER TABLE farms ADD COLUMN telegram_chat_id TEXT NOT NULL DEFAULT '';

-- A schedule may repeat: `runs` starts spread evenly from start_time to end_time, both included
-- (06:00–16:00, 5 runs → 06:00 08:30 11:00 13:30 16:00). greenhouse_id NULL = every enabled
-- greenhouse of the cluster; they share the pump, so the planner runs them back to back.
ALTER TABLE schedules ALTER COLUMN greenhouse_id DROP NOT NULL;
ALTER TABLE schedules ADD COLUMN end_time TIME;
ALTER TABLE schedules ADD COLUMN runs SMALLINT NOT NULL DEFAULT 1 CHECK (runs BETWEEN 1 AND 24);
ALTER TABLE schedules ADD CONSTRAINT schedules_repeat_check
    CHECK (runs = 1 OR (end_time IS NOT NULL AND end_time > start_time));

-- Repeats are schedules now and device-side circulation leaves the UI: switch off the ones
-- that run, and bump config_version so each device gets set_config on its next status.
UPDATE clusters
SET config = jsonb_set(config, '{circulation,enabled}', 'false'), config_version = config_version + 1
WHERE config -> 'circulation' ->> 'enabled' = 'true';

-- +goose Down
-- Lossy: "all greenhouses" schedules cannot be mapped back to one greenhouse.
DELETE FROM schedules WHERE greenhouse_id IS NULL;
ALTER TABLE schedules DROP CONSTRAINT schedules_repeat_check;
ALTER TABLE schedules DROP COLUMN runs;
ALTER TABLE schedules DROP COLUMN end_time;
ALTER TABLE schedules ALTER COLUMN greenhouse_id SET NOT NULL;
ALTER TABLE farms DROP COLUMN telegram_chat_id;
