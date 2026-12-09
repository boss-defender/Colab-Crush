package colab

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/fsext"
	"github.com/charmbracelet/crush/internal/httpx"
	"github.com/charmbracelet/crush/internal/llamaprops"
)

// Probe budgets. A Cloudflare quick tunnel answers a live Colab box in a few
// hundred milliseconds, and a dead one either refuses instantly or hangs until
// the TCP timeout, so these are deliberately short: the UI must never wait on
// a probe, and a slightly stale answer is always better than a frozen prompt.
const (
	probeTimeout    = 2500 * time.Millisecond
	probeTimeoutNet = 4 * time.Second  // hard ceiling for one server
	probeTTL        = 45 * time.Second // how long a result counts as fresh
	probeMaxWorkers = 6                // 10 tunnels, without a thundering herd
	cacheFile       = "endpoints.json"
	cacheKeep       = 40 // most recent entries kept on disk
)

// Endpoint is everything we learned about one Colab server: what it serves and
// whether it is answering right now.
type Endpoint struct {
	Server // the file entry this came from (Label, Host, BaseURL, Slot…)

	Reachable bool      `json:"reachable"`
	LatencyMS int64     `json:"latency_ms"`
	CheckedAt time.Time `json:"checked_at"`
	Err       string    `json:"error,omitempty"`

	ModelID       string   `json:"model_id,omitempty"`
	ContextWindow int      `json:"context_window,omitempty"`
	MaxOutput     int      `json:"max_output,omitempty"`
	Vision        bool     `json:"vision,omitempty"`
	Tools         bool     `json:"tools,omitempty"`
	Slots         int      `json:"slots,omitempty"`
	EffortLevels  []string `json:"effort_levels,omitempty"`
	DefaultEffort string   `json:"default_effort,omitempty"`
	ThinkingOff   bool     `json:"thinking_off,omitempty"`
	ModelPath     string   `json:"model_path,omitempty"`
	BuildInfo     string   `json:"build_info,omitempty"`

	// Source records where the metadata came from, for `crush-colab model list
	// --verbose` and for debugging an odd tunnel.
	Source []string `json:"source,omitempty"`
}

// Label prefers the model the tunnel reported over the hint in the file.
func (e Endpoint) Label() string {
	switch {
	case strings.TrimSpace(e.Name) != "":
		return strings.TrimSpace(e.Name)
	case e.ModelID != "":
		return e.ModelID
	case strings.TrimSpace(e.Model) != "":
		return strings.TrimSpace(e.Model)
	default:
		return e.Host()
	}
}

// Stale reports whether this result is old enough to be worth refreshing.
func (e Endpoint) Stale(now time.Time) bool { return now.Sub(e.CheckedAt) > probeTTL }

// Prober probes Colab servers and remembers what it found. It is safe for
// concurrent use: the UI asks for names while the watchdog refreshes.
type Prober struct {
	client *http.Client

	mu    sync.RWMutex
	cache map[string]Endpoint // keyed by normalised URL
}

// NewProber returns a Prober seeded from the on-disk cache, so the first frame
// of the TUI can already show model names without waiting for the network.
func NewProber() *Prober {
	p := &Prober{
		client: &http.Client{
			Transport: httpx.HTTP1Transport(),
			Timeout:   probeTimeout,
		},
		cache: map[string]Endpoint{},
	}
	p.loadCache()
	return p
}

// Cached returns the last known state of a server, if any.
func (p *Prober) Cached(s Server) (Endpoint, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	e, ok := p.cache[cacheKey(s)]
	return e, ok
}

// CachedByURL returns the last known state of a URL, regardless of slot.
func (p *Prober) CachedByURL(url string) (Endpoint, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	e, ok := p.cache[strings.TrimRight(strings.ToLower(strings.TrimSpace(url)), "/")]
	return e, ok
}

// Snapshot returns a copy of every cached endpoint.
func (p *Prober) Snapshot() []Endpoint {
	p.mu.RLock()
	defer p.mu.RUnlock()
	out := make([]Endpoint, 0, len(p.cache))
	for _, e := range p.cache {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Slot < out[j].Slot })
	return out
}

// Probe checks one server and records the result. It never returns an error:
// an unreachable tunnel is a normal state, reported in Endpoint.Err.
func (p *Prober) Probe(ctx context.Context, s Server) Endpoint {
	ctx, cancel := context.WithTimeout(ctx, probeBudget())
	defer cancel()

	start := time.Now()
	ep := Endpoint{Server: s, CheckedAt: time.Now()}

	// The hints in servers.env are promises the user made; honour them until
	// the tunnel says otherwise.
	if model := strings.TrimSpace(s.Model); model != "" {
		ep.ModelID = model
	}
	if s.ContextWindow > 0 {
		ep.ContextWindow = s.ContextWindow
		ep.Source = append(ep.Source, "servers.env")
	}
	if s.MaxOutput > 0 {
		ep.MaxOutput = s.MaxOutput
	}

	props, err := llamaprops.Get(ctx, p.client, rootURL(s), s.Key)
	ep.LatencyMS = time.Since(start).Milliseconds()

	if err != nil {
		ep.Reachable = false
		ep.Err = describeProbeFailure(err)
	} else {
		ep.Reachable = true
		p.apply(&ep, props)
	}

	inferVisionFromName(&ep)
	fillDefaults(&ep)

	p.store(s, ep)
	return ep
}

// apply copies what the server reported over the endpoint's current state.
// Values the user pinned in servers.env win, because an override that the
// probe silently replaced would be worse than useless.
func (p *Prober) apply(ep *Endpoint, props llamaprops.Props) {
	ep.Source = append(ep.Source, props.Sources...)

	if strings.TrimSpace(ep.Model) == "" {
		if name := props.ModelName(); name != "" {
			ep.ModelID = name
		}
	}
	if ep.ContextWindow == 0 && props.ContextWindow > 0 {
		ep.ContextWindow = props.ContextWindow
	}
	if ep.MaxOutput == 0 && props.MaxOutput > 0 {
		ep.MaxOutput = props.MaxOutput
	}
	ep.Vision = ep.Vision || props.Vision
	ep.Tools = props.Tools
	ep.Slots = props.Slots
	ep.ThinkingOff = props.ThinkingOff
	ep.ModelPath = props.ModelPath
	ep.BuildInfo = props.BuildInfo

	levels := props.EffortLevels
	if ep.Effort != "" {
		// A tier the user asked for must be offered even when detection
		// missed it, and it becomes the default.
		levels = dedupe(append([]string{ep.Effort}, levels...))
		ep.DefaultEffort = ep.Effort
	}
	ep.EffortLevels = levels
	if ep.DefaultEffort == "" && len(levels) > 0 {
		ep.DefaultEffort = levels[len(levels)-1]
	}
}

// inferVisionFromName is a hint, not detection: the notebooks build the
// projector path from the model name, and llama-server does not report the
// projector in /props on every build.
func inferVisionFromName(ep *Endpoint) {
	if ep.Vision {
		return
	}
	name := strings.ToLower(ep.ModelID + " " + ep.ModelPath)
	for _, marker := range []string{"-vl", "_vl", "vl-", "vision", "llava", "omni", "mmproj"} {
		if strings.Contains(name, marker) {
			ep.Vision = true
			ep.Source = append(ep.Source, "model name (vision hint)")
			return
		}
	}
}

// fillDefaults makes an endpoint safe to register as a provider even when the
// tunnel told us almost nothing.
func fillDefaults(ep *Endpoint) {
	if ep.ModelID == "" && ep.Reachable {
		// Only claim a name for a server that answered. An offline tunnel with
		// no known model is better described by its host than by a placeholder
		// that looks like a real model id.
		ep.ModelID = "colab-model"
	}
	if ep.ContextWindow <= 0 {
		// A Colab notebook that reports nothing is still a working server;
		// 32k keeps auto-compaction sane and servers.env can override it.
		ep.ContextWindow = 32768
		ep.Source = append(ep.Source, "default context window")
	}
	if ep.MaxOutput <= 0 {
		// A reasoning-heavy quantised model can spend an entire 8k output
		// budget before it writes a single answer token, which is how a
		// request ends up TRUNCATED after minutes of thinking. Give the
		// server a quarter of its window up to a 32k cap, with a small floor
		// so a degenerate window still produces something.
		ep.MaxOutput = max(min(ep.ContextWindow/4, 32768), 1024)
	}
	if ep.DefaultEffort == "" && len(ep.EffortLevels) > 0 {
		ep.DefaultEffort = ep.EffortLevels[len(ep.EffortLevels)-1]
	}
	// llama-server with --jinja handles tools, and every Colab notebook in the
	// wild passes it. Not sending tools would silently break agentic use, so
	// assume support for a server that answers at all.
	if ep.Reachable {
		ep.Tools = true
	}
}

func rootURL(s Server) string { return strings.TrimSuffix(strings.TrimRight(s.URL, "/"), "/v1") }

// probeBudget is the hard ceiling for one server probe. An unreachable tunnel
// is re-probed on the next config load or /connect refresh, so a dead server
// costs at most this budget once per TTL. CRUSH_COLAB_PROBE_TIMEOUT overrides
// it, in seconds.
func probeBudget() time.Duration {
	if v := strings.TrimSpace(os.Getenv(EnvProbeTimeout)); v != "" {
		if secs, err := strconv.ParseFloat(v, 64); err == nil && secs > 0 {
			budget := time.Duration(secs * float64(time.Second))
			return min(max(budget, 500*time.Millisecond), time.Minute)
		}
	}
	return probeTimeoutNet
}

func describeProbeFailure(err error) string {
	switch {
	case errors.Is(err, llamaprops.ErrUnauthorized):
		return "refused: this tunnel wants an API key (set COLAB_AGENT_API_KEY)"
	case errors.Is(err, llamaprops.ErrNotFound):
		return "not a llama.cpp server (no /props)"
	case errors.Is(err, llamaprops.ErrNotJSON):
		return "answered with something that is not JSON (tunnel error page?)"
	case isTimeout(err):
		return "timed out (tunnel asleep, or the Colab session stopped)"
	}
	msg := err.Error()
	if strings.Contains(msg, "no such host") || strings.Contains(msg, "no address associated") {
		return "tunnel no longer exists (the Colab session probably restarted)"
	}
	return msg
}

func isTimeout(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var netErr interface{ Timeout() bool }
	if errors.As(err, &netErr) {
		return netErr.Timeout()
	}
	return strings.Contains(err.Error(), "context deadline exceeded")
}

// ProbeAll probes every server in parallel, preserving the input order. Fresh
// cached results are reused unless force is set, which keeps a repeat /model or
// /connect at zero network cost.
func (p *Prober) ProbeAll(ctx context.Context, servers []Server, force bool) []Endpoint {
	now := time.Now()
	out := make([]Endpoint, len(servers))
	work := make([]int, 0, len(servers))

	for i, s := range servers {
		if !force {
			// A fresh result is reused whether the tunnel answered or not.
			// Re-probing an unreachable one on every config load is what
			// made a dead tunnel stall startup for its whole timeout; a
			// returning tunnel is picked up after the TTL, or immediately by
			// /connect (Ctrl+R) and the model subcommands, which force.
			if cached, ok := p.Cached(s); ok && !cached.Stale(now) {
				out[i] = cached
				out[i].Server = s // keep slot/slot-owned fields current
				continue
			}
		}
		work = append(work, i)
	}
	if len(work) == 0 {
		return out
	}

	workers := min(probeMaxWorkers, len(work))
	var wg sync.WaitGroup
	jobs := make(chan int)
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// Each worker owns the indices it receives, so the writes to out
			// are disjoint and need no lock.
			for i := range jobs {
				out[i] = p.Probe(ctx, servers[i])
			}
		}()
	}
	for _, i := range work {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	return out
}

// --- cache -----------------------------------------------------------------

func cacheKey(s Server) string {
	return strings.TrimRight(strings.ToLower(strings.TrimSpace(s.URL)), "/")
}

func (p *Prober) store(s Server, ep Endpoint) {
	p.mu.Lock()
	p.cache[cacheKey(s)] = ep
	p.mu.Unlock()
	p.saveCache()
}

func cachePath() string {
	return filepath.Join(config.GlobalCacheDir(), "crush-colab", cacheFile)
}

func (p *Prober) loadCache() {
	raw, err := os.ReadFile(cachePath())
	if err != nil {
		return
	}
	var list []Endpoint
	if err := json.Unmarshal(raw, &list); err != nil {
		return
	}
	for _, ep := range list {
		p.cache[strings.TrimRight(strings.ToLower(ep.URL), "/")] = ep
	}
}

// saveCache writes the endpoint memory. Failures are ignored on purpose: the
// cache is an optimisation, and a read-only home directory must not break the
// CLI.
func (p *Prober) saveCache() {
	snapshot := p.Snapshot()
	if len(snapshot) == 0 {
		return
	}
	if len(snapshot) > cacheKeep {
		sort.Slice(snapshot, func(i, j int) bool { return snapshot[i].CheckedAt.After(snapshot[j].CheckedAt) })
		snapshot = snapshot[:cacheKeep]
	}
	raw, err := json.MarshalIndent(snapshot, "", "  ")
	if err != nil {
		return
	}
	path := cachePath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}
	_ = fsext.AtomicWriteFile(path, raw, 0o644)
}

func dedupe(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		s = strings.ToLower(strings.TrimSpace(s))
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}
