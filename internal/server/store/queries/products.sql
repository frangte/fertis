-- name: ListProducts :many
SELECT p.*, f.filename AS firmware_filename, f.sha256 AS firmware_sha256, f.size AS firmware_size,
       f.uploaded_at AS firmware_uploaded_at
FROM products p
LEFT JOIN product_firmware f ON f.product_id = p.id
ORDER BY p.id;

-- name: CreateProduct :one
INSERT INTO products (code, name, description, fw_version, components)
VALUES ($1, $2, $3, $4, $5)
RETURNING *;

-- name: UpdateProduct :one
UPDATE products
SET code        = COALESCE(sqlc.narg(code), code),
    name        = COALESCE(sqlc.narg(name), name),
    description = COALESCE(sqlc.narg(description), description),
    fw_version  = COALESCE(sqlc.narg(fw_version), fw_version),
    components  = COALESCE(sqlc.narg(components), components)
WHERE id = sqlc.arg(id)
RETURNING *;

-- name: DeleteProduct :execrows
DELETE FROM products WHERE id = $1;

-- name: UpsertFirmware :exec
INSERT INTO product_firmware (product_id, filename, sha256, size, data)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (product_id) DO UPDATE
SET filename = excluded.filename, sha256 = excluded.sha256, size = excluded.size,
    data = excluded.data, uploaded_at = now();

-- name: GetFirmware :one
SELECT * FROM product_firmware WHERE product_id = $1;
