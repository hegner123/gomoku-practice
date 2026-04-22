# UI Refactor Plan

Rebuild the frontend around a fixed left sidebar so the board owns
every vertical pixel of the viewport. Libraries move to dedicated
full-stage screens with client-side search and filter. Inline forms
and confirmations move to native `<dialog>` modals so nothing else can
grow or shrink the stage.

## Scope

Single-user local tool. The current database holds **12 games, 1
shape, 182 moves**. Server-side pagination, filter predicates, LIKE
search, and new indexes are deferred to Open Items with a concrete
trigger (see "Future backend scaling"). Everything in v1 is
client-side or a UI shell/dialog change. The API response shape
(bare JSON array from `handleListGames` / `handleListShapes`) does
not change in v1.

## Goals

- Board is always centered, square, and uses the full available height
  minus the sidebar's horizontal footprint. No vertical chrome.
- Zero scrolling on any routine view at viewports >= 640x600.
- Games and Shapes become separate routes with their own search,
  filter, and scroll affordances. All client-side.
- Library lists stay responsive at current scale (up to the 1000-row
  trigger defined in Open Items > Future backend scaling) without a
  JS framework and without server-side pagination.
- New AI Game and every confirmation prompt become native `<dialog>`.
- Keep a single-file `static/app.js` and single-file `static/style.css`.
  If `app.js` passes ~1800 lines post-refactor, split at the region
  boundaries listed in Frontend > File layout.

## Non-Goals

- No native-app / Electron wrapper.
- No multi-select, no drag-reorder, no bulk edit in library views.
- No WebSockets. Counts refresh on navigation, not live.
- No command-palette or keyboard shortcut system beyond these two:
  Esc closes dialog, Enter submits dialog. No other keyboard handlers
  are added in v1. Full keyboard nav is a later pass.
- No theming / skin system; the existing dark palette stays.
- No drawer pattern for phones in the first cut (deferred).
- **No server-side pagination, new indexes, or new migrations in v1.**
  Trigger for reopening is in Open Items > "Future backend scaling."
- **No API response-shape change in v1.** `GET /api/games` and
  `GET /api/shapes` continue to return bare arrays.

## Architecture

### Shell

Single-page-app with three virtual views sharing one DOM shell:

| Route        | Primary stage content | Sidebar state |
|--------------|-----------------------|---------------|
| `#/play`     | Board + dialogs       | play-contextual block visible |
| `#/games`    | Games library screen  | library nav highlighted |
| `#/shapes`   | Shapes library screen | library nav highlighted |

Play-state (`state.stones`, `state.aiGame`, `state.replay`, etc.) is
preserved across navigation. Switching to a library screen hides the
board DOM but leaves state intact; switching back shows exactly what
the user was looking at.

### Routing

`window.location.hash` drives the view. Format:

```
#/play
#/games?q=smoke&ai=1&difficulty=strong
#/shapes?q=cross
```

A single `navigate(view, params)` function:

1. Cancels any in-flight AI move via `AbortController` (see
   Navigation and cancellation below).
2. Updates `state.view` and the URL hash.
3. Toggles `hidden` on `#play-stage`, `#games-stage`, `#shapes-stage`.
4. Calls the view's `render()` function.

`window.addEventListener("hashchange", ...)` mirrors browser
back/forward into `navigate()`.

### Layout

CSS grid on `<body>`, with `dvh` as the primary height and `vh` as a
fallback so iOS Safari / Android Chrome URL-bar animations do not
clip content:

```
body {
    display: grid;
    grid-template-columns: var(--sidebar-w) 1fr;
    height: 100vh;   /* fallback for browsers that lack dvh */
    height: 100dvh;  /* dynamic viewport on modern browsers */
    overflow: hidden;
}
aside.sidebar { grid-column: 1; overflow-y: auto; }
main.stage    { grid-column: 2; overflow: hidden; }
```

Sidebar width CSS variables:

- `--sidebar-w: 240px` default
- `@media (max-width: 1000px) { --sidebar-w: 56px; }` icon-rail
- `@media (max-height: 700px) { .brand-title { display: none; } }`

Board sizing inside `main.stage`:

```
.board-wrap {
    display: flex; align-items: center; justify-content: center;
    height: 100%;
}
#board {
    width: min(100%, 100vh);
    aspect-ratio: 1 / 1;
}
```

**Invariant (do not simplify):** `width: min(100%, 100vh)` is chosen
because `100%` is width-constrained by `main.stage` (grid column 2)
and `100vh` is height-constrained by body. `aspect-ratio: 1 / 1`
derives the height from whichever is smaller. Replacing either term
breaks the square-and-fits-viewport guarantee.

### Sidebar anatomy

```
<aside class="sidebar">
  <div class="brand">Gomoku</div>
  <nav class="sidebar-nav">
    <button data-view="play">Play</button>
    <button data-view="games"> Games <span class="count"></span></button>
    <button data-view="shapes">Shapes <span class="count"></span></button>
  </nav>

  <section class="play-only">             <!-- contextual -->
    <div class="mode-group">
      <button data-mode="alternating">Alt</button>
      <button data-mode="single">Single</button>
      <button data-mode="record">Record</button>
      <button data-mode="ai">Play AI</button>
    </div>
    <div class="actions">
      <button id="undo" hidden>Undo</button>
      <button id="clear">Clear</button>
      <button id="save-shape" disabled>Save current</button>
    </div>
  </section>

  <section class="status">
    <div id="status"></div>
    <div id="eval-line" hidden></div>      <!-- AI debug line -->
  </section>

  <button class="settings" title="Settings">(gear)</button>
</aside>
```

- Play-only section hides under library routes.
- Replay controls (first/prev/slider/next/last) are moved from their
  current board-adjacent location (inside `.board-container` in
  today's HTML) into the play-only sidebar section, replacing the
  mode-group while `state.replay` is set. **This is a deliberate UX
  change**, motivated by the "no vertical chrome around the board"
  goal. Board remains unobstructed during replay.
- `.brand-title` is the text span inside `.brand`; the container stays
  so the collapsed icon-rail keeps its top anchor.

Icon-rail mode (< 1000px width) turns text labels off and icons on
via `[data-view]::before` content. Nothing shifts position; only
widths and label visibility change.

### Dialogs

Three native `<dialog>` elements live at the end of `<body>`:

| ID                  | Purpose                                           |
|---------------------|---------------------------------------------------|
| `#new-ai-dialog`    | Name + color + difficulty + Start/Cancel.         |
| `#confirm-dialog`   | Generic title + message + confirm/cancel labels.  |
| `#settings-dialog`  | Engine-eval toggle and future prefs.              |

Helper functions:

```
function showConfirm({
    title,
    message,
    confirmLabel = "OK",
    cancelLabel  = "Cancel",
    destructive  = false,
}) -> Promise<bool>

function showNewAIDialog(defaults) -> Promise<spec | null>
function showSettings()
```

`showConfirm` replaces every `window.confirm` site (resign, delete
shape, delete game, exit-AI-on-load). `showNewAIDialog` replaces the
inline form, seeds its fields from localStorage and the passed
defaults, and resolves with the spec or `null` on cancel.

#### Dialog return-value contract

`<dialog>` elements close on Esc with an empty `returnValue`. The
helpers normalize this:

- Confirm button submit handler sets `returnValue = "confirm"` and
  calls `dlg.close()`. `showConfirm` resolves `true`.
- Cancel button sets `returnValue = "cancel"`. `showConfirm` resolves
  `false`.
- Esc key sets `returnValue = ""` (browser default). `showConfirm`
  resolves `false` (any non-`"confirm"` returnValue resolves false).
- The AI dialog's form submit sets `returnValue = "submit"`;
  `showNewAIDialog` resolves with the spec when `returnValue ===
  "submit"` and resolves `null` for every other value including `""`
  (Esc) and `"cancel"`.

Do not add a `cancel` event handler in v1. Esc-close proceeds via the
browser default and the return-value contract above. Future additions
may attach one if a validation-in-progress needs to hold the dialog
open.

#### State re-check after await

`window.confirm` is synchronous; `showConfirm` is not. Every callsite
that `await`s `showConfirm` and then mutates or calls the server MUST
re-validate the state preconditions it depends on after the await.

Pattern:

```js
// WRONG: state.aiGame could have been cleared during the await.
if (!await showConfirm({...})) return;
await api.resignAIGame(state.aiGame.id);

// CORRECT:
if (!await showConfirm({...})) return;
if (!state.aiGame || state.aiGame.winner) return; // re-check
await api.resignAIGame(state.aiGame.id);
```

The 8 existing `confirm()` sites in `static/app.js` (lines 404, 586,
749, 752, 770, 781, 786, 800) each get a migration plus an explicit
re-check of the precondition that callsite depends on. Specifically:

| File:line (current) | Precondition to re-check after await       |
|---------------------|--------------------------------------------|
| app.js:404 (setMode "ai")          | `state.aiGame && !state.aiGame.winner` |
| app.js:586 (handleAIResign)        | `state.aiGame && !state.aiGame.winner` |
| app.js:749 (onLoadShape, record)   | `state.mode === "record" && state.recording` |
| app.js:752 (onLoadShape, ai)       | `state.aiGame`                         |
| app.js:770 (onDeleteShape)         | (no state dep; proceed)                |
| app.js:781 (onLoadGame, record)    | `state.mode === "record" && state.recording` |
| app.js:786 (onLoadGame, ai)        | `state.aiGame`                         |
| app.js:800 (onDeleteGame)          | (no state dep; proceed)                |

### Navigation and cancellation

`navigate(view, params)` does not block nor prompt. Two edge cases
require explicit handling:

**1. Pending AI move during navigation.** `handleAIBoardClick` sends a
POST to `/api/games/:id/ai/move` that may take several seconds. If the
user navigates to `#/games` mid-flight, the fetch's `.then()` must not
mutate play-state silently.

The AI-move fetch uses `AbortController`:

```js
async function handleAIBoardClick(row, col) {
    // (existing optimistic placement of human stone)
    const ctrl = new AbortController();
    state.pending.aiMoveAbort = ctrl;
    let resp;
    try {
        resp = await api.playAIMove(state.aiGame.id, human, { signal: ctrl.signal });
    } catch (err) {
        if (err.name === "AbortError") {
            // Rollback: delete the optimistic stone from state.stones,
            // decrement humanMovesPlayed, reset nextColor to human, and
            // call renderStones() + updateStatus().
            rollbackHumanMove(key, human.color);
            return;
        }
        // For non-abort errors: call the existing rollback in
        // handleAIBoardClick (see the current static/app.js error branch
        // around line 553-562 which already deletes the stone and
        // restores nextColor) and surface the error via the existing
        // status pathway. Do not introduce new error-handling behavior.
    } finally {
        if (state.pending.aiMoveAbort === ctrl) state.pending.aiMoveAbort = null;
    }
    // (existing response handling)
}
```

`navigate()` calls `cancelPendingAIMove()` at the top: if a controller
is live, abort it and roll back the optimistic human stone. The user
returns to `#/play` with the board in its pre-click state, not a
half-applied move.

**2. Mutation-triggered count refresh.** When the user deletes a game
or shape from the library view, decrement the sidebar count badge
optimistically in the same handler, after the API call succeeds:

```js
await api.deleteGame(id);
if (state.counts.games !== null) state.counts.games -= 1;
renderSidebarCounts();
```

Counts fully refresh on next navigation that triggers a list fetch.

### Library screens

Both `#/games` and `#/shapes` share a scaffold:

```
<main id="games-stage" class="stage library" hidden>
  <header class="library-header">
    <h2>Games</h2>
    <input type="search" id="games-search" placeholder="Search...">
  </header>
  <div class="library-filters">
    <!-- games-only: AI/Record chips, difficulty, winner -->
  </div>
  <ul id="games-list" class="library-list"></ul>
  <div id="games-footer" class="library-footer"></div>
</main>
```

- Search input is debounced at exactly 250ms and pushes to the URL.
- Filters are rendered from a config so games and shapes can share
  the filter-chip code with different option sets.
- Full list is fetched on route entry (or on first entry, then
  re-used until a mutation invalidates it). No infinite scroll in v1.
  At 12 rows today and at 1000 rows (the Open Items > Future backend
  scaling trigger), the browser renders all items in a single pass
  without jank.
- Fixed row height of 48px via CSS for alignment. `content-visibility:
  auto` is intentionally **not** used: it would collapse off-screen
  rows during filter transitions and fight the `.hidden` class the
  filter applies per-row. If row count growth demands virtualization
  in a future pass, introduce it together with server-side pagination
  (see Open Items).
- Footer shows `Showing N of M` when a filter is applied, else hidden.

#### List states

The list `<ul>` renders one of four states:

- **Loading**: `<li class="loading">Loading…</li>` while
  `state.games.rows === null` (initial fetch in flight).
- **Empty (no data)**: `<li class="empty">No games yet.</li>` when
  the fetch returned `[]`.
- **Empty (filtered)**: `<li class="empty">No games match your search.</li>`
  when the filter yields nothing against a non-empty dataset.
- **Error**: `<li class="error">Could not load games: <msg>
  <button class="retry">Retry</button></li>`. The retry button
  clears the error and re-fires the fetch.

`state.games.rows === null` distinguishes "not yet fetched" from `[]`
("fetched, empty"), which drives the Loading-vs-Empty choice.

#### Row actions

Clicking a row **loads** the item (replay the game, load the shape
onto the board) and navigates back to `#/play`. A trailing `x` delete
button is a secondary action. The exact call is:

```js
await showConfirm({
    title: "Delete game?",      // or "Delete shape?" for shapes
    message: "This cannot be undone.",
    destructive: true,
    confirmLabel: "Delete",
});
```

Long item names truncate to a single line via `white-space: nowrap;
overflow: hidden; text-overflow: ellipsis;`; a `title` attribute
holds the full text. Fixed row height of 48px keeps layout stable
during filter/unfilter transitions.

## Backend

**No backend changes in v1.** `handleListGames` (handlers.go:68),
`handleListShapes` (handlers.go:371), and the underlying sqlc queries
(`queries/games.sql:14-21`, `queries/shapes.sql:9-12`) continue to
return the existing bare-array shape. No new migration, no new
indexes, no new query params.

### Why not server-side pagination in v1

- Current database: 12 games, 1 shape, 182 moves.
- Rendering 1000 rows of a `<ul>` with 48px fixed-height `<li>` items
  is below the perceptual threshold and does not require
  virtualization in v1.
- Client-side filter on 1000 rows using `String.prototype.includes`
  is sub-millisecond.
- Introducing server-side pagination requires: breaking the API
  shape, two new sqlc queries, Go parameter parsing with range
  validation, LIKE-escape handling, five new indexes, and an
  `IntersectionObserver` sentinel. That investment is not justified
  at the current or projected scale.

The trigger for reopening this work is in Open Items > "Future
backend scaling."

## Frontend

### File layout

Stay single-file, with a documented split threshold:

- `static/app.js`, grown with comment-delimited regions:
  ```
  // region: state
  // region: router
  // region: sidebar
  // region: play-view
  // region: games-view
  // region: shapes-view
  // region: dialogs
  // region: api
  ```
- **Split threshold**: if `app.js` exceeds 1800 lines after the
  refactor, split at region boundaries into:
  - `static/app.js` (init + state + router)
  - `static/play.js`
  - `static/library.js` (games + shapes views)
  - `static/dialogs.js`

  Load order via sequential `<script defer>` tags in `index.html` at
  the end of `<head>`; no bundler. All modules assume DOM is ready at
  script execution. Defer the split until the threshold is reached
  rather than pre-splitting.
- `static/style.css`, rewritten around the grid shell.
- `static/index.html`, rewritten. One `<aside class="sidebar">`, one
  `<main class="stage">` with three child `<section>`s (one per view),
  and the three `<dialog>` elements.

### State additions

```
state.view    = "play" | "games" | "shapes"
state.games   = { q, filters: { ai, difficulty, winner },
                  rows: null | [...], error: null | string,
                  loading: false }
state.shapes  = { q, rows: null | [...], error: null | string,
                  loading: false }
state.counts  = { games: null, shapes: null } // sidebar badges
state.dialogs = { open: null }
state.pending = { aiMoveAbort: null }         // AbortController
```

`state.games.rows === null` means "not yet fetched"; `[]` means
"fetched and empty". This drives the loading-vs-empty UI state.

Play-state (`stones`, `mode`, `nextColor`, `aiGame`, `replay`,
`debugEval`, etc.) stays exactly as today.

### API client

The existing zero-arg list calls stay. Only `playAIMove` gains a
`{ signal }` option for cancellation:

```js
api.listGames()    // unchanged: bare-array response
api.listShapes()   // unchanged: bare-array response

api.playAIMove: (gameId, move, opts = {}) => apiJSON(
    `/api/games/${gameId}/ai/move`,
    {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(move),
        signal: opts.signal,
    },
),
```

`apiJSON` is extended to forward `signal` to `fetch`.

Sidebar counts come from the list responses: on a successful
`listGames()` fetch, `state.counts.games = rows.length`. No separate
count endpoint.

### Router

```js
function navigate(view, params = {}) {
    cancelPendingAIMove();
    state.view = view;
    const query = new URLSearchParams(params).toString();
    const target = query ? `#/${view}?${query}` : `#/${view}`;
    if (location.hash !== target) location.hash = target;
    renderView();
}

function renderView() {
    document.getElementById("play-stage").hidden = state.view !== "play";
    document.getElementById("games-stage").hidden = state.view !== "games";
    document.getElementById("shapes-stage").hidden = state.view !== "shapes";
    document.querySelectorAll(".sidebar-nav [data-view]").forEach(b => {
        b.classList.toggle("active", b.dataset.view === state.view);
    });
    if (state.view === "games") renderGamesView();
    if (state.view === "shapes") renderShapesView();
    // play view renders via existing updateStatus/updateModeUI paths.
}

function cancelPendingAIMove() {
    const ctrl = state.pending.aiMoveAbort;
    if (!ctrl) return;
    ctrl.abort();
    state.pending.aiMoveAbort = null;
}

window.addEventListener("hashchange", handleHashChange);
```

On load, `handleHashChange()` parses `location.hash` and calls
`navigate()` once with the initial view + params.

### Dialog helpers

```js
async function showConfirm({
    title,
    message,
    confirmLabel = "OK",
    cancelLabel  = "Cancel",
    destructive  = false,
}) {
    const dlg = document.getElementById("confirm-dialog");
    dlg.querySelector(".title").textContent = title;
    dlg.querySelector(".message").textContent = message;
    const confirmBtn = dlg.querySelector(".confirm");
    confirmBtn.textContent = confirmLabel;
    confirmBtn.classList.toggle("destructive", destructive);
    dlg.querySelector(".cancel").textContent = cancelLabel;
    return new Promise((resolve) => {
        const onClose = () => {
            dlg.removeEventListener("close", onClose);
            resolve(dlg.returnValue === "confirm");
        };
        dlg.addEventListener("close", onClose);
        dlg.showModal();
    });
}
```

Destructive confirmations (delete game, delete shape, resign) pass
`destructive: true` and a verb-specific `confirmLabel` ("Delete",
"Resign"). CSS styles `.destructive` with a red background and
contrasting text.

Every existing `confirm(...)` call is migrated to `await
showConfirm({...})` and is followed by the state re-check documented
above.

## Responsive

Three breakpoints, controlled via CSS custom properties and a single
media query each:

- `min-width: 1000px`, full sidebar (240px), text labels.
- `700 <= width < 1000px`, icon-rail (56px), label-less.
- `height < 700px`, brand title hidden to reclaim ~40px on laptops.

Below 700px width the plan is the drawer pattern (icon rail +
slide-in panel on a toggle button). That's explicitly out of scope
for v1 and tracked under Open Items.

The status block stays visible in both sidebar widths; in icon-rail
mode it becomes a narrow stack of icons where each icon sets a native
`title` attribute with the full label, and the AI debug line
truncates via `white-space: nowrap; overflow: hidden; text-overflow:
ellipsis;`.

Body height uses `100dvh` with a `100vh` fallback (see Layout above)
so iOS Safari and iPadOS URL-bar chrome does not clip the board.

## Phasing

Incremental. Each phase ships in a working state. Phase numbering
reflects the current plan; **the previously-numbered Phase 4 (backend
scaling) is deferred** to Open Items.

### Phase 1, Shell + routing

- New `index.html` skeleton: sidebar, three stages, three dialogs
  (empty stubs).
- Grid-based CSS shell with `dvh`/`vh` body height.
- Hash router + `navigate()` with `cancelPendingAIMove()` hook (the
  AbortController is wired in Phase 2 when the AI dialog migration
  happens).
- Play stage renders board (reused from current code).
- Sidebar mode-group + actions wired to existing handlers.
- Library routes render an empty placeholder page.

### Phase 2, Dialogs + cancellation

- `<dialog>` shells for New AI, confirm, settings with the return-value
  contract implemented.
- Port `openAIStartForm` / `onAIStartSubmit` to `showNewAIDialog`.
- Port every `confirm(...)` to `showConfirm(...)`:
  - Destructive styling on delete-game, delete-shape, resign.
  - Add explicit state re-check after each await (see table above).
- Wire `AbortController` into `playAIMove`; `navigate()` cancels
  in-flight requests and rolls back the optimistic human stone.
- Wire Settings dialog to hold the "Show engine eval" toggle.
- Remove the inline form and "Show engine eval" checkbox from the
  sidebar.
- The sidebar `[data-mode="ai"]` button label cycles between "Play
  AI" (no active game), "Resign" (active AI game), and "Play again"
  (finished AI game). This mirrors current behavior at app.js:335-347;
  only the selector changes.

### Phase 3, Library screens (client-side)

- Render the current list inside the new library scaffolds.
- Client-side search (debounced 250ms, URL-synced).
- Filter chips present and operate on client-side state.
- Row actions: load (replay/apply) and delete-with-confirm.
- Loading / empty / search-empty / error-with-retry list states.
- Sidebar counts set from list-response length on fetch; decrement
  optimistically on delete.

### Phase 4, Responsive polish

- Icon-rail CSS + icons.
- Brand-hide rule for short viewports.
- Shakespeare smoke across wide / medium / narrow viewports.
- Real-device sanity at viewport 1024x768 (iPad landscape). Phone
  drawer pattern (width < 700px) remains out of scope; see Open Items.

## Testing

### Go (backend)

Unchanged. No new backend tests in v1 (no backend code changes).

### Client-state

`static/tests/client_state.test.js` is 821 lines today. The refactor
removes DOM IDs and button-text assertions it pins (`#ai-start-form`
at lines 176/192/524; `#debug-eval` at lines 338/343; `#mode-ai`
button text "Play AI" / "Resign" / "Play again" at lines 440/450/460)
and adds the new test groups enumerated below. **Budget this as work
equal in scope to the implementation, not a "companion update."** The
same PR ships both.

New groups to add:

- `navigate` updates `state.view` and `location.hash` for each route.
- `handleHashChange` parses params into `state.games` / `state.shapes`.
- Search debounce collapses rapid key events into one filter pass
  (250ms).
- `showConfirm` resolves `true` for `returnValue === "confirm"`,
  `false` for `"cancel"`, `false` for `""` (Esc).
- `showConfirm` applies the `destructive` class on the confirm button
  when the flag is true.
- After `await showConfirm` resolves, the follow-up handler re-reads
  state before acting. Test: stub `showConfirm` to return a Promise
  that, when resolved, first sets `state.aiGame = null` then yields
  `true`. Assert the resign callsite observes the mutation and no-ops
  instead of calling `api.resignAIGame`.
- `showNewAIDialog` resolves with the spec on submit and `null` on
  cancel / Esc.
- `cancelPendingAIMove` aborts the in-flight `playAIMove` and rolls
  back the optimistic human stone from `state.stones`.
- Sidebar counts update after navigation from play to games.
- Deleting a game decrements the cached sidebar count with no
  additional network round trip.
- Sidebar nav receives the `active` class in icon-rail mode
  (classList assertion; visual presentation covered by Shakespeare).

### Shakespeare smoke

- Play view at 1440x900: board fills height; no scroll.
- Play view at 900x700: sidebar collapses to icon rail; board still
  fills height.
- Play view at 600x600 height: brand title hidden.
- Games view with 50 seeded rows: client-side filter narrows list.
  Measure with `performance.now()` around the filter-and-render call;
  assert < 100ms.
- Search debounce: typing "smoke" triggers one filter pass after
  250ms.
- Resign confirm uses the new `<dialog>` with the destructive
  styling, not a browser prompt.

## Migration & Dependents

This is a near-total rewrite of the frontend. Backend is unchanged in
v1.

- **`static/index.html`**, rewritten.
- **`static/style.css`**, rewritten around the grid shell. Preserve
  these class names from the current stylesheet: stone colors
  (`.stone.black`, `.stone.white`), board grid lines, and star-point
  markers. All other classes are discarded and re-introduced only as
  needed.
- **`static/app.js`**, regions added; all DOM IDs checked against the
  new HTML.

### Dependents to Update

DOM elements the current `static/index.html` and `static/app.js` rely
on that must be migrated or removed in the rewrite. Every item below
is confined to files the plan already lists as rewritten; this table
is for implementer cross-check:

| Current element           | Fate in refactor                      | Used by (file:line) |
|---------------------------|---------------------------------------|---------------------|
| `#mode-record`            | replaced by sidebar `[data-mode="record"]` | app.js:316, 330, 1022 |
| `#mode-ai`                | replaced by sidebar `[data-mode="ai"]`; pinned by test | app.js (mode-handling), client_state.test.js:440, 450, 460 |
| `#ai-start-form`          | replaced by `#new-ai-dialog`          | app.js:452, 468, 1043; client_state.test.js:176, 192, 524 |
| `#ai-name`, `#ai-start`, `#ai-cancel`, `#ai-difficulty`, `input[name="ai-color"]` | become fields inside `#new-ai-dialog` | app.js:457, 463, 464, 471, 476, 478, 481, 1044 |
| `#debug-eval`             | moved into `#settings-dialog`         | app.js:1055, 1076; client_state.test.js:338, 343 |
| `#save-shape`             | retained, re-homed into sidebar `.actions` | app.js:302, 1054 |
| `.board-container`        | removed (replay controls move to sidebar; board lives in `.board-wrap` inside `main.stage`) | index.html:53 |
| `#hint`                   | retained; placed inside `.status` section of sidebar, below `#status` and above `#eval-line` | app.js:351 |
- **`static/tests/client_state.test.js`**, rewritten (similar scope
  to implementation; see Testing > Client-state).
- **`handlers.go`**, unchanged.
- **`queries/games.sql` + `queries/shapes.sql`**, unchanged.
- **`internal/db/*`**, unchanged.
- **`ai_handlers_test.go` + adversarial variant**, unchanged.
- **`AI_PLAYER_PLAN.md`**, unchanged, still accurate.

## Open items

- Right-sidebar option (user preference toggle), v2.
- Phone drawer pattern (width < 700px), v2.
- Keyboard nav: `/` focuses search, arrow keys move selection, Enter
  loads, Del deletes, v2.
- Bulk delete / multi-select, v2.
- Live count updates (polling or WebSockets), deferred; on-navigation
  is sufficient.
- Resume an in-progress AI game from the library (today's library
  always triggers replay), separate plan.

### Future backend scaling (deferred)

**Trigger**: when `games` exceeds 1000 rows OR library render time
(DOMContentLoaded to first paint of `#games-list`) exceeds 100ms at
any row count.

**Work**:

- Migration `0003_list_filters.sql` with `CREATE INDEX IF NOT EXISTS`
  for `idx_games_created_at`, `idx_games_ai_enabled`,
  `idx_games_difficulty`, `idx_games_winner`, `idx_shapes_created_at`.
  `IF NOT EXISTS` for idempotency under goose `up`.
- Rewrite `ListGames` / `ListShapes` with `q`, `limit`, `offset`, and
  filter params. Keep the existing `LEFT JOIN moves ... GROUP BY g.id`
  form for `move_count`; do not switch to a correlated subquery.
  Append `COUNT(*) OVER ()` to the SELECT for `total` in one round
  trip. No separate `CountGames` query.
- Escape `%`, `_`, and `\` in `q` before binding, and use
  `LIKE ? ESCAPE '\'`.
- Handler: parse `q`, `limit` (default 50, max 500), `offset` (default
  0), `ai` (int, -1 = all), `difficulty` (empty = all), `winner`
  (empty = all). 400 on out-of-range.
- Response shape becomes `{ rows, total, limit, offset }`. This is a
  breaking change. Ship the Go rewrite, the sqlc regeneration, the Go
  test updates, and the client switch to server-side pagination
  (`IntersectionObserver` sentinel in the library footer) in **one
  commit**, not across a phase boundary.
- Error-state UI in the library footer (retry button) remains.
- If `games` eventually exceeds ~50k rows, add FTS5 as a separate
  migration, with the triggers specified explicitly and tested against
  a production-scale copy first.

## Open questions, answered

1. **What user-visible problem is server-side pagination solving at
   current scale?** None. Current DB: 12 games, 1 shape, 182 moves.
   Client-side render of 1000 rows completes in under 10ms. Deferred.
   Trigger condition in Open Items > "Future backend scaling."

2. **Rollback plan for the breaking API shape change.** Not
   applicable in v1 (no shape change). In the deferred scaling work,
   rollback is `git revert` of the commit that ships shape-change +
   client-switch atomically; goose `down` drops the new indexes. This
   is a single-user local tool; no staged rollout is needed.

3. **Pending AI-move requests during navigation.** `AbortController`
   cancels the in-flight `POST /api/games/:id/ai/move`. The
   optimistic human-stone placement in `handleAIBoardClick` is rolled
   back on `AbortError`. State is consistent when the user returns to
   `#/play`: their click is un-made, and they can re-click.

4. **State re-check after `await showConfirm`.** Every callsite
   re-validates the precondition (`state.aiGame`,
   `state.recording`, `state.replay`) it depends on after the await,
   before proceeding. See table under Dialogs > State re-check after
   await.

5. **`CREATE INDEX IF NOT EXISTS` in migrations.** Not applicable in
   v1. In the deferred scaling work, yes: `IF NOT EXISTS` for
   idempotency under goose re-runs.

6. **Search-field escape for `%` and `_`.** Not applicable in v1
   (client-side filter uses `String.prototype.includes`, no SQL
   wildcards). In the deferred scaling work, escape `%`, `_`, and `\`
   before binding, and use `LIKE ? ESCAPE '\'`.

7. **Library loading / error UX.** Four states rendered in the
   `<ul>`: loading, empty-no-data, empty-no-match, error-with-retry.
   See Library screens > List states.

8. **AI mid-game plus library access.** Library views remain
   accessible. `state.aiGame` is preserved across navigation. Any
   pending `/ai/move` is cancelled via AbortController; the
   optimistic human stone is rolled back. The engine has no
   wall-clock turn timer (moves are synchronous per click), so
   nothing expires while the user is in a library view.
