package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"testing"

	"gomoku-practice/internal/db"
)

// TestAIHandlers_PlayMove_UnknownGame maps to 404.
func TestAIHandlers_PlayMove_UnknownGame(t *testing.T) {
	srv, _, _ := setupTestServer(t)
	resp := postJSON(t, srv.URL+"/api/games/99999/ai/move", map[string]any{
		"row": 7, "col": 7, "color": "black",
	})
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusNotFound {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("status = %d, want 404, body = %s", resp.StatusCode, body)
	}
}

// TestAIHandlers_PlayMove_OutOfBounds: coords outside [0,14] are
// rejected with 400 at the adapter layer and surfaced as 400.
func TestAIHandlers_PlayMove_OutOfBounds(t *testing.T) {
	srv, _, _ := setupTestServer(t)
	startResp := postJSON(t, srv.URL+"/api/games/ai", map[string]any{
		"name": "oob", "humanColor": "black", "difficulty": "beginner",
	})
	if startResp.StatusCode != http.StatusCreated {
		t.Fatalf("start status = %d", startResp.StatusCode)
	}
	var start struct {
		Game db.Game `json:"game"`
	}
	readJSON(t, startResp, &start)

	cases := []map[string]any{
		{"row": -1, "col": 7, "color": "black"},
		{"row": 15, "col": 7, "color": "black"},
		{"row": 7, "col": 20, "color": "black"},
	}
	for _, body := range cases {
		resp := postJSON(t, srv.URL+fmt.Sprintf("/api/games/%d/ai/move", start.Game.ID), body)
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusBadRequest {
			raw, _ := io.ReadAll(resp.Body)
			t.Fatalf("out-of-bounds %+v: status = %d, want 400, body = %s", body, resp.StatusCode, raw)
		}
	}
}

// TestAIHandlers_PlayMove_OccupiedCell: the human sends a move to an
// already-occupied cell; expect 409.
func TestAIHandlers_PlayMove_OccupiedCell(t *testing.T) {
	srv, _, _ := setupTestServer(t)
	startResp := postJSON(t, srv.URL+"/api/games/ai", map[string]any{
		"name": "occ", "humanColor": "black", "difficulty": "beginner",
	})
	if startResp.StatusCode != http.StatusCreated {
		t.Fatalf("start status = %d", startResp.StatusCode)
	}
	var start struct {
		Game db.Game `json:"game"`
	}
	readJSON(t, startResp, &start)

	first := postJSON(t, srv.URL+fmt.Sprintf("/api/games/%d/ai/move", start.Game.ID), map[string]any{
		"row": 7, "col": 7, "color": "black",
	})
	if first.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(first.Body)
		t.Fatalf("first move status = %d, body = %s", first.StatusCode, body)
	}
	_ = first.Body.Close()

	second := postJSON(t, srv.URL+fmt.Sprintf("/api/games/%d/ai/move", start.Game.ID), map[string]any{
		"row": 7, "col": 7, "color": "black",
	})
	defer func() { _ = second.Body.Close() }()
	if second.StatusCode != http.StatusConflict {
		body, _ := io.ReadAll(second.Body)
		t.Fatalf("second move status = %d, want 409, body = %s", second.StatusCode, body)
	}
}

// TestAIHandlers_Undo_UnknownGame maps to 404.
func TestAIHandlers_Undo_UnknownGame(t *testing.T) {
	srv, _, _ := setupTestServer(t)
	resp := postJSON(t, srv.URL+"/api/games/99999/ai/undo", nil)
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", resp.StatusCode)
	}
}

// TestAIHandlers_Resign_UnknownGame maps to 404.
func TestAIHandlers_Resign_UnknownGame(t *testing.T) {
	srv, _, _ := setupTestServer(t)
	resp := postJSON(t, srv.URL+"/api/games/99999/ai/resign", nil)
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", resp.StatusCode)
	}
}

// TestAIHandlers_Resign_Idempotent: a second Resign returns the same
// winner and a 200.
func TestAIHandlers_Resign_Idempotent(t *testing.T) {
	srv, queries, _ := setupTestServer(t)
	ctx := context.Background()

	startResp := postJSON(t, srv.URL+"/api/games/ai", map[string]any{
		"name": "twice", "humanColor": "black", "difficulty": "beginner",
	})
	if startResp.StatusCode != http.StatusCreated {
		t.Fatalf("start status = %d", startResp.StatusCode)
	}
	var start struct {
		Game db.Game `json:"game"`
	}
	readJSON(t, startResp, &start)

	first := postJSON(t, srv.URL+fmt.Sprintf("/api/games/%d/ai/resign", start.Game.ID), nil)
	if first.StatusCode != http.StatusOK {
		t.Fatalf("first resign status = %d", first.StatusCode)
	}
	var firstBody struct{ Winner string }
	readJSON(t, first, &firstBody)

	second := postJSON(t, srv.URL+fmt.Sprintf("/api/games/%d/ai/resign", start.Game.ID), nil)
	if second.StatusCode != http.StatusOK {
		t.Fatalf("second resign status = %d", second.StatusCode)
	}
	var secondBody struct{ Winner string }
	readJSON(t, second, &secondBody)
	if firstBody.Winner != secondBody.Winner {
		t.Fatalf("winner drifted: %q -> %q", firstBody.Winner, secondBody.Winner)
	}

	row, err := queries.GetGame(ctx, start.Game.ID)
	if err != nil {
		t.Fatalf("get game: %v", err)
	}
	if row.Winner != firstBody.Winner {
		t.Fatalf("db winner = %q, want %q", row.Winner, firstBody.Winner)
	}
}

// TestAIHandlers_NonAIGame_AIEndpoints: endpoints scoped to AI games
// reject a plain recording with 409.
func TestAIHandlers_NonAIGame_AIEndpoints(t *testing.T) {
	srv, queries, _ := setupTestServer(t)
	plain, err := queries.CreateGame(context.Background(), "plain")
	if err != nil {
		t.Fatalf("CreateGame: %v", err)
	}
	base := fmt.Sprintf("%s/api/games/%d", srv.URL, plain.ID)
	cases := []struct {
		url  string
		body any
	}{
		{base + "/ai/move", map[string]any{"row": 7, "col": 7, "color": "black"}},
		{base + "/ai/undo", nil},
		{base + "/ai/resign", nil},
	}
	for _, c := range cases {
		resp := postJSON(t, c.url, c.body)
		if resp.StatusCode != http.StatusConflict {
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			t.Fatalf("%s: status = %d, want 409, body = %s", c.url, resp.StatusCode, body)
		}
		_ = resp.Body.Close()
	}
}

// TestAIHandlers_PlayMove_AfterResign: after resign, further moves
// should 409 (game already over).
func TestAIHandlers_PlayMove_AfterResign(t *testing.T) {
	srv, _, _ := setupTestServer(t)
	startResp := postJSON(t, srv.URL+"/api/games/ai", map[string]any{
		"name": "after-resign", "humanColor": "black", "difficulty": "beginner",
	})
	if startResp.StatusCode != http.StatusCreated {
		t.Fatalf("start status = %d", startResp.StatusCode)
	}
	var start struct {
		Game db.Game `json:"game"`
	}
	readJSON(t, startResp, &start)

	resign := postJSON(t, srv.URL+fmt.Sprintf("/api/games/%d/ai/resign", start.Game.ID), nil)
	if resign.StatusCode != http.StatusOK {
		t.Fatalf("resign status = %d", resign.StatusCode)
	}
	_ = resign.Body.Close()

	move := postJSON(t, srv.URL+fmt.Sprintf("/api/games/%d/ai/move", start.Game.ID), map[string]any{
		"row": 7, "col": 7, "color": "black",
	})
	defer func() { _ = move.Body.Close() }()
	if move.StatusCode != http.StatusConflict {
		body, _ := io.ReadAll(move.Body)
		t.Fatalf("status = %d, want 409, body = %s", move.StatusCode, body)
	}
}

// TestAIHandlers_PlayMove_BadColor: invalid color field rejected 400.
func TestAIHandlers_PlayMove_BadColor(t *testing.T) {
	srv, _, _ := setupTestServer(t)
	startResp := postJSON(t, srv.URL+"/api/games/ai", map[string]any{
		"name": "bc", "humanColor": "black", "difficulty": "beginner",
	})
	if startResp.StatusCode != http.StatusCreated {
		t.Fatalf("start status = %d", startResp.StatusCode)
	}
	var start struct {
		Game db.Game `json:"game"`
	}
	readJSON(t, startResp, &start)

	resp := postJSON(t, srv.URL+fmt.Sprintf("/api/games/%d/ai/move", start.Game.ID), map[string]any{
		"row": 7, "col": 7, "color": "chartreuse",
	})
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusBadRequest {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("status = %d, want 400, body = %s", resp.StatusCode, body)
	}
}
