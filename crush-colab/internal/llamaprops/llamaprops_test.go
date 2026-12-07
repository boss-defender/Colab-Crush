package llamaprops

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

// liveProps is a trimmed copy of what a real JANGHT Qwen4 notebook answers on
// /props. The shape matters more than the values: it is what the detection
// code has to survive.
const liveProps = `{
  "bos_token": "<|im_start|>",
  "build_info": "b12987-ef708d40d",
  "chat_template": "{%- if enable_thinking is defined -%}{%- set reasoning_effort = 'high'|'off' -%}{%- endif -%}{%- if reasoning_effort == 'low' or reasoning_effort == 'medium' or reasoning_effort == 'high' or reasoning_effort == 'xhigh' -%}",
  "chat_template_caps": {
    "supports_object_arguments": true,
    "supports_parallel_tool_calls": true,
    "supports_preserve_reasoning": true,
    "supports_reasoning_effort": true,
    "supports_string_content": true,
    "supports_system_role": true,
    "supports_tool_calls": true,
    "supports_tools": true,
    "supports_typed_content": true,
    "reasoning_effort_levels": ["low", "high", "xhigh"],
    "reasoning_effort_rejected": ["minimal", "medium", "max"]
  },
  "cors_proxy_enabled": false,
  "default_generation_settings": {"n_ctx": 98304, "params": {"temperature": 0.8}},
  "is_sleeping": false,
  "media_marker": "<__media__>",
  "modalities": {"vision": true, "video": true, "audio": false},
  "model_alias": "Qwen4-35B-A3B-AD-IQ2_XS",
  "model_ftype": "IQ2_XS",
  "model_path": "/content/models/Qwen4-35B-A3B-AD-IQ2_XS.gguf",
  "total_slots": 1
}`

const liveModels = `{
  "object": "list",
  "data": [{
    "id": "Qwen4-35B-A3B-AD-IQ2_XS",
    "aliases": ["Qwen4-35B-A3B-AD-IQ2_XS"],
    "name": "Qwen4-35B-A3B-AD-IQ2_XS",
    "object": "model",
    "owned_by": "llamacpp",
    "architecture": {"input_modalities": ["text", "image", "video"], "output_modalities": ["text"]},
    "capabilities": ["completion", "multimodal"],
    "meta": {"n_vocab": 248320, "n_ctx": 98304, "n_ctx_train": 1048576, "n_embd": 2048}
  }]
}`

func decodeFixtures(t *testing.T, props, models string) Props {
	t.Helper()
	var p, m map[string]any
	if props != "" {
		if err := json.Unmarshal([]byte(props), &p); err != nil {
			t.Fatalf("props fixture is not JSON: %v", err)
		}
	}
	if models != "" {
		if err := json.Unmarshal([]byte(models), &m); err != nil {
			t.Fatalf("models fixture is not JSON: %v", err)
		}
	}
	return Decode(p, m)
}

func TestDecodeLiveColabNotebook(t *testing.T) {
	t.Parallel()
	got := decodeFixtures(t, liveProps, liveModels)

	if want := "Qwen4-35B-A3B-AD-IQ2_XS"; got.ModelAlias != want {
		t.Errorf("ModelAlias = %q, want %q", got.ModelAlias, want)
	}
	if want := "Qwen4-35B-A3B-AD-IQ2_XS"; got.ModelID != want {
		t.Errorf("ModelID = %q, want %q", got.ModelID, want)
	}
	if want := 98304; got.ContextWindow != want {
		t.Errorf("ContextWindow = %d, want %d", got.ContextWindow, want)
	}
	if !got.Vision {
		t.Error("Vision = false, want true (modalities and input_modalities both say image)")
	}
	if !got.Tools {
		t.Error("Tools = false, want true")
	}
	// The three accepted tiers, in strength order, with the rejected ones gone.
	if want := []string{"low", "high", "xhigh"}; !reflect.DeepEqual(got.EffortLevels, want) {
		t.Errorf("EffortLevels = %v, want %v", got.EffortLevels, want)
	}
	if !got.ThinkingOff {
		t.Error("ThinkingOff = false, want true (template defines enable_thinking)")
	}
	if want := 1; got.Slots != want {
		t.Errorf("Slots = %d, want %d", got.Slots, want)
	}
	if got.BuildInfo != "b12987-ef708d40d" {
		t.Errorf("BuildInfo = %q", got.BuildInfo)
	}
	if got.ModelName() != "Qwen4-35B-A3B-AD-IQ2_XS" {
		t.Errorf("ModelName() = %q", got.ModelName())
	}
}

func TestDecodeRejectedTiersAreDropped(t *testing.T) {
	t.Parallel()
	// A server that offers five tiers and rejects two must offer three, not
	// five: this is the bug the old Python CLI had.
	props := `{"chat_template_caps": {
		"reasoning_effort_levels": ["minimal", "low", "medium", "high", "xhigh"],
		"reasoning_effort_rejected": ["minimal", "medium"]
	}}`
	got := decodeFixtures(t, props, "")
	if want := []string{"low", "high", "xhigh"}; !reflect.DeepEqual(got.EffortLevels, want) {
		t.Errorf("EffortLevels = %v, want %v", got.EffortLevels, want)
	}
}

func TestDecodeNoEffortSupport(t *testing.T) {
	t.Parallel()
	props := `{"chat_template_caps": {"supports_reasoning_effort": false},
	          "chat_template": "{{ messages }}"}`
	got := decodeFixtures(t, props, "")
	if len(got.EffortLevels) != 0 {
		t.Errorf("EffortLevels = %v, want none", got.EffortLevels)
	}
	if got.ThinkingOff {
		t.Error("ThinkingOff = true, want false for a template with no thinking switch")
	}
}

func TestDecodeOffIsRefused(t *testing.T) {
	t.Parallel()
	props := `{"chat_template_caps": {
		"reasoning_effort_levels": ["low", "high"],
		"reasoning_effort_rejected": ["off"]
	}, "chat_template": "{% if enable_thinking %}...{% endif %} reasoning_effort"}`
	got := decodeFixtures(t, props, "")
	if got.ThinkingOff {
		t.Error("ThinkingOff = true even though the server rejects off")
	}
}

func TestLevelsFromTemplate(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		tmpl string
		want []string
	}{
		{
			name: "quoted levels near reasoning_effort",
			tmpl: `{%- if reasoning_effort == 'low' or reasoning_effort == 'xhigh' -%}`,
			want: []string{"low", "xhigh"},
		},
		{
			name: "double quoted",
			tmpl: `{% set reasoning_effort = "high" %}`,
			want: []string{"high"},
		},
		{
			name: "nothing to find",
			tmpl: `{{ messages }}`,
			want: nil,
		},
		{
			name: "levels far away are not claimed",
			tmpl: "reasoning_effort" + strings.Repeat(" ", 600) + "'max'",
			want: nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := LevelsFromTemplate(tt.tmpl); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("LevelsFromTemplate() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestOffInTemplate(t *testing.T) {
	t.Parallel()
	if !OffInTemplate(`{%- if reasoning_effort == 'off' -%}`) {
		t.Error("OffInTemplate = false for a template that names off")
	}
	if !OffInTemplate(`{% if enable_thinking is defined %} reasoning_effort {% endif %}`) {
		t.Error("OffInTemplate = false for a template with enable_thinking")
	}
	if OffInTemplate(`{{ messages }}`) {
		t.Error("OffInTemplate = true for a template with no thinking switch")
	}
}

func TestDecodeEmptyInputs(t *testing.T) {
	t.Parallel()
	got := Decode(nil, nil)
	if got.ContextWindow != 0 || got.ModelID != "" || len(got.EffortLevels) != 0 {
		t.Errorf("Decode(nil, nil) = %+v, want zero value", got)
	}
}

func TestDecodeContextWindowFallbacks(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		props string
		want  int
	}{
		{"top level n_ctx", `{"n_ctx": 8192}`, 8192},
		{"generation settings", `{"default_generation_settings": {"n_ctx": 4096}}`, 4096},
		{"context_length alias", `{"context_length": 65536}`, 65536},
		{"trained maximum last", `{"n_ctx_train": 131072}`, 131072},
		{"string valued", `{"n_ctx": "2048"}`, 2048},
		{"absent", `{}`, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := decodeFixtures(t, tt.props, "").ContextWindow; got != tt.want {
				t.Errorf("ContextWindow = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestGetOverHTTP(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/props":
			_, _ = w.Write([]byte(liveProps))
		case "/v1/models":
			_, _ = w.Write([]byte(liveModels))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	got, err := Get(ctx, srv.Client(), srv.URL, "secret")
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if got.ContextWindow != 98304 {
		t.Errorf("ContextWindow = %d, want 98304", got.ContextWindow)
	}

	if _, err := Get(ctx, srv.Client(), srv.URL, "wrong"); err == nil {
		t.Error("Get() with a bad key should fail")
	}
}

func TestGetUnreachable(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	var p Props
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := Get(ctx, srv.Client(), srv.URL, ""); err == nil {
		t.Error("Get() against a server with neither endpoint should fail")
	}
	_ = p
}

// TestLiveTunnel probes a real Colab tunnel when one is named in the
// environment. It is skipped otherwise, so the suite stays offline by default:
//
//	CRUSH_COLAB_LIVE_URL=https://xxx.trycloudflare.com go test ./internal/llamaprops -run Live -v
func TestLiveTunnel(t *testing.T) {
	url := strings.TrimSpace(os.Getenv("CRUSH_COLAB_LIVE_URL"))
	if url == "" {
		t.Skip("set CRUSH_COLAB_LIVE_URL to probe a real Colab tunnel")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	got, err := Get(ctx, &http.Client{Timeout: 20 * time.Second}, url, "")
	if err != nil {
		t.Fatalf("Get(%s) error = %v", url, err)
	}
	if got.ContextWindow <= 0 {
		t.Errorf("ContextWindow = %d, want a real window", got.ContextWindow)
	}
	if got.ModelID == "" {
		t.Error("ModelID is empty: the tunnel did not report a model")
	}
	t.Logf("live: model=%s ctx=%d vision=%v tools=%v thinking_off=%v efforts=%v build=%s",
		got.ModelName(), got.ContextWindow, got.Vision, got.Tools, got.ThinkingOff, got.EffortLevels, got.BuildInfo)
}

// TestModelsListedUnderModelsKey covers llama-server's own listing shape:
// {"models":[{"name":...,"model":...}]} instead of the OpenAI
// {"data":[{"id":...}]}. Reading only "data" lost the name and left the
// placeholder model id in place.
func TestModelsListedUnderModelsKey(t *testing.T) {
	t.Parallel()
	got := decodeFixtures(t, "", `{"models":[{"name":"Qwen4-35B","model":"Qwen4-35B"}]}`)
	if want := "Qwen4-35B"; got.ModelID != want {
		t.Errorf("ModelID = %q, want %q", got.ModelID, want)
	}
	if want := "Qwen4-35B"; got.ModelAlias != want {
		t.Errorf("ModelAlias = %q, want %q", got.ModelAlias, want)
	}
}

// TestGetAcceptsABareModelArray covers a server that answers /v1/models with
// a top-level JSON array rather than an object.
func TestGetAcceptsABareModelArray(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			_, _ = w.Write([]byte(`[{"id":"bare-model"}]`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	got, err := Get(ctx, srv.Client(), srv.URL, "")
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if want := "bare-model"; got.ModelID != want {
		t.Errorf("ModelID = %q, want %q", got.ModelID, want)
	}
}
