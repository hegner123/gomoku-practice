"use strict";

// region: state

const BOARD_SIZE = 15;
const CELL = 40;
const PAD = 30;
const SVG_SIZE = PAD * 2 + CELL * (BOARD_SIZE - 1);
const STAR_POINTS = [[3, 3], [3, 11], [7, 7], [11, 3], [11, 11]];
const SVG_NS = "http://www.w3.org/2000/svg";
const LINE_COLOR = "#6a6a6a";
const STONE_COLORS = {
    black: { fill: "#f5a623", stroke: "#c78710" },
    white: { fill: "#4dd4e8", stroke: "#2fb8cc" },
};

const HINTS = {
    alternating: "Click an intersection to place a stone. Click a stone to remove it.",
    single: "Click an intersection to place a black stone. Click a stone to remove it.",
    record: "Recording: every placement is saved. Click Stop to finish. Click Undo to remove the last move.",
    replay: "Replaying: use the controls, slider, or arrow keys. Esc exits.",
    ai: "Playing against the engine. Undo removes your last pair. Resign ends the game.",
};

const DIFFICULTY_LABELS = {
    beginner: "Beginner",
    casual: "Casual",
    medium: "Medium",
    strong: "Strong",
    master: "Master",
};

const SEARCH_DEBOUNCE_MS = 250;

const state = {
    // play
    stones: new Map(),
    mode: "alternating",
    nextColor: "black",
    recording: null,
    replay: null,
    aiGame: null,
    aiThinking: false,
    aiLastAnalysis: null,
    debugEval: false,
    // shell
    view: "play",
    games:  { q: "", filters: { ai: "", difficulty: "", winner: "" }, rows: null, error: null, loading: false },
    shapes: { q: "",                                                   rows: null, error: null, loading: false },
    counts: { games: null, shapes: null },
    dialogs: { open: null },
    pending: { aiMoveAbort: null },
};

// region: api

async function apiJSON(url, options = {}) {
    const res = await fetch(url, options);
    if (res.status === 204) return null;
    const ct = res.headers.get("content-type") || "";
    const body = ct.includes("application/json") ? await res.json() : null;
    if (!res.ok) {
        const msg = (body && body.error) || `${res.status} ${res.statusText}`;
        const err = new Error(msg);
        err.status = res.status;
        throw err;
    }
    return body;
}

const api = {
    createShape: (name, stones) => apiJSON("/api/shapes", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ name, stones }),
    }),
    listShapes: () => apiJSON("/api/shapes"),
    getShape: (id) => apiJSON(`/api/shapes/${id}`),
    deleteShape: (id) => apiJSON(`/api/shapes/${id}`, { method: "DELETE" }),
    createGame: (name) => apiJSON("/api/games", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ name }),
    }),
    listGames: () => apiJSON("/api/games"),
    getGame: (id) => apiJSON(`/api/games/${id}`),
    deleteGame: (id) => apiJSON(`/api/games/${id}`, { method: "DELETE" }),
    appendMove: (gameId, move) => apiJSON(`/api/games/${gameId}/moves`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(move),
    }),
    deleteLastMove: (gameId) => apiJSON(`/api/games/${gameId}/moves/last`, {
        method: "DELETE",
    }),
    createAIGame: (spec) => apiJSON("/api/games/ai", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(spec),
    }),
    playAIMove: (gameId, move, opts = {}) => apiJSON(`/api/games/${gameId}/ai/move`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(move),
        signal: opts.signal,
    }),
    undoAIPair: (gameId) => apiJSON(`/api/games/${gameId}/ai/undo`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
    }),
    resignAIGame: (gameId) => apiJSON(`/api/games/${gameId}/ai/resign`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
    }),
};

// region: router

function parseHash() {
    const raw = location.hash || "";
    const match = raw.match(/^#\/([a-z]+)(?:\?(.*))?$/);
    if (!match) return { view: "play", params: {} };
    const view = match[1];
    const params = {};
    if (match[2]) {
        const sp = new URLSearchParams(match[2]);
        for (const [k, v] of sp) params[k] = v;
    }
    if (view !== "play" && view !== "games" && view !== "shapes") {
        return { view: "play", params: {} };
    }
    return { view, params };
}

function navigate(view, params = {}) {
    cancelPendingAIMove();
    state.view = view;
    applyRouteParamsToState(view, params);
    const pruned = {};
    for (const [k, v] of Object.entries(params)) {
        if (v !== "" && v != null) pruned[k] = String(v);
    }
    const query = new URLSearchParams(pruned).toString();
    const target = query ? `#/${view}?${query}` : `#/${view}`;
    if (location.hash !== target) location.hash = target;
    renderView();
}

function applyRouteParamsToState(view, params) {
    if (view === "games") {
        state.games.q = params.q || "";
        state.games.filters.ai = params.ai || "";
        state.games.filters.difficulty = params.difficulty || "";
        state.games.filters.winner = params.winner || "";
    }
    if (view === "shapes") {
        state.shapes.q = params.q || "";
    }
}

function renderView() {
    document.getElementById("play-stage").hidden = state.view !== "play";
    document.getElementById("games-stage").hidden = state.view !== "games";
    document.getElementById("shapes-stage").hidden = state.view !== "shapes";
    document.getElementById("play-sidebar").hidden = state.view !== "play";
    document.querySelectorAll(".sidebar-nav [data-view]").forEach((b) => {
        b.classList.toggle("active", b.dataset.view === state.view);
    });
    if (state.view === "games") renderGamesView();
    if (state.view === "shapes") renderShapesView();
    if (state.view === "play") {
        updateStatus();
        updateModeUI();
    }
}

function handleHashChange() {
    const parsed = parseHash();
    applyRouteParamsToState(parsed.view, parsed.params);
    state.view = parsed.view;
    renderView();
}

function cancelPendingAIMove() {
    const ctrl = state.pending.aiMoveAbort;
    if (!ctrl) return;
    ctrl.abort();
    state.pending.aiMoveAbort = null;
}

// region: sidebar

function wireSidebar() {
    document.querySelectorAll(".sidebar-nav [data-view]").forEach((b) => {
        b.addEventListener("click", () => {
            const view = b.dataset.view;
            if (view === "games") navigate("games", routeParamsFromState("games"));
            else if (view === "shapes") navigate("shapes", routeParamsFromState("shapes"));
            else navigate("play");
        });
    });
    document.getElementById("open-settings").addEventListener("click", () => { showSettings(); });
}

function routeParamsFromState(view) {
    if (view === "games") {
        const g = state.games;
        const p = {};
        if (g.q) p.q = g.q;
        if (g.filters.ai) p.ai = g.filters.ai;
        if (g.filters.difficulty) p.difficulty = g.filters.difficulty;
        if (g.filters.winner) p.winner = g.filters.winner;
        return p;
    }
    if (view === "shapes") {
        const p = {};
        if (state.shapes.q) p.q = state.shapes.q;
        return p;
    }
    return {};
}

function renderSidebarCounts() {
    const g = document.getElementById("count-games");
    const s = document.getElementById("count-shapes");
    g.textContent = state.counts.games === null ? "" : String(state.counts.games);
    s.textContent = state.counts.shapes === null ? "" : String(state.counts.shapes);
}

// region: play-view

function svgEl(tag, attrs) {
    const el = document.createElementNS(SVG_NS, tag);
    for (const [k, v] of Object.entries(attrs)) el.setAttribute(k, String(v));
    return el;
}

function intersectionXY(row, col) {
    return { x: PAD + col * CELL, y: PAD + row * CELL };
}

function drawBoard() {
    const svg = document.getElementById("board");
    svg.setAttribute("viewBox", `0 0 ${SVG_SIZE} ${SVG_SIZE}`);
    svg.innerHTML = "";
    for (let i = 0; i < BOARD_SIZE; i++) {
        const pos = PAD + i * CELL;
        svg.appendChild(svgEl("line", {
            x1: PAD, y1: pos, x2: SVG_SIZE - PAD, y2: pos,
            stroke: LINE_COLOR, "stroke-width": 1,
        }));
        svg.appendChild(svgEl("line", {
            x1: pos, y1: PAD, x2: pos, y2: SVG_SIZE - PAD,
            stroke: LINE_COLOR, "stroke-width": 1,
        }));
    }
    for (const [r, c] of STAR_POINTS) {
        const { x, y } = intersectionXY(r, c);
        svg.appendChild(svgEl("circle", {
            cx: x, cy: y, r: 3.5, fill: LINE_COLOR,
        }));
    }
    svg.appendChild(svgEl("g", { id: "stones" }));
    const preview = svgEl("circle", {
        id: "preview-stone",
        cx: 0, cy: 0, r: CELL * 0.44,
        fill: STONE_COLORS.black.fill,
        stroke: STONE_COLORS.black.stroke,
        "stroke-width": 1,
        "pointer-events": "none",
        opacity: 0,
    });
    svg.appendChild(preview);
    svg.addEventListener("click", onBoardClick);
    svg.addEventListener("mousemove", onBoardMouseMove);
    svg.addEventListener("mouseleave", onBoardMouseLeave);
}

// previewColorAt returns the color a click on (row, col) would place,
// or null if the preview should be hidden (invalid target, wrong
// turn, occupied cell, replay, etc.).
function previewColorAt(row, col) {
    if (state.replay) return null;
    if (state.stones.has(`${row},${col}`)) return null;
    if (state.mode === "ai") {
        if (!state.aiGame || state.aiGame.winner || state.aiThinking) return null;
        if (state.nextColor !== state.aiGame.humanColor) return null;
        return state.aiGame.humanColor;
    }
    if (state.mode === "record" && !state.recording) return null;
    if (state.mode === "single") return "black";
    return state.nextColor;
}

function onBoardMouseMove(e) {
    const target = boardClickTarget(e);
    if (!target) { hidePreview(); return; }
    const color = previewColorAt(target.row, target.col);
    if (!color) { hidePreview(); return; }
    showPreview(target.row, target.col, color);
}

function onBoardMouseLeave() { hidePreview(); }

function showPreview(row, col, color) {
    const circle = document.getElementById("preview-stone");
    if (!circle) return;
    const { x, y } = intersectionXY(row, col);
    const palette = STONE_COLORS[color] || STONE_COLORS.black;
    circle.setAttribute("cx", String(x));
    circle.setAttribute("cy", String(y));
    circle.setAttribute("fill", palette.fill);
    circle.setAttribute("stroke", palette.stroke);
    circle.setAttribute("opacity", "0.4");
}

function hidePreview() {
    const circle = document.getElementById("preview-stone");
    if (!circle) return;
    circle.setAttribute("opacity", "0");
}

function boardClickTarget(e) {
    const svg = e.currentTarget;
    const pt = svg.createSVGPoint();
    pt.x = e.clientX;
    pt.y = e.clientY;
    const ctm = svg.getScreenCTM();
    if (!ctm) return null;
    const local = pt.matrixTransform(ctm.inverse());
    const col = Math.round((local.x - PAD) / CELL);
    const row = Math.round((local.y - PAD) / CELL);
    if (row < 0 || row >= BOARD_SIZE || col < 0 || col >= BOARD_SIZE) return null;
    const dx = local.x - (PAD + col * CELL);
    const dy = local.y - (PAD + row * CELL);
    if (Math.hypot(dx, dy) > CELL * 0.5) return null;
    return { row, col };
}

function onBoardClick(e) {
    if (state.replay) return;
    const target = boardClickTarget(e);
    if (!target) return;
    hidePreview();
    if (state.mode === "ai") {
        handleAIBoardClick(target.row, target.col);
        return;
    }
    if (state.mode === "record") {
        handleRecordClick(target.row, target.col);
        return;
    }
    placeOrRemoveFree(target.row, target.col);
}

function placeOrRemoveFree(row, col) {
    const key = `${row},${col}`;
    if (state.stones.has(key)) {
        state.stones.delete(key);
    } else {
        const color = state.mode === "single" ? "black" : state.nextColor;
        state.stones.set(key, color);
        if (state.mode === "alternating") {
            state.nextColor = state.nextColor === "black" ? "white" : "black";
        }
    }
    renderStones();
    updateStatus();
    updateSaveButton();
}

async function handleRecordClick(row, col) {
    const key = `${row},${col}`;
    if (state.stones.has(key)) return;
    const rec = state.recording;
    if (!rec) return;
    const color = state.nextColor;
    try {
        await api.appendMove(rec.gameId, { row, col, color });
    } catch (e) {
        alert("Record failed: " + e.message);
        return;
    }
    state.stones.set(key, color);
    state.nextColor = color === "black" ? "white" : "black";
    renderStones();
    updateStatus();
}

async function handleUndo() {
    const rec = state.recording;
    if (!rec) return;
    try {
        await api.deleteLastMove(rec.gameId);
    } catch (e) {
        if (e.status === 404) return;
        alert("Undo failed: " + e.message);
        return;
    }
    const keys = [...state.stones.keys()];
    if (keys.length === 0) return;
    const lastKey = keys[keys.length - 1];
    const lastColor = state.stones.get(lastKey);
    state.stones.delete(lastKey);
    state.nextColor = lastColor;
    renderStones();
    updateStatus();
}

function renderStones() {
    const layer = document.getElementById("stones");
    if (!layer) return;
    layer.innerHTML = "";
    for (const [key, color] of state.stones) {
        const [row, col] = key.split(",").map(Number);
        const { x, y } = intersectionXY(row, col);
        const palette = STONE_COLORS[color] ?? STONE_COLORS.black;
        layer.appendChild(svgEl("circle", {
            cx: x, cy: y, r: CELL * 0.44,
            fill: palette.fill,
            stroke: palette.stroke,
            "stroke-width": 1,
        }));
    }
}

function updateStatus() {
    const el = document.getElementById("status");
    if (!el) return;
    const count = state.stones.size;
    if (state.replay) {
        const total = state.replay.moves.length;
        el.textContent = `Replaying "${state.replay.gameName}" - move ${state.replay.index} of ${total}`;
        renderEvalLine();
        return;
    }
    if (state.mode === "ai" && state.aiGame) {
        el.textContent = buildAIStatus();
        renderEvalLine();
        return;
    }
    if (state.mode === "record" && state.recording) {
        const moves = `${count} move${count === 1 ? "" : "s"}`;
        el.textContent = `Recording "${state.recording.gameName}" - next: ${state.nextColor} - ${moves}`;
        renderEvalLine();
        return;
    }
    const stones = `${count} stone${count === 1 ? "" : "s"}`;
    el.textContent = state.mode === "single"
        ? `Single color (black) - ${stones}`
        : `Alternating - next: ${state.nextColor} - ${stones}`;
    renderEvalLine();
}

function renderEvalLine() {
    const line = document.getElementById("eval-line");
    if (!line) return;
    const show = state.debugEval && state.mode === "ai" && state.aiLastAnalysis;
    line.hidden = !show;
    if (show) line.textContent = formatAnalysis(state.aiLastAnalysis);
}

function buildAIStatus() {
    const game = state.aiGame;
    const diffLabel = DIFFICULTY_LABELS[game.difficulty] || game.difficulty;
    const header = `AI · ${diffLabel} · you: ${capitalize(game.humanColor)}`;
    let tail;
    if (game.winner) {
        tail = `- winner: ${game.winner}`;
    } else if (state.aiThinking) {
        tail = "- ...thinking...";
    } else if (state.nextColor === game.humanColor) {
        tail = "- your move";
    } else {
        tail = "- engine to move";
    }
    let line = `${header} ${tail}`;
    if (state.debugEval && state.aiLastAnalysis) {
        line += "  " + formatAnalysis(state.aiLastAnalysis);
    }
    return line;
}

function capitalize(s) { return s.charAt(0).toUpperCase() + s.slice(1); }

function formatAnalysis(an) {
    if (!an) return "";
    const score = an.score >= 0 ? `+${an.score}` : String(an.score);
    const pv = (an.pv || []).slice(0, 6).map((m) => coordToNotation({ x: m.col, y: m.row })).join(" ");
    return `score: ${score}  depth: ${an.depth}  pv: ${pv}`;
}

// coordToNotation maps {x, y} (0-indexed from top-left in our schema
// where y = row, x = col) to standard Gomoku notation (columns A-O
// skipping I, rows 1-15 counted from the bottom-left).
function coordToNotation({ x, y }) {
    const letters = "ABCDEFGHJKLMNOP";
    if (x < 0 || x >= letters.length || y < 0 || y >= BOARD_SIZE) return "??";
    return letters[x] + String(BOARD_SIZE - y);
}

function updateSaveButton() {
    const btn = document.getElementById("save-shape");
    if (!btn) return;
    const blocked = state.mode === "record" || state.mode === "ai" || state.replay !== null;
    btn.disabled = state.stones.size === 0 || blocked;
}

function currentHintKey() {
    if (state.replay) return "replay";
    return state.mode;
}

function updateModeUI() {
    document.querySelectorAll(".mode-btn").forEach((b) => b.classList.remove("active"));
    if (!state.replay) {
        const btnId = state.mode === "single" ? "mode-single"
            : state.mode === "record" ? "mode-record"
            : state.mode === "ai" ? "mode-ai"
            : "mode-alt";
        const btn = document.getElementById(btnId);
        if (btn) btn.classList.add("active");
    }
    document.body.classList.toggle("recording", state.mode === "record" && !state.replay);
    document.body.classList.toggle("replaying", state.replay !== null);
    document.body.classList.toggle("ai-playing", state.mode === "ai" && !state.replay);

    const inRecord = state.mode === "record" && !state.replay;
    const inAI = state.mode === "ai" && state.aiGame !== null && !state.replay;
    document.getElementById("undo").hidden = !(inRecord || inAI);
    document.getElementById("clear").hidden = inRecord || inAI || state.replay !== null;

    const recBtn = document.getElementById("mode-record");
    recBtn.textContent = inRecord ? "Stop" : "Record";
    recBtn.title = inRecord ? "Stop recording" : "Start recording";
    recBtn.setAttribute("aria-pressed", inRecord ? "true" : "false");

    const aiBtn = document.getElementById("mode-ai");
    const inAITerminal = inAI && !!state.aiGame.winner;
    const inAIActive = inAI && !state.aiGame.winner;
    if (inAIActive) {
        aiBtn.textContent = "Resign";
        aiBtn.title = "Resign this AI game";
    } else if (inAITerminal) {
        aiBtn.textContent = "Play again";
        aiBtn.title = "Start a new AI game with the same settings";
    } else {
        aiBtn.textContent = "Play AI";
        aiBtn.title = "Start a new AI game";
    }
    aiBtn.setAttribute("aria-pressed", inAI ? "true" : "false");

    document.getElementById("hint").textContent = HINTS[currentHintKey()] || HINTS.alternating;
    updateUndoDisabled();
}

function updateUndoDisabled() {
    const btn = document.getElementById("undo");
    if (state.mode !== "ai" || !state.aiGame) {
        btn.disabled = false;
        return;
    }
    const openingOnly = state.aiGame.humanColor === "white"
        && state.aiGame.humanMovesPlayed === 0;
    btn.disabled = state.aiThinking || !!state.aiGame.winner || openingOnly;
}

function recomputeNextColor() {
    let blacks = 0;
    for (const c of state.stones.values()) if (c === "black") blacks++;
    const whites = state.stones.size - blacks;
    state.nextColor = blacks <= whites ? "black" : "white";
}

async function enterRecordMode() {
    const raw = prompt("Name this recording:");
    if (raw === null) return false;
    const name = raw.trim();
    if (!name) return false;
    let game;
    try {
        game = await api.createGame(name);
    } catch (e) {
        alert("Could not start recording: " + e.message);
        return false;
    }
    state.stones.clear();
    state.mode = "record";
    state.nextColor = "black";
    state.recording = { gameId: game.id, gameName: game.name };
    renderStones();
    updateStatus();
    updateSaveButton();
    updateModeUI();
    bumpGamesCacheInvalidate();
    return true;
}

async function setMode(mode) {
    if (state.replay) exitReplay();
    if (mode === state.mode) return;

    if (state.mode === "ai" && state.aiGame && !state.aiGame.winner) {
        const ok = await showConfirm({
            title: "Exit AI game?",
            message: "The current AI game will end.",
            confirmLabel: "Exit",
        });
        if (!ok) return;
        if (!state.aiGame) return;
        exitAIGame("alternating");
    } else if (state.mode === "ai" && state.aiGame) {
        exitAIGame("alternating");
    }

    if (state.mode === "record" && state.recording && mode !== "record") {
        stopRecording();
    }

    if (mode === "record") {
        await enterRecordMode();
        return;
    }
    if (mode === "ai") {
        await startAIGameFlow();
        return;
    }
    state.mode = mode;
    state.recording = null;
    if (mode === "alternating") recomputeNextColor();
    else state.nextColor = "black";
    updateStatus();
    updateSaveButton();
    updateModeUI();
}

const AI_DEFAULTS_KEY = "ai.defaults";

function loadAIDefaults() {
    try {
        const raw = localStorage.getItem(AI_DEFAULTS_KEY);
        if (!raw) return null;
        const parsed = JSON.parse(raw);
        if (!parsed || typeof parsed !== "object") return null;
        return parsed;
    } catch (_) { return null; }
}

function saveAIDefaults(color, difficulty) {
    try {
        localStorage.setItem(AI_DEFAULTS_KEY, JSON.stringify({ color, difficulty }));
    } catch (_) {}
}

async function startAIGameFlow() {
    const defaults = loadAIDefaults();
    const spec = await showNewAIDialog(defaults);
    if (!spec) return;
    let resp;
    try {
        resp = await api.createAIGame(spec);
    } catch (err) {
        alert("Could not start AI game: " + err.message);
        return;
    }
    saveAIDefaults(spec.humanColor, spec.difficulty);
    enterAIGame(resp.game, resp.openingMove || null);
    bumpGamesCacheInvalidate();
}

function enterAIGame(game, openingMove) {
    state.stones.clear();
    state.mode = "ai";
    state.recording = null;
    state.aiGame = {
        id: game.id,
        humanColor: game.human_color,
        difficulty: game.difficulty,
        winner: game.winner || "",
        humanMovesPlayed: 0,
    };
    state.aiLastAnalysis = null;
    state.aiThinking = false;
    if (openingMove) {
        placeAIStone(openingMove);
    }
    state.nextColor = state.aiGame.humanColor;
    renderStones();
    updateStatus();
    updateSaveButton();
    updateModeUI();
}

function placeAIStone(move) {
    state.stones.set(`${move.row},${move.col}`, move.color);
}

function exitAIGame(nextMode = "alternating") {
    state.aiGame = null;
    state.aiThinking = false;
    state.aiLastAnalysis = null;
    state.stones.clear();
    state.mode = nextMode;
    recomputeNextColor();
    renderStones();
    updateStatus();
    updateSaveButton();
    updateModeUI();
}

async function handleAIBoardClick(row, col) {
    if (!state.aiGame || state.aiThinking || state.aiGame.winner) return;
    const key = `${row},${col}`;
    if (state.stones.has(key)) return;
    if (state.nextColor !== state.aiGame.humanColor) return;
    const human = { row, col, color: state.aiGame.humanColor };
    state.stones.set(key, human.color);
    state.aiGame.humanMovesPlayed += 1;
    state.nextColor = opponentColor(human.color);
    state.aiThinking = true;
    renderStones();
    updateStatus();
    updateUndoDisabled();

    const ctrl = new AbortController();
    state.pending.aiMoveAbort = ctrl;
    let resp;
    try {
        resp = await api.playAIMove(state.aiGame.id, human, { signal: ctrl.signal });
    } catch (err) {
        if (err.name === "AbortError") {
            rollbackHumanMove(key, human.color);
            return;
        }
        rollbackHumanMove(key, human.color);
        alert("AI move failed: " + err.message);
        return;
    } finally {
        if (state.pending.aiMoveAbort === ctrl) state.pending.aiMoveAbort = null;
    }
    if (!state.aiGame) return;
    state.aiThinking = false;
    state.aiLastAnalysis = resp.analysis || null;
    if (resp.engineMove) {
        placeAIStone(resp.engineMove);
        state.nextColor = state.aiGame.humanColor;
    }
    if (resp.winner) {
        state.aiGame.winner = resp.winner;
    }
    renderStones();
    updateStatus();
    updateUndoDisabled();
    bumpGamesCacheInvalidate();
}

function rollbackHumanMove(key, humanColor) {
    state.stones.delete(key);
    if (state.aiGame) state.aiGame.humanMovesPlayed = Math.max(0, state.aiGame.humanMovesPlayed - 1);
    state.nextColor = humanColor;
    state.aiThinking = false;
    renderStones();
    updateStatus();
    updateUndoDisabled();
}

function opponentColor(c) { return c === "black" ? "white" : "black"; }

async function handleAIResign() {
    if (!state.aiGame || state.aiGame.winner) {
        exitAIGame();
        return;
    }
    const ok = await showConfirm({
        title: "Resign?",
        message: "This ends the current AI game.",
        destructive: true,
        confirmLabel: "Resign",
    });
    if (!ok) return;
    if (!state.aiGame || state.aiGame.winner) return;
    try {
        await api.resignAIGame(state.aiGame.id);
    } catch (err) {
        alert("Resign failed: " + err.message);
        return;
    }
    bumpGamesCacheInvalidate();
    exitAIGame();
}

async function handleAIUndo() {
    if (!state.aiGame || state.aiThinking || state.aiGame.winner) return;
    let resp;
    try {
        resp = await api.undoAIPair(state.aiGame.id);
    } catch (err) {
        alert("Undo failed: " + err.message);
        return;
    }
    if (!resp || !resp.removed) return;
    try {
        const detail = await api.getGame(state.aiGame.id);
        syncAIFromGameDetail(detail);
    } catch (err) {
        alert("Undo state sync failed: " + err.message);
    }
    bumpGamesCacheInvalidate();
}

function syncAIFromGameDetail(detail) {
    state.stones.clear();
    for (const m of detail.moves || []) {
        state.stones.set(`${m.row},${m.col}`, m.color);
    }
    state.aiGame = {
        id: detail.id,
        humanColor: detail.human_color,
        difficulty: detail.difficulty,
        winner: detail.winner || "",
        humanMovesPlayed: (detail.moves || []).filter((m) => m.color === detail.human_color).length,
    };
    state.aiLastAnalysis = null;
    state.aiThinking = false;
    state.nextColor = state.aiGame.humanColor;
    const moveCount = (detail.moves || []).length;
    if (moveCount > 0) {
        const last = detail.moves[moveCount - 1];
        state.nextColor = opponentColor(last.color);
    } else {
        state.nextColor = "black";
    }
    renderStones();
    updateStatus();
    updateUndoDisabled();
}

function stopRecording() {
    if (state.mode !== "record" || !state.recording) return;
    state.mode = "alternating";
    state.recording = null;
    recomputeNextColor();
    updateStatus();
    updateSaveButton();
    updateModeUI();
}

function stonesArray() {
    const out = [];
    for (const [key, color] of state.stones) {
        const [row, col] = key.split(",").map(Number);
        out.push({ row, col, color });
    }
    return out;
}

function setStonesFromArray(arr) {
    state.stones.clear();
    for (const s of arr) state.stones.set(`${s.row},${s.col}`, s.color);
    recomputeNextColor();
    renderStones();
    updateStatus();
    updateSaveButton();
}

async function onSaveShape() {
    if (state.stones.size === 0 || state.mode === "record" || state.replay) return;
    const raw = prompt("Name this shape:");
    if (raw === null) return;
    const name = raw.trim();
    if (!name) return;
    try {
        await api.createShape(name, stonesArray());
        bumpShapesCacheInvalidate();
    } catch (e) {
        alert("Save failed: " + e.message);
    }
}

async function onLoadShape(id) {
    if (state.mode === "record") {
        const ok = await showConfirm({
            title: "Exit record mode?",
            message: "Loading a shape will exit record mode.",
            confirmLabel: "Load",
        });
        if (!ok) return;
        if (!(state.mode === "record" && state.recording)) return;
    }
    if (state.mode === "ai" && state.aiGame) {
        const ok = await showConfirm({
            title: "Exit AI game?",
            message: "Loading a shape will exit the current AI game.",
            confirmLabel: "Load",
        });
        if (!ok) return;
        if (!state.aiGame) return;
        exitAIGame("alternating");
    }
    if (state.replay) exitReplay();
    try {
        const shape = await api.getShape(id);
        if (state.mode === "record") {
            state.mode = "alternating";
            state.recording = null;
        }
        setStonesFromArray(shape.stones);
        updateModeUI();
        navigate("play");
    } catch (e) {
        alert("Load failed: " + e.message);
    }
}

async function onDeleteShape(id, name) {
    const ok = await showConfirm({
        title: "Delete shape?",
        message: `"${name}" will be permanently deleted.`,
        destructive: true,
        confirmLabel: "Delete",
    });
    if (!ok) return;
    try {
        await api.deleteShape(id);
    } catch (e) {
        alert("Delete failed: " + e.message);
        return;
    }
    state.shapes.rows = (state.shapes.rows || []).filter((s) => s.id !== id);
    if (state.counts.shapes !== null) state.counts.shapes -= 1;
    renderSidebarCounts();
    if (state.view === "shapes") renderShapesView();
}

async function onLoadGame(id, name) {
    if (state.mode === "record") {
        const ok = await showConfirm({
            title: "Exit record mode?",
            message: "Replaying will exit record mode.",
            confirmLabel: "Replay",
        });
        if (!ok) return;
        if (!(state.mode === "record" && state.recording)) return;
        state.mode = "alternating";
        state.recording = null;
    }
    if (state.mode === "ai" && state.aiGame) {
        const ok = await showConfirm({
            title: "Exit AI game?",
            message: "Replaying will exit the current AI game.",
            confirmLabel: "Replay",
        });
        if (!ok) return;
        if (!state.aiGame) return;
        exitAIGame("alternating");
    }
    let detail;
    try {
        detail = await api.getGame(id);
    } catch (e) {
        alert("Load failed: " + e.message);
        return;
    }
    enterReplay(detail);
    navigate("play");
}

async function onDeleteGame(id, name) {
    const ok = await showConfirm({
        title: "Delete game?",
        message: `"${name}" and its moves will be permanently deleted.`,
        destructive: true,
        confirmLabel: "Delete",
    });
    if (!ok) return;
    try {
        await api.deleteGame(id);
    } catch (e) {
        alert("Delete failed: " + e.message);
        return;
    }
    if (state.replay && state.replay.gameId === id) exitReplay();
    state.games.rows = (state.games.rows || []).filter((g) => g.id !== id);
    if (state.counts.games !== null) state.counts.games -= 1;
    renderSidebarCounts();
    if (state.view === "games") renderGamesView();
}

function enterReplay(detail) {
    state.replay = {
        gameId: detail.id,
        gameName: detail.name,
        moves: detail.moves || [],
        index: (detail.moves || []).length,
    };
    const slider = document.getElementById("replay-slider");
    slider.max = String(state.replay.moves.length);
    slider.value = String(state.replay.index);
    applyReplayState();
    updateModeUI();
}

function exitReplay() {
    state.replay = null;
    updateModeUI();
    updateStatus();
    updateSaveButton();
}

function applyReplayState() {
    state.stones.clear();
    const { moves, index } = state.replay;
    for (let i = 0; i < index; i++) {
        const m = moves[i];
        state.stones.set(`${m.row},${m.col}`, m.color);
    }
    renderStones();
    updateStatus();
    updateReplayCounter();
}

function setReplayIndex(next) {
    if (!state.replay) return;
    const total = state.replay.moves.length;
    const clamped = Math.max(0, Math.min(total, next));
    if (clamped === state.replay.index) return;
    state.replay.index = clamped;
    document.getElementById("replay-slider").value = String(clamped);
    applyReplayState();
}

function updateReplayCounter() {
    const counter = document.getElementById("replay-counter");
    const total = state.replay ? state.replay.moves.length : 0;
    const index = state.replay ? state.replay.index : 0;
    counter.textContent = `${index} / ${total}`;
}

function bumpGamesCacheInvalidate() {
    state.games.rows = null;
    state.games.error = null;
    if (state.view === "games") renderGamesView();
}

function bumpShapesCacheInvalidate() {
    state.shapes.rows = null;
    state.shapes.error = null;
    if (state.view === "shapes") renderShapesView();
}

// region: games-view

const gamesSearchDebouncer = makeDebouncer(SEARCH_DEBOUNCE_MS);
const shapesSearchDebouncer = makeDebouncer(SEARCH_DEBOUNCE_MS);

function makeDebouncer(ms) {
    let handle = null;
    return function debounce(fn) {
        if (handle) clearTimeout(handle);
        handle = setTimeout(() => { handle = null; fn(); }, ms);
    };
}

function wireGamesView() {
    const searchEl = document.getElementById("games-search");
    searchEl.addEventListener("input", () => {
        gamesSearchDebouncer(() => {
            state.games.q = searchEl.value;
            syncGamesHash();
            renderGamesList();
        });
    });
    document.querySelectorAll("#games-filters [data-filter]").forEach((btn) => {
        btn.addEventListener("click", () => {
            state.games.filters.ai = btn.dataset.value;
            syncGamesHash();
            renderGamesView();
        });
    });
    document.getElementById("games-difficulty").addEventListener("change", (e) => {
        state.games.filters.difficulty = e.target.value;
        syncGamesHash();
        renderGamesList();
    });
    document.getElementById("games-winner").addEventListener("change", (e) => {
        state.games.filters.winner = e.target.value;
        syncGamesHash();
        renderGamesList();
    });
}

function syncGamesHash() {
    const params = routeParamsFromState("games");
    const pruned = new URLSearchParams(params).toString();
    const target = pruned ? `#/games?${pruned}` : `#/games`;
    if (location.hash !== target) history.replaceState(null, "", target);
}

function syncShapesHash() {
    const params = routeParamsFromState("shapes");
    const pruned = new URLSearchParams(params).toString();
    const target = pruned ? `#/shapes?${pruned}` : `#/shapes`;
    if (location.hash !== target) history.replaceState(null, "", target);
}

async function renderGamesView() {
    const searchEl = document.getElementById("games-search");
    if (searchEl.value !== state.games.q) searchEl.value = state.games.q;
    document.querySelectorAll("#games-filters [data-filter=\"ai\"]").forEach((btn) => {
        btn.classList.toggle("active", btn.dataset.value === state.games.filters.ai);
    });
    document.getElementById("games-difficulty").value = state.games.filters.difficulty;
    document.getElementById("games-winner").value = state.games.filters.winner;

    if (state.games.rows === null && !state.games.loading) {
        await fetchGames();
    }
    renderGamesList();
}

async function fetchGames() {
    state.games.loading = true;
    state.games.error = null;
    renderGamesList();
    try {
        const rows = await api.listGames();
        state.games.rows = rows || [];
        state.counts.games = state.games.rows.length;
        state.games.error = null;
    } catch (e) {
        state.games.rows = null;
        state.games.error = e.message;
    } finally {
        state.games.loading = false;
        renderSidebarCounts();
        renderGamesList();
    }
}

function filterGames(rows) {
    const q = state.games.q.trim().toLowerCase();
    const { ai, difficulty, winner } = state.games.filters;
    return rows.filter((g) => {
        if (q && !(g.name || "").toLowerCase().includes(q)) return false;
        if (ai === "1" && !g.ai_enabled) return false;
        if (ai === "0" && g.ai_enabled) return false;
        if (difficulty && g.difficulty !== difficulty) return false;
        if (winner === "none") {
            if (g.winner) return false;
        } else if (winner) {
            if (g.winner !== winner) return false;
        }
        return true;
    });
}

function renderGamesList() {
    const list = document.getElementById("games-list");
    const footer = document.getElementById("games-footer");
    list.innerHTML = "";
    if (state.games.loading && state.games.rows === null) {
        list.appendChild(makeStateRow("loading", "Loading..."));
        footer.hidden = true;
        return;
    }
    if (state.games.error) {
        list.appendChild(makeErrorRow(state.games.error, "games"));
        footer.hidden = true;
        return;
    }
    const rows = state.games.rows || [];
    if (rows.length === 0) {
        list.appendChild(makeStateRow("empty", "No games yet."));
        footer.hidden = true;
        return;
    }
    const filtered = filterGames(rows);
    if (filtered.length === 0) {
        list.appendChild(makeStateRow("empty", "No games match your search."));
        footer.hidden = false;
        footer.textContent = `Showing 0 of ${rows.length}`;
        return;
    }
    for (const g of filtered) {
        appendGameRow(list, g);
    }
    if (filtered.length === rows.length) {
        footer.hidden = true;
    } else {
        footer.hidden = false;
        footer.textContent = `Showing ${filtered.length} of ${rows.length}`;
    }
}

function appendGameRow(list, g) {
    const count = Number(g.move_count || 0);
    const parts = [`${count} move${count === 1 ? "" : "s"}`];
    if (g.ai_enabled) {
        const diff = DIFFICULTY_LABELS[g.difficulty] || g.difficulty || "AI";
        parts.push(`AI · ${diff}`);
    }
    if (g.winner) parts.push(`winner: ${g.winner}`);
    const meta = `(${parts.join(" · ")})`;
    appendLibraryRow(list, {
        id: g.id,
        label: g.name,
        meta,
        active: state.replay !== null && state.replay.gameId === g.id,
        onLoad: () => onLoadGame(g.id, g.name),
        onDelete: () => onDeleteGame(g.id, g.name),
        deleteLabel: `Delete game ${g.name}`,
    });
}

// region: shapes-view

function wireShapesView() {
    const searchEl = document.getElementById("shapes-search");
    searchEl.addEventListener("input", () => {
        shapesSearchDebouncer(() => {
            state.shapes.q = searchEl.value;
            syncShapesHash();
            renderShapesList();
        });
    });
}

async function renderShapesView() {
    const searchEl = document.getElementById("shapes-search");
    if (searchEl.value !== state.shapes.q) searchEl.value = state.shapes.q;
    if (state.shapes.rows === null && !state.shapes.loading) {
        await fetchShapes();
    }
    renderShapesList();
}

async function fetchShapes() {
    state.shapes.loading = true;
    state.shapes.error = null;
    renderShapesList();
    try {
        const rows = await api.listShapes();
        state.shapes.rows = rows || [];
        state.counts.shapes = state.shapes.rows.length;
        state.shapes.error = null;
    } catch (e) {
        state.shapes.rows = null;
        state.shapes.error = e.message;
    } finally {
        state.shapes.loading = false;
        renderSidebarCounts();
        renderShapesList();
    }
}

function filterShapes(rows) {
    const q = state.shapes.q.trim().toLowerCase();
    if (!q) return rows;
    return rows.filter((s) => (s.name || "").toLowerCase().includes(q));
}

function renderShapesList() {
    const list = document.getElementById("shapes-list");
    const footer = document.getElementById("shapes-footer");
    list.innerHTML = "";
    if (state.shapes.loading && state.shapes.rows === null) {
        list.appendChild(makeStateRow("loading", "Loading..."));
        footer.hidden = true;
        return;
    }
    if (state.shapes.error) {
        list.appendChild(makeErrorRow(state.shapes.error, "shapes"));
        footer.hidden = true;
        return;
    }
    const rows = state.shapes.rows || [];
    if (rows.length === 0) {
        list.appendChild(makeStateRow("empty", "No shapes yet."));
        footer.hidden = true;
        return;
    }
    const filtered = filterShapes(rows);
    if (filtered.length === 0) {
        list.appendChild(makeStateRow("empty", "No shapes match your search."));
        footer.hidden = false;
        footer.textContent = `Showing 0 of ${rows.length}`;
        return;
    }
    for (const s of filtered) {
        appendLibraryRow(list, {
            id: s.id,
            label: s.name,
            onLoad: () => onLoadShape(s.id),
            onDelete: () => onDeleteShape(s.id, s.name),
            deleteLabel: `Delete shape ${s.name}`,
        });
    }
    if (filtered.length === rows.length) {
        footer.hidden = true;
    } else {
        footer.hidden = false;
        footer.textContent = `Showing ${filtered.length} of ${rows.length}`;
    }
}

// region: library-shared

function appendLibraryRow(parent, { id, label, meta, onLoad, onDelete, active, deleteLabel }) {
    const li = document.createElement("li");
    li.className = "item" + (active ? " active" : "");
    if (id != null) li.dataset.id = String(id);

    const nameBtn = document.createElement("button");
    nameBtn.className = "name";
    nameBtn.type = "button";
    nameBtn.title = label;
    nameBtn.addEventListener("click", onLoad);

    const labelSpan = document.createElement("span");
    labelSpan.textContent = label;
    labelSpan.className = "label";
    nameBtn.appendChild(labelSpan);

    if (meta) {
        const metaSpan = document.createElement("span");
        metaSpan.className = "meta";
        metaSpan.textContent = meta;
        nameBtn.appendChild(metaSpan);
    }

    const delBtn = document.createElement("button");
    delBtn.className = "delete";
    delBtn.type = "button";
    delBtn.textContent = "\u00d7";
    delBtn.title = "Delete";
    delBtn.setAttribute("aria-label", deleteLabel || `Delete ${label}`);
    delBtn.addEventListener("click", onDelete);

    li.appendChild(nameBtn);
    li.appendChild(delBtn);
    parent.appendChild(li);
}

function makeStateRow(kind, text) {
    const li = document.createElement("li");
    li.className = kind;
    li.textContent = text;
    return li;
}

function makeErrorRow(msg, which) {
    const li = document.createElement("li");
    li.className = "error";
    const span = document.createElement("span");
    span.textContent = `Could not load ${which}: ${msg}`;
    const btn = document.createElement("button");
    btn.className = "retry";
    btn.type = "button";
    btn.textContent = "Retry";
    btn.addEventListener("click", () => {
        if (which === "games") { state.games.error = null; fetchGames(); }
        else { state.shapes.error = null; fetchShapes(); }
    });
    li.appendChild(span);
    li.appendChild(btn);
    return li;
}

// region: dialogs

async function showConfirm({
    title,
    message,
    confirmLabel = "OK",
    cancelLabel = "Cancel",
    destructive = false,
}) {
    const dlg = document.getElementById("confirm-dialog");
    dlg.querySelector(".title").textContent = title;
    dlg.querySelector(".message").textContent = message;
    const confirmBtn = dlg.querySelector(".confirm");
    confirmBtn.textContent = confirmLabel;
    confirmBtn.classList.toggle("destructive", !!destructive);
    dlg.querySelector(".cancel").textContent = cancelLabel;
    dlg.returnValue = "";
    return new Promise((resolve) => {
        const onClose = () => {
            dlg.removeEventListener("close", onClose);
            state.dialogs.open = null;
            resolve(dlg.returnValue === "confirm");
        };
        dlg.addEventListener("close", onClose);
        state.dialogs.open = "confirm";
        dlg.showModal();
    });
}

async function showNewAIDialog(defaults) {
    const dlg = document.getElementById("new-ai-dialog");
    const nameEl = document.getElementById("ai-name");
    const diffEl = document.getElementById("ai-difficulty");
    const startBtn = document.getElementById("ai-start");
    nameEl.value = "";
    startBtn.disabled = false;
    if (defaults) {
        const colorRadio = document.querySelector(`input[name="ai-color"][value="${defaults.color}"]`);
        if (colorRadio) colorRadio.checked = true;
        if (defaults.difficulty && DIFFICULTY_LABELS[defaults.difficulty]) {
            diffEl.value = defaults.difficulty;
        }
    }
    dlg.returnValue = "";
    return new Promise((resolve) => {
        const onClose = () => {
            dlg.removeEventListener("close", onClose);
            state.dialogs.open = null;
            if (dlg.returnValue !== "submit") { resolve(null); return; }
            const name = nameEl.value.trim();
            if (!name) { resolve(null); return; }
            const humanColor = document.querySelector('input[name="ai-color"]:checked').value;
            const difficulty = diffEl.value;
            resolve({ name, humanColor, difficulty });
        };
        dlg.addEventListener("close", onClose);
        state.dialogs.open = "new-ai";
        dlg.showModal();
        setTimeout(() => nameEl.focus(), 0);
    });
}

function showSettings() {
    const dlg = document.getElementById("settings-dialog");
    const cb = document.getElementById("debug-eval");
    cb.checked = !!state.debugEval;
    state.dialogs.open = "settings";
    const onClose = () => {
        dlg.removeEventListener("close", onClose);
        state.dialogs.open = null;
    };
    dlg.addEventListener("close", onClose);
    dlg.showModal();
}

function wireDialogs() {
    const aiDlg = document.getElementById("new-ai-dialog");
    const aiForm = document.getElementById("new-ai-form");
    const aiCancel = document.getElementById("ai-cancel");
    const aiStart = document.getElementById("ai-start");

    aiCancel.setAttribute("formnovalidate", "");
    aiCancel.addEventListener("click", () => {
        aiDlg.returnValue = "cancel";
    });
    aiStart.addEventListener("click", () => {
        if (!aiForm.checkValidity()) return;
        aiDlg.returnValue = "submit";
    });

    const confirmDlg = document.getElementById("confirm-dialog");
    confirmDlg.querySelector(".confirm").addEventListener("click", () => {
        confirmDlg.returnValue = "confirm";
    });
    confirmDlg.querySelector(".cancel").addEventListener("click", () => {
        confirmDlg.returnValue = "cancel";
    });

    const settingsDlg = document.getElementById("settings-dialog");
    document.getElementById("debug-eval").addEventListener("change", (e) => {
        state.debugEval = e.target.checked;
        try { localStorage.setItem("debug.showEval", String(state.debugEval)); } catch (_) {}
        if (state.view === "play") updateStatus();
    });
    settingsDlg.addEventListener("close", () => { state.dialogs.open = null; });
}

// region: replay + controls

function wireReplayControls() {
    document.getElementById("replay-first").addEventListener("click", () => setReplayIndex(0));
    document.getElementById("replay-prev").addEventListener("click", () => {
        if (state.replay) setReplayIndex(state.replay.index - 1);
    });
    document.getElementById("replay-next").addEventListener("click", () => {
        if (state.replay) setReplayIndex(state.replay.index + 1);
    });
    document.getElementById("replay-last").addEventListener("click", () => {
        if (state.replay) setReplayIndex(state.replay.moves.length);
    });
    document.getElementById("replay-slider").addEventListener("input", (e) => {
        setReplayIndex(Number(e.target.value));
    });
}

function wireKeyboard() {
    document.addEventListener("keydown", (e) => {
        if (!state.replay) return;
        if (state.dialogs.open) return;
        const tag = e.target && e.target.tagName;
        if (tag === "INPUT" || tag === "TEXTAREA") return;
        switch (e.key) {
            case "ArrowLeft":
                e.preventDefault();
                setReplayIndex(state.replay.index - 1);
                break;
            case "ArrowRight":
                e.preventDefault();
                setReplayIndex(state.replay.index + 1);
                break;
            case "Home":
                e.preventDefault();
                setReplayIndex(0);
                break;
            case "End":
                e.preventDefault();
                setReplayIndex(state.replay.moves.length);
                break;
            case "Escape":
                e.preventDefault();
                exitReplay();
                break;
        }
    });
}

function wirePlayControls() {
    document.getElementById("mode-alt").addEventListener("click", () => setMode("alternating"));
    document.getElementById("mode-single").addEventListener("click", () => setMode("single"));
    document.getElementById("mode-record").addEventListener("click", () => {
        if (state.mode === "record" && state.recording && !state.replay) {
            stopRecording();
        } else {
            setMode("record");
        }
    });
    document.getElementById("mode-ai").addEventListener("click", () => {
        if (state.mode === "ai" && state.aiGame && !state.replay) {
            if (state.aiGame.winner) {
                exitAIGame("alternating");
                startAIGameFlow();
            } else {
                handleAIResign();
            }
        } else {
            setMode("ai");
        }
    });
    document.getElementById("clear").addEventListener("click", () => {
        if (state.mode === "record" || state.mode === "ai" || state.replay) return;
        state.stones.clear();
        state.nextColor = "black";
        renderStones();
        updateStatus();
        updateSaveButton();
    });
    document.getElementById("undo").addEventListener("click", dispatchUndo);
    document.getElementById("save-shape").addEventListener("click", onSaveShape);
}

function dispatchUndo() {
    if (state.mode === "ai" && state.aiGame) {
        handleAIUndo();
        return;
    }
    handleUndo();
}

function loadDebugPref() {
    let pref = false;
    try { pref = localStorage.getItem("debug.showEval") === "true"; } catch (_) {}
    state.debugEval = pref;
    const cb = document.getElementById("debug-eval");
    if (cb) cb.checked = pref;
}

// region: init

async function prefetchSidebarCounts() {
    try {
        const [games, shapes] = await Promise.all([api.listGames(), api.listShapes()]);
        state.games.rows = games || [];
        state.counts.games = state.games.rows.length;
        state.shapes.rows = shapes || [];
        state.counts.shapes = state.shapes.rows.length;
    } catch (_) {
        state.counts.games = null;
        state.counts.shapes = null;
    }
    renderSidebarCounts();
}

function init() {
    drawBoard();
    wireSidebar();
    wirePlayControls();
    wireReplayControls();
    wireKeyboard();
    wireGamesView();
    wireShapesView();
    wireDialogs();
    loadDebugPref();

    window.addEventListener("hashchange", handleHashChange);
    const parsed = parseHash();
    state.view = parsed.view;
    applyRouteParamsToState(parsed.view, parsed.params);

    updateStatus();
    updateSaveButton();
    updateModeUI();
    renderView();
    prefetchSidebarCounts();
}

init();
