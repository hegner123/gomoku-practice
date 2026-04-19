-- name: CreateGame :one
INSERT INTO games (name) VALUES (?) RETURNING *;

-- name: GetGame :one
SELECT * FROM games WHERE id = ? LIMIT 1;

-- name: ListGames :many
SELECT g.id, g.name, g.created_at, g.updated_at,
       CAST(COUNT(m.move_number) AS INTEGER) AS move_count
FROM games g
LEFT JOIN moves m ON m.game_id = g.id
GROUP BY g.id
ORDER BY g.created_at DESC;

-- name: RenameGame :one
UPDATE games
SET name = ?, updated_at = datetime('now')
WHERE id = ?
RETURNING *;

-- name: DeleteGame :execrows
DELETE FROM games WHERE id = ?;
