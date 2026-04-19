-- +goose Up
CREATE TABLE shapes (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL CHECK(length(name) <= 255),
    stones TEXT NOT NULL,
    created_at TEXT NOT NULL DEFAULT (datetime('now')),
    updated_at TEXT NOT NULL DEFAULT (datetime('now'))
);

CREATE TABLE games (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL DEFAULT '' CHECK(length(name) <= 255),
    created_at TEXT NOT NULL DEFAULT (datetime('now')),
    updated_at TEXT NOT NULL DEFAULT (datetime('now'))
);

-- CASCADE justification: a move row is meaningless without its parent game;
-- deleting a game must atomically remove its ordered move sequence.
CREATE TABLE moves (
    game_id INTEGER NOT NULL,
    move_number INTEGER NOT NULL CHECK(move_number >= 0),
    row INTEGER NOT NULL CHECK(row BETWEEN 0 AND 14),
    col INTEGER NOT NULL CHECK(col BETWEEN 0 AND 14),
    color TEXT NOT NULL CHECK(color IN ('black', 'white')),
    created_at TEXT NOT NULL DEFAULT (datetime('now')),
    PRIMARY KEY (game_id, move_number),
    FOREIGN KEY (game_id) REFERENCES games(id) ON DELETE CASCADE
);

CREATE INDEX idx_moves_game_id ON moves(game_id);

-- +goose Down
DROP TABLE moves;
DROP TABLE games;
DROP TABLE shapes;
