-- name: CreateGame :one
INSERT INTO games (name) VALUES (?) RETURNING *;

-- name: CreateAIGame :one
INSERT INTO games (
    name, ai_enabled, human_color, difficulty, rules, seed
) VALUES (
    ?, 1, ?, ?, ?, ?
) RETURNING *;

-- name: GetGame :one
SELECT * FROM games WHERE id = ? LIMIT 1;

-- name: ListGames :many
SELECT g.id, g.name, g.created_at, g.updated_at,
       g.ai_enabled, g.human_color, g.difficulty, g.winner,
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

-- name: SetGameWinner :execrows
UPDATE games
SET winner = ?, updated_at = datetime('now')
WHERE id = ?;

-- name: DeleteGame :execrows
DELETE FROM games WHERE id = ?;
