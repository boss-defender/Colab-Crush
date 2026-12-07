package colab

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/csync"
)

// fakeTunnel is a stand-in for a Colab notebook's llama-server: the same
// endpoints, the same shapes, no GPU.
type fakeTunnel struct {
	*httptest.Server
	propsHits  atomic.Int64
	modelHits  atomic.Int64
	healthHits atomic.Int64
	slots      int
	model      string
	ctxWindow  int
	vision     bool
	efforts    []string
	rejected   []string
}

func newFakeTunnel(t *testing.T, model string) *fakeTunnel {
	t.Helper()
	f := &fakeTunnel{slots: 1, model: model, ctxWindow: 98304, vision: true,
		efforts: []string{"low", "high", "xhigh"}, rejected: []string{"minimal", "medium", "max"}}
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
		f.healthHits.Add(1)
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("/props", func(w http.ResponseWriter, _ *http.Request) {
		f.propsHits.Add(1)
		writeJSON(w, map[string]any{
			"default_generation_settings": map[string]any{"n_ctx": f.ctxWindow},
			"total_slots":                 f.slots,
			"model_alias":                 f.model,
			"model_path":                  "/content/models/" + f.model + ".gguf",
			"build_info":                  "b12987-test",
			"modalities":                  map[string]any{"vision": f.vision},
			"chat_template_caps": map[string]any{
				"supports_tools":            true,
				"supports_reasoning_effort": true,
				"reasoning_effort_levels":   f.efforts,
				"reasoning_effort_rejected": f.rejected,
			},
			"chat_template": "{%- if enable_thinking -%}{%- set reasoning_effort = 'off' -%}{%- endif -%}",
		})
	})
	mux.HandleFunc("/v1/models", func(w http.ResponseWriter, _ *http.Request) {
		f.modelHits.Add(1)
		writeJSON(w, map[string]any{
			"object": "list",
			"data": []any{map[string]any{
				"id": f.model, "object": "model",
				"meta": map[string]any{"n_ctx": f.ctxWindow},
			}},
		})
	})
	f.Server = httptest.NewServer(mux)
	t.Cleanup(f.Close)
	return f
}

func writeJSON(w http.ResponseWriter, payload any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(payload)
}

// newTestConfig builds the smallest config Injection can register into.
func newTestConfig() *config.Config {
	return &config.Config{
		Providers: csync.NewMap[string, config.ProviderConfig](),
		Models:    map[config.SelectedModelType]config.SelectedModel{},
	}
}

func TestProbeDetectsWhatTheTunnelServes(t *testing.T) {
	t.Parallel()
	tunnel := newFakeTunnel(t, "Qwen4-35B-A3B-Uncensored-AD-IQ2_XS")
	p := NewProber()
	p.cache = map[string]Endpoint{} // isolate from the on-disk cache

	ep := p.Probe(context.Background(), Server{Slot: 1, URL: tunnel.URL})
	if !ep.Reachable {
		t.Fatalf("tunnel should be reachable: %s", ep.Err)
	}
	if ep.ModelID != "Qwen4-35B-A3B-Uncensored-AD-IQ2_XS" {
		t.Errorf("ModelID = %q", ep.ModelID)
	}
	if ep.ContextWindow != 98304 {
		t.Errorf("ContextWindow = %d", ep.ContextWindow)
	}
	if !ep.Vision || !ep.Tools {
		t.Errorf("Vision=%v Tools=%v, want both true", ep.Vision, ep.Tools)
	}
	if len(ep.EffortLevels) != 3 || ep.EffortLevels[0] != "low" {
		t.Errorf("EffortLevels = %v (rejected tiers must be dropped)", ep.EffortLevels)
	}
	if !ep.ThinkingOff {
		t.Error("ThinkingOff = false, want true")
	}
	if ep.Slots != 1 {
		t.Errorf("Slots = %d, want 1", ep.Slots)
	}
	if ep.LatencyMS < 0 {
		t.Errorf("LatencyMS = %d", ep.LatencyMS)
	}
}

func TestProbeReportsAnUnreachableTunnel(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	p := NewProber()
	p.cache = map[string]Endpoint{}
	ep := p.Probe(context.Background(), Server{Slot: 1, URL: srv.URL})
	if ep.Reachable {
		t.Error("a server with neither endpoint should be unreachable")
	}
	if ep.Err == "" {
		t.Error("an unreachable server needs a reason")
	}
}

func TestProbeAllIsParallelAndCached(t *testing.T) {
	t.Parallel()
	slow := newFakeTunnel(t, "Slow-Model")
	fast := newFakeTunnel(t, "Fast-Model")

	p := NewProber()
	p.cache = map[string]Endpoint{}
	servers := []Server{
		{Slot: 1, URL: slow.URL},
		{Slot: 2, URL: fast.URL},
	}

	start := time.Now()
	got := p.ProbeAll(context.Background(), servers, true)
	if len(got) != 2 || !got[0].Reachable || !got[1].Reachable {
		t.Fatalf("ProbeAll returned %+v", got)
	}
	if got[0].Slots == 0 || got[1].Slots == 0 {
		t.Error("ProbeAll should keep the per-server slot counts")
	}
	_ = start

	// A second pass without force reuses the cached results: no new requests.
	before := slow.propsHits.Load() + slow.modelHits.Load()
	p.ProbeAll(context.Background(), servers, false)
	after := slow.propsHits.Load() + slow.modelHits.Load()
	if after != before {
		t.Errorf("cached probe made %d extra requests", after-before)
	}
}

func TestInjectRegistersProvidersAndSelectsOne(t *testing.T) {
	t.Parallel()
	tunnel := newFakeTunnel(t, "Qwen4-35B-A3B-Uncensored-AD-IQ2_XS")
	dir := t.TempDir()
	path := filepath.Join(dir, "servers.env")

	file := Parse(path, []byte("COLAB_AGENT_URL="+tunnel.URL+"\n"))
	cfg := newTestConfig()

	p := NewProber()
	p.cache = map[string]Endpoint{}
	in, err := Inject(context.Background(), cfg, p, file, true, true)
	if err != nil {
		t.Fatalf("Inject() error = %v", err)
	}
	if len(in.Added) != 1 || in.Added[0] != "colab1" {
		t.Fatalf("Added = %v", in.Added)
	}
	if in.AutoSelected != "colab1/Qwen4-35B-A3B-Uncensored-AD-IQ2_XS" {
		t.Errorf("AutoSelected = %q", in.AutoSelected)
	}
	if _, ok := cfg.Providers.Get("colab1"); !ok {
		t.Fatal("provider colab1 was not registered")
	}
	set, ok := cfg.Providers.Get("colab1")
	if !ok || set.BaseURL != tunnel.URL+"/v1" {
		t.Errorf("provider base URL = %q, want %q", set.BaseURL, tunnel.URL+"/v1")
	}
	if set.Type != "colab" {
		t.Errorf("provider type = %q, want colab", set.Type)
	}
	if len(set.Models) != 1 || set.Models[0].ID != "Qwen4-35B-A3B-Uncensored-AD-IQ2_XS" {
		t.Fatalf("models = %+v", set.Models)
	}
	if set.Models[0].ContextWindow != 98304 {
		t.Errorf("context window = %d", set.Models[0].ContextWindow)
	}
	if !set.Models[0].Capabilities.Vision {
		t.Error("vision capability was not carried over")
	}
	levels := set.Models[0].ReasoningEffortLevels()
	if len(levels) != 4 || levels[3] != EffortOff {
		t.Errorf("effort levels = %v, want the detected tiers plus off", levels)
	}
	if set.SystemPromptPrefix == "" {
		t.Error("a model that does not know what it is needs an identity prefix")
	}
}

func TestSubagentConcurrencyFollowsTheServerSlots(t *testing.T) {
	t.Parallel()
	// Not ours: no opinion.
	if got := SubagentConcurrency("openai"); got != 0 {
		t.Errorf("SubagentConcurrency(openai) = %d, want 0", got)
	}

	// Known slots from the last injection.
	setLast(Injection{BySlot: map[int]Endpoint{
		1: {Server: Server{Slot: 1}, Slots: 1},
		2: {Server: Server{Slot: 2}, Slots: 4},
		3: {Server: Server{Slot: 3}, Slots: 99},
	}})
	t.Cleanup(func() { setLast(Injection{}) })

	if got := SubagentConcurrency("colab1"); got != 1 {
		t.Errorf("single-slot server = %d, want 1", got)
	}
	if got := SubagentConcurrency("colab2"); got != 4 {
		t.Errorf("four-slot server = %d, want 4", got)
	}
	if got := SubagentConcurrency("colab3"); got != 5 {
		t.Errorf("a wide server is capped at the tool runtime's five, got %d", got)
	}
	// A provider we have never probed is assumed to be the common single-slot
	// notebook rather than an unlimited server.
	setLast(Injection{BySlot: map[int]Endpoint{}})
	if got := SubagentConcurrency("colab9"); got != 1 {
		t.Errorf("unprobed server = %d, want 1", got)
	}
}
