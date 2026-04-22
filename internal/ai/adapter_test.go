package ai

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	gomoku "github.com/hegner123/gomoku-engine"
)

// TestAdapter_ReplayEquivalence confirms that dropping the cache and
// rehydrating from the persisted moves restores the exact same board
// state. Snapshot() exposes only the cell array (per engine README),
// so direct equality on it is a valid board-state check; we also
// compare Turn(), MoveCount(), and Winner() as independent cross-checks.
func TestAdapter_ReplayEquivalence(t *testing.T) {
	adapter, queries, _ := setupAdapter(t, 4)
	ctx := context.Background()

	spec := AIGameSpec{Name: "replay", HumanColor: "black", Difficulty: "beginner", Rules: "freestyle"}
	game, _, err := adapter.StartGame(ctx, spec)
	if err != nil {
		t.Fatalf("StartGame: %v", err)
	}

	occ := make(map[[2]int]bool)
	const pairs = 3
	for i := 0; i < pairs; i++ {
		r, c := nextEmpty(occ)
		occ[[2]int{r, c}] = true
		res, err := adapter.PlayMove(ctx, game.ID, Move{Row: r, Col: c, Color: "black"})
		if err != nil {
			t.Fatalf("PlayMove %d: %v", i, err)
		}
		if res.EngineMove == nil {
			t.Fatalf("PlayMove %d: engine did not reply (winner=%q)", i, res.Winner)
		}
		occ[[2]int{res.EngineMove.Row, res.EngineMove.Col}] = true
	}

	// Capture original engine state under its mutex.
	orig, origTurn, origCount, origWinStone, origWinOver := snapshotUnderMu(t, adapter, game.ID)

	// Drop the cache and verify rehydration from the moves rows matches.
	adapter.Close(game.ID)
	adapter.mu.Lock()
	if _, ok := adapter.entries[game.ID]; ok {
		adapter.mu.Unlock()
		t.Fatal("entry not evicted by Close")
	}
	adapter.mu.Unlock()

	gameRow := mustGetGame(t, queries, game.ID)
	entry, err := adapter.acquire(ctx, gameRow)
	if err != nil {
		t.Fatalf("acquire (rehydrate): %v", err)
	}
	defer adapter.release(game.ID)

	entry.mu.Lock()
	defer entry.mu.Unlock()
	rehyd := entry.eng.Snapshot()
	rehydTurn := entry.eng.Turn()
	rehydCount := entry.eng.MoveCount()
	rehydWinStone, rehydWinOver := entry.eng.Winner()

	if rehyd != orig {
		t.Fatalf("board snapshot differs after rehydrate.\nmoves: %s", describeMoves(t, queries, game.ID))
	}
	if rehydTurn != origTurn {
		t.Fatalf("Turn() = %v, want %v", rehydTurn, origTurn)
	}
	if rehydCount != origCount {
		t.Fatalf("MoveCount() = %d, want %d", rehydCount, origCount)
	}
	if rehydWinOver != origWinOver || rehydWinStone != origWinStone {
		t.Fatalf("Winner() = (%v, %v), want (%v, %v)", rehydWinStone, rehydWinOver, origWinStone, origWinOver)
	}
}

func snapshotUnderMu(t *testing.T, adapter *Adapter, gameID int64) ([gomoku.BoardCells]gomoku.Stone, gomoku.Stone, int16, gomoku.Stone, bool) {
	t.Helper()
	adapter.mu.Lock()
	entry, ok := adapter.entries[gameID]
	adapter.mu.Unlock()
	if !ok {
		t.Fatalf("entry for %d missing", gameID)
	}
	entry.mu.Lock()
	defer entry.mu.Unlock()
	s, over := entry.eng.Winner()
	return entry.eng.Snapshot(), entry.eng.Turn(), entry.eng.MoveCount(), s, over
}

// TestAdapter_UndoPairRoundTrip plays 3 pairs, undoes one, plays one more
// pair. Asserts the deleted rows were the last two, that the ensuing
// move sequence is contiguous with alternating colors, and that the
// final move count is correct.
func TestAdapter_UndoPairRoundTrip(t *testing.T) {
	adapter, queries, _ := setupAdapter(t, 4)
	ctx := context.Background()

	spec := AIGameSpec{Name: "undo", HumanColor: "black", Difficulty: "beginner", Rules: "freestyle"}
	game, _, err := adapter.StartGame(ctx, spec)
	if err != nil {
		t.Fatalf("StartGame: %v", err)
	}

	occ := make(map[[2]int]bool)
	play := func() {
		t.Helper()
		r, c := nextEmpty(occ)
		occ[[2]int{r, c}] = true
		res, err := adapter.PlayMove(ctx, game.ID, Move{Row: r, Col: c, Color: "black"})
		if err != nil {
			t.Fatalf("PlayMove: %v", err)
		}
		if res.EngineMove != nil {
			occ[[2]int{res.EngineMove.Row, res.EngineMove.Col}] = true
		}
	}
	for i := 0; i < 3; i++ {
		play()
	}

	preUndoMoves, err := queries.ListMovesByGame(ctx, game.ID)
	if err != nil {
		t.Fatalf("list moves: %v", err)
	}
	if len(preUndoMoves) != 6 {
		t.Fatalf("pre-undo move count = %d, want 6", len(preUndoMoves))
	}
	lastTwo := preUndoMoves[4:]

	removed, err := adapter.UndoPair(ctx, game.ID)
	if err != nil {
		t.Fatalf("UndoPair: %v", err)
	}
	if removed != 2 {
		t.Fatalf("removed = %d, want 2", removed)
	}

	postUndoMoves, err := queries.ListMovesByGame(ctx, game.ID)
	if err != nil {
		t.Fatalf("list moves: %v", err)
	}
	if len(postUndoMoves) != 4 {
		t.Fatalf("post-undo count = %d, want 4", len(postUndoMoves))
	}
	// Re-occupy based on what actually remains (engine's 2nd move may
	// have been different after rehydrate — we only know the DB state).
	occ = map[[2]int]bool{}
	for _, m := range postUndoMoves {
		occ[[2]int{int(m.Row), int(m.Col)}] = true
	}

	// Drop the no-longer-valid last pair assertion: we assert the
	// deleted rows matched the last two by cross-checking that
	// pre-undo had them at indices 4,5 AND post-undo does not.
	postSet := map[[2]int]bool{}
	for _, m := range postUndoMoves {
		postSet[[2]int{int(m.Row), int(m.Col)}] = true
	}
	for _, m := range lastTwo {
		if postSet[[2]int{int(m.Row), int(m.Col)}] {
			t.Fatalf("deleted row still present: (%d,%d)", m.Row, m.Col)
		}
	}

	// Play one more pair; engine may pick differently post-rebuild (cold
	// TT) and that is explicitly allowed by the plan.
	play()

	finalMoves, err := queries.ListMovesByGame(ctx, game.ID)
	if err != nil {
		t.Fatalf("list moves: %v", err)
	}
	if len(finalMoves) != 6 {
		t.Fatalf("final move count = %d, want 6", len(finalMoves))
	}
	for i, m := range finalMoves {
		if m.MoveNumber != int64(i) {
			t.Fatalf("move[%d].move_number = %d, want %d", i, m.MoveNumber, i)
		}
		wantColor := "black"
		if i%2 == 1 {
			wantColor = "white"
		}
		if m.Color != wantColor {
			t.Fatalf("move[%d].color = %q, want %q", i, m.Color, wantColor)
		}
	}
}

// TestAdapter_UndoAtEngineOnlyOpening checks that when the engine has
// played its opening move but the human has not yet moved, UndoPair is
// a no-op.
func TestAdapter_UndoAtEngineOnlyOpening(t *testing.T) {
	adapter, queries, _ := setupAdapter(t, 4)
	ctx := context.Background()

	spec := AIGameSpec{Name: "undo-opening", HumanColor: "white", Difficulty: "beginner", Rules: "freestyle"}
	game, opening, err := adapter.StartGame(ctx, spec)
	if err != nil {
		t.Fatalf("StartGame: %v", err)
	}
	if opening == nil {
		t.Fatal("expected opening move because human is white")
	}
	before := mustCountMoves(t, queries, game.ID)
	if before != 1 {
		t.Fatalf("pre-undo count = %d, want 1", before)
	}

	removed, err := adapter.UndoPair(ctx, game.ID)
	if err != nil {
		t.Fatalf("UndoPair: %v", err)
	}
	if removed != 0 {
		t.Fatalf("removed = %d, want 0", removed)
	}

	after := mustCountMoves(t, queries, game.ID)
	if after != before {
		t.Fatalf("moves changed: %d -> %d", before, after)
	}
}

// TestAdapter_Resign starts an in-flight Think at Master difficulty,
// calls Resign, and asserts PlayMove returns an engine-timeout error,
// the game row has winner=white, and the cache entry is evicted.
func TestAdapter_Resign(t *testing.T) {
	adapter, queries, _ := setupAdapter(t, 4)
	ctx := context.Background()

	spec := AIGameSpec{Name: "resign", HumanColor: "black", Difficulty: "master", Rules: "freestyle"}
	game, _, err := adapter.StartGame(ctx, spec)
	if err != nil {
		t.Fatalf("StartGame: %v", err)
	}

	errCh := make(chan error, 1)
	go func() {
		_, perr := adapter.PlayMove(context.Background(), game.ID, Move{Row: 7, Col: 7, Color: "black"})
		errCh <- perr
	}()

	// Wait for the Think to start. 100ms is well within Master's 6s MaxTime.
	time.Sleep(150 * time.Millisecond)

	winner, err := adapter.Resign(ctx, game.ID)
	if err != nil {
		t.Fatalf("Resign: %v", err)
	}
	if winner != "white" {
		t.Fatalf("winner = %q, want white", winner)
	}

	select {
	case perr := <-errCh:
		if perr == nil {
			t.Fatal("PlayMove returned nil after Resign")
		}
		if !errors.Is(perr, ErrEngineTimeout) && !errors.Is(perr, context.Canceled) && !errors.Is(perr, context.DeadlineExceeded) {
			t.Fatalf("PlayMove err = %v, want engine timeout/canceled", perr)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("PlayMove did not return within 5s of Resign")
	}

	row := mustGetGame(t, queries, game.ID)
	if row.Winner != "white" {
		t.Fatalf("DB winner = %q, want white", row.Winner)
	}

	adapter.mu.Lock()
	_, exists := adapter.entries[game.ID]
	adapter.mu.Unlock()
	if exists {
		t.Fatal("entry should have been evicted after Resign")
	}
}

// TestAdapter_CrossGameConcurrency runs PlayMove on two separate games
// in parallel and asserts both complete cleanly with independent cache
// entries.
func TestAdapter_CrossGameConcurrency(t *testing.T) {
	adapter, _, _ := setupAdapter(t, 4)
	ctx := context.Background()

	const gameCount = 2
	ids := make([]int64, gameCount)
	for i := 0; i < gameCount; i++ {
		spec := AIGameSpec{
			Name:       fmt.Sprintf("g%d", i),
			HumanColor: "black",
			Difficulty: "beginner",
			Rules:      "freestyle",
		}
		g, _, err := adapter.StartGame(ctx, spec)
		if err != nil {
			t.Fatalf("StartGame %d: %v", i, err)
		}
		ids[i] = g.ID
	}

	var wg sync.WaitGroup
	errs := make([]error, gameCount)
	for i, id := range ids {
		wg.Add(1)
		go func(idx int, gid int64) {
			defer wg.Done()
			_, err := adapter.PlayMove(context.Background(), gid, Move{Row: 7, Col: 7, Color: "black"})
			errs[idx] = err
		}(i, id)
	}
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("game %d: %v", i, err)
		}
	}
	for _, id := range ids {
		adapter.mu.Lock()
		_, ok := adapter.entries[id]
		adapter.mu.Unlock()
		if !ok {
			t.Fatalf("entry for %d missing after concurrent play", id)
		}
	}
}

// TestAdapter_RefcountVsEviction verifies that an entry with refs > 0
// cannot be evicted to make room for a new entry, and is evicted as
// soon as its refs drop to zero.
func TestAdapter_RefcountVsEviction(t *testing.T) {
	adapter, queries, _ := setupAdapter(t, 1)
	ctx := context.Background()

	specA := AIGameSpec{Name: "A", HumanColor: "black", Difficulty: "beginner", Rules: "freestyle"}
	gameA, _, err := adapter.StartGame(ctx, specA)
	if err != nil {
		t.Fatalf("StartGame A: %v", err)
	}

	gameARow := mustGetGame(t, queries, gameA.ID)
	entryA, err := adapter.acquire(ctx, gameARow)
	if err != nil {
		t.Fatalf("acquire A: %v", err)
	}
	_ = entryA

	// Creating B while A has refs > 0 must NOT evict A.
	specB := AIGameSpec{Name: "B", HumanColor: "black", Difficulty: "beginner", Rules: "freestyle"}
	gameB, _, err := adapter.StartGame(ctx, specB)
	if err != nil {
		t.Fatalf("StartGame B: %v", err)
	}

	adapter.mu.Lock()
	_, hasA := adapter.entries[gameA.ID]
	_, hasB := adapter.entries[gameB.ID]
	adapter.mu.Unlock()
	if !hasA {
		t.Fatal("A was evicted despite refs > 0")
	}
	if !hasB {
		t.Fatal("B not cached after StartGame")
	}

	// Drop A's ref. Now A is evictable.
	adapter.release(gameA.ID)

	// Create C. The cache is over-cap, so insertFresh will evict
	// zero-ref entries. A is older than B, so A goes first.
	specC := AIGameSpec{Name: "C", HumanColor: "black", Difficulty: "beginner", Rules: "freestyle"}
	gameC, _, err := adapter.StartGame(ctx, specC)
	if err != nil {
		t.Fatalf("StartGame C: %v", err)
	}

	adapter.mu.Lock()
	_, hasA2 := adapter.entries[gameA.ID]
	_, hasC := adapter.entries[gameC.ID]
	adapter.mu.Unlock()
	if hasA2 {
		t.Fatal("A should have been evicted once refs dropped to 0")
	}
	if !hasC {
		t.Fatal("C not cached after StartGame")
	}
}
