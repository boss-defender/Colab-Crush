package config

import (
	"context"
	"log/slog"
	"sync"
)

// ProviderSource is a plugin that adds providers to a config after it has been
// loaded from disk. It exists for providers that are not declared in a config
// file at all: crush-colab's Google Colab tunnels, whose URLs change every time
// the user restarts their notebook and therefore cannot be written down once.
//
// A source runs on every [Load], after the on-disk providers are configured and
// before selected models are resolved, so the models it adds can be selected,
// listed and picked exactly like declared ones. Returning an error is fine and
// expected when the outside world is unreachable: the error is logged and the
// config stays usable.
type ProviderSource func(ctx context.Context, cfg *Config) error

var (
	providerSourcesMu sync.Mutex
	providerSources   []ProviderSource
)

// RegisterProviderSource adds a source, to be run by every later [Load].
// Registering the same function twice is ignored. Sources are appended, so a
// source registered by an import of the package that owns them still runs
// whatever else registers.
func RegisterProviderSource(src ProviderSource) {
	if src == nil {
		return
	}
	providerSourcesMu.Lock()
	defer providerSourcesMu.Unlock()
	providerSources = append(providerSources, src)
}

// ResetProviderSources drops every registered source. It exists for tests,
// which must not have a source reaching for the network mid-assertion.
func ResetProviderSources() {
	providerSourcesMu.Lock()
	defer providerSourcesMu.Unlock()
	providerSources = nil
}

// applyProviderSources runs every registered source. A failing source is
// logged and skipped: a Colab tunnel that is down must never stop crush from
// starting with the providers the user does have.
func applyProviderSources(ctx context.Context, cfg *Config) {
	providerSourcesMu.Lock()
	sources := make([]ProviderSource, len(providerSources))
	copy(sources, providerSources)
	providerSourcesMu.Unlock()

	for _, src := range sources {
		if err := src(ctx, cfg); err != nil {
			slog.Warn("Provider source failed", "error", err)
		}
	}
}
