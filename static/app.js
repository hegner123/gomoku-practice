"use strict";

const BOARD_SIZE = 15;
const CELL = 40;
const PAD = 30;
const SVG_SIZE = PAD * 2 + CELL * (BOARD_SIZE - 1);
const STAR_POINTS = [[3, 3], [3, 11], [7, 7], [11, 3], [11, 11]];
const SVG_NS = "http://www.w3.org/2000/svg";
const LINE_COLOR = "#2a1f10";

const HINTS = {
    alternating: "Click an intersection to place a stone. Click a stone to remove it.",
    single: "Click an intersection to place a black stone. Click a stone to remove it.",
    record: "Recording: every placement is saved. Click Undo to remove the last move.",
    replay: "Replaying: use the controls, slider, or arrow keys. Esc exits.",
};

const state = {
    stones: new Map(),
    mode: "alternating",
    nextColor: "black",
    recording: null,
    replay: null,
};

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
    svg.addEventListener("click", onBoardClick);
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
    refreshGames();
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
    refreshGames();
}

function renderStones() {
    const layer = document.getElementById("stones");
    layer.innerHTML = "";
    for (const [key, color] of state.stones) {
        const [row, col] = key.split(",").map(Number);
        const { x, y } = intersectionXY(row, col);
        layer.appendChild(svgEl("circle", {
            cx: x, cy: y, r: CELL * 0.44,
            fill: color === "black" ? "#111" : "#f8f8f8",
            stroke: color === "black" ? "#000" : "#555",
            "stroke-width": 1,
        }));
    }
}

function updateStatus() {
    const el = document.getElementById("status");
    const count = state.stones.size;
    if (state.replay) {
        const total = state.replay.moves.length;
        el.textContent = `Replaying "${state.replay.gameName}" — move ${state.replay.index} of ${total}`;
        return;
    }
    if (state.mode === "record" && state.recording) {
        const moves = `${count} move${count === 1 ? "" : "s"}`;
        el.textContent = `Recording "${state.recording.gameName}" — next: ${state.nextColor} — ${moves}`;
        return;
    }
    const stones = `${count} stone${count === 1 ? "" : "s"}`;
    el.textContent = state.mode === "single"
        ? `Single color (black) — ${stones}`
        : `Alternating — next: ${state.nextColor} — ${stones}`;
}

function updateSaveButton() {
    const btn = document.getElementById("save-shape");
    btn.disabled = state.stones.size === 0 || state.mode === "record" || state.replay !== null;
}

function currentHintKey() {
    if (state.replay) return "replay";
    return state.mode;
}

function updateModeUI() {
    document.querySelectorAll(".mode-btn").forEach(b => b.classList.remove("active"));
    if (!state.replay) {
        const btnId = state.mode === "single" ? "mode-single"
            : state.mode === "record" ? "mode-record"
            : "mode-alt";
        document.getElementById(btnId).classList.add("active");
    }
    document.body.classList.toggle("recording", state.mode === "record" && !state.replay);
    document.body.classList.toggle("replaying", state.replay !== null);

    const inRecord = state.mode === "record" && !state.replay;
    document.getElementById("undo").hidden = !inRecord;
    document.getElementById("clear").hidden = inRecord || state.replay !== null;

    document.getElementById("replay-controls").hidden = state.replay === null;
    document.getElementById("hint").textContent = HINTS[currentHintKey()] || HINTS.alternating;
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
    refreshGames();
    return true;
}

async function setMode(mode) {
    if (state.replay) exitReplay();
    if (mode === state.mode) return;
    if (mode === "record") {
        await enterRecordMode();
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
};

async function onSaveShape() {
    if (state.stones.size === 0 || state.mode === "record" || state.replay) return;
    const raw = prompt("Name this shape:");
    if (raw === null) return;
    const name = raw.trim();
    if (!name) return;
    try {
        await api.createShape(name, stonesArray());
        await refreshShapes();
    } catch (e) {
        alert("Save failed: " + e.message);
    }
}

async function onLoadShape(id) {
    if (state.mode === "record") {
        if (!confirm("Loading a shape will exit record mode. Continue?")) return;
    }
    if (state.replay) exitReplay();
    try {
        const shape = await api.getShape(id);
        state.mode = state.mode === "record" ? "alternating" : state.mode;
        state.recording = null;
        setStonesFromArray(shape.stones);
        updateModeUI();
    } catch (e) {
        alert("Load failed: " + e.message);
    }
}

async function onDeleteShape(id, name) {
    if (!confirm(`Delete shape "${name}"?`)) return;
    try {
        await api.deleteShape(id);
        await refreshShapes();
    } catch (e) {
        alert("Delete failed: " + e.message);
    }
}

async function onLoadGame(id, name) {
    if (state.mode === "record") {
        if (!confirm("Replaying will exit record mode. Continue?")) return;
        state.mode = "alternating";
        state.recording = null;
    }
    let detail;
    try {
        detail = await api.getGame(id);
    } catch (e) {
        alert("Load failed: " + e.message);
        return;
    }
    enterReplay(detail);
}

async function onDeleteGame(id, name) {
    if (!confirm(`Delete game "${name}"? All moves will be lost.`)) return;
    try {
        await api.deleteGame(id);
        if (state.replay && state.replay.gameId === id) exitReplay();
        await refreshGames();
    } catch (e) {
        alert("Delete failed: " + e.message);
    }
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
    highlightActiveGame();
}

function exitReplay() {
    state.replay = null;
    updateModeUI();
    updateStatus();
    updateSaveButton();
    highlightActiveGame();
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

function highlightActiveGame() {
    const items = document.querySelectorAll("#games-list .item");
    items.forEach(item => {
        const gid = Number(item.dataset.id);
        item.classList.toggle("active", state.replay !== null && state.replay.gameId === gid);
    });
}

function renderLibraryItem(parent, { id, label, meta, onLoad, onDelete, active, deleteLabel }) {
    const li = document.createElement("li");
    li.className = "item" + (active ? " active" : "");
    if (id != null) li.dataset.id = String(id);

    const nameBtn = document.createElement("button");
    nameBtn.className = "name";
    nameBtn.type = "button";
    nameBtn.title = "Load";
    nameBtn.addEventListener("click", onLoad);
    const labelSpan = document.createElement("span");
    labelSpan.textContent = label;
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

function renderListFallback(list, { emptyText, errorText }) {
    const li = document.createElement("li");
    li.className = errorText ? "error" : "empty";
    li.textContent = errorText || emptyText;
    list.appendChild(li);
}

function renderShapes(shapes) {
    const list = document.getElementById("shapes-list");
    list.innerHTML = "";
    if (!shapes || shapes.length === 0) {
        renderListFallback(list, { emptyText: "No shapes yet." });
        return;
    }
    for (const s of shapes) {
        renderLibraryItem(list, {
            id: s.id, label: s.name,
            onLoad: () => onLoadShape(s.id),
            onDelete: () => onDeleteShape(s.id, s.name),
            deleteLabel: `Delete shape ${s.name}`,
        });
    }
}

function renderGames(games) {
    const list = document.getElementById("games-list");
    list.innerHTML = "";
    if (!games || games.length === 0) {
        renderListFallback(list, { emptyText: "No games yet." });
        return;
    }
    for (const g of games) {
        const count = Number(g.move_count || 0);
        const meta = `(${count} move${count === 1 ? "" : "s"})`;
        renderLibraryItem(list, {
            id: g.id, label: g.name, meta,
            active: state.replay !== null && state.replay.gameId === g.id,
            onLoad: () => onLoadGame(g.id, g.name),
            onDelete: () => onDeleteGame(g.id, g.name),
            deleteLabel: `Delete game ${g.name}`,
        });
    }
}

async function refreshShapes() {
    const list = document.getElementById("shapes-list");
    try {
        renderShapes(await api.listShapes());
    } catch (e) {
        list.innerHTML = "";
        renderListFallback(list, { errorText: "Could not load shapes: " + e.message });
    }
}

async function refreshGames() {
    const list = document.getElementById("games-list");
    try {
        renderGames(await api.listGames());
    } catch (e) {
        list.innerHTML = "";
        renderListFallback(list, { errorText: "Could not load games: " + e.message });
    }
}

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

function wireControls() {
    document.getElementById("mode-alt").addEventListener("click", () => setMode("alternating"));
    document.getElementById("mode-single").addEventListener("click", () => setMode("single"));
    document.getElementById("mode-record").addEventListener("click", () => setMode("record"));
    document.getElementById("clear").addEventListener("click", () => {
        if (state.mode === "record" || state.replay) return;
        state.stones.clear();
        state.nextColor = "black";
        renderStones();
        updateStatus();
        updateSaveButton();
    });
    document.getElementById("undo").addEventListener("click", handleUndo);
    document.getElementById("save-shape").addEventListener("click", onSaveShape);
    wireReplayControls();
    wireKeyboard();
}

function init() {
    drawBoard();
    wireControls();
    updateStatus();
    updateSaveButton();
    updateModeUI();
    refreshShapes();
    refreshGames();
}

init();
