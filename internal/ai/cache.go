package ai

import (
	"container/list"
	"context"
	"database/sql"
	"sync"
	"time"

	gomoku "github.com/hegner123/gomoku-engine"

	"gomoku-practice/internal/db"
)

const DefaultCacheSize = 32

type engineEntry struct {
	gameID   int64
	eng      *gomoku.Engine
	rules    gomoku.Rules
	mu       sync.Mutex
	refs     int32
	cancel   context.CancelFunc
	lastUsed time.Time
	lruElem  *list.Element
}

// Adapter owns the per-game engine cache. One instance is wired in main.
type Adapter struct {
	db       *sql.DB
	queries  *db.Queries
	capacity int

	mu      sync.Mutex
	cond    *sync.Cond
	entries map[int64]*engineEntry
	lru     *list.List // Front = most recently used.
}

func NewAdapter(database *sql.DB, queries *db.Queries, capacity int) *Adapter {
	if capacity <= 0 {
		capacity = DefaultCacheSize
	}
	a := &Adapter{
		db:       database,
		queries:  queries,
		capacity: capacity,
		entries:  make(map[int64]*engineEntry, capacity),
		lru:      list.New(),
	}
	a.cond = sync.NewCond(&a.mu)
	return a
}

// acquire returns an entry with refs incremented. The caller MUST call
// release when done. If the game is not cached, rehydrates from moves.
func (a *Adapter) acquire(ctx context.Context, game db.Game) (*engineEntry, error) {
	a.mu.Lock()
	if e, ok := a.entries[game.ID]; ok {
		e.refs++
		e.lastUsed = time.Now()
		a.lru.MoveToFront(e.lruElem)
		a.mu.Unlock()
		return e, nil
	}
	a.mu.Unlock()

	eng, err := a.rehydrate(ctx, game)
	if err != nil {
		return nil, err
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	// Re-check in case another request populated while we rehydrated.
	if e, ok := a.entries[game.ID]; ok {
		e.refs++
		e.lastUsed = time.Now()
		a.lru.MoveToFront(e.lruElem)
		return e, nil
	}
	a.evictUntilBelowCap()
	e := &engineEntry{
		gameID:   game.ID,
		eng:      eng,
		rules:    rulesEnum[game.Rules],
		refs:     1,
		lastUsed: time.Now(),
	}
	e.lruElem = a.lru.PushFront(e)
	a.entries[game.ID] = e
	return e, nil
}

// insertFresh installs a freshly-constructed engine in the cache with
// refs = 0. Used by StartGame, which builds the engine (and optionally
// plays the opening move) BEFORE any handler request touches it.
func (a *Adapter) insertFresh(gameID int64, eng *gomoku.Engine, rules gomoku.Rules) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.evictUntilBelowCap()
	e := &engineEntry{
		gameID:   gameID,
		eng:      eng,
		rules:    rules,
		refs:     0,
		lastUsed: time.Now(),
	}
	e.lruElem = a.lru.PushFront(e)
	a.entries[gameID] = e
}

func (a *Adapter) release(gameID int64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	e, ok := a.entries[gameID]
	if !ok {
		return
	}
	e.refs--
	if e.refs <= 0 {
		e.refs = 0
		a.cond.Broadcast()
	}
}

// Close evicts the entry eagerly. Blocks until refs == 0.
func (a *Adapter) Close(gameID int64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for {
		e, ok := a.entries[gameID]
		if !ok {
			return
		}
		if e.refs == 0 {
			a.lru.Remove(e.lruElem)
			delete(a.entries, gameID)
			return
		}
		a.cond.Wait()
	}
}

// cancelInflight aborts an in-flight Think on the given game without
// blocking. Holds only the map mutex, never the entry mutex.
func (a *Adapter) cancelInflight(gameID int64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	e, ok := a.entries[gameID]
	if !ok || e.cancel == nil {
		return
	}
	e.cancel()
}

// evictUntilBelowCap drops zero-refcount entries from the LRU tail
// until the cache is under capacity. Caller holds a.mu.
func (a *Adapter) evictUntilBelowCap() {
	for len(a.entries) >= a.capacity {
		if !a.evictOldestZeroRef() {
			return
		}
	}
}

func (a *Adapter) evictOldestZeroRef() bool {
	for e := a.lru.Back(); e != nil; e = e.Prev() {
		entry, ok := e.Value.(*engineEntry)
		if !ok {
			continue
		}
		if entry.refs == 0 {
			a.lru.Remove(e)
			delete(a.entries, entry.gameID)
			return true
		}
	}
	return false
}

// rehydrate rebuilds an engine from persisted moves. Never calls Think.
func (a *Adapter) rehydrate(ctx context.Context, game db.Game) (*gomoku.Engine, error) {
	rules, ok := rulesEnum[game.Rules]
	if !ok {
		return nil, errInvalidRules(game.Rules)
	}
	moves, err := a.queries.ListMovesByGame(ctx, game.ID)
	if err != nil {
		return nil, err
	}
	eng := gomoku.New(rules)
	for _, m := range moves {
		c, cerr := toCoord(int(m.Row), int(m.Col))
		if cerr != nil {
			return nil, cerr
		}
		if !validColor(m.Color) {
			return nil, errInvalidMoveColor(m.MoveNumber, m.Color)
		}
		mv := gomoku.Move{Coord: c, Stone: stoneFor(m.Color)}
		if err := eng.Apply(mv); err != nil {
			return nil, errRehydrate(m.MoveNumber, err)
		}
	}
	return eng, nil
}
