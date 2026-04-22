package ai

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"time"

	gomoku "github.com/hegner123/gomoku-engine"

	"gomoku-practice/internal/db"
)

// StartGame persists an AI game, constructs the engine, and optionally
// plays the opening move when the human chose white. Game row insert and
// the opening-move insert share one SQL transaction.
func (a *Adapter) StartGame(ctx context.Context, spec AIGameSpec) (db.Game, *Move, error) {
	if err := validateSpec(spec); err != nil {
		return db.Game{}, nil, err
	}
	rules := rulesEnum[spec.Rules]
	seed, err := generateSeed()
	if err != nil {
		return db.Game{}, nil, err
	}

	eng := gomoku.New(rules)
	var opening *Move
	if spec.HumanColor == "white" {
		mv, an, openErr := runOpening(ctx, eng, spec.Difficulty, seed)
		if openErr != nil {
			return db.Game{}, nil, openErr
		}
		_ = an
		opening = mv
	}

	game, err := a.persistStart(ctx, spec, seed, opening)
	if err != nil {
		return db.Game{}, nil, err
	}
	a.insertFresh(game.ID, eng, rules)
	return game, opening, nil
}

func (a *Adapter) persistStart(ctx context.Context, spec AIGameSpec, seed int64, opening *Move) (db.Game, error) {
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return db.Game{}, fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	q := a.queries.WithTx(tx)
	game, err := q.CreateAIGame(ctx, db.CreateAIGameParams{
		Name:       spec.Name,
		HumanColor: spec.HumanColor,
		Difficulty: spec.Difficulty,
		Rules:      spec.Rules,
		Seed:       seed,
	})
	if err != nil {
		return db.Game{}, fmt.Errorf("create ai game: %w", err)
	}
	if opening != nil {
		if _, err := q.AppendMove(ctx, db.AppendMoveParams{
			GameID: game.ID,
			Row:    int64(opening.Row),
			Col:    int64(opening.Col),
			Color:  opening.Color,
		}); err != nil {
			return db.Game{}, fmt.Errorf("append opening: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return db.Game{}, fmt.Errorf("commit: %w", err)
	}
	return game, nil
}

// PlayMoveResult bundles everything PlayMove needs to return.
type PlayMoveResult struct {
	HumanMove  Move
	EngineMove *Move
	Analysis   *Analysis
	Winner     string
}

// PlayMove applies the human move, asks the engine for a reply, and
// commits both moves plus any terminal winner in a single transaction.
// Think runs BEFORE the transaction, so a Think failure produces no DB
// writes and leaves the engine state rolled back via Undo.
func (a *Adapter) PlayMove(ctx context.Context, gameID int64, human Move) (*PlayMoveResult, error) {
	game, err := a.loadActiveAIGame(ctx, gameID)
	if err != nil {
		return nil, err
	}
	if human.Color != game.HumanColor {
		return nil, fmt.Errorf("%w: you play %s", ErrNotHumanTurn, game.HumanColor)
	}
	coord, err := toCoord(human.Row, human.Col)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}

	entry, err := a.acquire(ctx, game)
	if err != nil {
		return nil, err
	}

	entry.mu.Lock()
	res, err := a.playMoveLocked(ctx, entry, game, human, coord)
	entry.mu.Unlock()

	// Release BEFORE Close: Close waits on refs == 0, so deferring
	// release until after Close would deadlock on our own ref.
	a.release(gameID)

	if err == nil && res != nil && res.Winner != "" {
		a.Close(gameID)
	}
	return res, err
}

func (a *Adapter) playMoveLocked(ctx context.Context, entry *engineEntry, game db.Game, human Move, coord gomoku.Coord) (*PlayMoveResult, error) {
	humanMv := gomoku.Move{Coord: coord, Stone: stoneFor(human.Color)}
	if err := entry.eng.Apply(humanMv); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrIllegalMove, err)
	}

	if s, over := entry.eng.Winner(); over {
		winner := terminalResult(s)
		if err := a.commitPlayMove(ctx, game.ID, &human, nil, winner); err != nil {
			_ = entry.eng.Undo()
			return nil, err
		}
		return &PlayMoveResult{HumanMove: human, Winner: winner}, nil
	}

	an, err := a.runThinkForEntry(ctx, entry, game)
	if err != nil {
		_ = entry.eng.Undo()
		return nil, err
	}
	engRow, engCol, cerr := fromCoord(an.BestMove.Coord)
	if cerr != nil {
		_ = entry.eng.Undo()
		return nil, cerr
	}
	if err := entry.eng.Apply(an.BestMove); err != nil {
		_ = entry.eng.Undo()
		return nil, fmt.Errorf("engine returned illegal move: %w", err)
	}
	engineMove := Move{Row: engRow, Col: engCol, Color: colorFor(an.BestMove.Stone)}

	winner := ""
	if s, over := entry.eng.Winner(); over {
		winner = terminalResult(s)
	}
	if err := a.commitPlayMove(ctx, game.ID, &human, &engineMove, winner); err != nil {
		_ = entry.eng.Undo()
		_ = entry.eng.Undo()
		return nil, err
	}
	return &PlayMoveResult{
		HumanMove:  human,
		EngineMove: &engineMove,
		Analysis:   analysisFromEngine(an),
		Winner:     winner,
	}, nil
}

func (a *Adapter) runThinkForEntry(ctx context.Context, entry *engineEntry, game db.Game) (gomoku.Analysis, error) {
	b := budgets[game.Difficulty]
	thinkCtx, cancel := context.WithTimeout(ctx, b.MaxTime+time.Second)
	a.mu.Lock()
	entry.cancel = cancel
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		entry.cancel = nil
		a.mu.Unlock()
		cancel()
	}()

	opts := gomoku.ThinkOptions{
		Difficulty: difficultyEnum[game.Difficulty],
		MaxTime:    b.MaxTime,
		MaxNodes:   b.MaxNodes,
		Seed:       uint64(game.Seed),
	}
	an, err := entry.eng.Think(thinkCtx, opts)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			return an, fmt.Errorf("%w: %v", ErrEngineTimeout, err)
		}
		return an, fmt.Errorf("think: %w", err)
	}
	return an, nil
}

func (a *Adapter) commitPlayMove(ctx context.Context, gameID int64, human, engine *Move, winner string) error {
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	q := a.queries.WithTx(tx)
	if human != nil {
		if _, err := q.AppendMove(ctx, db.AppendMoveParams{
			GameID: gameID, Row: int64(human.Row), Col: int64(human.Col), Color: human.Color,
		}); err != nil {
			return fmt.Errorf("append human move: %w", err)
		}
	}
	if engine != nil {
		if _, err := q.AppendMove(ctx, db.AppendMoveParams{
			GameID: gameID, Row: int64(engine.Row), Col: int64(engine.Col), Color: engine.Color,
		}); err != nil {
			return fmt.Errorf("append engine move: %w", err)
		}
	}
	if winner != "" {
		if _, err := q.SetGameWinner(ctx, db.SetGameWinnerParams{Winner: winner, ID: gameID}); err != nil {
			return fmt.Errorf("set winner: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

// UndoPair removes the last human+engine move pair. Returns removed = 0
// when only the engine's opening move exists and the human has not yet
// played. Evicts the cache entry so the next request rehydrates from
// the post-undo move list.
func (a *Adapter) UndoPair(ctx context.Context, gameID int64) (int, error) {
	game, err := a.queries.GetGame(ctx, gameID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrGameNotFound
	}
	if err != nil {
		return 0, err
	}
	if game.AiEnabled == 0 {
		return 0, ErrNotAIGame
	}

	removed, err := a.undoPairTx(ctx, game)
	if err != nil {
		return 0, err
	}
	if removed > 0 {
		a.Close(gameID)
	}
	return removed, nil
}

func (a *Adapter) undoPairTx(ctx context.Context, game db.Game) (int, error) {
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	q := a.queries.WithTx(tx)

	count, err := q.CountMovesByGame(ctx, game.ID)
	if err != nil {
		return 0, err
	}
	if count == 0 {
		return 0, nil
	}
	if count == 1 && game.HumanColor == "white" {
		// Engine-opened only, human hasn't played.
		return 0, nil
	}
	n := int64(2)
	if count == 1 {
		n = 1
	}
	if _, err := q.DeleteLastNMoves(ctx, db.DeleteLastNMovesParams{GameID: game.ID, Limit: n}); err != nil {
		return 0, fmt.Errorf("delete last moves: %w", err)
	}
	if game.Winner != "" {
		if _, err := q.SetGameWinner(ctx, db.SetGameWinnerParams{Winner: "", ID: game.ID}); err != nil {
			return 0, fmt.Errorf("clear winner: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit: %w", err)
	}
	return int(n), nil
}

// Resign cancels any in-flight Think, waits for the entry mutex to
// become free, marks the AI as the winner, and evicts the entry.
// Returns the winner color written to the game row.
func (a *Adapter) Resign(ctx context.Context, gameID int64) (string, error) {
	game, err := a.queries.GetGame(ctx, gameID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrGameNotFound
	}
	if err != nil {
		return "", err
	}
	if game.AiEnabled == 0 {
		return "", ErrNotAIGame
	}
	if game.Winner != "" {
		return game.Winner, nil
	}

	a.cancelInflight(gameID)

	// Drain the entry mutex if the entry still exists, so any in-flight
	// Think has returned before we evict and write the winner.
	a.mu.Lock()
	entry, ok := a.entries[gameID]
	a.mu.Unlock()
	if ok {
		entry.mu.Lock()
		entry.mu.Unlock() //nolint:staticcheck // intentional: wait for Think to unwind
	}

	winner := opponent(game.HumanColor)
	if _, err := a.queries.SetGameWinner(ctx, db.SetGameWinnerParams{Winner: winner, ID: gameID}); err != nil {
		return "", fmt.Errorf("set winner: %w", err)
	}
	a.Close(gameID)
	return winner, nil
}

// --- helpers ---

func (a *Adapter) loadActiveAIGame(ctx context.Context, gameID int64) (db.Game, error) {
	game, err := a.queries.GetGame(ctx, gameID)
	if errors.Is(err, sql.ErrNoRows) {
		return db.Game{}, ErrGameNotFound
	}
	if err != nil {
		return db.Game{}, err
	}
	if game.AiEnabled == 0 {
		return db.Game{}, ErrNotAIGame
	}
	if game.Winner != "" {
		return db.Game{}, ErrGameOver
	}
	return game, nil
}

func runOpening(ctx context.Context, eng *gomoku.Engine, difficulty string, seed int64) (*Move, gomoku.Analysis, error) {
	b := budgets[difficulty]
	thinkCtx, cancel := context.WithTimeout(ctx, b.MaxTime+time.Second)
	defer cancel()
	opts := gomoku.ThinkOptions{
		Difficulty: difficultyEnum[difficulty],
		MaxTime:    b.MaxTime,
		MaxNodes:   b.MaxNodes,
		Seed:       uint64(seed),
	}
	an, err := eng.Think(thinkCtx, opts)
	if err != nil {
		return nil, an, fmt.Errorf("opening think: %w", err)
	}
	row, col, cerr := fromCoord(an.BestMove.Coord)
	if cerr != nil {
		return nil, an, cerr
	}
	if err := eng.Apply(an.BestMove); err != nil {
		return nil, an, fmt.Errorf("apply opening: %w", err)
	}
	return &Move{Row: row, Col: col, Color: "black"}, an, nil
}

func analysisFromEngine(an gomoku.Analysis) *Analysis {
	pv := make([]Move, 0, len(an.PrincipalVariation))
	for _, m := range an.PrincipalVariation {
		r, c, err := fromCoord(m.Coord)
		if err != nil {
			continue
		}
		pv = append(pv, Move{Row: r, Col: c, Color: colorFor(m.Stone)})
	}
	return &Analysis{Score: an.Score, Depth: an.Depth, PV: pv}
}

func validateSpec(spec AIGameSpec) error {
	if spec.Name == "" {
		return fmt.Errorf("%w: name is required", ErrInvalidInput)
	}
	if !validColor(spec.HumanColor) {
		return fmt.Errorf("%w: invalid human color %q", ErrInvalidInput, spec.HumanColor)
	}
	if !validDifficulty(spec.Difficulty) {
		return fmt.Errorf("%w: invalid difficulty %q", ErrInvalidInput, spec.Difficulty)
	}
	if !validRules(spec.Rules) {
		return fmt.Errorf("%w: invalid rules %q", ErrInvalidInput, spec.Rules)
	}
	return nil
}

const positiveInt64Mask uint64 = 0x7FFFFFFFFFFFFFFF

func generateSeed() (int64, error) {
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return 0, fmt.Errorf("read rand: %w", err)
	}
	return int64(binary.LittleEndian.Uint64(buf[:]) & positiveInt64Mask), nil
}
