-- name: CreateShape :one
INSERT INTO shapes (name, stones)
VALUES (?, ?)
RETURNING *;

-- name: GetShape :one
SELECT * FROM shapes WHERE id = ? LIMIT 1;

-- name: ListShapes :many
SELECT id, name, created_at, updated_at
FROM shapes
ORDER BY created_at DESC;

-- name: RenameShape :one
UPDATE shapes
SET name = ?, updated_at = datetime('now')
WHERE id = ?
RETURNING *;

-- name: DeleteShape :execrows
DELETE FROM shapes WHERE id = ?;
