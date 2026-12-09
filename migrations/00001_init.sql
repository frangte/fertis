-- +goose Up
CREATE EXTENSION IF NOT EXISTS timescaledb;

CREATE TABLE farms (
    id                   BIGSERIAL PRIMARY KEY,
    name                 TEXT        NOT NULL,
    address              TEXT        NOT NULL DEFAULT '',
    max_concurrent_pumps INT         NOT NULL DEFAULT 2 CHECK (max_concurrent_pumps >= 1),
    timezone             TEXT        NOT NULL DEFAULT 'Asia/Ho_Chi_Minh',
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE devices (
    id                 TEXT PRIMARY KEY,
    claim_state        TEXT        NOT NULL DEFAULT 'pending' CHECK (claim_state IN ('pending', 'assigned')),
    model              TEXT        NOT NULL DEFAULT '',
    fw_version         TEXT        NOT NULL DEFAULT '',
    greenhouses        SMALLINT    NOT NULL DEFAULT 5 CHECK (greenhouses BETWEEN 1 AND 5),
    mqtt_password_hash TEXT        NOT NULL DEFAULT '',
    first_seen         TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen          TIMESTAMPTZ,
    online             BOOLEAN     NOT NULL DEFAULT false
);

CREATE TABLE clusters (
    id               BIGSERIAL PRIMARY KEY,
    farm_id          BIGINT      NOT NULL REFERENCES farms (id) ON DELETE CASCADE,
    device_id        TEXT        NOT NULL UNIQUE REFERENCES devices (id),
    name             TEXT        NOT NULL,
    config_version   BIGINT      NOT NULL DEFAULT 0,
    config           JSONB       NOT NULL DEFAULT '{}',
    schedule_version BIGINT      NOT NULL DEFAULT 0,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX clusters_farm ON clusters (farm_id);

CREATE TABLE greenhouses (
    id         BIGSERIAL PRIMARY KEY,
    cluster_id BIGINT   NOT NULL REFERENCES clusters (id) ON DELETE CASCADE,
    no         SMALLINT NOT NULL CHECK (no BETWEEN 1 AND 5),
    name       TEXT     NOT NULL,
    enabled    BOOLEAN  NOT NULL DEFAULT true,
    UNIQUE (cluster_id, no)
);

CREATE TABLE recipes (
    id          BIGSERIAL PRIMARY KEY,
    farm_id     BIGINT           NOT NULL REFERENCES farms (id) ON DELETE CASCADE,
    name        TEXT             NOT NULL,
    dosing_pair SMALLINT         NOT NULL CHECK (dosing_pair BETWEEN 1 AND 5),
    pre_s       INT              NOT NULL CHECK (pre_s >= 0),
    dose_s      INT              NOT NULL CHECK (dose_s > 0),
    flush_s     INT              NOT NULL CHECK (flush_s >= 0),
    ec_min      DOUBLE PRECISION,
    ec_max      DOUBLE PRECISION,
    ph_min      DOUBLE PRECISION,
    ph_max      DOUBLE PRECISION,
    stop_on_ec  BOOLEAN          NOT NULL DEFAULT false,
    created_at  TIMESTAMPTZ      NOT NULL DEFAULT now()
);
CREATE INDEX recipes_farm ON recipes (farm_id);

CREATE TABLE schedules (
    id            BIGSERIAL PRIMARY KEY,
    cluster_id    BIGINT      NOT NULL REFERENCES clusters (id) ON DELETE CASCADE,
    greenhouse_id BIGINT      NOT NULL REFERENCES greenhouses (id) ON DELETE CASCADE,
    recipe_id     BIGINT      NOT NULL REFERENCES recipes (id),
    start_time    TIME        NOT NULL, -- local time in the farm's timezone
    days_of_week  SMALLINT[]  NOT NULL DEFAULT '{1,2,3,4,5,6,7}', -- ISO: 1 = Monday .. 7 = Sunday
    valid_from    DATE,
    valid_to      DATE,
    enabled       BOOLEAN     NOT NULL DEFAULT true,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX schedules_cluster ON schedules (cluster_id);

CREATE TABLE jobs (
    id               TEXT PRIMARY KEY, -- j-YYYYMMDD-HHMM-cNN-gN[-suffix]
    schedule_id      BIGINT REFERENCES schedules (id) ON DELETE SET NULL,
    cluster_id       BIGINT      NOT NULL REFERENCES clusters (id) ON DELETE CASCADE,
    greenhouse_id    BIGINT      NOT NULL REFERENCES greenhouses (id),
    recipe_id        BIGINT      NOT NULL REFERENCES recipes (id),
    start_at         TIMESTAMPTZ NOT NULL, -- after pump-limit shifting
    planned_start_at TIMESTAMPTZ NOT NULL, -- original time from the schedule
    state            TEXT        NOT NULL DEFAULT 'planned'
        CHECK (state IN ('planned', 'synced', 'running', 'done', 'failed', 'missed', 'interrupted', 'cancelled')),
    step             TEXT        NOT NULL DEFAULT '',
    started_at       TIMESTAMPTZ,
    ended_at         TIMESTAMPTZ,
    fault_code       TEXT        NOT NULL DEFAULT '',
    source           TEXT        NOT NULL CHECK (source IN ('manual', 'schedule')),
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX jobs_cluster_start ON jobs (cluster_id, start_at);
CREATE INDEX jobs_state_start ON jobs (state, start_at);

CREATE TABLE telemetry (
    ts            TIMESTAMPTZ NOT NULL, -- device clock
    received_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    device_id     TEXT        NOT NULL,
    seq           BIGINT      NOT NULL,
    pressure_bar  DOUBLE PRECISION,
    pressure2_bar DOUBLE PRECISION,
    ec            DOUBLE PRECISION,
    ph            DOUBLE PRECISION,
    water_temp_c  DOUBLE PRECISION,
    b8_relays     TEXT        NOT NULL,
    e8_relays     TEXT        NOT NULL,
    di            TEXT        NOT NULL,
    mode          TEXT        NOT NULL DEFAULT '',
    state         TEXT        NOT NULL,
    job_id        TEXT,
    replayed      BOOLEAN     NOT NULL DEFAULT false
);
SELECT create_hypertable('telemetry', 'ts', chunk_time_interval => INTERVAL '1 day');
-- TimescaleDB requires the time column in unique indexes; replays keep the original ts.
CREATE UNIQUE INDEX telemetry_dedupe ON telemetry (device_id, seq, ts);
CREATE INDEX telemetry_device_ts ON telemetry (device_id, ts DESC);
CREATE INDEX telemetry_job ON telemetry (job_id, ts) WHERE job_id IS NOT NULL;

CREATE TABLE events (
    id          BIGSERIAL PRIMARY KEY,
    ts          TIMESTAMPTZ NOT NULL,
    received_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    device_id   TEXT        NOT NULL,
    seq         BIGINT      NOT NULL,
    type        TEXT        NOT NULL,
    job_id      TEXT,
    replayed    BOOLEAN     NOT NULL DEFAULT false,
    payload     JSONB       NOT NULL,
    UNIQUE (device_id, seq, ts)
);
CREATE INDEX events_device_ts ON events (device_id, ts DESC);
CREATE INDEX events_job ON events (job_id, ts) WHERE job_id IS NOT NULL;

CREATE TABLE alarms (
    id         BIGSERIAL PRIMARY KEY,
    cluster_id BIGINT REFERENCES clusters (id) ON DELETE CASCADE,
    device_id  TEXT        NOT NULL,
    job_id     TEXT,
    code       TEXT        NOT NULL,
    severity   TEXT        NOT NULL CHECK (severity IN ('critical', 'high', 'medium', 'low')),
    source     TEXT        NOT NULL CHECK (source IN ('device', 'server')),
    latched    BOOLEAN     NOT NULL DEFAULT false,
    message    TEXT        NOT NULL DEFAULT '',
    raised_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    cleared_at TIMESTAMPTZ,
    acked_at   TIMESTAMPTZ,
    ack_note   TEXT        NOT NULL DEFAULT ''
);
CREATE INDEX alarms_cluster_raised ON alarms (cluster_id, raised_at DESC);
CREATE INDEX alarms_open ON alarms (device_id, code) WHERE cleared_at IS NULL;

CREATE TABLE commands (
    cmd_id    TEXT PRIMARY KEY,
    device_id TEXT        NOT NULL REFERENCES devices (id) ON DELETE CASCADE,
    type      TEXT        NOT NULL,
    payload   JSONB       NOT NULL,
    sent_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    ack_at    TIMESTAMPTZ,
    ok        BOOLEAN,
    reason    TEXT        NOT NULL DEFAULT '',
    rtt_ms    INT
);
CREATE INDEX commands_device_sent ON commands (device_id, sent_at DESC);

-- +goose Down
DROP TABLE commands;
DROP TABLE alarms;
DROP TABLE events;
DROP TABLE telemetry;
DROP TABLE jobs;
DROP TABLE schedules;
DROP TABLE recipes;
DROP TABLE greenhouses;
DROP TABLE clusters;
DROP TABLE devices;
DROP TABLE farms;
