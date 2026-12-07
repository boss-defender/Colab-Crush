package agent

import (
	"context"
	"errors"
	"testing"

	"charm.land/fantasy"
	"github.com/stretchr/testify/require"
)

func TestAutoSummarizeBuffer(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		cw   int64
		want int64
	}{
		// A 90% trigger for a normal window: 98,304 tokens leaves 9,830.
		{"colab 96k window", 98304, 9830},
		// 10% of a large window, unchanged by the floor.
		{"200k window", 200_000, 20_000},
		// Small windows cannot spare 10% and still summarize: a quarter is
		// the most that can be held back.
		{"8k window floors at a quarter", 8192, 2048},
		{"4k window", 4096, 1024},
		// Never negative, never more than the window.
		{"unknown window", 0, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tt.want, autoSummarizeBuffer(tt.cw))
		})
	}
}

func TestAutoSummarizeBufferIsAlwaysLessThanTheWindow(t *testing.T) {
	t.Parallel()
	for cw := int64(1); cw <= 1_000_000; cw += 997 {
		buffer := autoSummarizeBuffer(cw)
		require.Less(t, buffer, cw, "window %d would compact on the first turn", cw)
	}
}

func TestIsContextOverflowError(t *testing.T) {
	t.Parallel()

	overflow := []error{
		&fantasy.ProviderError{ContextTooLargeErr: true},
		&fantasy.ProviderError{
			Message:    "request (200000 tokens) exceeds the available context size (98304 tokens), try increasing it",
			StatusCode: 400,
		},
		&fantasy.ProviderError{
			Message:    "the input is too long for the model's context size",
			StatusCode: 400,
		},
		&fantasy.ProviderError{
			Message:    "This model's maximum context length is 98304 tokens",
			StatusCode: 400,
		},
		errors.New(`POST /v1/chat/completions: 400 {"error":{"message":"the prompt is too long"}}`),
	}
	for _, err := range overflow {
		require.True(t, isContextOverflowError(err), "should be a context overflow: %v", err)
	}

	notOverflow := []error{
		context.DeadlineExceeded,
		context.Canceled,
		errors.New("rate limit exceeded"),
		errors.New("connection refused"),
		&fantasy.ProviderError{Message: "The requested model is not supported.", StatusCode: 400},
	}
	for _, err := range notOverflow {
		require.False(t, isContextOverflowError(err), "should not be a context overflow: %v", err)
	}
}
