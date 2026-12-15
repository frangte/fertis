-- make seed: one sample farm, four sample recipes and one sample product (idempotent).
-- Devices are not seeded: register sim-001.. on the Thiết bị page before `make sims`.
INSERT INTO farms (name, address)
SELECT 'Trang trại mẫu', 'Đức Trọng, Lâm Đồng'
WHERE NOT EXISTS (SELECT 1 FROM farms WHERE name = 'Trang trại mẫu');

INSERT INTO recipes (farm_id, name, dosing_pair, pre_s, dose_s, flush_s, ec_min, ec_max, ph_min, ph_max, stop_on_ec)
SELECT f.id, r.name, r.pair, r.pre_s, r.dose_s, r.flush_s, r.ec_min, r.ec_max, r.ph_min, r.ph_max, r.stop_on_ec
FROM farms f
CROSS JOIN (VALUES
    ('Rau lá – sinh trưởng',  1, 60, 300, 120, 1.2, 2.2, 5.5, 6.8, false),
    ('Cà chua – ra hoa',      2, 60, 420, 120, 1.8, 3.0, 5.5, 6.5, true),
    ('Thử nhanh (demo)',      3,  5,  40,  15, 0.4, 3.5, 4.5, 7.5, false),
    -- pair 5 lands near EC 2.4 / pH 6.0 in the sim, inside the range ~10 s into dosing (t_ec_s is 15 s)
    ('Dưa lưới – nuôi trái',  5, 60, 240,  60, 1.8, 2.8, 5.5, 6.5, true)
) AS r(name, pair, pre_s, dose_s, flush_s, ec_min, ec_max, ph_min, ph_max, stop_on_ec)
WHERE f.name = 'Trang trại mẫu'
  AND NOT EXISTS (SELECT 1 FROM recipes x WHERE x.farm_id = f.id AND x.name = r.name);

INSERT INTO products (code, name, description, fw_version, components)
VALUES ('FERTI-B8E8-V3', 'Ferti Doser B8+E8 v3', 'Bộ châm phân 5 nhà màng', '0.1.0',
        '[{"name":"Bo B8 (8 rơ-le)","qty":1},{"name":"Bo E8 (mở rộng)","qty":1},{"name":"Cảm biến EC","qty":1},{"name":"Cảm biến pH","qty":1},{"name":"Cảm biến áp suất","qty":2}]')
ON CONFLICT (code) DO NOTHING;
