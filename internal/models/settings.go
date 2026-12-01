package models

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

var ErrInvalidBudget = errors.New("budget must be a single line of at most 100 characters")

// An empty budget means the organizer has not configured it yet.
type GameSettings struct {
	Budget string `json:"budget,omitempty"`
}

func (s GameSettings) Validate() error {
	if utf8.RuneCountInString(s.Budget) > 100 || strings.TrimSpace(s.Budget) != s.Budget ||
		strings.IndexFunc(s.Budget, unicode.IsControl) >= 0 {
		return ErrInvalidBudget
	}
	return nil
}
