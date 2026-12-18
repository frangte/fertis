-- +goose Up
-- dosing_pair 0 = plain water: no pair opens, pre_s is the watering time.
ALTER TABLE recipes DROP CONSTRAINT recipes_dosing_pair_check;
ALTER TABLE recipes DROP CONSTRAINT recipes_dose_s_check;
ALTER TABLE recipes ADD CONSTRAINT recipes_dosing_pair_check CHECK (dosing_pair BETWEEN 0 AND 5);
ALTER TABLE recipes ADD CONSTRAINT recipes_dose_s_check CHECK (dose_s >= 0);
ALTER TABLE recipes ADD CONSTRAINT recipes_plain_water_check CHECK ((dosing_pair = 0) = (dose_s = 0));

-- +goose Down
-- Fails while plain-water recipes exist: delete them by hand first.
ALTER TABLE recipes DROP CONSTRAINT recipes_plain_water_check;
ALTER TABLE recipes DROP CONSTRAINT recipes_dose_s_check;
ALTER TABLE recipes DROP CONSTRAINT recipes_dosing_pair_check;
ALTER TABLE recipes ADD CONSTRAINT recipes_dosing_pair_check CHECK (dosing_pair BETWEEN 1 AND 5);
ALTER TABLE recipes ADD CONSTRAINT recipes_dose_s_check CHECK (dose_s > 0);
