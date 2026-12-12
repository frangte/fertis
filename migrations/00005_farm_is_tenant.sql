-- +goose Up
-- A farm (trang trại) is now the tenant: users belong to one farm, the tenants table goes away.
ALTER TABLE users ADD COLUMN farm_id BIGINT REFERENCES farms (id) ON DELETE CASCADE;
UPDATE users u SET farm_id = (SELECT min(f.id) FROM farms f WHERE f.tenant_id = u.tenant_id)
WHERE u.tenant_id IS NOT NULL;
DELETE FROM users WHERE role <> 'superadmin' AND farm_id IS NULL;
ALTER TABLE users DROP CONSTRAINT users_check;
ALTER TABLE users ADD CONSTRAINT users_farm_check CHECK ((role = 'superadmin') = (farm_id IS NULL));
ALTER TABLE users DROP COLUMN tenant_id;
ALTER TABLE farms DROP COLUMN tenant_id;
DROP TABLE tenants;

-- Labels group the clusters of one farm (e.g. "Khu A").
CREATE TABLE labels (
    id      BIGSERIAL PRIMARY KEY,
    farm_id BIGINT NOT NULL REFERENCES farms (id) ON DELETE CASCADE,
    name    TEXT   NOT NULL,
    UNIQUE (farm_id, name)
);
ALTER TABLE clusters ADD COLUMN label_id BIGINT REFERENCES labels (id) ON DELETE SET NULL;

-- The smartfarm kits Ferti sells.
CREATE TABLE products (
    id          BIGSERIAL PRIMARY KEY,
    code        TEXT        NOT NULL UNIQUE,
    name        TEXT        NOT NULL,
    description TEXT        NOT NULL DEFAULT '',
    fw_version  TEXT        NOT NULL DEFAULT '',
    components  JSONB       NOT NULL DEFAULT '[]', -- [{name, qty}]
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Current firmware file of a product; its own table so listing products never reads the binary.
CREATE TABLE product_firmware (
    product_id  BIGINT PRIMARY KEY REFERENCES products (id) ON DELETE CASCADE,
    filename    TEXT        NOT NULL,
    sha256      TEXT        NOT NULL,
    size        INT         NOT NULL,
    data        BYTEA       NOT NULL,
    uploaded_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- NULL only for devices that said hello before pre-registration existed.
ALTER TABLE devices ADD COLUMN product_id BIGINT REFERENCES products (id);

-- +goose Down
ALTER TABLE devices DROP COLUMN product_id;
DROP TABLE product_firmware;
DROP TABLE products;
ALTER TABLE clusters DROP COLUMN label_id;
DROP TABLE labels;

CREATE TABLE tenants (
    id         BIGSERIAL PRIMARY KEY,
    name       TEXT        NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE farms ADD COLUMN tenant_id BIGINT REFERENCES tenants (id);
ALTER TABLE users ADD COLUMN tenant_id BIGINT REFERENCES tenants (id) ON DELETE CASCADE;
-- Lossy: farm accounts are dropped; superadmins survive.
DELETE FROM users WHERE role <> 'superadmin';
ALTER TABLE users DROP CONSTRAINT users_farm_check;
ALTER TABLE users DROP COLUMN farm_id;
ALTER TABLE users ADD CONSTRAINT users_check CHECK ((role = 'superadmin') = (tenant_id IS NULL));
