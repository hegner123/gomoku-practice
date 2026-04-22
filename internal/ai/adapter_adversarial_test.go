package ai

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"gomoku-practice/internal/db"
)

// TestAdapter_PlayMove_OccupiedCell: Apply must reject placing onto an
// existing stone, the engine state must remain intact (one entry Undo
// triggered by our error path), and no move rows may be inserted.
func TestAdapter_PlayMove_OccupiedCell(t *testing.T) {
	adapter, queries, _ := setupAdapter(t, 4)
	ctx := context.Background()

	spec := AIGameSpec{Name: "occ", HumanColor: "black", Difficulty: "beginner", Rules: "freestyle"}
	game, _, err := adapter.StartGame(ctx, spec)
	if err != nil {
		t.Fatalf("StartGame: %v", err)
	}

	// First move on (7,7) succeeds.
	if _, err := adapter.PlayMove(ctx, game.ID, Move{Row: 7, Col: 7, Color: "black"}); err != nil {
		t.Fatalf("initial PlayMove: %v", err)
	}
	countBefore, err := queries.CountMovesByGame(ctx, game.ID)
	if err != nil {
		t.Fatalf("count: %v", err)
	}
	if countBefore != 2 {
		t.Fatalf("after first pair, moves = %d, want 2", countBefore)
	}

	// Replaying the same cell must be rejected.
	_, err = adapter.PlayMove(ctx, game.ID, Move{Row: 7, Col: 7, Color: "black"})
	if err == nil {
		t.Fatal("PlayMove on occupied cell should have failed")
	}
	if !errors.Is(err, ErrIllegalMove) {
		t.Fatalf("err = %v, want ErrIllegalMove", err)
	}
	// No new rows were written.
	countAfter, err := queries.CountMovesByGame(ctx, game.ID)
	if err != nil {
		t.Fatalf("count: %v", err)
	}
	if countAfter != countBefore {
		t.Fatalf("moves changed after rejected PlayMove: %d -> %d", countBefore, countAfter)
	}

	// Engine state should still accept a legal next move. This
	// confirms the error path's Undo restored turn/side-to-move.
	if _, err := adapter.PlayMove(ctx, game.ID, Move{Row: 0, Col: 0, Color: "black"}); err != nil {
		t.Fatalf("subsequent legal PlayMove: %v (engine state corrupted by rejected apply?)", err)
	}
}

// TestAdapter_PlayMove_OutOfBounds: coords outside [0, 14] are rejected
// by the adapter with ErrInvalidInput and produce no DB writes.
func TestAdapter_PlayMove_OutOfBounds(t *testing.T) {
	adapter, queries, _ := setupAdapter(t, 4)
	ctx := context.Background()

	spec := AIGameSpec{Name: "oob", HumanColor: "black", Difficulty: "beginner", Rules: "freestyle"}
	game, _, err := adapter.StartGame(ctx, spec)
	if err != nil {
		t.Fatalf("StartGame: %v", err)
	}

	cases := []Move{
		{Row: -1, Col: 7, Color: "black"},
		{Row: 15, Col: 7, Color: "black"},
		{Row: 7, Col: -1, Color: "black"},
		{Row: 7, Col: 15, Color: "black"},
	}
	for _, m := range cases {
		_, err := adapter.PlayMove(ctx, game.ID, m)
		if !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("PlayMove %+v: err = %v, want ErrInvalidInput", m, err)
		}
	}
	if n, _ := queries.CountMovesByGame(ctx, game.ID); n != 0 {
		t.Fatalf("moves = %d after all rejects, want 0", n)
	}
}

// TestAdapter_PlayMove_NotAIGame: record-mode games must be rejected.
func TestAdapter_PlayMove_NotAIGame(t *testing.T) {
	adapter, queries, _ := setupAdapter(t, 4)
	ctx := context.Background()

	plainGame, err := queries.CreateGame(ctx, "plain")
	if err != nil {
		t.Fatalf("CreateGame: %v", err)
	}
	_, err = adapter.PlayMove(ctx, plainGame.ID, Move{Row: 7, Col: 7, Color: "black"})
	if !errors.Is(err, ErrNotAIGame) {
		t.Fatalf("err = %v, want ErrNotAIGame", err)
	}
}

// TestAdapter_PlayMove_GameNotFound: unknown ID surfaces ErrGameNotFound.
func TestAdapter_PlayMove_GameNotFound(t *testing.T) {
	adapter, _, _ := setupAdapter(t, 4)
	ctx := context.Background()

	_, err := adapter.PlayMove(ctx, 99_999, Move{Row: 7, Col: 7, Color: "black"})
	if !errors.Is(err, ErrGameNotFound) {
		t.Fatalf("err = %v, want ErrGameNotFound", err)
	}
}

// TestAdapter_PlayMove_AfterResign: a resigned game rejects further moves.
func TestAdapter_PlayMove_AfterResign(t *testing.T) {
	adapter, _, _ := setupAdapter(t, 4)
	ctx := context.Background()

	spec := AIGameSpec{Name: "post-resign", HumanColor: "black", Difficulty: "beginner", Rules: "freestyle"}
	game, _, err := adapter.StartGame(ctx, spec)
	if err != nil {
		t.Fatalf("StartGame: %v", err)
	}
	if _, err := adapter.Resign(ctx, game.ID); err != nil {
		t.Fatalf("Resign: %v", err)
	}
	_, err = adapter.PlayMove(ctx, game.ID, Move{Row: 7, Col: 7, Color: "black"})
	if !errors.Is(err, ErrGameOver) {
		t.Fatalf("err = %v, want ErrGameOver", err)
	}
}

// TestAdapter_Resign_Idempotent: a second Resign on a already-terminal
// game returns the stored winner and does not error.
func TestAdapter_Resign_Idempotent(t *testing.T) {
	adapter, _, _ := setupAdapter(t, 4)
	ctx := context.Background()

	spec := AIGameSpec{Name: "idem", HumanColor: "white", Difficulty: "beginner", Rules: "freestyle"}
	game, _, err := adapter.StartGame(ctx, spec)
	if err != nil {
		t.Fatalf("StartGame: %v", err)
	}
	w1, err := adapter.Resign(ctx, game.ID)
	if err != nil {
		t.Fatalf("first Resign: %v", err)
	}
	w2, err := adapter.Resign(ctx, game.ID)
	if err != nil {
		t.Fatalf("second Resign: %v", err)
	}
	if w1 != w2 {
		t.Fatalf("winners differ: %q vs %q", w1, w2)
	}
	if w1 != "black" {
		t.Fatalf("human was white, expected winner=black, got %q", w1)
	}
}

// TestAdapter_Resign_NoInflightThink: resigning an idle game just sets
// the winner and evicts the cache — the mutex-drain path must be a
// no-op rather than deadlocking.
func TestAdapter_Resign_NoInflightThink(t *testing.T) {
	adapter, queries, _ := setupAdapter(t, 4)
	ctx := context.Background()

	spec := AIGameSpec{Name: "idle-resign", HumanColor: "black", Difficulty: "beginner", Rules: "freestyle"}
	game, _, err := adapter.StartGame(ctx, spec)
	if err != nil {
		t.Fatalf("StartGame: %v", err)
	}
	winner, err := adapter.Resign(ctx, game.ID)
	if err != nil {
		t.Fatalf("Resign: %v", err)
	}
	if winner != "white" {
		t.Fatalf("winner = %q, want white", winner)
	}
	row := mustGetGame(t, queries, game.ID)
	if row.Winner != "white" {
		t.Fatalf("db winner = %q, want white", row.Winner)
	}
	adapter.mu.Lock()
	_, exists := adapter.entries[game.ID]
	adapter.mu.Unlock()
	if exists {
		t.Fatal("entry should be evicted")
	}
}

// TestAdapter_Resign_UnknownGame: unknown ID surfaces ErrGameNotFound.
func TestAdapter_Resign_UnknownGame(t *testing.T) {
	adapter, _, _ := setupAdapter(t, 4)
	_, err := adapter.Resign(context.Background(), 99_999)
	if !errors.Is(err, ErrGameNotFound) {
		t.Fatalf("err = %v, want ErrGameNotFound", err)
	}
}

// TestAdapter_HumanWinTerminates exercises the terminal-detection fast
// path: by seeding the moves table so that the board has black with 4
// in a column, the human's next move completes 5 in a row. PlayMove
// must set winner=black, skip Think (no engine reply), and evict the
// cache.
func TestAdapter_HumanWinTerminates(t *testing.T) {
	adapter, queries, _ := setupAdapter(t, 4)
	ctx := context.Background()

	spec := AIGameSpec{Name: "hw", HumanColor: "black", Difficulty: "beginner", Rules: "freestyle"}
	game, _, err := adapter.StartGame(ctx, spec)
	if err != nil {
		t.Fatalf("StartGame: %v", err)
	}

	preseed := []struct {
		row, col int
		color    string
	}{
		{0, 0, "black"},
		{7, 0, "white"},
		{1, 0, "black"},
		{7, 1, "white"},
		{2, 0, "black"},
		{7, 2, "white"},
		{3, 0, "black"},
		{7, 3, "white"},
	}
	for _, m := range preseed {
		_, err := queries.AppendMove(ctx, db.AppendMoveParams{
			GameID: game.ID, Row: int64(m.row), Col: int64(m.col), Color: m.color,
		})
		if err != nil {
			t.Fatalf("seed move (%d,%d %s): %v", m.row, m.col, m.color, err)
		}
	}

	// Evict the fresh-engine entry so the next PlayMove rehydrates
	// from the seeded rows.
	adapter.Close(game.ID)

	// (4, 0) closes a 5-in-a-column for black.
	res, err := adapter.PlayMove(ctx, game.ID, Move{Row: 4, Col: 0, Color: "black"})
	if err != nil {
		t.Fatalf("PlayMove (winning): %v", err)
	}
	if res.Winner != "black" {
		t.Fatalf("winner = %q, want black", res.Winner)
	}
	if res.EngineMove != nil {
		t.Fatalf("engine replied after terminal human win: %+v", res.EngineMove)
	}
	if res.Analysis != nil {
		t.Fatalf("engine analysis present on terminal human win: %+v", res.Analysis)
	}

	row := mustGetGame(t, queries, game.ID)
	if row.Winner != "black" {
		t.Fatalf("db winner = %q, want black. moves: %s", row.Winner, describeMoves(t, queries, game.ID))
	}
	adapter.mu.Lock()
	_, exists := adapter.entries[game.ID]
	adapter.mu.Unlock()
	if exists {
		t.Fatal("entry should be evicted after terminal")
	}
}

// TestAdapter_UndoPair_ClearsWinner: calling UndoPair on a terminated
// game must null out the stored winner so the game is playable again.
func TestAdapter_UndoPair_ClearsWinner(t *testing.T) {
	adapter, queries, _ := setupAdapter(t, 4)
	ctx := context.Background()

	spec := AIGameSpec{Name: "clr", HumanColor: "black", Difficulty: "beginner", Rules: "freestyle"}
	game, _, err := adapter.StartGame(ctx, spec)
	if err != nil {
		t.Fatalf("StartGame: %v", err)
	}
	if _, err := adapter.PlayMove(ctx, game.ID, Move{Row: 7, Col: 7, Color: "black"}); err != nil {
		t.Fatalf("PlayMove: %v", err)
	}
	if _, err := adapter.Resign(ctx, game.ID); err != nil {
		t.Fatalf("Resign: %v", err)
	}
	row := mustGetGame(t, queries, game.ID)
	if row.Winner == "" {
		t.Fatal("precondition: Resign should have set winner")
	}

	removed, err := adapter.UndoPair(ctx, game.ID)
	if err != nil {
		t.Fatalf("UndoPair: %v", err)
	}
	if removed != 2 {
		t.Fatalf("removed = %d, want 2", removed)
	}
	row = mustGetGame(t, queries, game.ID)
	if row.Winner != "" {
		t.Fatalf("winner not cleared: %q", row.Winner)
	}
}

// TestAdapter_Rehydrate_LongGame plays several pairs on cells spaced
// so neither side can form 5-in-a-row, then verifies the freshly
// rehydrated engine matches the live engine's board state. Cells are
// 3+ apart on both axes so at most two black stones can fall on any
// single line, far below the 5 required for a terminal position.
func TestAdapter_Rehydrate_LongGame(t *testing.T) {
	adapter, queries, _ := setupAdapter(t, 4)
	ctx := context.Background()

	spec := AIGameSpec{Name: "long", HumanColor: "black", Difficulty: "beginner", Rules: "freestyle"}
	game, _, err := adapter.StartGame(ctx, spec)
	if err != nil {
		t.Fatalf("StartGame: %v", err)
	}

	humanCells := [][2]int{
		{0, 0}, {0, 5}, {0, 10}, {5, 0}, {5, 10}, {10, 0}, {10, 5}, {10, 10},
	}
	for _, hc := range humanCells {
		res, err := adapter.PlayMove(ctx, game.ID, Move{Row: hc[0], Col: hc[1], Color: "black"})
		if err != nil {
			if errors.Is(err, ErrIllegalMove) {
				// Engine claimed this spot; skip and keep going.
				continue
			}
			t.Fatalf("PlayMove (%d,%d): %v", hc[0], hc[1], err)
		}
		if res.Winner != "" {
			// Unlikely given the spread pattern, but stop if it
			// happens rather than try to snapshot an evicted engine.
			break
		}
	}

	// Capture the current engine state via acquire. Whether the live
	// engine was still cached or got evicted by a terminal, this call
	// gives us a deterministic reference snapshot.
	gameRow := mustGetGame(t, queries, game.ID)
	ref, err := adapter.acquire(ctx, gameRow)
	if err != nil {
		t.Fatalf("acquire (reference): %v", err)
	}
	ref.mu.Lock()
	orig := ref.eng.Snapshot()
	origTurn := ref.eng.Turn()
	origCount := ref.eng.MoveCount()
	origWin, origOver := ref.eng.Winner()
	ref.mu.Unlock()
	adapter.release(game.ID)

	// Force a clean rehydrate and compare.
	adapter.Close(game.ID)
	entry, err := adapter.acquire(ctx, gameRow)
	if err != nil {
		t.Fatalf("acquire post-evict: %v", err)
	}
	defer adapter.release(game.ID)

	entry.mu.Lock()
	defer entry.mu.Unlock()
	if got := entry.eng.Snapshot(); got != orig {
		t.Fatalf("snapshot mismatch after long-game rehydrate. moves: %s", describeMoves(t, queries, game.ID))
	}
	if entry.eng.Turn() != origTurn {
		t.Fatalf("turn mismatch")
	}
	if entry.eng.MoveCount() != origCount {
		t.Fatalf("move count mismatch")
	}
	gotWin, gotOver := entry.eng.Winner()
	if gotWin != origWin || gotOver != origOver {
		t.Fatalf("winner mismatch")
	}
}

// TestAdapter_ConcurrentPlayMoveSameGame: two goroutines racing on the
// same cell of the same game must serialize into one success and one
// rejection.
func TestAdapter_ConcurrentPlayMoveSameGame(t *testing.T) {
	adapter, _, _ := setupAdapter(t, 4)
	ctx := context.Background()

	spec := AIGameSpec{Name: "race", HumanColor: "black", Difficulty: "beginner", Rules: "freestyle"}
	game, _, err := adapter.StartGame(ctx, spec)
	if err != nil {
		t.Fatalf("StartGame: %v", err)
	}

	const n = 2
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, perr := adapter.PlayMove(ctx, game.ID, Move{Row: 7, Col: 7, Color: "black"})
			errs[idx] = perr
		}(i)
	}
	wg.Wait()

	ok := 0
	bad := 0
	for _, e := range errs {
		if e == nil {
			ok++
		} else {
			bad++
		}
	}
	if ok != 1 || bad != 1 {
		t.Fatalf("expected 1 success / 1 failure, got %d / %d: %v", ok, bad, errs)
	}
}

// TestAdapter_StartGame_InvalidSpec rejects each class of malformed
// spec. ValidateSpec is a narrow function; keep these inputs minimal.
func TestAdapter_StartGame_InvalidSpec(t *testing.T) {
	adapter, _, _ := setupAdapter(t, 4)
	ctx := context.Background()

	cases := []struct {
		name string
		spec AIGameSpec
	}{
		{"empty name", AIGameSpec{Name: "", HumanColor: "black", Difficulty: "beginner", Rules: "freestyle"}},
		{"bad color", AIGameSpec{Name: "x", HumanColor: "purple", Difficulty: "beginner", Rules: "freestyle"}},
		{"bad difficulty", AIGameSpec{Name: "x", HumanColor: "black", Difficulty: "godmode", Rules: "freestyle"}},
		{"bad rules", AIGameSpec{Name: "x", HumanColor: "black", Difficulty: "beginner", Rules: "drunken"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := adapter.StartGame(ctx, tc.spec)
			if !errors.Is(err, ErrInvalidInput) {
				t.Fatalf("err = %v, want ErrInvalidInput", err)
			}
		})
	}
}

// TestAdapter_NewAdapter_ZeroCapacityUsesDefault: NewAdapter(0) must
// substitute DefaultCacheSize, not silently cache zero entries.
func TestAdapter_NewAdapter_ZeroCapacityUsesDefault(t *testing.T) {
	database, queries := setupTestDB(t)
	adapter := NewAdapter(database, queries, 0)
	if adapter.capacity != DefaultCacheSize {
		t.Fatalf("capacity = %d, want %d", adapter.capacity, DefaultCacheSize)
	}
	adapter = NewAdapter(database, queries, -5)
	if adapter.capacity != DefaultCacheSize {
		t.Fatalf("negative capacity = %d, want %d", adapter.capacity, DefaultCacheSize)
	}
}

// TestAdapter_UndoPair_UnknownGame surfaces ErrGameNotFound.
func TestAdapter_UndoPair_UnknownGame(t *testing.T) {
	adapter, _, _ := setupAdapter(t, 4)
	_, err := adapter.UndoPair(context.Background(), 99_999)
	if !errors.Is(err, ErrGameNotFound) {
		t.Fatalf("err = %v, want ErrGameNotFound", err)
	}
}

// TestAdapter_UndoPair_NonAIGame rejects non-AI games.
func TestAdapter_UndoPair_NonAIGame(t *testing.T) {
	adapter, queries, _ := setupAdapter(t, 4)
	ctx := context.Background()

	plainGame, err := queries.CreateGame(ctx, "plain")
	if err != nil {
		t.Fatalf("CreateGame: %v", err)
	}
	_, err = adapter.UndoPair(ctx, plainGame.ID)
	if !errors.Is(err, ErrNotAIGame) {
		t.Fatalf("err = %v, want ErrNotAIGame", err)
	}
}

// describeHumanWin helps a future debugger; keeps the adversarial
// table above purely behavioral. Not a test.
var _ = fmt.Sprintf
