package colab

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseTemplate(t *testing.T) {
	t.Parallel()
	f := Parse("/tmp/servers.env", []byte(template))
	if got := len(f.All()); got != 1 {
		t.Fatalf("template has %d blocks, want 1", got)
	}
	if got := len(f.Configured()); got != 0 {
		t.Errorf("Configured() = %d, want 0 for an empty template", got)
	}
}

func TestParseRepeatedBlocks(t *testing.T) {
	t.Parallel()
	src := `
# my colab servers
# 1)
COLAB_AGENT_URL=https://one.trycloudflare.com
COLAB_AGENT_MODEL=Qwen4-35B

# 2)
COLAB_AGENT_URL=https://two.trycloudflare.com
COLAB_AGENT_MODEL=

# 3)
COLAB_AGENT_URL=
COLAB_AGENT_MODEL=
`
	f := Parse("/tmp/servers.env", []byte(src))
	got := f.Configured()
	if len(got) != 2 {
		t.Fatalf("Configured() = %d servers, want 2: %+v", len(got), got)
	}
	if got[0].Slot != 1 || got[0].URL != "https://one.trycloudflare.com" || got[0].Model != "Qwen4-35B" {
		t.Errorf("server 1 = %+v", got[0])
	}
	if got[1].Slot != 2 || got[1].Model != "" {
		t.Errorf("server 2 = %+v", got[1])
	}
	if f.Len() != 3 {
		t.Errorf("Len() = %d, want 3 blocks parsed", f.Len())
	}
}

func TestParseForgivingSyntax(t *testing.T) {
	t.Parallel()
	src := strings.Join([]string{
		`export COLAB_AGENT_URL="https://quoted.trycloudflare.com"   # inline comment`,
		`COLAB_AGENT_MODEL='Model With Spaces'`,
		`COLAB_AGENT_NAME=`,
		`colab_agent_api_key = token # lower case key, spaces around =`,
		`COLAB_AGENT_CONTEXT_WINDOW=65536`,
		`COLAB_AGENT_TAGS=fast, colab, uncensored`,
		`COLAB_AGENT_EFFORT=XHIGH`,
		`COLAB_AGENT_URL_2=https://numbered.trycloudflare.com \`,
		`COLAB_AGENT_MODEL_2=NumberedModel`,
		`COLAB_AGENT_DISABLED_3=true`,
		`COLAB_AGENT_URL_3=https://disabled.trycloudflare.com`,
	}, "\r\n")

	f := Parse("/tmp/servers.env", []byte(src))
	all := f.All()
	if len(all) != 3 {
		t.Fatalf("parsed %d blocks, want 3: %+v", len(all), all)
	}
	first := all[0]
	if first.URL != "https://quoted.trycloudflare.com" {
		t.Errorf("quoted URL = %q", first.URL)
	}
	if first.Model != "Model With Spaces" {
		t.Errorf("single-quoted model = %q", first.Model)
	}
	if first.Key != "token" {
		t.Errorf("api key = %q, want token", first.Key)
	}
	if first.ContextWindow != 65536 {
		t.Errorf("context window = %d", first.ContextWindow)
	}
	if len(first.Tags) != 3 {
		t.Errorf("tags = %v, want 3", first.Tags)
	}
	if first.Effort != "xhigh" {
		t.Errorf("effort = %q, want xhigh (lower-cased)", first.Effort)
	}
	if all[1].URL != "https://numbered.trycloudflare.com" || all[1].Model != "NumberedModel" {
		t.Errorf("numbered block = %+v", all[1])
	}
	if !all[2].Disabled {
		t.Errorf("block 3 should be disabled: %+v", all[2])
	}
	if got := len(f.Active()); got != 2 {
		t.Errorf("Active() = %d, want 2 (disabled server excluded)", got)
	}
}

func TestParseCommentsAreNotAssignments(t *testing.T) {
	t.Parallel()
	src := "# COLAB_AGENT_URL=https://commented-out.trycloudflare.com\n" +
		"COLAB_AGENT_URL=https://real.trycloudflare.com\n"
	f := Parse("/tmp/servers.env", []byte(src))
	got := f.Configured()
	if len(got) != 1 || got[0].URL != "https://real.trycloudflare.com" {
		t.Fatalf("Configured() = %+v, want only the uncommented server", got)
	}
}

func TestAddUsesEmptySlotThenAppends(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "servers.env")
	f := Parse(path, []byte(template))

	slot, err := f.Add("https://first.trycloudflare.com")
	if err != nil {
		t.Fatalf("Add() error = %v", err)
	}
	if slot != 1 {
		t.Errorf("first Add landed in slot %d, want 1 (the template's empty block)", slot)
	}
	slot, err = f.Add("https://second.trycloudflare.com")
	if err != nil {
		t.Fatalf("Add() error = %v", err)
	}
	if slot != 2 {
		t.Errorf("second Add landed in slot %d, want 2", slot)
	}
	if err := f.Save(); err != nil {
		t.Fatalf("Save() error = %v", err)
	}

	reloaded, err := LoadFrom(path)
	if err != nil {
		t.Fatalf("LoadFrom() error = %v", err)
	}
	got := reloaded.Configured()
	if len(got) != 2 {
		t.Fatalf("reloaded %d servers, want 2: %+v", len(got), got)
	}
	if got[0].URL != "https://first.trycloudflare.com" || got[1].URL != "https://second.trycloudflare.com" {
		t.Errorf("reloaded servers = %+v", got)
	}
	// The template's comments must survive an edit.
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "crush-colab — Google Colab model servers") {
		t.Error("editing the file dropped its header comment")
	}
}

func TestAddRejectsRubbish(t *testing.T) {
	t.Parallel()
	f := Parse("/tmp/servers.env", []byte(template))
	for _, bad := range []string{"", "  ", "not-a-url", "ftp://example.com", "https://", "https://a b.com"} {
		if _, err := f.Add(bad); err == nil {
			t.Errorf("Add(%q) should have failed", bad)
		}
	}
}

func TestAddIsIdempotent(t *testing.T) {
	t.Parallel()
	f := Parse("/tmp/servers.env", []byte(template))
	slot, err := f.Add("https://one.trycloudflare.com")
	if err != nil {
		t.Fatal(err)
	}
	again, err := f.Add("https://one.trycloudflare.com/")
	if err != nil {
		t.Fatal(err)
	}
	if again != slot {
		t.Errorf("re-adding the same URL gave slot %d, want %d", again, slot)
	}
	if len(f.Configured()) != 1 {
		t.Errorf("Configured() = %d, want 1", len(f.Configured()))
	}
}

func TestAddStopsAtTenServers(t *testing.T) {
	t.Parallel()
	f := Parse("/tmp/servers.env", []byte(template))
	for i := range MaxServers {
		if _, err := f.Add(urlFor(i)); err != nil {
			t.Fatalf("Add #%d error = %v", i+1, err)
		}
	}
	if _, err := f.Add("https://one-too-many.trycloudflare.com"); err == nil {
		t.Fatal("the eleventh server should be refused")
	}
	if got := len(f.Configured()); got != MaxServers {
		t.Errorf("Configured() = %d, want %d", got, MaxServers)
	}
	if err := f.Save(); err != nil {
		t.Fatal(err)
	}
	if got := len(f.Configured()); got != MaxServers {
		t.Errorf("after save, Configured() = %d, want %d", got, MaxServers)
	}
}

func TestRemoveAndRemoveAll(t *testing.T) {
	t.Parallel()
	f := Parse("/tmp/servers.env", []byte(template))
	_, _ = f.Add("https://one.trycloudflare.com")
	_, _ = f.Add("https://two.trycloudflare.com")
	_ = f.SetModel("https://two.trycloudflare.com", "Model-Two")

	removed, err := f.Remove("two")
	if err != nil {
		t.Fatalf("Remove() error = %v", err)
	}
	if removed.URL != "https://two.trycloudflare.com" {
		t.Errorf("removed %+v", removed)
	}
	got := f.Configured()
	if len(got) != 1 || got[0].URL != "https://one.trycloudflare.com" {
		t.Fatalf("after Remove, Configured() = %+v", got)
	}

	if n := f.RemoveAll(); n != 1 {
		t.Errorf("RemoveAll() = %d, want 1", n)
	}
	if got := len(f.Configured()); got != 0 {
		t.Errorf("after RemoveAll, Configured() = %d", got)
	}
	// The blocks themselves stay, so the slots can be reused.
	if _, err := f.Add("https://three.trycloudflare.com"); err != nil {
		t.Errorf("Add after RemoveAll failed: %v", err)
	}
}

func TestRemoveWhere(t *testing.T) {
	t.Parallel()
	f := Parse("/tmp/servers.env", []byte(template))
	_, _ = f.Add("https://keep.trycloudflare.com")
	_, _ = f.Add("https://drop.trycloudflare.com")
	removed := f.RemoveWhere(func(s Server) bool { return strings.Contains(s.URL, "drop") })
	if len(removed) != 1 {
		t.Fatalf("RemoveWhere removed %d, want 1", len(removed))
	}
	if got := f.Configured(); len(got) != 1 || got[0].URL != "https://keep.trycloudflare.com" {
		t.Errorf("Configured() = %+v", got)
	}
}

func TestFind(t *testing.T) {
	t.Parallel()
	f := Parse("/tmp/servers.env", []byte(template))
	_, _ = f.Add("https://alpha-host.trycloudflare.com")
	_, _ = f.Add("https://beta-host.trycloudflare.com")
	_ = f.SetModel("2", "Qwen4-35B-A3B-Uncensored")

	for _, key := range []string{"1", "alpha-host.trycloudflare.com", "https://alpha-host.trycloudflare.com", "alpha"} {
		s, ok := f.Find(key)
		if !ok || s.Slot != 1 {
			t.Errorf("Find(%q) = %+v ok=%v, want slot 1", key, s, ok)
		}
	}
	if s, ok := f.Find("Qwen4-35B-A3B-Uncensored"); !ok || s.Slot != 2 {
		t.Errorf("Find by model name = %+v ok=%v, want slot 2", s, ok)
	}
	if _, ok := f.Find("nope.trycloudflare.com"); ok {
		t.Error("Find() matched a server that does not exist")
	}
}

func TestSetModelOnBlockWithoutTheKey(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "servers.env")
	f := Parse(path, []byte("COLAB_AGENT_URL=https://one.trycloudflare.com\n"))
	if err := f.SetModel("1", "Detected-Model"); err != nil {
		t.Fatalf("SetModel() error = %v", err)
	}
	if err := f.Save(); err != nil {
		t.Fatal(err)
	}
	reloaded, err := LoadFrom(path)
	if err != nil {
		t.Fatal(err)
	}
	got := reloaded.Configured()
	if len(got) != 1 || got[0].Model != "Detected-Model" {
		t.Fatalf("model was not written: %+v", got)
	}
}

func TestBaseURL(t *testing.T) {
	t.Parallel()
	tests := []struct{ in, want string }{
		{"https://x.trycloudflare.com", "https://x.trycloudflare.com/v1"},
		{"https://x.trycloudflare.com/", "https://x.trycloudflare.com/v1"},
		{"https://x.trycloudflare.com/v1", "https://x.trycloudflare.com/v1"},
		{"https://x.trycloudflare.com/v1/", "https://x.trycloudflare.com/v1"},
		{"http://127.0.0.1:8080", "http://127.0.0.1:8080/v1"},
	}
	for _, tt := range tests {
		s := Server{URL: tt.in}
		if got := s.BaseURL(); got != tt.want {
			t.Errorf("BaseURL(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestLoadMissingFileGivesTemplate(t *testing.T) {
	t.Parallel()
	f, err := LoadFrom(filepath.Join(t.TempDir(), "nope", "servers.env"))
	if err != nil {
		t.Fatalf("LoadFrom() error = %v", err)
	}
	if f.Len() == 0 {
		t.Error("a missing file should yield the template, not an empty file")
	}
	if err := f.Save(); err != nil {
		t.Fatalf("Save() to a missing directory should create it: %v", err)
	}
	if _, err := os.Stat(f.Path()); err != nil {
		t.Errorf("file was not created: %v", err)
	}
}

func urlFor(i int) string {
	return "https://server-" + string(rune('a'+i)) + ".trycloudflare.com"
}

// The Colab notebooks print the two keys joined by a trailing backslash, and
// users paste that shape straight into servers.env. Editing one key must not
// overwrite the other: both used to map to the same physical line.
func TestEditKeepsJoinedContinuationLines(t *testing.T) {
	t.Parallel()
	src := "COLAB_AGENT_URL=https://joined.trycloudflare.com \\\nCOLAB_AGENT_MODEL=Qwen\n"
	f := Parse("/tmp/servers.env", []byte(src))
	if got := f.Configured(); len(got) != 1 || got[0].URL != "https://joined.trycloudflare.com" {
		t.Fatalf("parsed %+v", got)
	}

	if err := f.SetModel("1", "Detected-Model"); err != nil {
		t.Fatalf("SetModel() error = %v", err)
	}
	got := f.Configured()
	if len(got) != 1 {
		t.Fatalf("after SetModel, Configured() = %+v", got)
	}
	if got[0].URL != "https://joined.trycloudflare.com" {
		t.Errorf("SetModel clobbered the URL: %q", got[0].URL)
	}
	if got[0].Model != "Detected-Model" {
		t.Errorf("Model = %q, want Detected-Model", got[0].Model)
	}

	if err := f.SetName("1", "Prod Box"); err != nil {
		t.Fatalf("SetName() error = %v", err)
	}
	got = f.Configured()
	if len(got) != 1 || got[0].URL != "https://joined.trycloudflare.com" || got[0].Name != "Prod Box" {
		t.Fatalf("after SetName, server = %+v", got)
	}
	if strings.Contains(strings.Join(f.lines, "\n"), "\\\n") {
		t.Errorf("rewritten file still has a continuation:\n%s", strings.Join(f.lines, "\n"))
	}
}

// Removing a server must clear every key crush-colab owns, so a later server
// that reuses the block cannot inherit the old one's bearer token or overrides.
func TestRemoveClearsEveryManagedKey(t *testing.T) {
	t.Parallel()
	src := strings.Join([]string{
		"COLAB_AGENT_URL=https://old.trycloudflare.com",
		"COLAB_AGENT_MODEL=Old-Model",
		"COLAB_AGENT_NAME=prod",
		"COLAB_AGENT_API_KEY=sk-secret",
		"COLAB_AGENT_CONTEXT_WINDOW=98304",
		"COLAB_AGENT_MAX_OUTPUT=4096",
		"COLAB_AGENT_EFFORT=high",
		"COLAB_AGENT_TAGS=prod,gpu",
		"COLAB_AGENT_DISABLED=0",
		"",
	}, "\n")
	f := Parse("/tmp/servers.env", []byte(src))
	if _, err := f.Remove("old"); err != nil {
		t.Fatalf("Remove() error = %v", err)
	}
	slot, err := f.Add("https://new.trycloudflare.com")
	if err != nil {
		t.Fatalf("Add() error = %v", err)
	}
	got, ok := f.Find(itoa(slot))
	if !ok {
		t.Fatalf("Find(%d) failed", slot)
	}
	if got.Key != "" || got.Name != "" || got.Effort != "" || got.ContextWindow != 0 ||
		got.MaxOutput != 0 || len(got.Tags) != 0 || got.Disabled {
		t.Errorf("reused block inherited stale fields: %+v", got)
	}
	if strings.Contains(strings.Join(f.lines, "\n"), "sk-secret") {
		t.Errorf("removed server's API key is still in the file:\n%s", strings.Join(f.lines, "\n"))
	}
}

func TestAddNormalisesV1Suffix(t *testing.T) {
	t.Parallel()
	f := Parse("/tmp/servers.env", []byte(template))
	first, err := f.Add("https://one.trycloudflare.com")
	if err != nil {
		t.Fatal(err)
	}
	second, err := f.Add("https://one.trycloudflare.com/v1")
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Errorf("Add(/v1) made a duplicate server: %d then %d", first, second)
	}
	if got := len(f.Configured()); got != 1 {
		t.Errorf("Configured() = %d, want 1", got)
	}
	if _, err := f.Remove("https://one.trycloudflare.com/v1"); err != nil {
		t.Errorf("Remove(/v1) did not match the stored URL: %v", err)
	}
	if got := len(f.Configured()); got != 0 {
		t.Errorf("after Remove(/v1), Configured() = %d", got)
	}
}

// A block written with numbered keys must get numbered insertions, or a new
// key would land in whichever positional block happens to sit at the end.
func TestInsertIntoNumberedBlockUsesNumberedKey(t *testing.T) {
	t.Parallel()
	src := "COLAB_AGENT_URL_3=https://three.trycloudflare.com\n"
	f := Parse("/tmp/servers.env", []byte(src))
	if err := f.SetModel("3", "Numbered-Model"); err != nil {
		t.Fatalf("SetModel() error = %v", err)
	}
	s, ok := f.Find("3")
	if !ok || s.Model != "Numbered-Model" {
		t.Fatalf("slot 3 = %+v ok=%v", s, ok)
	}
	if !strings.Contains(strings.Join(f.lines, "\n"), "COLAB_AGENT_MODEL_3=") {
		t.Errorf("inserted an anonymous key into a numbered block:\n%s", strings.Join(f.lines, "\n"))
	}
}
