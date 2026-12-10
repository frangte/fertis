-- +goose Up
-- A tenant is a customer (nhà vườn) that owns farms; its users see only those farms.
CREATE TABLE tenants (
    id         BIGSERIAL PRIMARY KEY,
    name       TEXT        NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- NULL = not handed to a tenant yet (only superadmins see it).
ALTER TABLE farms ADD COLUMN tenant_id BIGINT REFERENCES tenants (id);
CREATE INDEX farms_tenant ON farms (tenant_id);

CREATE TABLE users (
    id            BIGSERIAL PRIMARY KEY,
    username      TEXT        NOT NULL UNIQUE,
    password_hash TEXT        NOT NULL, -- bcrypt
    role          TEXT        NOT NULL CHECK (role IN ('superadmin', 'admin', 'member')),
    tenant_id     BIGINT REFERENCES tenants (id) ON DELETE CASCADE,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK ((role = 'superadmin') = (tenant_id IS NULL))
);

-- +goose Down
DROP TABLE users;
ALTER TABLE farms DROP COLUMN tenant_id;
DROP TABLE tenants;
