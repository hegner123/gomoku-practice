-- name: AppendMove :one
INSERT INTO moves (game_id, move_number, row, col, color)
VALUES (
    @game_id,
    COALESCE((SELECT MAX(move_number) + 1 FROM moves WHERE game_id = @game_id), 0),
    @row,
    @col,
    @color
)
RETURNING *;

-- name: ListMovesByGame :many
SELECT * FROM moves
WHERE game_id = ?
ORDER BY move_number ASC;

-- name: CountMovesByGame :one
SELECT COUNT(*) AS move_count FROM moves WHERE game_id = ?;

-- name: DeleteLastMove :execrows
DELETE FROM moves
WHERE rowid = (
    SELECT m.rowid FROM moves AS m
    WHERE m.game_id = ?
    ORDER BY m.move_number DESC
    LIMIT 1
);

-- name: DeleteLastNMoves :execrows
DELETE FROM moves
WHERE rowid IN (
    SELECT m.rowid FROM moves AS m
    WHERE m.game_id = ?1
    ORDER BY m.move_number DESC
    LIMIT ?2
);
