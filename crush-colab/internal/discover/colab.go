package discover

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"

	"charm.land/catwalk/v3/pkg/catwalk"

	"github.com/charmbracelet/crush/internal/llamaprops"
)

func init() {
	RegisterEnricher("colab", &colabEnricher{})
}

// ColabProviderType is the provider type crush-colab gives a Google Colab
// tunnel. Registering an enricher under it does three things at once: the type
// becomes legal in a config file, discovery models get llama.cpp's metadata
// instead of bare ids, and the provider is routed to the OpenAI-compatible
// client.
const ColabProviderType = "colab"

// colabEnricher fills in what a Colab box is running from llama-server's own
// /props endpoint: the context window it was started with, whether it has a
// vision projector, and which reasoning effort tiers its chat template
// accepts. Without this, a discovered Colab model is just a name.
type colabEnricher struct{}

func (e *colabEnricher) EnrichModels(ctx context.Context, cfg Config, resolver Resolver, models []catwalk.Model) ([]catwalk.Model, error) {
	// /props lives at the server root, not under the OpenAI-compatible /v1
	// prefix that the base URL normally carries.
	props, err := propsOf(ctx, cfg, resolver)
	if err != nil {
		// Enrichment is best-effort: a server that will not talk about itself
		// still serves chat completions.
		return models, nil
	}

	levels := props.EffortLevels
	// The default tier is the strongest one the server accepts. It has to be
	// picked before "off" joins the list, or the default would be "off".
	defaultLevel := ""
	if len(levels) > 0 {
		defaultLevel = levels[len(levels)-1]
	}
	if props.ThinkingOff && !slices.Contains(levels, llamaprops.OffTier) {
		levels = append(append([]string(nil), levels...), llamaprops.OffTier)
	}

	for i := range models {
		if models[i].ContextWindow == 0 && props.ContextWindow > 0 {
			models[i].ContextWindow = int64(props.ContextWindow)
		}
		if models[i].DefaultMaxTokens == 0 && props.MaxOutput > 0 {
			models[i].DefaultMaxTokens = int64(props.MaxOutput)
		}
		if !models[i].Capabilities.Vision && props.Vision {
			models[i].Capabilities.Vision = true
			if models[i].MaxAttachments == 0 {
				models[i].MaxAttachments = 4
			}
		}
		if len(models[i].Reasoning.EffortLevels) == 0 && len(levels) > 0 {
			models[i].Reasoning.Thinking = catwalk.ThinkingToggleable
			models[i].Reasoning.EffortLevels = catwalk.NewEffortLevels(levels...)
			if defaultLevel != "" {
				models[i].Reasoning.DefaultEffortLevel = defaultLevel
			}
		} else if models[i].Reasoning.Thinking == "" && props.ThinkingOff {
			models[i].Reasoning.Thinking = catwalk.ThinkingToggleable
		}
		if models[i].Name == "" {
			models[i].Name = props.ModelName()
		}
	}
	return models, nil
}

// propsOf fetches and decodes /props and /v1/models for one endpoint.
func propsOf(ctx context.Context, cfg Config, resolver Resolver) (llamaprops.Props, error) {
	root := stripV1Suffix(cfg.BaseURL)

	var propsBody, modelsBody map[string]any
	if resp, err := doRequest(ctx, http.MethodGet, root, "/props", cfg.APIKey, cfg.ExtraHeaders, resolver, nil); err == nil {
		defer resp.Body.Close() //nolint:errcheck
		if resp.StatusCode == http.StatusOK {
			_ = json.NewDecoder(resp.Body).Decode(&propsBody)
		}
	}
	if resp, err := doRequest(ctx, http.MethodGet, root, "/v1/models", cfg.APIKey, cfg.ExtraHeaders, resolver, nil); err == nil {
		defer resp.Body.Close() //nolint:errcheck
		if resp.StatusCode == http.StatusOK {
			_ = json.NewDecoder(resp.Body).Decode(&modelsBody)
		}
	}
	if propsBody == nil && modelsBody == nil {
		return llamaprops.Props{}, llamaprops.ErrNotFound
	}
	return llamaprops.Decode(propsBody, modelsBody), nil
}
