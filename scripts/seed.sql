-- make seed: one sample farm and three sample recipes (idempotent by name).
INSERT INTO farms (name, address, max_concurrent_pumps)
SELECT 'Trang trại mẫu', 'Đức Trọng, Lâm Đồng', 2
WHERE NOT EXISTS (SELECT 1 FROM farms WHERE name = 'Trang trại mẫu');

INSERT INTO recipes (farm_id, name, dosing_pair, pre_s, dose_s, flush_s, ec_min, ec_max, ph_min, ph_max, stop_on_ec)
SELECT f.id, r.name, r.pair, r.pre_s, r.dose_s, r.flush_s, r.ec_min, r.ec_max, r.ph_min, r.ph_max, r.stop_on_ec
FROM farms f
CROSS JOIN (VALUES
    ('Rau lá – sinh trưởng',  1, 60, 300, 120, 1.2, 2.2, 5.5, 6.8, false),
    ('Cà chua – ra hoa',      2, 60, 420, 120, 1.8, 3.0, 5.5, 6.5, true),
    ('Thử nhanh (demo)',      3,  5,  40,  15, 0.4, 3.5, 4.5, 7.5, false)
) AS r(name, pair, pre_s, dose_s, flush_s, ec_min, ec_max, ph_min, ph_max, stop_on_ec)
WHERE f.name = 'Trang trại mẫu'
  AND NOT EXISTS (SELECT 1 FROM recipes x WHERE x.farm_id = f.id AND x.name = r.name);
