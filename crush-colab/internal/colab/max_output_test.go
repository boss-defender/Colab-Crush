package colab

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestFillDefaultsRaisesTheOutputBudget pins the fix for reasoning-heavy turns
// that used to finish at FinishReasonLength: a model that reports only a
// context window must be given room for a long chain of thought plus an
// answer, not the old hard 8192 cap.
func TestFillDefaultsRaisesTheOutputBudget(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		cw   int
		want int
	}{
		{"96k window gets 24k", 98304, 24576},
		{"200k window is capped at 32k", 200_000, 32768},
		{"32k window gets 8k", 32768, 8192},
		{"8k window gets a quarter", 8192, 2048},
		{"tiny window keeps a floor", 2048, 1024},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ep := Endpoint{}
			ep.ContextWindow = tt.cw
			fillDefaults(&ep)
			require.Equal(t, tt.want, ep.MaxOutput)
		})
	}
}

// TestFillDefaultsKeepsAnExplicitBudget: an explicit overrides wins, so a
// server that reported its own max_output is not overruled.
func TestFillDefaultsKeepsAnExplicitBudget(t *testing.T) {
	t.Parallel()

	ep := Endpoint{}
	ep.ContextWindow = 98304
	ep.MaxOutput = 4096
	fillDefaults(&ep)
	require.Equal(t, 4096, ep.MaxOutput)
}
