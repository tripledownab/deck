package ui

import (
	"testing"

	"github.com/tripledownab/deck/internal/coord"
)

func TestReviewBadge(t *testing.T) {
	for want, b := range map[string]coord.Badge{
		"":                           {},
		"⚗ 1":                        {Running: 1}, // codex reports nothing until it ends
		"⚗ 1 · 1.5k":                 {Running: 1, Output: 1500},
		"⚗ $0.37":                    {Spent: 0.37},
		"⚗ 1.5k tok":                 {Unpriced: 1500},
		"⚗ 2 · 1.5k · $0.37 · 9 tok": {Running: 2, Output: 1500, Spent: 0.37, Unpriced: 9},
	} {
		if got := reviewBadge(b); got != want {
			t.Errorf("reviewBadge(%+v) = %q, want %q", b, got, want)
		}
	}
}
