# AI Player Plan

Add a "Play AI" mode backed by [`github.com/hegner123/gomoku-engine`](https://github.com/hegner123/gomoku-engine).
Human plays in the browser, engine runs in-process on the Go server, moves go over HTTP.

## Goals

- A fourth mode button "Play AI" alongside Alternating / Single color / Record.
- Pick color (Black / White) and difficulty (Master / Strong / Medium / Casual / Beginner) on start.
- Games are persisted and replayable via the existing games library.
- Freestyle rules at launch; Standard is a later additive option.
- Debug toggle to surface engine evaluation (score, depth, PV) for human inspection, available from Phase 1.

## Non-Goals

- No browser-side engine (no WASM build).
- No multi-user auth, no multi-instance server, no hot-standby failover.
- No opening book, no cloud-hosted engine, no HTTP engine-as-a-service.
- No attempt to make engine `Think` deterministic move-by-move during live play. Replay determinism comes from the `moves` table; replay does not rerun `Think`.

## Architecture

- Engine runs as a Go library, one `*gomoku.Engine` per active game, cached server-side in a map keyed by `game_id`.
- Engine is not concurrent-safe (per README). Each game has a dedicated `sync.Mutex` held for the duration of a `Think` call on that game.
- Cache-map mutations (insert, evict, lookup) are serialized by a separate map-level `sync.Mutex`, so a long-running `Think` on entry A cannot race an eviction targeting entry A.
- Each entry holds a refcount. Eviction is blocked while `refs > 0`. A request takes `+1` ref before releasing the map-level lock, so the entry it is about to use cannot be evicted out from under it.
- LRU eviction caps memory (engine is ~32 MB each). On cache miss or post-eviction, rehydrate a fresh `*Engine` and replay the persisted `moves` for that game via `Apply` only. Rehydration never calls `Think`.
- Engine lives in new package `internal/ai/`. Handlers are in a new file `ai_handlers.go` at the root, alongside the existing `handlers.go`.

### Why server-side, not WASM

- Engine binary + runtime would add several MB to the static bundle.
- `Think` is CPU-heavy and would block the browser main thread or need Web Workers.
- Server-side keeps the frontend thin and the engine state authoritative.

### Determinism

Per the engine README, `Think` is deterministic only when `MaxTime == 0 && RandomSeed == false && ctx` is not cancelled during the search.

- **Live play uses `MaxTime > 0`.** Live `Think` calls are non-deterministic by construction. This is acceptable: a live opponent will never replay the same position.
- **Replay is deterministic** because replay does not call `Think`. Replay re-`Apply`s the stored `moves` rows in order. The `seed` column is recorded for diagnostic "reproduce this game on a fresh engine" use; replay correctness does not depend on it.
- **Rehydration-on-cache-miss** for an in-progress game accepts that the new engine's transposition table is cold. The next `Think` may choose a different move than a hypothetical uninterrupted engine would have. This is not a correctness issue because no commitment to that next move has been written to the DB yet.
- **`Analysis.Elapsed` is informational** per the engine docs and must not be included in any golden-file test or persisted analysis record.

## Data Model

Migration `migrations/0002_ai_game.sql` adds columns to `games`. All `NOT NULL DEFAULT`'d so existing rows stay valid (satisfies the "no nullable columns without a default" rule). Membership validation for AI-only text columns happens at the API boundary, not via SQL CHECK, so values are easy to evolve. The `winner` column does get a CHECK constraint because its state machine is frozen.

| Column | Type | Default | Meaning |
|---|---|---|---|
| `ai_enabled` | INTEGER | 0 | 1 = AI game, 0 = human recording |
| `human_color` | TEXT | `''` | `'black'` or `'white'`; `''` when `ai_enabled = 0` |
| `difficulty` | TEXT | `''` | `master` / `strong` / `medium` / `casual` / `beginner`; `''` when `ai_enabled = 0` |
| `rules` | TEXT | `'freestyle'` | `'freestyle'` at launch; `'standard'` reserved |
| `seed` | INTEGER | 0 | Engine random seed for live play (diagnostic use) |
| `winner` | TEXT | `''` | `CHECK (winner IN ('', 'black', 'white', 'draw'))` |

Rollback (Down) drops each column.

`ai_enabled` is the authoritative "is this an AI game" signal; the other AI-only columns are interpreted only when `ai_enabled = 1`. Empty-string sentinels exist because SQLite TEXT columns compose poorly with NULL plus `NOT NULL DEFAULT`.

`seed` is stored as SQLite `INTEGER` (signed 64-bit) but the engine's `ThinkOptions.Seed` field is `uint64`. The adapter converts via `int64(seed)` on write and `uint64(row.Seed)` on read. The adapter generates seeds in the `int64`-safe range (`[0, 2^63 − 1]`) only; values above that are out of scope.

## Backend

### Package `internal/ai/`

- `Adapter` — owns `map[int64]*engineEntry`, the LRU list, a map-level `sync.Mutex`, and the eviction policy. One instance, wired in `main.go`.
- `type engineEntry struct { eng *gomoku.Engine; mu sync.Mutex; refs int; cancel context.CancelFunc; lastUsed time.Time }`
- `StartGame(ctx, spec AIGameSpec) (*db.Game, *Move, error)` — persists the game row, creates the engine, plays the opening move if `human_color == 'white'`. Game-row insert and the optional opening-move insert share one SQL transaction.
- `PlayMove(ctx, gameID int64, move Move) (engineMove *Move, analysis Analysis, winner string, error)` — pipeline: acquire entry ref, acquire entry mutex, `Apply` human move in-memory, run `Think`, `Apply` engine reply in-memory, then open ONE SQL transaction that inserts both moves and updates `winner` if terminal. On `Think` failure, no DB writes happen at all. Release entry mutex, release ref.
- `UndoPair(ctx, gameID int64) (removed int, err error)` — runs one SQL transaction that deletes the last human move and last engine move and sets `winner = ''`. After the transaction commits, calls `Close(gameID)` to evict the entry under the map-level mutex; `Close` blocks until `refs == 0` so the next request rehydrates from the post-undo `moves` rows. Returns `removed = 0` if the only move on the board is the engine's opening and the human has not yet played; in that case the cache entry is left in place.
- `Resign(ctx, gameID int64) error` — calls the entry's stored `cancel` to abort any in-flight `Think`, waits for the entry mutex to become free, sets `winner` to the AI's color on the game row, evicts the entry.
- `Close(gameID int64)` — eager eviction when a game ends. Blocks until `refs == 0`.
- Internal `rehydrate(game)` — `gomoku.New(rules)` + iterate `moves` + `Apply` each. Never calls `Think`.

### Coordinate conversion

The engine uses `gomoku.Move{Coord{X int8, Y int8}, Stone}` where `X` is the column and `Y` is the row. The DB schema stores `row int64, col int64`. The adapter converts on every boundary crossing:
- DB → engine: `Move{Coord{X: int8(row.Col), Y: int8(row.Row)}, stoneFor(color)}`
- engine → DB: `{row: int64(m.Coord.Y), col: int64(m.Coord.X)}`

The adapter bounds-checks both axes to `[0, 14]` before `int8` narrowing. The DB CHECK constraint already enforces this on insert; the adapter validates on read for defense-in-depth.

### Mutex and ctx cancellation lifetime

- The goroutine that calls `Think` is the goroutine that owns the entry mutex.
- The handler does NOT `defer entry.mu.Unlock()`. It unlocks explicitly only after `Think` has returned (success, error, or `ctx.Err()`).
- When a handler-level `context.WithTimeout` fires, the engine honors cancellation per its README and returns promptly. The owning goroutine then releases the mutex. The HTTP handler does not return until that sequence completes. A subsequent request on the same game will therefore block on the mutex only for the remaining cancellation-unwind time, not indefinitely.

### Think budgets by difficulty

Starting values; tune after real games.

| Level | MaxTime | MaxNodes |
|---|---|---|
| Beginner | 250ms | 2,000 |
| Casual | 500ms | 5,000 |
| Medium | 1s | 20,000 |
| Strong | 3s | 80,000 |
| Master | 6s | 200,000 |

`MaxNodes` is a hard ceiling so pathological positions still return in bounded time.
`MaxTime` is the live-play wall-clock cap. The handler's own `context.WithTimeout` is set to `MaxTime + 1s` so cancellation only fires if the engine fails to honor its own budget.
`MaxDepth` is left unset so the engine applies its built-in per-difficulty defaults (Master=10, Strong=8, Medium=6, Casual=4, Beginner=2). If future tuning requires a non-default depth, add it to the `ThinkOptions` construction and document the override alongside the budget table.

### New endpoints

- `POST /api/games/ai` — body `{name, humanColor, difficulty}`. Returns `{game, openingMove?}`. `openingMove` is present when `humanColor == 'white'`.
- `POST /api/games/{id}/ai/move` — body `{row, col}`. Returns `{humanMove, engineMove, analysis, winner?}`. `analysis` wire fields: `score` (from `Analysis.Score`, `int32`), `depth` (from `Analysis.Depth`, `int8`), `pv` (from `Analysis.PrincipalVariation`, a `[]Move` serialized as an array of `{row, col, color}` objects after coordinate conversion).
- `POST /api/games/{id}/ai/undo` — removes the last human+engine pair. Returns `{removed: 2}` normally; returns `{removed: 0}` if the board state is "engine opened, human has not played" or there are no moves.
- `POST /api/games/{id}/ai/resign` — marks the game as resigned. Returns `{winner: <ai color>}`.

Existing `/api/games/{id}/moves` (record-mode append) and `DELETE /api/games/{id}/moves/last` (record-mode undo) are extended with one server-side guard: both reject with `409 Conflict` when the target game's `ai_enabled = 1`. AI games must go through the AI endpoints so the engine cache stays in sync with the DB. Separating endpoints keeps error paths clean.

### Persistence contract

- `StartGame` uses one SQL transaction around the game-row insert and the optional opening-move insert.
- `PlayMove` runs `Think` BEFORE opening any SQL transaction. On `Think` success, one SQL transaction inserts the human move, inserts the engine move, and updates `winner` if terminal. On `Think` failure, no DB writes happen. There is no compensating-delete crash window.
- `UndoPair` uses one SQL transaction to remove both move rows and zero `winner`.
- `Resign` is a single `UPDATE games SET winner = ?` and does not touch `moves`.

## Frontend

### New mode: "Play AI"

- Add a fourth `.mode-btn` in the header controls: **Play AI**, beside Alternating / Single color / Record.
- Click reveals a minimal inline form (not a modal) under the controls row: name input, color radio, difficulty dropdown, **Start** / **Cancel** buttons.
- While in an AI game:
  - Top-level mode button flips to **Resign** (same UX shape as Record → Stop). Click calls `POST /api/games/{id}/ai/resign`, then returns the UI to Alternating mode.
  - Status line shows `AI · Strong · you: Black — your move`, or `…thinking…` during an in-flight request.
  - Undo button visible. The frontend dispatches Undo to `POST /api/games/{id}/ai/undo` when `state.aiGame != null`, and to `DELETE /api/games/{id}/moves/last` in record mode. Mode dispatch lives in one place in `static/app.js`.
  - Undo disabled when the server would return `removed = 0` (engine-only opening, no human move yet).
  - Clear and Save current are fully disabled (greyed out, no click handler) while in an AI game. The shape library remains clickable; each shape click opens the confirmation prompt "Loading a shape will exit the AI game. Continue?" (same pattern as the existing record→shape confirmation), and on confirm the AI mode exits before the shape loads.
  - Board border uses a distinct color (amber `#d08b3a`) to separate AI mode from Record (red) and Replay (blue).
- Games library shows AI games with a badge: `(AI · Strong)`. Replay works unchanged because moves are still rows in `moves`.

### Debug toggle

- Small checkbox in the header: **Show engine eval**. Off by default.
- State persists in `localStorage` under key `debug.showEval`.
- When on and in an AI game, the status line appends: `score: +120  depth: 8  pv: H8 H9 G8 …`.
- Hidden entirely when off. No engine introspection is offered in non-AI modes.
- Coordinates render in standard Gomoku notation (columns A–O skipping the letter I, rows 1–15, origin at bottom-left). One helper `coordToNotation({x, y})` in `static/app.js` owns the mapping.

### API client additions

In `static/app.js`:
- `api.createAIGame(spec)` → `POST /api/games/ai`
- `api.playAIMove(id, move)` → `POST /api/games/{id}/ai/move`
- `api.undoAIPair(id)` → `POST /api/games/{id}/ai/undo`
- `api.resignAIGame(id)` → `POST /api/games/{id}/ai/resign`
- `state.aiGame = { id, humanColor, difficulty, thinking: false }` new sub-state, null when not in an AI game.

### Error UX

- `Think` timeout or engine error: status flashes `AI thinking timed out — retry?` with a one-click retry that re-POSTs the same move. The server never persisted the human move on failure, so retry is safe and idempotent.
- Multi-tab conflict: two tabs driving the same game will cause board desync, because the second tab's `POST` will either be rejected (occupied cell) or applied to a different board state than its local UI shows. We accept this for v1 because this is a single-user local tool. Not framed as "last-write-wins."
- Engine illegal-move response (shouldn't happen): surface as a terminal error with the underlying engine message.

## Concurrency & memory

- Per-game mutex serializes `Think` calls on the same game. Cross-game concurrency is supported: two different games can `Think` in parallel.
- Engine read methods (`At`, `Turn`, `Winner`, `MoveCount`) are also not safe during a running `Think` on the same engine (per engine docs). Any diagnostic or status endpoint that inspects engine state must either take the entry mutex or call `Snapshot()` before starting the `Think`. The adapter exposes no read-without-lock path.
- Map-level mutex serializes insert, evict, and lookup on the engine cache.
- Entry refcounts prevent eviction while a request is still using the entry.
- LRU cap defaults to 32 engines (~1 GB worst case). Configurable via the `-ai-cache-size` flag.
- Eviction on: cap exceeded AND target entry `refs == 0`, game terminal (`winner` set), explicit `Close`, post-`UndoPair` rebuild.
- Rehydration cost: `O(moves_played)` calls to `Apply`. Fast relative to one `Think`, but the rehydrated engine's TT is cold; the first post-rehydrate `Think` may run closer to `MaxTime` than steady-state `Think`s at the same difficulty.

## Phasing

1. **Core AI game + rehydrate + debug toggle.** `StartGame`, `PlayMove` (Think-then-single-txn-commit), rehydration-on-cache-miss, debug toggle visible. UI: Play AI button, inline start form, move round-trip, shape library disabled in AI mode. Verify end-to-end games against Beginner, Medium, AND Master (do not rely on Medium-only testing to certify the budget table).
2. **Undo + Resign.** `UndoPair` and `Resign` endpoints wired to UI. Undo button disables when `removed = 0`. Resign cancels in-flight `Think`, marks `winner`.
3. **LRU + operational hardening.** LRU cap enforced via refcount-aware eviction. `context.WithTimeout` wired. Cross-game concurrency exercised. Document any first-post-rehydrate slowdown.
4. **Visual polish.** Terminal detection surfaces `winner` in the library. Amber border for AI mode. Replay badge. Tune budgets based on real-game feel.

Standard rules and any engine-hint affordances for human-vs-human modes are explicitly out of scope for v1.

## Testing

- Adapter unit tests:
  - **Replay equivalence.** Start a game, record N pairs via `PlayMove`, drop the cache, rehydrate, and assert byte-equality on the move-derived subset of `Snapshot()` (board cells, side-to-move, move count, terminal state). Before writing the test, confirm against the engine README that `Snapshot()` excludes search state (transposition table, killer moves, history heuristic). If `Snapshot()` includes search state, replace the assertion with a per-cell board comparison plus `Turn()`, `MoveCount()`, and `Winner()` equality.
  - **`UndoPair` round-trip.** Play 3 pairs, undo 1, play 1 more pair. Assert the two DELETE'd rows are correct and the board remains self-consistent. Do NOT assert the engine's post-undo replies match the pre-undo replies — cold TT after rebuild makes that non-deterministic.
  - **Undo at engine-only opening.** Engine opens (human is white), user has not played; `UndoPair` returns `{removed: 0}`, board state unchanged.
  - **Resign.** Start a `Think`, call `Resign`, assert `PlayMove` returns `ctx.Err()`, `winner` is set on the game row, entry is evicted.
  - **Cross-game concurrency.** Two different games `PlayMove` in parallel; both complete, entries remain independent.
  - **Refcount vs eviction.** Flood the cache to force eviction while an entry's mutex is held and `refs > 0`; assert eviction is deferred until `refs == 0`.
- Handler integration tests using `httptest`: start AI game → play moves → undo → resign. Assert DB state at each step.
- Frontend smoke test via shakespeare: start AI game, play 3 moves, verify engine responses render, toggle debug view, resign.

## Dependents to Update

Changes to the `games` schema and new AI endpoints touch code that is currently unaware of AI games. Address each during the implementation phase noted.

- **`internal/db/models.go` `Game` struct** (Phase 1) — regenerating sqlc after migration `0002_ai_game.sql` widens the struct with `AiEnabled`, `HumanColor`, `Difficulty`, `Rules`, `Seed`, `Winner`. Endpoints that return `db.Game` directly (`handleGetGame` in `handlers.go:82`, `handleCreateGame` in `handlers.go:146`) and the embedded `gameDetailResponse` in `handlers.go:63` will serialize the new fields onto non-AI games. Defaults keep them stable (`0` / `''`) so clients see predictable types.
- **`queries.ListGames` row shape** (Phase 1) — `ListGamesRow` in `internal/db/games.sql.go:56` must include `ai_enabled` and `difficulty` so the frontend library badge (`static/app.js` `renderGames`) can render `(AI · Strong)`. Update `queries/games.sql` and regenerate sqlc.
- **`handleDeleteLastMove` in `handlers.go:218`** (Phase 1) — add the `409 Conflict` guard when `ai_enabled = 1`. Prevents stray record-mode undo from desyncing the engine cache.
- **`handleAppendMove` in `handlers.go:169`** (Phase 1) — same `409 Conflict` guard when `ai_enabled = 1`. Keeps the append endpoint record-mode only.
- **Routing in `main.go:89`** (Phase 1) — AI routes register via a new `registerAIRoutes(mux, queries, adapter)` called from `buildHandler`. `registerGameRoutes` in `handlers.go:54` is not extended.
- **Frontend `renderGames` in `static/app.js:503`** (Phase 4) — read `g.ai_enabled` and `g.difficulty` from each `ListGamesRow` and render the `(AI · Strong)` badge when set.

## Open items (not blocking v1)

- Opening-move cache per difficulty — micro-optimization, skip for now.
- Resign vs. "end game" button wording — revisit after live testing.
- Engine upgrade path: if the engine changes scoring units, historical `analysis` displays on old replays may be misleading. We don't store per-move analysis today; flag if we add it later.
- Pending-AI-reply startup reconciliation: not needed given single-transaction persistence, but worth reconsidering if we ever split the txn.
