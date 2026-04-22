package ai

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/pressly/goose/v3"
	_ "modernc.org/sqlite"

	"gomoku-practice/internal/db"
)

// migrationsDir is the absolute path to the project's migrations/ dir.
// Tests run with cwd = this package dir, so it resolves against that.
const migrationsDir = "../../migrations"

// setupTestDB creates a fresh temp-file SQLite database with all
// migrations applied. Each test gets its own file to avoid cross-test
// interference; the file is deleted by t.TempDir() cleanup.
func setupTestDB(t *testing.T) (*sql.DB, *db.Queries) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "gomoku-test.db")
	dsn := "file:" + path + "?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)"
	database, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := database.PingContext(context.Background()); err != nil {
		t.Fatalf("ping db: %v", err)
	}
	applyMigrations(t, database)
	return database, db.New(database)
}

func applyMigrations(t *testing.T, database *sql.DB) {
	t.Helper()
	abs, err := filepath.Abs(migrationsDir)
	if err != nil {
		t.Fatalf("abs migrations dir: %v", err)
	}
	if _, err := os.Stat(abs); err != nil {
		t.Fatalf("migrations dir %s: %v", abs, err)
	}
	goose.SetBaseFS(os.DirFS(abs))
	t.Cleanup(func() { goose.SetBaseFS(nil) })
	if err := goose.SetDialect("sqlite3"); err != nil {
		t.Fatalf("set dialect: %v", err)
	}
	if err := goose.Up(database, "."); err != nil {
		t.Fatalf("goose up: %v", err)
	}
}

// setupAdapter builds a freshly-migrated adapter with the given capacity.
// capacity <= 0 uses the default.
func setupAdapter(t *testing.T, capacity int) (*Adapter, *db.Queries, *sql.DB) {
	t.Helper()
	database, queries := setupTestDB(t)
	adapter := NewAdapter(database, queries, capacity)
	return adapter, queries, database
}

// nextEmpty returns the first [row, col] pair in row-major order that
// is not in the occupied set. Used by tests to pick a guaranteed-legal
// human move regardless of where the engine has been playing.
func nextEmpty(occ map[[2]int]bool) (int, int) {
	for r := 0; r < BoardSize; r++ {
		for c := 0; c < BoardSize; c++ {
			if !occ[[2]int{r, c}] {
				return r, c
			}
		}
	}
	panic("board full")
}

// mustCountMoves returns the number of rows in moves for gameID, failing
// the test on error.
func mustCountMoves(t *testing.T, queries *db.Queries, gameID int64) int64 {
	t.Helper()
	n, err := queries.CountMovesByGame(context.Background(), gameID)
	if err != nil {
		t.Fatalf("count moves: %v", err)
	}
	return n
}

// mustGetGame returns the game row, failing the test on error.
func mustGetGame(t *testing.T, queries *db.Queries, gameID int64) db.Game {
	t.Helper()
	g, err := queries.GetGame(context.Background(), gameID)
	if err != nil {
		t.Fatalf("get game: %v", err)
	}
	return g
}

// describeMoves prints the moves list for test failure messages.
func describeMoves(t *testing.T, queries *db.Queries, gameID int64) string {
	t.Helper()
	moves, err := queries.ListMovesByGame(context.Background(), gameID)
	if err != nil {
		return fmt.Sprintf("<err: %v>", err)
	}
	out := ""
	for _, m := range moves {
		out += fmt.Sprintf("[%d:%s@%d,%d]", m.MoveNumber, m.Color, m.Row, m.Col)
	}
	return out
}
