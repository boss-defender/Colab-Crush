package colab

import (
	"context"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/crush/internal/config"
)

// A Colab tunnel dies in two ways: outright (the notebook stopped, DNS is
// gone) and softly (the box is asleep and every request hangs until it
// times out). Both look like "the model stopped answering" to the user, and
// both are fixed the same way: notice, find a server that does answer, move
// the session there, and compact the conversation so the new model picks it up.
//
// The watchdog here is deliberately conservative. It does not switch on the
// first failed request — a single 429 or a slow first token is not a dead
// server — and it never switches to a server it has not just seen answer.

// DefaultUnresponsiveAfter is how long a server may stay silent before we look
// for another one. The user asked for about a minute.
const DefaultUnresponsiveAfter = 60 * time.Second

// HealthCheckInterval is how often the active server is poked while a turn is
// in flight. /health is cheap and does not queue behind a generating model.
const HealthCheckInterval = 5 * time.Second

// healthCheckTimeout bounds one /health request.
const healthCheckTimeout = 3 * time.Second

// Health is the watchdog's memory of one endpoint.
type Health struct {
	LastOK           time.Time
	LastFail         time.Time
	ConsecutiveFails int
	LastError        string
}

// Watchdog remembers which servers are answering.
type Watchdog struct {
	mu      sync.Mutex
	health  map[string]Health
	after   time.Duration
	client  *http.Client
	nowFunc func() time.Time
}

// NewWatchdog returns a watchdog that treats `after` of silence as dead.
func NewWatchdog(after time.Duration) *Watchdog {
	if after <= 0 {
		after = DefaultUnresponsiveAfter
	}
	return &Watchdog{
		health:  map[string]Health{},
		after:   after,
		client:  &http.Client{Timeout: healthCheckTimeout},
		nowFunc: time.Now,
	}
}

// Observe records the outcome of a request or health check against a URL.
func (w *Watchdog) Observe(url string, ok bool, errText string) {
	key := normalizeURL(url)
	now := w.nowFunc()
	w.mu.Lock()
	defer w.mu.Unlock()
	h := w.health[key]
	if ok {
		h.LastOK = now
		h.ConsecutiveFails = 0
		h.LastError = ""
	} else {
		h.LastFail = now
		h.ConsecutiveFails++
		h.LastError = errText
		if h.LastOK.IsZero() {
			// A server that has never answered is not "unresponsive since
			// its last success". Start the clock at the first failure, so a
			// server that was already dead at startup gets the same full
			// grace period as one that just went quiet.
			h.LastOK = now
		}
	}
	w.health[key] = h
}

// Fail records a failed request without a health check.
func (w *Watchdog) Fail(url, errText string) { w.Observe(url, false, errText) }

// OK records a successful request.
func (w *Watchdog) OK(url string) { w.Observe(url, true, "") }

// HealthFor returns a copy of what the watchdog knows about a URL.
func (w *Watchdog) HealthFor(url string) Health {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.health[normalizeURL(url)]
}

// Unresponsive reports whether a URL has been silent for long enough to act.
func (w *Watchdog) Unresponsive(url string) bool {
	w.mu.Lock()
	h := w.health[normalizeURL(url)]
	w.mu.Unlock()
	if h.LastOK.IsZero() {
		return false // never seen it work, so nothing to fail over from
	}
	return w.nowFunc().Sub(h.LastOK) >= w.after
}

// CheckHealth performs one health request and records it.
func (w *Watchdog) CheckHealth(ctx context.Context, s Server) error {
	ctx, cancel := context.WithTimeout(ctx, healthCheckTimeout)
	defer cancel()
	err := CheckHealth(ctx, w.client, s)
	if err != nil {
		w.Fail(s.URL, err.Error())
		return err
	}
	w.OK(s.URL)
	return nil
}

// CheckHealth asks a server whether it is alive. llama-server answers
// /health without touching the model, so this works even while a generation
// is running; a tunnel that is asleep or gone never answers at all.
func CheckHealth(ctx context.Context, client *http.Client, s Server) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rootURL(s)+"/health", nil)
	if err != nil {
		return err
	}
	if s.Key != "" {
		req.Header.Set("Authorization", "Bearer "+s.Key)
	}
	req.Header.Set("User-Agent", "crush-colab")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close() //nolint:errcheck
	if resp.StatusCode >= 400 {
		return errStatus(resp.StatusCode)
	}
	return nil
}

type statusError int

func (e statusError) Error() string { return "HTTP " + itoa(int(e)) }

func errStatus(code int) error { return statusError(code) }

func normalizeURL(u string) string {
	return strings.TrimRight(strings.ToLower(strings.TrimSpace(u)), "/")
}

// Plan is a failover decision: leave From, go to To, with the model selection
// that addresses To in crush.
type Plan struct {
	From      Endpoint
	To        Endpoint
	Selection config.SelectedModel
}

// PlanFor decides where a session should go when its current server has
// stopped answering. candidates should be every configured endpoint, current
// included; it picks the fastest one that just answered, never the current
// one, and never one that did not answer. A server the user disabled or that
// has no usable URL is not a candidate.
//
// It returns false when there is nowhere better to go, which is the common
// case for someone with a single Colab notebook: the right behaviour then is
// to wait, not to switch to a dead server.
func PlanFor(current Endpoint, candidates []Endpoint) (Plan, bool) {
	type pick struct {
		ep Endpoint
	}
	var viable []pick
	for _, ep := range candidates {
		if ep.Slot == current.Slot {
			continue // never "fail over" to where we already are
		}
		if !ep.Reachable || ep.ModelID == "" {
			continue
		}
		viable = append(viable, pick{ep})
	}
	if len(viable) == 0 {
		return Plan{}, false
	}
	sort.SliceStable(viable, func(i, j int) bool {
		if viable[i].ep.LatencyMS == viable[j].ep.LatencyMS {
			return viable[i].ep.Slot < viable[j].ep.Slot
		}
		return viable[i].ep.LatencyMS < viable[j].ep.LatencyMS
	})
	to := viable[0].ep
	return Plan{
		From: current,
		To:   to,
		Selection: config.SelectedModel{
			Provider: ProviderID(to.Slot),
			Model:    to.ModelID,
		},
	}, true
}

// ProviderIDOf is the provider id a selection would use, for matching.
func ProviderIDOf(sel config.SelectedModel) int { return SlotFromProviderID(sel.Provider) }

// IsColabSelection reports whether a selection points at a Colab tunnel.
func IsColabSelection(sel config.SelectedModel) bool { return IsColabProvider(sel.Provider) }
