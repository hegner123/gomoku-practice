package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"gomoku-practice/internal/ai"
	"gomoku-practice/internal/db"
)

// aiHandlerTimeout covers Master's 6s MaxTime (plus the adapter's own
// +1s grace) plus DB work. Resign needs to wait for an in-flight Think
// to unwind, so it uses the same cap.
const aiHandlerTimeout = 15 * time.Second

func registerAIRoutes(mux *http.ServeMux, adapter *ai.Adapter) {
	mux.Handle("POST /api/games/ai", handleStartAIGame(adapter))
	mux.Handle("POST /api/games/{id}/ai/move", handlePlayAIMove(adapter))
	mux.Handle("POST /api/games/{id}/ai/undo", handleUndoAIPair(adapter))
	mux.Handle("POST /api/games/{id}/ai/resign", handleResignAIGame(adapter))
}

type createAIGameRequest struct {
	Name       string `json:"name"`
	HumanColor string `json:"humanColor"`
	Difficulty string `json:"difficulty"`
}

type createAIGameResponse struct {
	Game        db.Game  `json:"game"`
	OpeningMove *ai.Move `json:"openingMove,omitempty"`
}

func handleStartAIGame(adapter *ai.Adapter) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req createAIGameRequest
		if err := decodeJSONBody(w, r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
			return
		}
		if err := validateName(req.Name); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		spec := ai.AIGameSpec{
			Name:       strings.TrimSpace(req.Name),
			HumanColor: req.HumanColor,
			Difficulty: req.Difficulty,
			Rules:      "freestyle",
		}
		ctx, cancel := context.WithTimeout(r.Context(), aiHandlerTimeout)
		defer cancel()
		game, opening, err := adapter.StartGame(ctx, spec)
		if err != nil {
			aiErrorResponse(w, "start ai game", err)
			return
		}
		writeJSON(w, http.StatusCreated, createAIGameResponse{Game: game, OpeningMove: opening})
	}
}

type playAIMoveRequest struct {
	Row   int    `json:"row"`
	Col   int    `json:"col"`
	Color string `json:"color"`
}

type aiMoveResponse struct {
	HumanMove  ai.Move      `json:"humanMove"`
	EngineMove *ai.Move     `json:"engineMove,omitempty"`
	Analysis   *ai.Analysis `json:"analysis,omitempty"`
	Winner     string       `json:"winner,omitempty"`
}

func handlePlayAIMove(adapter *ai.Adapter) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := parseIDPath(r)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		var req playAIMoveRequest
		if err := decodeJSONBody(w, r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
			return
		}
		if req.Color != validColorBlk && req.Color != validColorWht {
			writeError(w, http.StatusBadRequest, "invalid color")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), aiHandlerTimeout)
		defer cancel()
		res, err := adapter.PlayMove(ctx, id, ai.Move{Row: req.Row, Col: req.Col, Color: req.Color})
		if err != nil {
			aiErrorResponse(w, "play ai move", err)
			return
		}
		writeJSON(w, http.StatusOK, aiMoveResponse{
			HumanMove:  res.HumanMove,
			EngineMove: res.EngineMove,
			Analysis:   res.Analysis,
			Winner:     res.Winner,
		})
	}
}

type undoAIResponse struct {
	Removed int `json:"removed"`
}

func handleUndoAIPair(adapter *ai.Adapter) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := parseIDPath(r)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), dbOpTimeout)
		defer cancel()
		removed, err := adapter.UndoPair(ctx, id)
		if err != nil {
			aiErrorResponse(w, "undo ai pair", err)
			return
		}
		writeJSON(w, http.StatusOK, undoAIResponse{Removed: removed})
	}
}

type resignAIResponse struct {
	Winner string `json:"winner"`
}

func handleResignAIGame(adapter *ai.Adapter) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := parseIDPath(r)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), aiHandlerTimeout)
		defer cancel()
		winner, err := adapter.Resign(ctx, id)
		if err != nil {
			aiErrorResponse(w, "resign ai game", err)
			return
		}
		writeJSON(w, http.StatusOK, resignAIResponse{Winner: winner})
	}
}

func aiErrorResponse(w http.ResponseWriter, op string, err error) {
	switch {
	case errors.Is(err, ai.ErrGameNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, ai.ErrNotAIGame),
		errors.Is(err, ai.ErrGameOver),
		errors.Is(err, ai.ErrNotHumanTurn),
		errors.Is(err, ai.ErrIllegalMove):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, ai.ErrInvalidInput):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, ai.ErrEngineTimeout):
		writeError(w, http.StatusGatewayTimeout, err.Error())
	default:
		slog.Error(op, "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
	}
}
