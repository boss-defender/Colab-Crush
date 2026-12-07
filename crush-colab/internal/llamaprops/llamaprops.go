// Package llamaprops reads what a llama.cpp server (llama-server) says about
// itself: the context window it was started with, whether it has a vision
// projector, which reasoning effort tiers its chat template accepts, and the
// model alias the runtime was given.
//
// It exists because two very different callers need exactly the same
// knowledge: internal/colab, which probes Google Colab tunnels for the user,
// and internal/discover, which enriches models during provider auto-discovery.
// Keeping the parsing in one place is the only way the two cannot drift.
//
// llama-server's /props endpoint is the primary source. Its shape varies
// between builds, and the Colab notebooks add fields of their own
// (chat_template_caps, reasoning_effort_levels), so every lookup is tolerant:
// unknown shapes degrade to zero values rather than errors.
package llamaprops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
)

// Props is what one llama-server told us about itself.
type Props struct {
	// ModelID is the id the server answers to in the OpenAI API.
	ModelID string
	// ModelAlias is the --alias the runtime was started with, which is the
	// friendliest name to show (the Colab notebooks put the quant in it).
	ModelAlias string
	ModelPath  string
	BuildInfo  string

	ContextWindow int
	MaxOutput     int
	Vision        bool
	Tools         bool
	// Slots is how many requests the server can process at the same time
	// (llama-server's --parallel). A single-slot server answers one request at
	// a time, which is what decides whether fanning work out is worth it.
	Slots int

	// EffortLevels are the reasoning tiers the chat template accepts, in
	// ascending strength order.
	EffortLevels []string
	// RejectedEfforts are tiers the server says it refuses.
	RejectedEfforts []string
	// ThinkingOff reports whether thinking can be switched off entirely.
	ThinkingOff bool

	// Sources records which fields answered, for `--verbose` output and for
	// debugging a strange tunnel.
	Sources []string
}

// ModelName is the name to show a user: the alias when the runtime was given
// one, else the API model id, else the file name.
func (p Props) ModelName() string {
	switch {
	case strings.TrimSpace(p.ModelAlias) != "":
		return p.ModelAlias
	case strings.TrimSpace(p.ModelID) != "":
		return p.ModelID
	default:
		return modelFromPath(p.ModelPath)
	}
}

// OffTier is the pseudo-tier that turns thinking off.
const OffTier = "off"

// KnownEfforts is the tier vocabulary llama.cpp chat templates use, in
// ascending order. Order matters when scanning a template: it decides which
// tier we report as the default.
var KnownEfforts = []string{"minimal", "low", "medium", "high", "xhigh", "max"}

// Decode merges a /props body with an optional /v1/models body. Either may be
// nil; a nil or unrecognised body contributes nothing.
func Decode(props, models map[string]any) Props {
	var p Props
	p.fromProps(props)
	p.fromModels(models)
	p.finish()
	return p
}

func (p *Props) fromProps(props map[string]any) {
	if props == nil {
		return
	}
	p.Sources = append(p.Sources, "props")

	if v := firstInt(props, "n_ctx", "n_ctx_train", "context_length", "max_context_length", "context_window"); v > 0 {
		p.ContextWindow = v
	}
	if gen, ok := props["default_generation_settings"].(map[string]any); ok {
		if v := firstInt(gen, "n_ctx", "n_ctx_train"); v > 0 && p.ContextWindow == 0 {
			p.ContextWindow = v
		}
		if v := firstInt(gen, "n_predict", "max_tokens"); v > 0 {
			p.MaxOutput = v
		}
	}
	if v := firstInt(props, "n_predict", "max_tokens", "default_max_tokens"); v > 0 && p.MaxOutput == 0 {
		p.MaxOutput = v
	}

	p.Slots = firstInt(props, "total_slots", "n_slots", "parallel", "slots")
	p.ModelPath = firstString(props, "model_path")
	p.BuildInfo = firstString(props, "build_info")
	p.ModelAlias = firstString(props, "model_alias", "model", "model_name", "alias")
	p.ModelID = firstString(props, "model_id", "id")

	// Vision: an explicit modality block, then anything that looks like a
	// projector attachment.
	if mods, ok := props["modalities"].(map[string]any); ok {
		if b, ok := mods["vision"].(bool); ok && b {
			p.Vision = true
			p.Sources = append(p.Sources, "props.modalities")
		}
	}
	for _, key := range []string{"mmproj", "mmproj_path", "clip_model_path", "vision"} {
		switch v := props[key].(type) {
		case bool:
			p.Vision = p.Vision || v
		case string:
			p.Vision = p.Vision || strings.TrimSpace(v) != ""
		}
	}

	// The Colab notebooks publish reasoning metadata in a chat_template_caps
	// block; plain llama-server builds put some of it at the top level.
	caps, _ := props["chat_template_caps"].(map[string]any)
	for _, src := range []map[string]any{caps, props} {
		if src == nil {
			continue
		}
		p.RejectedEfforts = dedupe(p.RejectedEfforts, stringList(src["reasoning_effort_rejected"])...)
		if levels := stringList(src["reasoning_effort_levels"]); len(levels) > 0 {
			p.EffortLevels = dedupe(p.EffortLevels, levels...)
			p.Sources = append(p.Sources, "props.reasoning_effort_levels")
			break
		}
	}
	for _, key := range []string{"effort_levels", "reasoning_levels", "thinking_levels", "efforts", "reasoning_efforts"} {
		for _, src := range []map[string]any{caps, props} {
			if src == nil {
				continue
			}
			if levels := stringList(src[key]); len(levels) > 0 {
				p.EffortLevels = dedupe(p.EffortLevels, levels...)
				p.Sources = append(p.Sources, "props."+key)
				break
			}
		}
	}
	for _, src := range []map[string]any{caps, props} {
		if src == nil {
			continue
		}
		if b, ok := src["supports_reasoning_effort"].(bool); ok && !b {
			p.EffortLevels = nil
			p.Sources = append(p.Sources, "props.supports_reasoning_effort=false")
			break
		}
	}
	for _, src := range []map[string]any{caps, props} {
		if src == nil {
			continue
		}
		for _, key := range []string{"supports_tools", "supports_tool_calls"} {
			if b, ok := src[key].(bool); ok && b {
				p.Tools = true
				p.Sources = append(p.Sources, "props."+key)
			}
		}
	}

	// The chat template is the ground truth for what the server honours.
	if tmpl := firstString(props, "chat_template"); tmpl != "" {
		lower := strings.ToLower(tmpl)
		if strings.Contains(lower, "enable_thinking") {
			p.ThinkingOff = true
			p.Sources = append(p.Sources, "chat_template.enable_thinking")
		}
		if strings.Contains(lower, "reasoning_effort") {
			if levels := LevelsFromTemplate(tmpl); len(levels) > 0 && len(p.EffortLevels) == 0 {
				p.EffortLevels = levels
				p.Sources = append(p.Sources, "chat_template (scanned)")
			}
			if OffInTemplate(tmpl) {
				p.ThinkingOff = true
			}
		}
		if strings.Contains(lower, "tool_call") || strings.Contains(lower, "<tools>") {
			p.Tools = true
			p.Sources = append(p.Sources, "chat_template.tools")
		}
	}

	// Drop tiers the server says it refuses, and "off" when it is refused too.
	if len(p.RejectedEfforts) > 0 {
		var kept []string
		for _, l := range p.EffortLevels {
			if !slices.Contains(p.RejectedEfforts, l) {
				kept = append(kept, l)
			}
		}
		p.EffortLevels = kept
		if slices.Contains(p.RejectedEfforts, OffTier) {
			p.ThinkingOff = false
		}
	}
}

func (p *Props) fromModels(models map[string]any) {
	if models == nil {
		return
	}
	data, _ := models["data"].([]any)
	if len(data) == 0 {
		// llama-server answers /v1/models with {"models": [...]} rather than
		// the OpenAI {"data": [...]}; some builds include both. Read either.
		data, _ = models["models"].([]any)
	}
	if len(data) == 0 {
		if p.ModelID == "" {
			p.ModelID = firstString(models, "id", "model")
		}
		return
	}
	first, _ := data[0].(map[string]any)
	if first == nil {
		return
	}
	if id := firstString(first, "id", "name", "model"); id != "" && p.ModelID == "" {
		p.ModelID = id
		p.Sources = append(p.Sources, "v1/models")
	}
	meta, _ := first["meta"].(map[string]any)
	if meta != nil {
		if v := firstInt(meta, "n_ctx", "n_ctx_train"); v > 0 && p.ContextWindow == 0 {
			p.ContextWindow = v
		}
		if b, ok := meta["vision"].(bool); ok && b {
			p.Vision = true
		}
		for _, m := range anyList(meta["modalities"]) {
			if hasVisionWord(m) {
				p.Vision = true
			}
		}
	}
	// Newer llama-server builds describe the model's input modalities in an
	// architecture block, and list "multimodal" among its capabilities.
	if arch, ok := first["architecture"].(map[string]any); ok {
		for _, m := range anyList(arch["input_modalities"]) {
			if hasVisionWord(m) {
				p.Vision = true
			}
		}
	}
	if caps, ok := first["capabilities"].(map[string]any); ok {
		if b, ok := caps["vision"].(bool); ok && b {
			p.Vision = true
		}
	}
	for _, c := range anyList(first["capabilities"]) {
		if s, ok := c.(string); ok && strings.Contains(strings.ToLower(s), "multimodal") {
			p.Vision = true
		}
	}
	// The listing's name field is the alias the server was started with.
	if p.ModelAlias == "" {
		p.ModelAlias = firstString(first, "name")
	}
}

// hasVisionWord reports whether a modality entry means "accepts images".
func hasVisionWord(v any) bool {
	s, ok := v.(string)
	if !ok {
		return false
	}
	s = strings.ToLower(s)
	return strings.Contains(s, "vision") || strings.Contains(s, "image")
}

// finish fills gaps once every source has had a turn.
func (p *Props) finish() {
	if p.ModelAlias == "" && p.ModelPath != "" {
		p.ModelAlias = modelFromPath(p.ModelPath)
	}
	if p.ModelID == "" {
		p.ModelID = p.ModelAlias
	}
	if p.EffortLevels == nil && p.ThinkingOff {
		// The template can turn thinking off but named no tiers: offer the
		// middle set so /effort is not empty.
		p.EffortLevels = DefaultEfforts()
		p.Sources = append(p.Sources, "default tiers")
	}
}

// DefaultEfforts is the conservative tier set used when a template can turn
// thinking on and off but does not name its tiers. A wrong "max" is worse than
// a missing tier, so nothing stronger than "high" is claimed.
func DefaultEfforts() []string { return []string{"low", "medium", "high"} }

// LevelsFromTemplate finds the reasoning tiers a Jinja chat template accepts by
// scanning the quoted strings near each `reasoning_effort` mention. It is a
// heuristic, but it is the only signal a plain `llama-server --jinja` gives,
// and it is what the Colab notebooks rely on.
func LevelsFromTemplate(tmpl string) []string {
	lower := strings.ToLower(tmpl)
	found := map[string]bool{}
	for _, at := range mentions(lower, "reasoning_effort") {
		window := windowAround(lower, at, 240)
		for _, level := range KnownEfforts {
			if found[level] {
				continue
			}
			if strings.Contains(window, "'"+level+"'") || strings.Contains(window, `"`+level+`"`) {
				found[level] = true
			}
		}
	}
	var out []string
	for _, level := range KnownEfforts {
		if found[level] {
			out = append(out, level)
		}
	}
	return out
}

// OffInTemplate reports whether the template can disable thinking outright.
func OffInTemplate(tmpl string) bool {
	lower := strings.ToLower(tmpl)
	for _, at := range mentions(lower, "reasoning_effort") {
		window := windowAround(lower, at, 300)
		if strings.Contains(window, "'off'") || strings.Contains(window, `"off"`) ||
			strings.Contains(window, "none") || strings.Contains(window, "enable_thinking") {
			return true
		}
	}
	return false
}

// mentions returns every offset of needle in s.
func mentions(s, needle string) []int {
	var out []int
	for idx := 0; ; {
		i := strings.Index(s[idx:], needle)
		if i < 0 {
			return out
		}
		at := idx + i
		out = append(out, at)
		idx = at + len(needle)
		if idx >= len(s) {
			return out
		}
	}
}

func windowAround(s string, at, radius int) string {
	return s[max(0, at-radius):min(len(s), at+radius)]
}

// --- HTTP ------------------------------------------------------------------

// Fetcher is the little this package needs from an HTTP client, so callers can
// supply one with their own transport, timeouts and metrics.
type Fetcher interface {
	Do(*http.Request) (*http.Response, error)
}

// Get probes a llama-server at rootURL (the tunnel root, without /v1) and
// returns what it reported. It asks for /props first and /v1/models second;
// the props call is the one that always exists, so a failure there is the one
// worth reporting when both fail.
func Get(ctx context.Context, client Fetcher, rootURL, apiKey string) (Props, error) {
	root := strings.TrimSuffix(strings.TrimRight(rootURL, "/"), "/v1")

	props, propsErr := getJSON(ctx, client, root+"/props", apiKey)
	models, modelsErr := getJSON(ctx, client, root+"/v1/models", apiKey)
	if propsErr != nil && modelsErr != nil {
		return Props{}, fmt.Errorf("no /props or /v1/models response: %w", propsErr)
	}
	return Decode(props, models), nil
}

func getJSON(ctx context.Context, client Fetcher, url, apiKey string) (map[string]any, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "crush-colab")
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close() //nolint:errcheck

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	switch {
	case resp.StatusCode == http.StatusUnauthorized, resp.StatusCode == http.StatusForbidden:
		return nil, ErrUnauthorized
	case resp.StatusCode == http.StatusNotFound:
		return nil, ErrNotFound
	case resp.StatusCode >= 400:
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var parsed map[string]any
	if err := json.Unmarshal(body, &parsed); err != nil {
		// Some OpenAI-compatible servers answer /v1/models with a bare array.
		// Present it under "data" so the same readers apply.
		var list []any
		if listErr := json.Unmarshal(body, &list); listErr != nil {
			return nil, ErrNotJSON
		}
		return map[string]any{"data": list}, nil
	}
	return parsed, nil
}

var (
	// ErrUnauthorized means the tunnel wants an API key.
	ErrUnauthorized = errors.New("unauthorized: this tunnel wants an API key")
	// ErrNotFound means the endpoint does not exist on this server.
	ErrNotFound = errors.New("endpoint not found")
	// ErrNotJSON means the response was not JSON (a proxy error page, say).
	ErrNotJSON = errors.New("response was not JSON")
)

// --- small helpers ---------------------------------------------------------

func firstInt(m map[string]any, keys ...string) int {
	for _, k := range keys {
		switch v := m[k].(type) {
		case float64:
			if v > 0 {
				return int(v)
			}
		case int:
			if v > 0 {
				return v
			}
		case json.Number:
			if n, err := v.Int64(); err == nil && n > 0 {
				return int(n)
			}
		case string:
			// Some builds report these as strings.
			var n int
			if _, err := fmt.Sscanf(v, "%d", &n); err == nil && n > 0 {
				return n
			}
		}
	}
	return 0
}

func firstString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := m[k].(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

// stringList accepts ["a","b"], "a,b", and [{"value":"a"}].
func stringList(v any) []string {
	switch t := v.(type) {
	case []any:
		out := make([]string, 0, len(t))
		for _, item := range t {
			switch it := item.(type) {
			case string:
				out = append(out, strings.ToLower(strings.TrimSpace(it)))
			case map[string]any:
				if s := firstString(it, "value", "level", "name", "id"); s != "" {
					out = append(out, strings.ToLower(s))
				}
			}
		}
		return compact(out)
	case string:
		return compact(strings.Split(strings.ToLower(t), ","))
	}
	return nil
}

func anyList(v any) []any {
	if l, ok := v.([]any); ok {
		return l
	}
	return nil
}

func compact(in []string) []string {
	var out []string
	for _, s := range in {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func dedupe(dst []string, more ...string) []string {
	seen := make(map[string]bool, len(dst)+len(more))
	for _, s := range dst {
		seen[strings.ToLower(s)] = true
	}
	for _, s := range more {
		s = strings.ToLower(strings.TrimSpace(s))
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		dst = append(dst, s)
	}
	return dst
}

func modelFromPath(path string) string {
	if path == "" {
		return ""
	}
	return strings.TrimSuffix(filepath.Base(strings.TrimRight(path, "/")), ".gguf")
}
