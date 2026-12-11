-- +goose Up
-- 00004, not 00003: 00003 is taken by the tenants/users work in progress on main.
ALTER TABLE farms DROP COLUMN max_concurrent_pumps;

-- +goose Down
ALTER TABLE farms ADD COLUMN max_concurrent_pumps INT NOT NULL DEFAULT 2 CHECK (max_concurrent_pumps >= 1);
