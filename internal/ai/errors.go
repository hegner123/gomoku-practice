package ai

import (
	"errors"
	"fmt"
)

var (
	ErrGameNotFound  = errors.New("ai: game not found")
	ErrNotAIGame     = errors.New("ai: game is not an AI game")
	ErrGameOver      = errors.New("ai: game already has a winner")
	ErrNotHumanTurn  = errors.New("ai: not the human's turn")
	ErrInvalidInput  = errors.New("ai: invalid input")
	ErrIllegalMove   = errors.New("ai: illegal move")
	ErrEngineTimeout = errors.New("ai: engine think deadline exceeded")
)

func errInvalidRules(r string) error {
	return fmt.Errorf("%w: unknown rules %q", ErrInvalidInput, r)
}

func errInvalidMoveColor(n int64, c string) error {
	return fmt.Errorf("%w: move %d has invalid color %q", ErrInvalidInput, n, c)
}

func errRehydrate(n int64, err error) error {
	return fmt.Errorf("rehydrate move %d: %w", n, err)
}
