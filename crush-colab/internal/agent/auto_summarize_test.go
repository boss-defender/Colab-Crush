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
		// The default trigger is 85%, so a normal window leaves 15%.
		{"colab 96k window", 98304, 14745},
		{"200k window", 200_000, 30_000},
		// Small windows cannot spare 15% and still summarize: a quarter is
		// the most that can be held back.
		{"8k window floors at a quarter", 8192, 2048},
		{"4k window", 4096, 1024},
		// Never negative, never more than the window.
		{"unknown window", 0, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			a := &sessionAgent{}
			require.Equal(t, tt.want, a.autoSummarizeBuffer(tt.cw))
		})
	}
}

func TestAutoSummarizeBufferConfiguredThreshold(t *testing.T) {
	t.Parallel()
	tests := []struct {
		threshold int
		cw        int64
		want      int64
	}{
		{70, 200_000, 60_000},
		{90, 100_000, 10_000},
		{85, 98304, 14745},
		{99, 4_096, 40},
	}
	for _, tt := range tests {
		a := &sessionAgent{autoSummarizeThreshold: tt.threshold}
		require.Equal(t, tt.want, a.autoSummarizeBuffer(tt.cw), "threshold %d%% of %d", tt.threshold, tt.cw)
	}
}

func TestAutoSummarizeBufferIsAlwaysLessThanTheWindow(t *testing.T) {
	t.Parallel()
	for cw := int64(1); cw <= 1_000_000; cw += 997 {
		buffer := (&sessionAgent{}).autoSummarizeBuffer(cw)
		require.Less(t, buffer, cw, "window %d would compact on the first turn", cw)
	}
	for _, threshold := range []int{1, 50, 85, 99} {
		for cw := int64(1); cw <= 100_000; cw += 997 {
			buffer := (&sessionAgent{autoSummarizeThreshold: threshold}).autoSummarizeBuffer(cw)
			require.Less(t, buffer, cw, "threshold %d%% on window %d would compact on the first turn", threshold, cw)
		}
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
