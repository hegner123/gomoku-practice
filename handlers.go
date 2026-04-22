package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"gomoku-practice/internal/db"
)

const (
	boardSize     = 15
	maxStones     = boardSize * boardSize
	maxNameLen    = 255
	maxBodyBytes  = 128 * 1024
	dbOpTimeout   = 5 * time.Second
	validColorBlk = "black"
	validColorWht = "white"
)

type stoneJSON struct {
	Row   int    `json:"row"`
	Col   int    `json:"col"`
	Color string `json:"color"`
}

type createShapeRequest struct {
	Name   string      `json:"name"`
	Stones []stoneJSON `json:"stones"`
}

type shapeDetailResponse struct {
	ID        int64       `json:"id"`
	Name      string      `json:"name"`
	Stones    []stoneJSON `json:"stones"`
	CreatedAt string      `json:"created_at"`
	UpdatedAt string      `json:"updated_at"`
}

func registerShapeRoutes(mux *http.ServeMux, queries *db.Queries) {
	mux.Handle("POST /api/shapes", handleCreateShape(queries))
	mux.Handle("GET /api/shapes", handleListShapes(queries))
	mux.Handle("GET /api/shapes/{id}", handleGetShape(queries))
	mux.Handle("DELETE /api/shapes/{id}", handleDeleteShape(queries))
}

func registerGameRoutes(mux *http.ServeMux, queries *db.Queries) {
	mux.Handle("POST /api/games", handleCreateGame(queries))
	mux.Handle("GET /api/games", handleListGames(queries))
	mux.Handle("GET /api/games/{id}", handleGetGame(queries))
	mux.Handle("DELETE /api/games/{id}", handleDeleteGame(queries))
	mux.Handle("POST /api/games/{id}/moves", handleAppendMove(queries))
	mux.Handle("DELETE /api/games/{id}/moves/last", handleDeleteLastMove(queries))
}

type gameDetailResponse struct {
	db.Game
	Moves []db.Move `json:"moves"`
}

func handleListGames(queries *db.Queries) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), dbOpTimeout)
		defer cancel()
		rows, err := queries.ListGames(ctx)
		if err != nil {
			slog.Error("list games", "err", err)
			writeError(w, http.StatusInternalServerError, "could not list games")
			return
		}
		writeJSON(w, http.StatusOK, rows)
	}
}

func handleGetGame(queries *db.Queries) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := parseIDPath(r)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), dbOpTimeout)
		defer cancel()

		game, err := queries.GetGame(ctx, id)
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "game not found")
			return
		}
		if err != nil {
			slog.Error("get game", "err", err, "id", id)
			writeError(w, http.StatusInternalServerError, "could not load game")
			return
		}

		moves, err := queries.ListMovesByGame(ctx, id)
		if err != nil {
			slog.Error("list moves", "err", err, "game_id", id)
			writeError(w, http.StatusInternalServerError, "could not load moves")
			return
		}
		writeJSON(w, http.StatusOK, gameDetailResponse{Game: game, Moves: moves})
	}
}

func handleDeleteGame(queries *db.Queries) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := parseIDPath(r)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), dbOpTimeout)
		defer cancel()
		count, err := queries.DeleteGame(ctx, id)
		if err != nil {
			slog.Error("delete game", "err", err, "id", id)
			writeError(w, http.StatusInternalServerError, "could not delete game")
			return
		}
		if count == 0 {
			writeError(w, http.StatusNotFound, "game not found")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

type createGameRequest struct {
	Name string `json:"name"`
}

type appendMoveRequest struct {
	Row   int    `json:"row"`
	Col   int    `json:"col"`
	Color string `json:"color"`
}

func handleCreateGame(queries *db.Queries) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req createGameRequest
		if err := decodeJSONBody(w, r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
			return
		}
		if err := validateName(req.Name); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), dbOpTimeout)
		defer cancel()
		game, err := queries.CreateGame(ctx, strings.TrimSpace(req.Name))
		if err != nil {
			slog.Error("create game", "err", err)
			writeError(w, http.StatusInternalServerError, "could not create game")
			return
		}
		writeJSON(w, http.StatusCreated, game)
	}
}

func handleAppendMove(queries *db.Queries) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := parseIDPath(r)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		var req appendMoveRequest
		if err := decodeJSONBody(w, r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
			return
		}
		if req.Row < 0 || req.Row >= boardSize || req.Col < 0 || req.Col >= boardSize {
			writeError(w, http.StatusBadRequest, "position out of bounds")
			return
		}
		if req.Color != validColorBlk && req.Color != validColorWht {
			writeError(w, http.StatusBadRequest, "invalid color")
			return
		}

		ctx, cancel := context.WithTimeout(r.Context(), dbOpTimeout)
		defer cancel()

		existing, err := queries.GetGame(ctx, id)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				writeError(w, http.StatusNotFound, "game not found")
				return
			}
			slog.Error("get game", "err", err, "id", id)
			writeError(w, http.StatusInternalServerError, "could not verify game")
			return
		}
		if existing.AiEnabled == 1 {
			writeError(w, http.StatusConflict, "AI game: use /ai/move")
			return
		}

		move, err := queries.AppendMove(ctx, db.AppendMoveParams{
			GameID: id,
			Row:    int64(req.Row),
			Col:    int64(req.Col),
			Color:  req.Color,
		})
		if err != nil {
			slog.Error("append move", "err", err, "game_id", id)
			writeError(w, http.StatusInternalServerError, "could not append move")
			return
		}
		writeJSON(w, http.StatusCreated, move)
	}
}

func handleDeleteLastMove(queries *db.Queries) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := parseIDPath(r)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), dbOpTimeout)
		defer cancel()
		existing, err := queries.GetGame(ctx, id)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				writeError(w, http.StatusNotFound, "game not found")
				return
			}
			slog.Error("get game", "err", err, "id", id)
			writeError(w, http.StatusInternalServerError, "could not verify game")
			return
		}
		if existing.AiEnabled == 1 {
			writeError(w, http.StatusConflict, "AI game: use /ai/undo")
			return
		}
		count, err := queries.DeleteLastMove(ctx, id)
		if err != nil {
			slog.Error("delete last move", "err", err, "game_id", id)
			writeError(w, http.StatusInternalServerError, "could not undo")
			return
		}
		if count == 0 {
			writeError(w, http.StatusNotFound, "nothing to undo")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func validateName(name string) error {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return errors.New("name is required")
	}
	if len(trimmed) > maxNameLen {
		return fmt.Errorf("name too long (max %d)", maxNameLen)
	}
	return nil
}

func validateStones(stones []stoneJSON) error {
	if len(stones) == 0 {
		return errors.New("stones cannot be empty")
	}
	if len(stones) > maxStones {
		return fmt.Errorf("too many stones (max %d)", maxStones)
	}
	seen := make(map[[2]int]struct{}, len(stones))
	for i, s := range stones {
		if s.Row < 0 || s.Row >= boardSize || s.Col < 0 || s.Col >= boardSize {
			return fmt.Errorf("stone[%d]: (%d,%d) out of bounds", i, s.Row, s.Col)
		}
		if s.Color != validColorBlk && s.Color != validColorWht {
			return fmt.Errorf("stone[%d]: invalid color %q", i, s.Color)
		}
		key := [2]int{s.Row, s.Col}
		if _, dup := seen[key]; dup {
			return fmt.Errorf("stone[%d]: duplicate position (%d,%d)", i, s.Row, s.Col)
		}
		seen[key] = struct{}{}
	}
	return nil
}

func decodeJSONBody(w http.ResponseWriter, r *http.Request, target any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	return dec.Decode(target)
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		slog.Error("write json", "err", err)
	}
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func parseIDPath(r *http.Request) (int64, error) {
	raw := r.PathValue("id")
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid id %q", raw)
	}
	if id <= 0 {
		return 0, fmt.Errorf("id must be positive")
	}
	return id, nil
}

func handleCreateShape(queries *db.Queries) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req createShapeRequest
		if err := decodeJSONBody(w, r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
			return
		}
		if err := validateName(req.Name); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if err := validateStones(req.Stones); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}

		stonesBytes, err := json.Marshal(req.Stones)
		if err != nil {
			slog.Error("marshal stones", "err", err)
			writeError(w, http.StatusInternalServerError, "internal error")
			return
		}

		ctx, cancel := context.WithTimeout(r.Context(), dbOpTimeout)
		defer cancel()
		shape, err := queries.CreateShape(ctx, db.CreateShapeParams{
			Name:   strings.TrimSpace(req.Name),
			Stones: string(stonesBytes),
		})
		if err != nil {
			slog.Error("create shape", "err", err)
			writeError(w, http.StatusInternalServerError, "could not save shape")
			return
		}

		writeJSON(w, http.StatusCreated, shapeDetailResponse{
			ID:        shape.ID,
			Name:      shape.Name,
			Stones:    req.Stones,
			CreatedAt: shape.CreatedAt,
			UpdatedAt: shape.UpdatedAt,
		})
	}
}

func handleListShapes(queries *db.Queries) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), dbOpTimeout)
		defer cancel()
		rows, err := queries.ListShapes(ctx)
		if err != nil {
			slog.Error("list shapes", "err", err)
			writeError(w, http.StatusInternalServerError, "could not list shapes")
			return
		}
		writeJSON(w, http.StatusOK, rows)
	}
}

func handleGetShape(queries *db.Queries) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := parseIDPath(r)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}

		ctx, cancel := context.WithTimeout(r.Context(), dbOpTimeout)
		defer cancel()
		shape, err := queries.GetShape(ctx, id)
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "shape not found")
			return
		}
		if err != nil {
			slog.Error("get shape", "err", err, "id", id)
			writeError(w, http.StatusInternalServerError, "could not load shape")
			return
		}

		var stones []stoneJSON
		if err := json.Unmarshal([]byte(shape.Stones), &stones); err != nil {
			slog.Error("unmarshal stones", "err", err, "id", id)
			writeError(w, http.StatusInternalServerError, "corrupted shape data")
			return
		}

		writeJSON(w, http.StatusOK, shapeDetailResponse{
			ID:        shape.ID,
			Name:      shape.Name,
			Stones:    stones,
			CreatedAt: shape.CreatedAt,
			UpdatedAt: shape.UpdatedAt,
		})
	}
}

func handleDeleteShape(queries *db.Queries) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := parseIDPath(r)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}

		ctx, cancel := context.WithTimeout(r.Context(), dbOpTimeout)
		defer cancel()
		count, err := queries.DeleteShape(ctx, id)
		if err != nil {
			slog.Error("delete shape", "err", err, "id", id)
			writeError(w, http.StatusInternalServerError, "could not delete shape")
			return
		}
		if count == 0 {
			writeError(w, http.StatusNotFound, "shape not found")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
