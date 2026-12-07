package colab

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/charmbracelet/crush/internal/config"
)

// EnvDisable turns the whole Colab layer off, for someone who wants plain
// crush with their servers file still on disk.
const EnvDisable = "CRUSH_COLAB_OFF"

// EnvProbeTimeout overrides the per-server probe budget, in seconds.
const EnvProbeTimeout = "CRUSH_COLAB_PROBE_TIMEOUT"

func init() {
	config.RegisterProviderSource(Source)
}

var (
	proberOnce sync.Once
	prober     *Prober

	// lastInjection is the most recent merge of the servers file into a
	// config. The CLI and the TUI read it to show status without probing
	// again.
	lastInjection atomic.Pointer[Injection]
)

// Prober returns the process-wide prober, so the cache is shared between the
// config hook, the CLI subcommands and the TUI.
func ProberFor() *Prober {
	proberOnce.Do(func() { prober = NewProber() })
	return prober
}

// Last returns the most recent injection, if one has run.
func Last() (Injection, bool) {
	if p := lastInjection.Load(); p != nil {
		return *p, true
	}
	return Injection{}, false
}

// EndpointFor returns the last known state of the server behind a provider id,
// from the most recent injection or the prober's cache. It never touches the
// network, so a picker can call it while drawing.
func EndpointFor(providerID string) (Endpoint, bool) {
	slot := SlotFromProviderID(providerID)
	if slot == 0 {
		return Endpoint{}, false
	}
	if in, ok := Last(); ok {
		if ep, found := in.BySlot[slot]; found {
			return ep, true
		}
	}
	file, err := Load()
	if err != nil {
		return Endpoint{}, false
	}
	server, ok := file.Find(itoa(slot))
	if !ok {
		return Endpoint{}, false
	}
	return ProberFor().Cached(server)
}

func setLast(in Injection) { lastInjection.Store(&in) }

// Disabled reports whether the user turned the Colab layer off.
func Disabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(EnvDisable))) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// Source is the config.ProviderSource that makes Colab servers usable models.
// It runs on every config load: it reads the servers file, registers what it
// finds, and remembers the result for the UI and the CLI to display.
//
// It deliberately keeps the network budget tight. A fresh result is taken from
// cache and a tunnel that does not answer fast enough is registered as
// offline rather than holding up startup; /connect and the model subcommands
// re-probe on demand.
func Source(ctx context.Context, cfg *config.Config) error {
	if Disabled() {
		return nil
	}
	// Config loading must be side-effect free and hermetic: it never creates
	// or imports files, and it stays out of the way in tests. The template is
	// created by the first `model add`, `model edit`, or /connect instead, and
	// an old colab-cli install is imported by `model import`, on request.
	if testing.Testing() {
		return nil
	}
	file, err := Load()
	if err != nil {
		return err
	}
	if len(file.Configured()) == 0 {
		return nil
	}

	in, err := Inject(ctx, cfg, ProberFor(), file, false, true)
	setLast(in)
	return err
}

// Refresh re-probes every server and re-registers the providers in cfg,
// bypassing the cache. It is what /connect and `crush-colab model add` call
// when the user has just pasted a fresh tunnel URL.
func Refresh(ctx context.Context, cfg *config.Config) (Injection, error) {
	file, err := Load()
	if err != nil {
		return Injection{}, err
	}
	in, err := Inject(ctx, cfg, ProberFor(), file, true, false)
	setLast(in)
	return in, err
}

// Legacy files written by the Python colab-cli. Reading them once means a user
// who switches to crush-colab keeps the tunnels they already had. The old tool
// stored them under either name, global or per-project.
var legacyFiles = []string{
	".config/colab-cli/models.env",
	".config/colab-agent/models.env",
	".colab-cli/models.env",
	".colab-agent/models.env",
}

// ImportLegacy copies servers from a colab-cli models.env into the servers
// file, when one exists and there is room. It returns how many it added and
// never overwrites a server the user already configured.
func ImportLegacy() (int, error) {
	target, err := Load()
	if err != nil {
		return 0, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return 0, err
	}

	for _, rel := range legacyFiles {
		path := filepath.Join(home, rel)
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		legacy := Parse(path, raw)
		added := 0
		for _, s := range legacy.Configured() {
			if !ValidURL(s.URL) {
				continue
			}
			if _, exists := target.Find(s.URL); exists {
				continue
			}
			slot, err := target.Add(s.URL)
			if err != nil {
				break // all ten slots are spoken for
			}
			if s.Model != "" {
				_ = target.SetModel(itoa(slot), s.Model)
			}
			added++
		}
		if added > 0 {
			if err := target.Save(); err != nil {
				return added, err
			}
			return added, nil
		}
		// Nothing here: keep looking. An empty legacy file in one location is
		// not a reason to ignore a populated one somewhere else.
	}
	return 0, nil
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [8]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

// Watch polls the servers file for edits and reports when it changed, so a user
// editing it in another window is picked up without a restart. It stops when
// ctx is done.
func Watch(ctx context.Context, interval time.Duration, onChange func(*File)) {
	if interval <= 0 {
		interval = 3 * time.Second
	}
	var lastMod time.Time
	var lastSize int64
	if st, err := os.Stat(Path()); err == nil {
		lastMod, lastSize = st.ModTime(), st.Size()
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			st, err := os.Stat(Path())
			if err != nil {
				continue
			}
			if st.ModTime().Equal(lastMod) && st.Size() == lastSize {
				continue
			}
			lastMod, lastSize = st.ModTime(), st.Size()
			if file, err := Load(); err == nil {
				onChange(file)
			}
		}
	}
}
