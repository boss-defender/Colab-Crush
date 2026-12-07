package colab

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestWatchdogUnresponsiveAfterSilence(t *testing.T) {
	t.Parallel()
	now := time.Unix(1_700_000_000, 0)
	w := NewWatchdog(60 * time.Second)
	w.nowFunc = func() time.Time { return now }

	// A server that has never answered cannot be failed over from.
	w.Fail("https://a.test", "dial: no such host")
	if w.Unresponsive("https://a.test") {
		t.Error("a server that never answered should not look like an outage yet")
	}

	w.OK("https://a.test")
	now = now.Add(30 * time.Second)
	if w.Unresponsive("https://a.test") {
		t.Error("30s of silence is too early to declare the server dead")
	}
	now = now.Add(31 * time.Second)
	if !w.Unresponsive("https://a.test") {
		t.Error("61s of silence should count as unresponsive")
	}
	w.OK("https://a.test")
	if w.Unresponsive("https://a.test") {
		t.Error("a success must clear the outage")
	}
}

func TestWatchdogTracksURLsIndependently(t *testing.T) {
	t.Parallel()
	now := time.Unix(1_700_000_000, 0)
	w := NewWatchdog(60 * time.Second)
	w.nowFunc = func() time.Time { return now }

	w.OK("https://a.test")
	w.OK("https://b.test/")
	now = now.Add(90 * time.Second)
	w.Fail("https://a.test", "timeout")
	w.OK("https://b.test")

	if !w.Unresponsive("https://a.test/") {
		t.Error("a.test should be unresponsive (trailing slash must not matter)")
	}
	if w.Unresponsive("https://b.test") {
		t.Error("b.test answered, it must not be unresponsive")
	}
}

func TestPlanForPicksFastestHealthyAlternative(t *testing.T) {
	t.Parallel()
	current := Endpoint{Server: Server{Slot: 1, URL: "https://one.test"}, Reachable: true, ModelID: "M1"}
	candidates := []Endpoint{
		current,
		{Server: Server{Slot: 2, URL: "https://two.test"}, Reachable: true, ModelID: "M2", LatencyMS: 900},
		{Server: Server{Slot: 3, URL: "https://three.test"}, Reachable: true, ModelID: "M3", LatencyMS: 150},
		{Server: Server{Slot: 4, URL: "https://four.test"}, Reachable: false, ModelID: "M4"},
	}
	plan, ok := PlanFor(current, candidates)
	if !ok {
		t.Fatal("PlanFor found no plan, want the healthy alternative")
	}
	if plan.To.Slot != 3 {
		t.Errorf("chose slot %d, want the fastest healthy one (3)", plan.To.Slot)
	}
	if plan.Selection.Provider != "colab3" || plan.Selection.Model != "M3" {
		t.Errorf("selection = %+v", plan.Selection)
	}
}

func TestPlanForRefusesWhenAlone(t *testing.T) {
	t.Parallel()
	current := Endpoint{Server: Server{Slot: 1, URL: "https://one.test"}, Reachable: false}
	if _, ok := PlanFor(current, []Endpoint{current}); ok {
		t.Error("a single dead server is not a failover")
	}
	dead := Endpoint{Server: Server{Slot: 2, URL: "https://two.test"}, Reachable: false, ModelID: "M2"}
	if _, ok := PlanFor(current, []Endpoint{current, dead}); ok {
		t.Error("switching to another dead server is not a failover")
	}
}

func TestPlanForNeverPicksCurrent(t *testing.T) {
	t.Parallel()
	current := Endpoint{Server: Server{Slot: 1, URL: "https://one.test"}, Reachable: true, ModelID: "M1", LatencyMS: 1}
	other := Endpoint{Server: Server{Slot: 2, URL: "https://two.test"}, Reachable: true, ModelID: "M2", LatencyMS: 500}
	plan, ok := PlanFor(current, []Endpoint{current, other})
	if !ok || plan.To.Slot != 2 {
		t.Errorf("plan = %+v ok=%v, want slot 2", plan, ok)
	}
}

func TestCheckHealth(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	defer srv.Close()

	client := &http.Client{Timeout: 2 * time.Second}
	if err := CheckHealth(context.Background(), client, Server{URL: srv.URL}); err != nil {
		t.Errorf("CheckHealth() error = %v", err)
	}

	deadline, cancel := context.WithTimeout(context.Background(), time.Millisecond)
	defer cancel()
	time.Sleep(2 * time.Millisecond)
	if err := CheckHealth(deadline, client, Server{URL: srv.URL}); err == nil {
		t.Error("CheckHealth() with an expired context should fail")
	}
}

func TestHealthCheckDoesNotNeedAV1Suffix(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	// Users paste the bare tunnel URL, and BaseURL adds /v1; /health lives at
	// the root either way.
	if err := CheckHealth(context.Background(), srv.Client(), Server{URL: srv.URL + "/v1"}); err != nil {
		t.Errorf("CheckHealth() with a /v1 URL error = %v", err)
	}
}
