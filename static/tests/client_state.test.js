"use strict";

// client_state.test.js - adversarial tests for the app.js state machine.
//
// Run by loading the app at / and then executing this script in the
// page context. The script sets `window.runClientStateTests` so
// callers can invoke it and read back `{ total, passed, failed, tests }`.
//
// From shakespeare:
//   navigate("http://127.0.0.1:PORT/")
//   evaluate("(async()=>{const r=await fetch('/tests/client_state.test.js');
//             eval(await r.text()); return JSON.stringify(await runClientStateTests());})()")
//
// Tests reach through to real app.js globals (state, api, *) and to
// real DOM nodes; the init() bootstrap is expected to have run.
//
// Tests that invoke network-bound flows replace window.fetch with a
// queued mock for the duration of the test and restore it afterwards.

(function () {
    const tests = [];
    function test(name, fn) { tests.push({ name, fn }); }

    function assert(cond, msg) {
        if (!cond) throw new Error(msg || "assertion failed");
    }
    function assertEq(got, want, label) {
        if (got !== want) {
            throw new Error(`${label || "eq"}: got ${JSON.stringify(got)}, want ${JSON.stringify(want)}`);
        }
    }

    function saveState() {
        return {
            mode: state.mode,
            nextColor: state.nextColor,
            recording: state.recording,
            replay: state.replay,
            aiGame: state.aiGame ? { ...state.aiGame } : null,
            aiThinking: state.aiThinking,
            aiLastAnalysis: state.aiLastAnalysis,
            debugEval: state.debugEval,
            stones: new Map(state.stones),
            view: state.view,
            counts: { ...state.counts },
            games: {
                q: state.games.q,
                filters: { ...state.games.filters },
                rows: state.games.rows ? [...state.games.rows] : state.games.rows,
                error: state.games.error,
                loading: state.games.loading,
            },
            shapes: {
                q: state.shapes.q,
                rows: state.shapes.rows ? [...state.shapes.rows] : state.shapes.rows,
                error: state.shapes.error,
                loading: state.shapes.loading,
            },
            pending: { aiMoveAbort: state.pending.aiMoveAbort },
            hash: location.hash,
        };
    }
    function restoreState(snap) {
        state.mode = snap.mode;
        state.nextColor = snap.nextColor;
        state.recording = snap.recording;
        state.replay = snap.replay;
        state.aiGame = snap.aiGame;
        state.aiThinking = snap.aiThinking;
        state.aiLastAnalysis = snap.aiLastAnalysis;
        state.debugEval = snap.debugEval;
        state.stones.clear();
        for (const [k, v] of snap.stones) state.stones.set(k, v);
        state.view = snap.view;
        state.counts = snap.counts;
        state.games.q = snap.games.q;
        state.games.filters = snap.games.filters;
        state.games.rows = snap.games.rows;
        state.games.error = snap.games.error;
        state.games.loading = snap.games.loading;
        state.shapes.q = snap.shapes.q;
        state.shapes.rows = snap.shapes.rows;
        state.shapes.error = snap.shapes.error;
        state.shapes.loading = snap.shapes.loading;
        state.pending.aiMoveAbort = snap.pending.aiMoveAbort;
        if (location.hash !== snap.hash) history.replaceState(null, "", snap.hash || "#/play");
        try { renderStones(); updateStatus(); updateModeUI(); updateSaveButton(); } catch (_) {}
    }

    function mockFetch(queue) {
        const orig = window.fetch;
        const q = [...queue];
        window.fetch = async (_url, _opts) => {
            const next = q.shift();
            if (!next) throw new Error("mockFetch: queue exhausted");
            return {
                ok: next.ok !== false,
                status: next.status || 200,
                statusText: next.statusText || "OK",
                headers: { get: () => "application/json" },
                json: async () => next.body,
            };
        };
        return () => { window.fetch = orig; };
    }

    function sleep(ms) { return new Promise((r) => setTimeout(r, ms)); }

    // -------- Pure helpers --------

    test("coordToNotation: I-skip and row origin at bottom", () => {
        assertEq(coordToNotation({ x: 0, y: 0 }), "A15", "A15");
        assertEq(coordToNotation({ x: 0, y: 14 }), "A1", "A1");
        assertEq(coordToNotation({ x: 7, y: 0 }), "H15", "H15");
        assertEq(coordToNotation({ x: 8, y: 0 }), "J15", "J15 (I skipped)");
        assertEq(coordToNotation({ x: 14, y: 0 }), "P15", "P15");
        assertEq(coordToNotation({ x: 8, y: 7 }), "J8", "J8");
    });

    test("coordToNotation: out-of-range returns ??", () => {
        assertEq(coordToNotation({ x: -1, y: 0 }), "??", "negative x");
        assertEq(coordToNotation({ x: 15, y: 0 }), "??", "x out of range");
        assertEq(coordToNotation({ x: 0, y: 15 }), "??", "y out of range");
    });

    test("opponentColor is involutive", () => {
        assertEq(opponentColor("black"), "white");
        assertEq(opponentColor("white"), "black");
        assertEq(opponentColor(opponentColor("black")), "black");
    });

    // -------- Status text branching --------

    test("buildAIStatus: human's turn", () => {
        const snap = saveState();
        try {
            state.aiGame = { id: 1, humanColor: "black", difficulty: "beginner", winner: "", humanMovesPlayed: 0 };
            state.aiThinking = false;
            state.nextColor = "black";
            state.debugEval = false;
            const s = buildAIStatus();
            assert(s.includes("AI · Beginner · you: Black"), `header missing: ${s}`);
            assert(s.includes("your move"), `your move missing: ${s}`);
        } finally { restoreState(snap); }
    });

    test("buildAIStatus: thinking indicator", () => {
        const snap = saveState();
        try {
            state.aiGame = { id: 1, humanColor: "black", difficulty: "strong", winner: "", humanMovesPlayed: 1 };
            state.aiThinking = true;
            state.nextColor = "white";
            const s = buildAIStatus();
            assert(s.includes("thinking"), `thinking missing: ${s}`);
            assert(s.includes("AI · Strong"), `difficulty label missing: ${s}`);
        } finally { restoreState(snap); }
    });

    test("buildAIStatus: engine to move", () => {
        const snap = saveState();
        try {
            state.aiGame = { id: 1, humanColor: "black", difficulty: "medium", winner: "", humanMovesPlayed: 1 };
            state.aiThinking = false;
            state.nextColor = "white";
            const s = buildAIStatus();
            assert(s.includes("engine to move"), `engine to move missing: ${s}`);
        } finally { restoreState(snap); }
    });

    test("buildAIStatus: winner overrides other states", () => {
        const snap = saveState();
        try {
            state.aiGame = { id: 1, humanColor: "black", difficulty: "master", winner: "white", humanMovesPlayed: 2 };
            state.aiThinking = true;
            const s = buildAIStatus();
            assert(s.includes("winner: white"), `winner missing: ${s}`);
            assert(!s.includes("thinking"), `thinking should not appear: ${s}`);
        } finally { restoreState(snap); }
    });

    test("buildAIStatus: debug eval appends score/depth/pv", () => {
        const snap = saveState();
        try {
            state.aiGame = { id: 1, humanColor: "black", difficulty: "medium", winner: "", humanMovesPlayed: 1 };
            state.aiThinking = false;
            state.nextColor = "black";
            state.debugEval = true;
            state.aiLastAnalysis = {
                score: 120,
                depth: 8,
                pv: [{ row: 0, col: 7, color: "black" }],
            };
            const s = buildAIStatus();
            assert(s.includes("score: +120"), `signed score missing: ${s}`);
            assert(s.includes("depth: 8"), `depth missing: ${s}`);
            assert(s.includes("H15"), `pv notation missing: ${s}`);
        } finally { restoreState(snap); }
    });

    // -------- Mode transitions --------

    test("enterAIGame (human=black, no opening) populates state", () => {
        const snap = saveState();
        try {
            enterAIGame(
                { id: 42, name: "t", human_color: "black", difficulty: "beginner", winner: "" },
                null,
            );
            assertEq(state.mode, "ai", "mode");
            assertEq(state.aiGame.id, 42, "id");
            assertEq(state.aiGame.humanColor, "black", "humanColor");
            assertEq(state.aiGame.humanMovesPlayed, 0, "humanMovesPlayed");
            assertEq(state.stones.size, 0, "stones empty");
            assertEq(state.nextColor, "black", "black's turn");
        } finally { restoreState(snap); }
    });

    test("enterAIGame (human=white, with opening) places engine stone", () => {
        const snap = saveState();
        try {
            enterAIGame(
                { id: 7, name: "opp", human_color: "white", difficulty: "medium", winner: "" },
                { row: 7, col: 7, color: "black" },
            );
            assertEq(state.mode, "ai", "mode");
            assertEq(state.aiGame.humanColor, "white", "humanColor");
            assertEq(state.stones.size, 1, "opening stone");
            assertEq(state.stones.get("7,7"), "black", "opening stone color");
            assertEq(state.nextColor, "white", "human is up");
        } finally { restoreState(snap); }
    });

    test("exitAIGame clears aiGame and stones", () => {
        const snap = saveState();
        try {
            enterAIGame({ id: 1, name: "x", human_color: "black", difficulty: "beginner", winner: "" }, null);
            exitAIGame();
            assertEq(state.aiGame, null, "aiGame cleared");
            assertEq(state.stones.size, 0, "stones cleared");
            assert(state.mode !== "ai", "mode reset");
        } finally { restoreState(snap); }
    });

    // -------- Undo disable logic --------

    test("updateUndoDisabled: opening-only (human=white, 0 human moves) disables", () => {
        const snap = saveState();
        try {
            state.mode = "ai";
            state.aiGame = { id: 1, humanColor: "white", difficulty: "beginner", winner: "", humanMovesPlayed: 0 };
            state.aiThinking = false;
            updateUndoDisabled();
            assert(document.getElementById("undo").disabled, "undo should be disabled on engine-only opening");
        } finally { restoreState(snap); }
    });

    test("updateUndoDisabled: thinking disables", () => {
        const snap = saveState();
        try {
            state.mode = "ai";
            state.aiGame = { id: 1, humanColor: "black", difficulty: "beginner", winner: "", humanMovesPlayed: 1 };
            state.aiThinking = true;
            updateUndoDisabled();
            assert(document.getElementById("undo").disabled, "undo should be disabled while thinking");
        } finally { restoreState(snap); }
    });

    test("updateUndoDisabled: winner disables", () => {
        const snap = saveState();
        try {
            state.mode = "ai";
            state.aiGame = { id: 1, humanColor: "black", difficulty: "beginner", winner: "white", humanMovesPlayed: 3 };
            state.aiThinking = false;
            updateUndoDisabled();
            assert(document.getElementById("undo").disabled, "undo should be disabled when there's a winner");
        } finally { restoreState(snap); }
    });

    test("updateUndoDisabled: normal mid-game enables", () => {
        const snap = saveState();
        try {
            state.mode = "ai";
            state.aiGame = { id: 1, humanColor: "black", difficulty: "beginner", winner: "", humanMovesPlayed: 2 };
            state.aiThinking = false;
            updateUndoDisabled();
            assert(!document.getElementById("undo").disabled, "undo should be enabled in normal play");
        } finally { restoreState(snap); }
    });

    // -------- Snapshot rehydrate --------

    test("syncAIFromGameDetail: rebuilds state from moves", () => {
        const snap = saveState();
        try {
            const detail = {
                id: 9,
                name: "r",
                human_color: "black",
                difficulty: "strong",
                winner: "",
                moves: [
                    { row: 7, col: 7, color: "black" },
                    { row: 7, col: 8, color: "white" },
                    { row: 6, col: 7, color: "black" },
                    { row: 6, col: 8, color: "white" },
                ],
            };
            syncAIFromGameDetail(detail);
            assertEq(state.stones.size, 4, "all moves placed");
            assertEq(state.aiGame.id, 9, "id");
            assertEq(state.aiGame.humanMovesPlayed, 2, "human moves counted");
            assertEq(state.nextColor, "black", "next after white is black");
            assertEq(state.aiThinking, false, "thinking cleared");
        } finally { restoreState(snap); }
    });

    test("syncAIFromGameDetail: empty moves -> next=black, humanMovesPlayed=0", () => {
        const snap = saveState();
        try {
            const detail = {
                id: 9, name: "r", human_color: "white", difficulty: "medium", winner: "",
                moves: [],
            };
            syncAIFromGameDetail(detail);
            assertEq(state.stones.size, 0);
            assertEq(state.aiGame.humanMovesPlayed, 0);
            assertEq(state.nextColor, "black", "board starts black");
        } finally { restoreState(snap); }
    });

    // -------- Debug toggle --------

    test("loadDebugPref picks up localStorage value", () => {
        const snap = saveState();
        const prev = localStorage.getItem("debug.showEval");
        try {
            localStorage.setItem("debug.showEval", "true");
            loadDebugPref();
            assertEq(state.debugEval, true, "state.debugEval");
            assertEq(document.getElementById("debug-eval").checked, true, "checkbox checked");

            localStorage.setItem("debug.showEval", "false");
            loadDebugPref();
            assertEq(state.debugEval, false, "state off");
            assertEq(document.getElementById("debug-eval").checked, false, "checkbox unchecked");
        } finally {
            if (prev === null) localStorage.removeItem("debug.showEval");
            else localStorage.setItem("debug.showEval", prev);
            loadDebugPref();
            restoreState(snap);
        }
    });

    // -------- Board click guards --------

    test("handleAIBoardClick no-op when it's not the human's turn", async () => {
        const snap = saveState();
        try {
            state.mode = "ai";
            state.aiGame = { id: 1, humanColor: "black", difficulty: "beginner", winner: "", humanMovesPlayed: 1 };
            state.aiThinking = false;
            state.nextColor = "white";
            const sizeBefore = state.stones.size;
            await handleAIBoardClick(0, 0);
            assertEq(state.stones.size, sizeBefore, "no stone placed when not human's turn");
        } finally { restoreState(snap); }
    });

    test("handleAIBoardClick no-op on occupied cell", async () => {
        const snap = saveState();
        try {
            state.mode = "ai";
            state.aiGame = { id: 1, humanColor: "black", difficulty: "beginner", winner: "", humanMovesPlayed: 0 };
            state.aiThinking = false;
            state.nextColor = "black";
            state.stones.set("4,4", "white");
            const sizeBefore = state.stones.size;
            await handleAIBoardClick(4, 4);
            assertEq(state.stones.size, sizeBefore, "no change on occupied cell");
        } finally { restoreState(snap); }
    });

    test("handleAIBoardClick no-op when thinking", async () => {
        const snap = saveState();
        try {
            state.mode = "ai";
            state.aiGame = { id: 1, humanColor: "black", difficulty: "beginner", winner: "", humanMovesPlayed: 0 };
            state.aiThinking = true;
            state.nextColor = "black";
            const sizeBefore = state.stones.size;
            await handleAIBoardClick(0, 0);
            assertEq(state.stones.size, sizeBefore, "no click processed mid-think");
        } finally { restoreState(snap); }
    });

    test("handleAIBoardClick no-op after winner", async () => {
        const snap = saveState();
        try {
            state.mode = "ai";
            state.aiGame = { id: 1, humanColor: "black", difficulty: "beginner", winner: "white", humanMovesPlayed: 2 };
            state.aiThinking = false;
            state.nextColor = "black";
            const sizeBefore = state.stones.size;
            await handleAIBoardClick(0, 0);
            assertEq(state.stones.size, sizeBefore, "no click after terminal");
        } finally { restoreState(snap); }
    });

    // -------- Error rollback --------

    test("handleAIBoardClick rolls back optimistic stone on API error", async () => {
        const snap = saveState();
        const origAlert = window.alert;
        window.alert = () => {};
        const restore = mockFetch([{ ok: false, status: 500, body: { error: "boom" } }]);
        try {
            state.mode = "ai";
            state.aiGame = { id: 1, humanColor: "black", difficulty: "beginner", winner: "", humanMovesPlayed: 0 };
            state.aiThinking = false;
            state.nextColor = "black";
            const sizeBefore = state.stones.size;
            await handleAIBoardClick(3, 3);
            assertEq(state.stones.size, sizeBefore, "stone rolled back on error");
            assertEq(state.nextColor, "black", "nextColor rolled back to human");
            assertEq(state.aiThinking, false, "thinking flag cleared");
            assertEq(state.aiGame.humanMovesPlayed, 0, "humanMovesPlayed rolled back");
        } finally {
            restore();
            window.alert = origAlert;
            restoreState(snap);
        }
    });

    // -------- Mode-ai button label + Play Again flow --------

    test("updateModeUI: button reads 'Play AI' when no game", () => {
        const snap = saveState();
        try {
            state.mode = "alternating";
            state.aiGame = null;
            updateModeUI();
            assertEq(document.getElementById("mode-ai").textContent, "Play AI");
        } finally { restoreState(snap); }
    });

    test("updateModeUI: button reads 'Resign' mid-active-game", () => {
        const snap = saveState();
        try {
            state.mode = "ai";
            state.aiGame = { id: 1, humanColor: "black", difficulty: "beginner", winner: "", humanMovesPlayed: 1 };
            updateModeUI();
            assertEq(document.getElementById("mode-ai").textContent, "Resign");
        } finally { restoreState(snap); }
    });

    test("updateModeUI: button reads 'Play again' when winner is set", () => {
        const snap = saveState();
        try {
            state.mode = "ai";
            state.aiGame = { id: 1, humanColor: "black", difficulty: "beginner", winner: "white", humanMovesPlayed: 3 };
            updateModeUI();
            assertEq(document.getElementById("mode-ai").textContent, "Play again");
        } finally { restoreState(snap); }
    });

    // -------- setMode exit confirmation (via showConfirm) --------

    test("setMode: leaving active AI game prompts and respects Cancel", async () => {
        const snap = saveState();
        const origShowConfirm = window.showConfirm;
        window.showConfirm = async () => false;
        try {
            state.mode = "ai";
            state.aiGame = { id: 1, humanColor: "black", difficulty: "beginner", winner: "", humanMovesPlayed: 1 };
            state.stones.set("7,7", "black");
            await setMode("alternating");
            assertEq(state.mode, "ai", "mode should not change when user cancels");
            assert(state.aiGame !== null, "aiGame should survive cancel");
        } finally { window.showConfirm = origShowConfirm; restoreState(snap); }
    });

    test("setMode: leaving active AI game exits on confirm", async () => {
        const snap = saveState();
        const origShowConfirm = window.showConfirm;
        window.showConfirm = async () => true;
        try {
            state.mode = "ai";
            state.aiGame = { id: 1, humanColor: "black", difficulty: "beginner", winner: "", humanMovesPlayed: 1 };
            state.stones.set("7,7", "black");
            await setMode("single");
            assertEq(state.mode, "single", "mode should flip after confirm");
            assertEq(state.aiGame, null, "aiGame should clear");
            assertEq(state.stones.size, 0, "stones should clear");
        } finally { window.showConfirm = origShowConfirm; restoreState(snap); }
    });

    test("setMode: leaving TERMINATED AI game does not prompt", async () => {
        const snap = saveState();
        const origShowConfirm = window.showConfirm;
        let prompted = false;
        window.showConfirm = async () => { prompted = true; return true; };
        try {
            state.mode = "ai";
            state.aiGame = { id: 1, humanColor: "black", difficulty: "beginner", winner: "white", humanMovesPlayed: 3 };
            await setMode("alternating");
            assert(!prompted, "terminated game should not prompt");
            assertEq(state.mode, "alternating");
            assertEq(state.aiGame, null);
        } finally { window.showConfirm = origShowConfirm; restoreState(snap); }
    });

    // -------- State re-check after showConfirm await --------

    test("handleAIResign no-ops when aiGame cleared during await", async () => {
        const snap = saveState();
        const origShowConfirm = window.showConfirm;
        let networkCalls = 0;
        const origFetch = window.fetch;
        window.fetch = async () => { networkCalls++; return { ok: true, status: 200, headers: { get: () => "application/json" }, json: async () => ({}) }; };
        window.showConfirm = async () => {
            state.aiGame = null;
            return true;
        };
        try {
            state.mode = "ai";
            state.aiGame = { id: 1, humanColor: "black", difficulty: "beginner", winner: "", humanMovesPlayed: 1 };
            await handleAIResign();
            assertEq(networkCalls, 0, "resignAIGame should not be called after state.aiGame cleared during await");
        } finally {
            window.showConfirm = origShowConfirm;
            window.fetch = origFetch;
            restoreState(snap);
        }
    });

    // -------- Record -> AI cleanup --------

    test("setMode: record -> ai clears state.recording and opens AI dialog", async () => {
        const snap = saveState();
        const origShowNewAIDialog = window.showNewAIDialog;
        window.showNewAIDialog = async () => null;
        try {
            state.mode = "record";
            state.recording = { gameId: 99, gameName: "rec" };
            state.nextColor = "white";
            state.stones.set("0,0", "black");
            await setMode("ai");
            assertEq(state.recording, null, "recording should be cleared");
            assert(state.mode !== "record", "mode should no longer be 'record'");
        } finally {
            window.showNewAIDialog = origShowNewAIDialog;
            restoreState(snap);
        }
    });

    // -------- AI defaults persistence --------

    test("loadAIDefaults returns null when nothing saved", () => {
        const prev = localStorage.getItem(AI_DEFAULTS_KEY);
        try {
            localStorage.removeItem(AI_DEFAULTS_KEY);
            assertEq(loadAIDefaults(), null);
        } finally {
            if (prev !== null) localStorage.setItem(AI_DEFAULTS_KEY, prev);
        }
    });

    test("saveAIDefaults + showNewAIDialog pre-fills color and difficulty", async () => {
        const snap = saveState();
        const prev = localStorage.getItem(AI_DEFAULTS_KEY);
        try {
            saveAIDefaults("white", "strong");
            const dlg = document.getElementById("new-ai-dialog");
            const p = showNewAIDialog(loadAIDefaults());
            const colorRadio = document.querySelector('input[name="ai-color"]:checked');
            assertEq(colorRadio.value, "white", "color radio");
            assertEq(document.getElementById("ai-difficulty").value, "strong", "difficulty select");
            dlg.close("cancel");
            const result = await p;
            assertEq(result, null, "cancel resolves null");
        } finally {
            if (prev === null) localStorage.removeItem(AI_DEFAULTS_KEY);
            else localStorage.setItem(AI_DEFAULTS_KEY, prev);
            restoreState(snap);
        }
    });

    test("showNewAIDialog ignores unknown difficulty in defaults", async () => {
        const snap = saveState();
        try {
            const sel = document.getElementById("ai-difficulty");
            const originalVal = sel.value;
            const dlg = document.getElementById("new-ai-dialog");
            const p = showNewAIDialog({ color: "black", difficulty: "mythic" });
            assertEq(sel.value, originalVal, "should not accept unknown difficulty");
            dlg.close("cancel");
            await p;
        } finally { restoreState(snap); }
    });

    // -------- showConfirm --------

    test("showConfirm resolves true for returnValue 'confirm'", async () => {
        const dlg = document.getElementById("confirm-dialog");
        const p = showConfirm({ title: "t", message: "m" });
        dlg.close("confirm");
        assertEq(await p, true);
    });

    test("showConfirm resolves false for returnValue 'cancel'", async () => {
        const dlg = document.getElementById("confirm-dialog");
        const p = showConfirm({ title: "t", message: "m" });
        dlg.close("cancel");
        assertEq(await p, false);
    });

    test("showConfirm resolves false for empty returnValue (Esc)", async () => {
        const dlg = document.getElementById("confirm-dialog");
        const p = showConfirm({ title: "t", message: "m" });
        dlg.close("");
        assertEq(await p, false);
    });

    test("showConfirm applies destructive class to confirm button", async () => {
        const dlg = document.getElementById("confirm-dialog");
        const p = showConfirm({ title: "t", message: "m", destructive: true, confirmLabel: "Delete" });
        const btn = dlg.querySelector(".confirm");
        assert(btn.classList.contains("destructive"), "destructive class set");
        assertEq(btn.textContent, "Delete", "label set");
        dlg.close("cancel");
        await p;
        const p2 = showConfirm({ title: "t", message: "m", destructive: false, confirmLabel: "OK" });
        assert(!btn.classList.contains("destructive"), "destructive class removed");
        dlg.close("cancel");
        await p2;
    });

    // -------- showNewAIDialog --------

    test("showNewAIDialog resolves with spec on submit", async () => {
        const snap = saveState();
        try {
            const dlg = document.getElementById("new-ai-dialog");
            const p = showNewAIDialog(null);
            await sleep(10);
            document.getElementById("ai-name").value = "show-new-ai";
            document.querySelector('input[name="ai-color"][value="black"]').checked = true;
            document.getElementById("ai-difficulty").value = "casual";
            dlg.close("submit");
            const result = await p;
            assert(result, "spec returned");
            assertEq(result.name, "show-new-ai", "name");
            assertEq(result.humanColor, "black", "humanColor");
            assertEq(result.difficulty, "casual", "difficulty");
        } finally { restoreState(snap); }
    });

    test("showNewAIDialog resolves null on cancel", async () => {
        const dlg = document.getElementById("new-ai-dialog");
        const p = showNewAIDialog(null);
        dlg.close("cancel");
        assertEq(await p, null);
    });

    test("showNewAIDialog resolves null on Esc (empty returnValue)", async () => {
        const dlg = document.getElementById("new-ai-dialog");
        const p = showNewAIDialog(null);
        dlg.close("");
        assertEq(await p, null);
    });

    // -------- Stone preview --------

    test("previewColorAt alternating: nextColor", () => {
        const snap = saveState();
        try {
            state.mode = "alternating";
            state.nextColor = "white";
            state.stones.clear();
            assertEq(previewColorAt(7, 7), "white");
        } finally { restoreState(snap); }
    });

    test("previewColorAt single: always black", () => {
        const snap = saveState();
        try {
            state.mode = "single";
            state.nextColor = "white";
            state.stones.clear();
            assertEq(previewColorAt(0, 0), "black");
        } finally { restoreState(snap); }
    });

    test("previewColorAt occupied cell returns null", () => {
        const snap = saveState();
        try {
            state.mode = "alternating";
            state.nextColor = "black";
            state.stones.set("3,3", "white");
            assertEq(previewColorAt(3, 3), null);
        } finally { restoreState(snap); }
    });

    test("previewColorAt replay returns null", () => {
        const snap = saveState();
        try {
            state.replay = { gameId: 1, gameName: "r", moves: [], index: 0 };
            assertEq(previewColorAt(7, 7), null);
        } finally { restoreState(snap); }
    });

    test("previewColorAt record without recording returns null", () => {
        const snap = saveState();
        try {
            state.mode = "record";
            state.recording = null;
            assertEq(previewColorAt(7, 7), null);
        } finally { restoreState(snap); }
    });

    test("previewColorAt record with recording uses nextColor", () => {
        const snap = saveState();
        try {
            state.mode = "record";
            state.recording = { gameId: 1, gameName: "r" };
            state.nextColor = "black";
            state.stones.clear();
            assertEq(previewColorAt(2, 2), "black");
        } finally { restoreState(snap); }
    });

    test("previewColorAt AI human turn: humanColor", () => {
        const snap = saveState();
        try {
            state.mode = "ai";
            state.aiGame = { id: 1, humanColor: "white", difficulty: "beginner", winner: "", humanMovesPlayed: 0 };
            state.nextColor = "white";
            state.aiThinking = false;
            state.stones.clear();
            assertEq(previewColorAt(7, 7), "white");
        } finally { restoreState(snap); }
    });

    test("previewColorAt AI when engine's turn returns null", () => {
        const snap = saveState();
        try {
            state.mode = "ai";
            state.aiGame = { id: 1, humanColor: "black", difficulty: "beginner", winner: "", humanMovesPlayed: 1 };
            state.nextColor = "white";
            state.aiThinking = false;
            assertEq(previewColorAt(7, 7), null);
        } finally { restoreState(snap); }
    });

    test("previewColorAt AI while thinking returns null", () => {
        const snap = saveState();
        try {
            state.mode = "ai";
            state.aiGame = { id: 1, humanColor: "black", difficulty: "beginner", winner: "", humanMovesPlayed: 0 };
            state.nextColor = "black";
            state.aiThinking = true;
            assertEq(previewColorAt(7, 7), null);
        } finally { restoreState(snap); }
    });

    test("previewColorAt AI terminal returns null", () => {
        const snap = saveState();
        try {
            state.mode = "ai";
            state.aiGame = { id: 1, humanColor: "black", difficulty: "beginner", winner: "white", humanMovesPlayed: 3 };
            state.nextColor = "black";
            assertEq(previewColorAt(7, 7), null);
        } finally { restoreState(snap); }
    });

    test("showPreview + hidePreview toggle the DOM opacity", () => {
        const circle = document.getElementById("preview-stone");
        if (!circle) throw new Error("preview-stone element not in DOM");
        hidePreview();
        assertEq(circle.getAttribute("opacity"), "0", "hidden opacity");
        showPreview(5, 5, "black");
        assertEq(circle.getAttribute("opacity"), "0.4", "shown opacity");
        const cx = Number(circle.getAttribute("cx"));
        const cy = Number(circle.getAttribute("cy"));
        assertEq(cx, PAD + 5 * CELL, "cx matches intersectionXY");
        assertEq(cy, PAD + 5 * CELL, "cy matches intersectionXY");
        hidePreview();
    });

    // -------- Router --------

    test("parseHash: default view is play", () => {
        const prevHash = location.hash;
        try {
            history.replaceState(null, "", "#");
            const { view, params } = parseHash();
            assertEq(view, "play");
            assertEq(Object.keys(params).length, 0);
        } finally {
            history.replaceState(null, "", prevHash || "#/play");
        }
    });

    test("parseHash: parses view and query params", () => {
        const prevHash = location.hash;
        try {
            history.replaceState(null, "", "#/games?q=smoke&ai=1&difficulty=strong");
            const { view, params } = parseHash();
            assertEq(view, "games");
            assertEq(params.q, "smoke");
            assertEq(params.ai, "1");
            assertEq(params.difficulty, "strong");
        } finally {
            history.replaceState(null, "", prevHash || "#/play");
        }
    });

    test("navigate updates state.view and location.hash", () => {
        const snap = saveState();
        try {
            navigate("games", { q: "foo", ai: "1" });
            assertEq(state.view, "games");
            assert(location.hash.startsWith("#/games?"), `hash is ${location.hash}`);
            assert(location.hash.includes("q=foo"), "q in hash");
            assert(location.hash.includes("ai=1"), "ai in hash");
            navigate("play");
            assertEq(state.view, "play");
            assertEq(location.hash, "#/play");
        } finally { restoreState(snap); }
    });

    test("navigate applies params to state.games", () => {
        const snap = saveState();
        try {
            navigate("games", { q: "abc", difficulty: "medium" });
            assertEq(state.games.q, "abc");
            assertEq(state.games.filters.difficulty, "medium");
        } finally { restoreState(snap); }
    });

    // -------- Sidebar counts --------

    test("renderSidebarCounts reflects state.counts", () => {
        const snap = saveState();
        try {
            state.counts.games = 12;
            state.counts.shapes = 3;
            renderSidebarCounts();
            assertEq(document.getElementById("count-games").textContent, "12");
            assertEq(document.getElementById("count-shapes").textContent, "3");
            state.counts.games = null;
            renderSidebarCounts();
            assertEq(document.getElementById("count-games").textContent, "");
        } finally { restoreState(snap); }
    });

    test("onDeleteGame decrements cached count with no extra network call", async () => {
        const snap = saveState();
        const origShowConfirm = window.showConfirm;
        const origAlert = window.alert;
        window.alert = () => {};
        window.showConfirm = async () => true;
        let deleteCalls = 0;
        const origFetch = window.fetch;
        window.fetch = async (url, opts) => {
            if (opts && opts.method === "DELETE") {
                deleteCalls++;
                return { ok: true, status: 204, headers: { get: () => "" }, json: async () => null };
            }
            throw new Error("unexpected fetch: " + url);
        };
        try {
            state.games.rows = [
                { id: 1, name: "g1" },
                { id: 2, name: "g2" },
            ];
            state.counts.games = 2;
            state.view = "games";
            await onDeleteGame(1, "g1");
            assertEq(deleteCalls, 1, "exactly one DELETE call, no list refetch");
            assertEq(state.counts.games, 1, "count decremented");
            assertEq((state.games.rows || []).length, 1, "row removed from cached rows");
        } finally {
            window.fetch = origFetch;
            window.showConfirm = origShowConfirm;
            window.alert = origAlert;
            restoreState(snap);
        }
    });

    // -------- Debounced search --------

    test("games search collapses rapid key events into one filter pass", async () => {
        const snap = saveState();
        try {
            state.view = "games";
            state.games.rows = [
                { id: 1, name: "smoke test" },
                { id: 2, name: "other" },
            ];
            state.counts.games = state.games.rows.length;
            const input = document.getElementById("games-search");
            input.value = "s";
            input.dispatchEvent(new Event("input"));
            input.value = "sm";
            input.dispatchEvent(new Event("input"));
            input.value = "smoke";
            input.dispatchEvent(new Event("input"));
            assertEq(state.games.q, "", "q should not update until debounce fires");
            await sleep(320);
            assertEq(state.games.q, "smoke", "q updated once after debounce");
        } finally { restoreState(snap); }
    });

    // -------- cancelPendingAIMove --------

    test("cancelPendingAIMove aborts in-flight playAIMove and rolls back human stone", async () => {
        const snap = saveState();
        const origFetch = window.fetch;
        const origAlert = window.alert;
        window.alert = () => {};
        window.fetch = (_url, opts) => new Promise((_resolve, reject) => {
            if (opts && opts.signal) {
                opts.signal.addEventListener("abort", () => {
                    const err = new Error("aborted");
                    err.name = "AbortError";
                    reject(err);
                });
            }
        });
        try {
            state.mode = "ai";
            state.aiGame = { id: 77, humanColor: "black", difficulty: "medium", winner: "", humanMovesPlayed: 0 };
            state.aiThinking = false;
            state.nextColor = "black";
            state.stones.clear();
            const click = handleAIBoardClick(7, 7);
            await sleep(5);
            assert(state.stones.has("7,7"), "optimistic stone placed");
            assertEq(state.aiThinking, true, "thinking flag set");
            assert(state.pending.aiMoveAbort !== null, "controller registered");
            cancelPendingAIMove();
            await click;
            assert(!state.stones.has("7,7"), "optimistic stone rolled back after abort");
            assertEq(state.aiThinking, false, "thinking flag cleared");
            assertEq(state.nextColor, "black", "nextColor restored to human");
            assertEq(state.aiGame.humanMovesPlayed, 0, "humanMovesPlayed restored");
            assertEq(state.pending.aiMoveAbort, null, "controller cleared");
        } finally {
            window.fetch = origFetch;
            window.alert = origAlert;
            restoreState(snap);
        }
    });

    // -------- Runner --------

    async function runAll() {
        const results = [];
        for (const t of tests) {
            const start = Date.now();
            try {
                await t.fn();
                results.push({ name: t.name, ok: true, ms: Date.now() - start });
            } catch (err) {
                results.push({ name: t.name, ok: false, err: err.message || String(err), ms: Date.now() - start });
            }
        }
        const passed = results.filter((r) => r.ok).length;
        return {
            total: results.length,
            passed,
            failed: results.length - passed,
            tests: results,
        };
    }

    window.runClientStateTests = runAll;
})();
