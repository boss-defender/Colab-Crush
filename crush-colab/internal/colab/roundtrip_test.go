package colab

import (
	"os"
	"path/filepath"
	"testing"
)

// writeServers writes a servers.env into a temp dir and returns its path.
func writeServers(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "servers.env")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	return path
}

// server1 returns the block in slot 1, or fails.
func server1(t *testing.T, f *File) Server {
	t.Helper()
	for _, s := range f.All() {
		if s.Slot == 1 {
			return s
		}
	}
	t.Fatalf("no server in slot 1: %+v", f.All())
	return Server{}
}

// TestQuotedValuesSurviveARoundTrip guards the escaping asymmetry in the
// writer/parser pair: quoteValue escapes `"` and `\`, so the parser has to
// unescape them again. Before the fix the escaping was write-only, and a
// value grew another escaping level on every save/load cycle.
func TestQuotedValuesSurviveARoundTrip(t *testing.T) {
	t.Parallel()

	path := writeServers(t, "# 1)\nCOLAB_AGENT_URL=https://one.trycloudflare.com\n")

	const model = `model"x`
	const name = `a\b`

	f, err := LoadFrom(path)
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	if err := f.SetModel("1", model); err != nil {
		t.Fatalf("SetModel: %v", err)
	}
	if err := f.SetName("1", name); err != nil {
		t.Fatalf("SetName: %v", err)
	}
	if err := f.Save(); err != nil {
		t.Fatalf("Save: %v", err)
	}

	// Three cycles: a write-only escape compounds, so drift shows up quickly.
	for cycle := 1; cycle <= 3; cycle++ {
		got, err := LoadFrom(path)
		if err != nil {
			t.Fatalf("cycle %d LoadFrom: %v", cycle, err)
		}
		s := server1(t, got)
		if s.Model != model {
			t.Fatalf("cycle %d: Model = %q, want %q", cycle, s.Model, model)
		}
		if s.Name != name {
			t.Fatalf("cycle %d: Name = %q, want %q", cycle, s.Name, name)
		}
		if err := got.Save(); err != nil {
			t.Fatalf("cycle %d Save: %v", cycle, err)
		}
	}
}

// TestQuotedValueWithAnEmbeddedKeySurvives covers the joined-line splitter: a
// quoted value may contain the shape of an environment assignment ("prod
// BOX=1") without being cut in two at it.
func TestQuotedValueWithAnEmbeddedKeySurvives(t *testing.T) {
	t.Parallel()

	path := writeServers(t, "# 1)\nCOLAB_AGENT_URL=https://one.trycloudflare.com\n")

	const name = "prod BOX=1"

	f, err := LoadFrom(path)
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	if err := f.SetName("1", name); err != nil {
		t.Fatalf("SetName: %v", err)
	}
	if err := f.Save(); err != nil {
		t.Fatalf("Save: %v", err)
	}

	got, err := LoadFrom(path)
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	if s := server1(t, got); s.Name != name {
		t.Fatalf("Name = %q, want %q", s.Name, name)
	}
}

// TestPruneLeavesDisabledServersAlone is the regression test for the prune
// path: a disabled block never answers, so a prune that keys off
// reachability alone would delete a server the user switched off on purpose,
// taking its URL and API key with it.
func TestPruneLeavesDisabledServersAlone(t *testing.T) {
	t.Parallel()

	path := writeServers(t, `
COLAB_AGENT_URL=https://dead.trycloudflare.com
COLAB_AGENT_NAME=Dead

COLAB_AGENT_URL=https://off.trycloudflare.com
COLAB_AGENT_NAME=Off
COLAB_AGENT_DISABLED=1
`)

	f, err := LoadFrom(path)
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}

	probed := f.Active()
	if len(probed) != 1 || probed[0].Name != "Dead" {
		t.Fatalf("Active() = %+v, want only the enabled block", probed)
	}

	// The prune the CLI and the /connect dialog perform: nothing answered.
	alive := map[string]bool{}
	removed := f.RemoveWhere(func(s Server) bool { return s.Active() && !alive[s.URL] })
	if len(removed) != 1 || removed[0].Name != "Dead" {
		t.Fatalf("removed %+v, want only the enabled dead server", removed)
	}
	if err := f.Save(); err != nil {
		t.Fatalf("Save: %v", err)
	}

	after, err := LoadFrom(path)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if got := after.Configured(); len(got) != 1 || got[0].Name != "Off" {
		t.Fatalf("after prune Configured() = %+v, want the disabled server kept", got)
	}
}
