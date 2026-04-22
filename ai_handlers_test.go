package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/pressly/goose/v3"
	_ "modernc.org/sqlite"

	"gomoku-practice/internal/ai"
	"gomoku-practice/internal/db"
)

func setupTestServer(t *testing.T) (*httptest.Server, *db.Queries, *sql.DB) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "gomoku-handlers-test.db")
	dsn := "file:" + path + "?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)"
	database, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := database.PingContext(context.Background()); err != nil {
		t.Fatalf("ping db: %v", err)
	}

	abs, err := filepath.Abs("migrations")
	if err != nil {
		t.Fatalf("abs migrations: %v", err)
	}
	if _, err := os.Stat(abs); err != nil {
		t.Fatalf("migrations dir: %v", err)
	}
	goose.SetBaseFS(os.DirFS(abs))
	t.Cleanup(func() { goose.SetBaseFS(nil) })
	if err := goose.SetDialect("sqlite3"); err != nil {
		t.Fatalf("set dialect: %v", err)
	}
	if err := goose.Up(database, "."); err != nil {
		t.Fatalf("goose up: %v", err)
	}

	queries := db.New(database)
	adapter := ai.NewAdapter(database, queries, 4)
	handler, err := buildHandler(database, queries, adapter)
	if err != nil {
		t.Fatalf("buildHandler: %v", err)
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return srv, queries, database
}

func postJSON(t *testing.T, url string, body any) *http.Response {
	t.Helper()
	data, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	resp, err := http.Post(url, "application/json", bytes.NewReader(data))
	if err != nil {
		t.Fatalf("post %s: %v", url, err)
	}
	return resp
}

func readJSON(t *testing.T, resp *http.Response, out any) {
	t.Helper()
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			t.Fatalf("unmarshal %s: %v", string(raw), err)
		}
	}
}

// TestAIHandlers_EndToEnd drives the full AI lifecycle through HTTP
// and asserts DB state at each step.
func TestAIHandlers_EndToEnd(t *testing.T) {
	srv, queries, _ := setupTestServer(t)
	ctx := context.Background()

	// Start AI game
	resp := postJSON(t, srv.URL+"/api/games/ai", map[string]any{
		"name":       "integration",
		"humanColor": "black",
		"difficulty": "beginner",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("start status = %d", resp.StatusCode)
	}
	var startResp struct {
		Game        db.Game `json:"game"`
		OpeningMove *struct {
			Row, Col int
			Color    string
		} `json:"openingMove"`
	}
	readJSON(t, resp, &startResp)
	if startResp.Game.ID == 0 {
		t.Fatal("game id missing")
	}
	if startResp.Game.AiEnabled != 1 {
		t.Fatalf("ai_enabled = %d, want 1", startResp.Game.AiEnabled)
	}
	if startResp.OpeningMove != nil {
		t.Fatalf("human=black should not receive an opening move, got %+v", startResp.OpeningMove)
	}
	gameID := startResp.Game.ID

	// DB state: 0 moves, not terminal.
	if n, _ := queries.CountMovesByGame(ctx, gameID); n != 0 {
		t.Fatalf("initial moves = %d, want 0", n)
	}

	// Play a human move; engine responds in same call.
	resp = postJSON(t, srv.URL+fmt.Sprintf("/api/games/%d/ai/move", gameID), map[string]any{
		"row": 7, "col": 7, "color": "black",
	})
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("play status = %d, body = %s", resp.StatusCode, body)
	}
	var moveResp struct {
		HumanMove  ai.Move  `json:"humanMove"`
		EngineMove *ai.Move `json:"engineMove"`
		Winner     string   `json:"winner"`
	}
	readJSON(t, resp, &moveResp)
	if moveResp.EngineMove == nil {
		t.Fatal("engine did not reply")
	}
	if moveResp.HumanMove.Row != 7 || moveResp.HumanMove.Col != 7 {
		t.Fatalf("humanMove = %+v", moveResp.HumanMove)
	}
	if n, _ := queries.CountMovesByGame(ctx, gameID); n != 2 {
		t.Fatalf("moves after play = %d, want 2", n)
	}

	// Record-mode append must 409 for this AI game.
	resp = postJSON(t, srv.URL+fmt.Sprintf("/api/games/%d/moves", gameID), map[string]any{
		"row": 1, "col": 1, "color": "black",
	})
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("record append on ai game: status = %d, want 409", resp.StatusCode)
	}
	_ = resp.Body.Close()

	// Record-mode last-move delete must 409 for this AI game.
	req, _ := http.NewRequest(http.MethodDelete, srv.URL+fmt.Sprintf("/api/games/%d/moves/last", gameID), nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("delete: %v", err)
	}
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("record delete on ai game: status = %d, want 409", resp.StatusCode)
	}
	_ = resp.Body.Close()

	// Undo pair.
	resp = postJSON(t, srv.URL+fmt.Sprintf("/api/games/%d/ai/undo", gameID), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("undo status = %d", resp.StatusCode)
	}
	var undoResp struct{ Removed int }
	readJSON(t, resp, &undoResp)
	if undoResp.Removed != 2 {
		t.Fatalf("removed = %d, want 2", undoResp.Removed)
	}
	if n, _ := queries.CountMovesByGame(ctx, gameID); n != 0 {
		t.Fatalf("moves after undo = %d, want 0", n)
	}

	// Resign.
	resp = postJSON(t, srv.URL+fmt.Sprintf("/api/games/%d/ai/resign", gameID), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("resign status = %d", resp.StatusCode)
	}
	var resignResp struct{ Winner string }
	readJSON(t, resp, &resignResp)
	if resignResp.Winner != "white" {
		t.Fatalf("winner = %q, want white", resignResp.Winner)
	}
	row, err := queries.GetGame(ctx, gameID)
	if err != nil {
		t.Fatalf("get game: %v", err)
	}
	if row.Winner != "white" {
		t.Fatalf("db winner = %q, want white", row.Winner)
	}
}

// TestAIHandlers_StartValidation rejects malformed start requests.
func TestAIHandlers_StartValidation(t *testing.T) {
	srv, _, _ := setupTestServer(t)

	cases := []struct {
		name string
		body map[string]any
		want int
	}{
		{"missing name", map[string]any{"humanColor": "black", "difficulty": "beginner"}, http.StatusBadRequest},
		{"bad color", map[string]any{"name": "x", "humanColor": "purple", "difficulty": "beginner"}, http.StatusBadRequest},
		{"bad difficulty", map[string]any{"name": "x", "humanColor": "black", "difficulty": "impossible"}, http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp := postJSON(t, srv.URL+"/api/games/ai", tc.body)
			defer func() { _ = resp.Body.Close() }()
			if resp.StatusCode != tc.want {
				body, _ := io.ReadAll(resp.Body)
				t.Fatalf("status = %d, want %d, body = %s", resp.StatusCode, tc.want, body)
			}
		})
	}
}

// TestAIHandlers_WrongColor rejects a move from the wrong side.
func TestAIHandlers_WrongColor(t *testing.T) {
	srv, _, _ := setupTestServer(t)

	resp := postJSON(t, srv.URL+"/api/games/ai", map[string]any{
		"name": "wc", "humanColor": "white", "difficulty": "beginner",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("start status = %d", resp.StatusCode)
	}
	var startResp struct {
		Game db.Game `json:"game"`
	}
	readJSON(t, resp, &startResp)

	// Human is white; sending black should 409.
	resp = postJSON(t, srv.URL+fmt.Sprintf("/api/games/%d/ai/move", startResp.Game.ID), map[string]any{
		"row": 1, "col": 1, "color": "black",
	})
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusConflict {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("status = %d, want 409, body = %s", resp.StatusCode, body)
	}
}
