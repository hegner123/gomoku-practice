// Package ai glues the gomoku-engine library onto gomoku-practice: it
// owns a per-game engine cache, serializes Think calls per game, and
// persists moves through the existing sqlc-generated queries.
package ai

import (
	"fmt"
	"time"

	gomoku "github.com/hegner123/gomoku-engine"
)

const BoardSize = 15

type AIGameSpec struct {
	Name       string
	HumanColor string
	Difficulty string
	Rules      string
}

type Move struct {
	Row   int    `json:"row"`
	Col   int    `json:"col"`
	Color string `json:"color"`
}

type Analysis struct {
	Score int32  `json:"score"`
	Depth int8   `json:"depth"`
	PV    []Move `json:"pv"`
}

type budget struct {
	MaxTime  time.Duration
	MaxNodes int64
}

var budgets = map[string]budget{
	"beginner": {250 * time.Millisecond, 2_000},
	"casual":   {500 * time.Millisecond, 5_000},
	"medium":   {1 * time.Second, 20_000},
	"strong":   {3 * time.Second, 80_000},
	"master":   {6 * time.Second, 200_000},
}

var difficultyEnum = map[string]gomoku.Difficulty{
	"beginner": gomoku.DifficultyBeginner,
	"casual":   gomoku.DifficultyCasual,
	"medium":   gomoku.DifficultyMedium,
	"strong":   gomoku.DifficultyStrong,
	"master":   gomoku.DifficultyMaster,
}

var rulesEnum = map[string]gomoku.Rules{
	"freestyle": gomoku.RulesFreestyle,
	"standard":  gomoku.RulesStandard,
}

func validDifficulty(s string) bool {
	_, ok := difficultyEnum[s]
	return ok
}

func validRules(s string) bool {
	_, ok := rulesEnum[s]
	return ok
}

func validColor(s string) bool {
	return s == "black" || s == "white"
}

func stoneFor(color string) gomoku.Stone {
	if color == "black" {
		return gomoku.Black
	}
	return gomoku.White
}

func colorFor(s gomoku.Stone) string {
	if s == gomoku.Black {
		return "black"
	}
	return "white"
}

func opponent(color string) string {
	if color == "black" {
		return "white"
	}
	return "black"
}

func toCoord(row, col int) (gomoku.Coord, error) {
	if row < 0 || row >= BoardSize || col < 0 || col >= BoardSize {
		return gomoku.Coord{}, fmt.Errorf("out of bounds row=%d col=%d", row, col)
	}
	return gomoku.Coord{X: int8(col), Y: int8(row)}, nil
}

func fromCoord(c gomoku.Coord) (int, int, error) {
	r, col := int(c.Y), int(c.X)
	if r < 0 || r >= BoardSize || col < 0 || col >= BoardSize {
		return 0, 0, fmt.Errorf("engine coord out of bounds: %+v", c)
	}
	return r, col, nil
}

func terminalResult(s gomoku.Stone) string {
	if s == gomoku.Empty {
		return "draw"
	}
	return colorFor(s)
}
