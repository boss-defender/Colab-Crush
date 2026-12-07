package colab

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"charm.land/catwalk/v3/pkg/catwalk"

	"github.com/charmbracelet/crush/internal/config"
)

// ProviderType is the crush provider type for a Colab tunnel. Registering an
// enricher under this name makes the type legal in config, lets the schema
// generator see it, and routes the provider to the OpenAI-compatible client.
const ProviderType = "colab"

// ProviderPrefix is the provider ID prefix; slot N becomes "colabN".
const ProviderPrefix = "colab"

// EffortOff is the pseudo-tier that turns thinking off. llama.cpp templates
// accept "off" next to the real tiers, so it rides in the same field.
const EffortOff = "off"

// ProviderID returns the crush provider ID for a slot.
func ProviderID(slot int) string { return fmt.Sprintf("%s%d", ProviderPrefix, slot) }

// SlotFromProviderID recovers the slot from a provider ID, or 0 if the ID is
// not one of ours.
func SlotFromProviderID(id string) int {
	rest, ok := strings.CutPrefix(id, ProviderPrefix)
	if !ok {
		return 0
	}
	n := 0
	for _, r := range rest {
		if r < '0' || r > '9' {
			return 0
		}
		n = n*10 + int(r-'0')
	}
	if n < 1 || n > MaxServers {
		return 0
	}
	return n
}

// IsColabProvider reports whether a provider ID names a Colab tunnel.
func IsColabProvider(id string) bool { return SlotFromProviderID(id) > 0 }

// Injection is the result of merging the servers file into a config.
type Injection struct {
	Endpoints []Endpoint
	BySlot    map[int]Endpoint
	// Added lists the provider IDs that were (re)registered.
	Added []string
	// AutoSelected is the provider/model chosen when the config had no model.
	AutoSelected string
	// Selection is a model the caller must apply through its config store:
	// set when the config's Colab choice was removed, or when a Colab model
	// should be auto-selected but Inject was told not to write the published
	// Config itself (see Inject's writeSelections).
	Selection *config.SelectedModel
}

// Reachable returns the endpoints that answered a probe.
func (in Injection) Reachable() []Endpoint {
	out := make([]Endpoint, 0, len(in.Endpoints))
	for _, ep := range in.Endpoints {
		if ep.Reachable {
			out = append(out, ep)
		}
	}
	return out
}

// EndpointFor returns the endpoint behind a provider ID.
func (in Injection) EndpointFor(providerID string) (Endpoint, bool) {
	slot := SlotFromProviderID(providerID)
	if slot == 0 {
		return Endpoint{}, false
	}
	ep, ok := in.BySlot[slot]
	return ep, ok
}

// Inject probes every configured Colab server and registers the results as
// providers in cfg. It returns what it found so callers can show it, and it
// never fails: a tunnel that is down is registered as an unreachable endpoint
// so the user can still see it in the picker and retry.
//
// cfg may be nil (some call paths only want the probe results).
//
// writeSelections says whether Inject may write cfgs's model selections. It
// may during config load, where the Config under construction is not published
// yet. It must not when Inject runs off the UI thread (a refresh, /connect),
// because a published Config is treated as immutable by every reader: there the
// chosen selection is returned in Injection.Selection for the caller to apply
// through the config store.
func Inject(ctx context.Context, cfg *config.Config, p *Prober, file *File, force, writeSelections bool) (Injection, error) {
	out := Injection{BySlot: map[int]Endpoint{}}
	if file == nil {
		var err error
		if file, err = Load(); err != nil {
			return out, err
		}
	}
	// Disabled blocks (COLAB_AGENT_DISABLED=1) and malformed URLs are not
	// probed or registered: "disabled" means the user does not want the
	// server used, not that it should still appear in every picker.
	servers := file.Active()
	if len(servers) == 0 {
		// No servers at all: drop anything registered before, so removing the
		// last one removes it from the pickers too.
		if cfg != nil {
			for slot := 1; slot <= MaxServers; slot++ {
				cfg.Providers.Del(ProviderID(slot))
			}
			autoSelect(cfg, &out, writeSelections)
		}
		return out, nil
	}

	ctx, cancel := context.WithTimeout(ctx, probeTimeoutNet*3)
	defer cancel()

	out.Endpoints = p.ProbeAll(ctx, servers, force)
	for _, ep := range out.Endpoints {
		out.BySlot[ep.Slot] = ep
	}
	if cfg == nil {
		return out, nil
	}

	for _, ep := range out.Endpoints {
		pc := ProviderConfig(ep)
		cfg.Providers.Set(pc.ID, pc)
		out.Added = append(out.Added, pc.ID)
	}
	// A server removed from the file must disappear from the pickers too: its
	// provider entry would otherwise linger and a session pinned to it would
	// keep failing to resolve its model.
	for slot := 1; slot <= MaxServers; slot++ {
		if _, live := out.BySlot[slot]; live {
			continue
		}
		cfg.Providers.Del(ProviderID(slot))
	}

	out.AutoSelected = autoSelect(cfg, &out, writeSelections)
	return out, nil
}

// ProviderConfig builds the crush provider declaration for one endpoint.
func ProviderConfig(ep Endpoint) config.ProviderConfig {
	model := ModelFor(ep)
	id := ProviderID(ep.Slot)

	extraBody := map[string]any{}
	// llama.cpp keeps the conversation's KV cache between requests when asked,
	// which is the difference between a snappy agentic loop and re-reading the
	// whole transcript on every tool call. Servers that do not know the field
	// ignore it.
	extraBody["cache_prompt"] = true

	return config.ProviderConfig{
		ID:        id,
		Name:      providerName(ep),
		Type:      catwalk.Type(ProviderType),
		BaseURL:   ep.BaseURL(),
		APIKey:    ep.Key,
		FlatRate:  true,
		ExtraBody: extraBody,
		Models:    []catwalk.Model{model},
		// A Colab model has no idea it is not talking to a person in a chat
		// box, and will happily claim to be whatever the last line of its
		// training data suggested. Naming it up front is the cheapest fix,
		// and it also tells the model that its tools are real.
		SystemPromptPrefix: identityPrefix(ep, model),
	}
}

func providerName(ep Endpoint) string {
	label := ep.Label()
	if label == "" {
		label = fmt.Sprintf("server %d", ep.Slot)
	}
	if runes := []rune(label); len(runes) > 42 {
		label = string(runes[:39]) + "…"
	}
	status := ""
	if !ep.Reachable {
		status = " (offline)"
	}
	return fmt.Sprintf("Colab %d · %s%s", ep.Slot, label, status)
}

// ModelFor turns an endpoint into the catwalk model crush reasons about.
func ModelFor(ep Endpoint) catwalk.Model {
	levels := ep.EffortLevels
	thinking := catwalk.ThinkingNever
	if ep.ThinkingOff && !slices.Contains(levels, EffortOff) {
		levels = append(append([]string(nil), levels...), EffortOff)
	}
	if len(levels) > 0 || ep.ThinkingOff {
		thinking = catwalk.ThinkingToggleable
	}
	if thinking == catwalk.ThinkingNever && len(levels) > 0 {
		thinking = catwalk.ThinkingToggleable
	}

	id := ep.ModelID
	if id == "" {
		id = "colab-model"
	}
	model := catwalk.Model{
		ID:               id,
		Name:             displayName(ep),
		ContextWindow:    int64(ep.ContextWindow),
		DefaultMaxTokens: int64(ep.MaxOutput),
		Reasoning: catwalk.Reasoning{
			Thinking:     thinking,
			EffortLevels: catwalk.NewEffortLevels(levels...),
		},
		Capabilities: catwalk.Capabilities{},
	}
	if ep.DefaultEffort != "" {
		model.Reasoning.DefaultEffortLevel = ep.DefaultEffort
	} else if len(levels) > 0 {
		model.Reasoning.DefaultEffortLevel = levels[len(levels)-1]
	}
	if ep.Vision {
		model.Capabilities.Vision = true
		model.MaxAttachments = 4
	}
	return model
}

func displayName(ep Endpoint) string {
	if ep.Name != "" {
		return ep.Name
	}
	return ep.ModelID
}

// identityPrefix is prepended to the system prompt of every Colab model.
func identityPrefix(ep Endpoint, model catwalk.Model) string {
	name := model.ID
	if model.Name != "" {
		name = model.Name
	}
	var b strings.Builder
	fmt.Fprintf(&b, "You are %s, a large language model served from a Google Colab GPU over a Cloudflare tunnel by a program called crush-colab.\n", name)
	b.WriteString("Reply in your own voice and never claim to be a different model or a different vendor's assistant")
	if ep.BuildInfo != "" {
		fmt.Fprintf(&b, " (runtime: %s)", ep.BuildInfo)
	}
	b.WriteString(".\n")
	b.WriteString("The tools you are given run on the user's own machine, not in the Colab runtime: when you call a shell, file, or web tool it executes locally for the user.\n")
	return b.String()
}

// pickModel chooses a Colab endpoint to point a selection at, preferring one
// that answered.
func pickModel(in Injection) (config.SelectedModel, bool) {
	eps := in.Reachable()
	if len(eps) == 0 {
		eps = in.Endpoints
	}
	for _, ep := range eps {
		if ep.ModelID == "" {
			continue
		}
		return config.SelectedModel{Provider: ProviderID(ep.Slot), Model: ep.ModelID}, true
	}
	return config.SelectedModel{}, false
}

// autoSelect picks a model when the config has none, so a fresh crush-colab with
// one working tunnel starts working immediately instead of opening the
// first-run picker. It prefers a reachable endpoint, and never overrides a
// choice the user already made — except when that choice was a Colab server
// that has just been removed, which would otherwise leave the session pinned
// to a provider that no longer exists.
//
// When write is false the caller owns the write: the decision is returned in
// in.Selection instead of being applied to the published Config.
func autoSelect(cfg *config.Config, in *Injection, write bool) string {
	if cfg == nil {
		return ""
	}
	replacement, haveReplacement := pickModel(*in)

	// Colab selections that point at a server which is no longer in the file.
	var stale []config.SelectedModelType
	for _, kind := range []config.SelectedModelType{config.SelectedModelTypeLarge, config.SelectedModelTypeSmall} {
		sel, ok := cfg.Models[kind]
		if !ok || !IsColabProvider(sel.Provider) {
			continue
		}
		if _, live := in.BySlot[SlotFromProviderID(sel.Provider)]; !live {
			stale = append(stale, kind)
		}
	}
	hasLarge := false
	if sel, ok := cfg.Models[config.SelectedModelTypeLarge]; ok && sel.Provider != "" && sel.Model != "" {
		hasLarge = true
	}
	if len(stale) == 0 && hasLarge {
		return ""
	}
	if !haveReplacement {
		if write {
			for _, kind := range stale {
				delete(cfg.Models, kind)
			}
		}
		return ""
	}

	in.Selection = &replacement
	if !write {
		return ""
	}
	for _, kind := range stale {
		cfg.Models[kind] = replacement
	}
	if !hasLarge {
		cfg.Models[config.SelectedModelTypeLarge] = replacement
		cfg.Models[config.SelectedModelTypeSmall] = replacement
	}
	return replacement.Provider + "/" + replacement.Model
}

// SubagentConcurrency is how many requests may be in flight at once against a
// provider, or 0 when the provider is not a Colab tunnel and we have no
// opinion.
//
// A Colab notebook runs llama-server with a fixed number of slots (one, in
// every notebook seen so far). Sending five subagents at a single-slot server
// does not make anything faster: the requests queue, and each one that waits
// behind another pays for prompt re-evaluation on a T4. Knowing the slot count
// lets the agent fan out exactly as wide as the server can serve.
func SubagentConcurrency(providerID string) int {
	slot := SlotFromProviderID(providerID)
	if slot == 0 {
		return 0
	}
	if in, ok := Last(); ok {
		if ep, found := in.BySlot[slot]; found {
			return clampSlots(ep.Slots)
		}
	}
	// No probe result yet: assume the common case for a Colab notebook rather
	// than letting a burst of subagents hit a server we know nothing about.
	return 1
}

func clampSlots(slots int) int {
	switch {
	case slots <= 0:
		return 1
	case slots > 5:
		// Crush runs parallel tool calls five at a time at most; matching that
		// ceiling keeps this from being the only limit.
		return 5
	default:
		return slots
	}
}
