// Package colab teaches crush-colab about models served from Google Colab.
//
// A Colab notebook runs llama-server (llama.cpp) on a T4 GPU and publishes it
// through a Cloudflare quick tunnel, giving an OpenAI-compatible endpoint at
// https://<something>.trycloudflare.com. This package owns everything about
// those endpoints: the user-editable server list, probing a tunnel to learn
// what it serves, turning endpoints into crush providers, watching them for
// failure, and failing over to a healthy one without losing the conversation.
package colab

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/charmbracelet/crush/internal/fsext"
	"github.com/charmbracelet/crush/internal/home"
)

// MaxServers is how many Colab servers we accept. The user asked for ten.
const MaxServers = 10

// ServersEnvFile is the file name inside the crush-colab config directory.
const ServersEnvFile = "servers.env"

// EnvServersPath overrides the servers file location.
const EnvServersPath = "CRUSH_COLAB_SERVERS"

// Server is one Colab endpoint, as written in the servers file.
type Server struct {
	Slot int // 1..MaxServers, the block number in the file

	URL   string
	Model string // model id hint; empty means "detect from the tunnel"
	Name  string // display label; empty means "use the detected model id"
	Key   string `json:"-"` // bearer token, if the tunnel needs one; never cached

	// Optional overrides. Zero means "use whatever the tunnel reports".
	ContextWindow int
	MaxOutput     int

	Effort   string // preferred reasoning tier for this server
	Tags     []string
	Disabled bool
}

func newServer(slot int) *Server { return &Server{Slot: slot} }

// Configured reports whether the block has a URL the user cares about.
func (s Server) Configured() bool { return strings.TrimSpace(s.URL) != "" }

// Active reports whether a server is one we would actually talk to: enabled
// by the user and holding a usable URL.
//
// Anything that removes servers by "did it answer?" must test this first. A
// disabled block never answers, so pruning on reachability alone would delete
// a server the user switched off on purpose, taking its URL and API key with
// it.
func (s Server) Active() bool { return !s.Disabled && ValidURL(s.URL) }

// Label is what the UI shows for a server: NAME if set, else the model hint,
// else the host. The host keeps entries distinguishable before the first probe.
func (s Server) Label() string {
	switch {
	case strings.TrimSpace(s.Name) != "":
		return strings.TrimSpace(s.Name)
	case strings.TrimSpace(s.Model) != "":
		return strings.TrimSpace(s.Model)
	default:
		return s.Host()
	}
}

// Host returns the tunnel host without scheme, for compact display.
func (s Server) Host() string {
	u, err := url.Parse(s.URL)
	if err != nil || u.Host == "" {
		return strings.TrimSpace(s.URL)
	}
	return u.Host
}

// BaseURL is the OpenAI-compatible base URL crush talks to. llama-server serves
// /v1, and users paste the bare tunnel URL, so both forms are normalised.
func (s Server) BaseURL() string {
	raw := strings.TrimSpace(s.URL)
	if raw == "" {
		return ""
	}
	raw = strings.TrimRight(raw, "/")
	if len(raw) >= 3 && strings.EqualFold(raw[len(raw)-3:], "/v1") {
		return raw
	}
	return raw + "/v1"
}

// File is a parsed servers.env plus the raw lines, so edits preserve the
// user's comments, ordering and blank lines.
type File struct {
	path    string
	lines   []string
	servers []Server
	// assigns records where each parsed key lives in lines, so an edit rewrites
	// the one segment that changed instead of guessing at line numbers.
	assigns map[int][]assignment
	eol     string
}

// Path returns the servers file location, honouring CRUSH_COLAB_SERVERS.
func Path() string {
	if p := strings.TrimSpace(os.Getenv(EnvServersPath)); p != "" {
		return home.Long(p)
	}
	return filepath.Join(home.Config(), "crush-colab", ServersEnvFile)
}

const template = `# crush-colab — Google Colab model servers
#
# Paste the Cloudflare tunnel URL your Colab notebook printed next to
# COLAB_AGENT_URL. Leave COLAB_AGENT_MODEL empty and the model name,
# context window and reasoning levels are detected from the tunnel.
#
# Ten blocks are allowed; an empty URL means "ignore this block".
# Comments, blank lines and extra keys survive when crush-colab edits this
# file for you (/connect, "crush-colab model add ...").
#
# Optional keys per block: COLAB_AGENT_NAME, COLAB_AGENT_API_KEY,
# COLAB_AGENT_CONTEXT_WINDOW, COLAB_AGENT_MAX_OUTPUT, COLAB_AGENT_EFFORT.

# ---------------------------------------------------------------------------
# 1)
COLAB_AGENT_URL=
COLAB_AGENT_MODEL=
`

// NewFile returns an in-memory file containing the template.
func NewFile() *File {
	f := &File{path: Path(), eol: "\n"}
	f.lines = strings.Split(strings.TrimRight(template, "\n"), "\n")
	f.rebuild()
	return f
}

// Load reads the servers file. A missing file is not an error: the caller gets
// the template bound to the default path, ready to be created on first save.
func Load() (*File, error) { return LoadFrom(Path()) }

// LoadFrom reads a specific servers file.
func LoadFrom(path string) (*File, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		f := NewFile()
		f.path = path
		return f, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	f := &File{path: path, eol: "\n"}
	f.lines = strings.Split(strings.TrimRight(text, "\n"), "\n")
	f.rebuild()
	return f, nil
}

func (f *File) rebuild() {
	f.servers, f.assigns = parse(strings.Join(f.lines, "\n"))
}

type assignment struct {
	key   string
	value string
	line  int // first physical line of the logical line
	end   int // last physical line of the logical line
	seg   int // index of this segment inside the logical line
	slot  int // explicit slot from a _N suffix; 0 when the key is anonymous
}

// Parse turns file contents into a File. Parsing is deliberately forgiving:
// users hand-edit this file, so we accept `export `, quotes, backslash line
// continuations, inline comments, CRLF, and both the numbered
// (COLAB_AGENT_URL_3) and repeated-block spellings.
func Parse(path string, raw []byte) *File {
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	f := &File{path: path, eol: "\n"}
	f.lines = strings.Split(strings.TrimRight(text, "\n"), "\n")
	f.rebuild()
	return f
}

func parse(text string) ([]Server, map[int][]assignment) {
	assigns := scan(text)

	bySlot := map[int]*Server{}
	bySlotAssigns := map[int][]assignment{}
	order := []int{}
	take := func(slot int) *Server {
		if s, ok := bySlot[slot]; ok {
			return s
		}
		s := newServer(slot)
		bySlot[slot] = s
		order = append(order, slot)
		return s
	}

	// Keys with an explicit slot number claim it first, so a positional block
	// can never take a slot another block named outright.
	for _, a := range assigns {
		if a.slot >= 1 && a.slot <= MaxServers {
			applyKey(take(a.slot), a)
			bySlotAssigns[a.slot] = append(bySlotAssigns[a.slot], a)
		}
	}

	// Everything anonymous is positional: a URL key opens a block, and the
	// keys after it describe that block. Blocks take the lowest free slots, so
	// a file that mixes "COLAB_AGENT_URL_3" with plain blocks still ends up
	// with every server in a distinct slot.
	var groups [][]assignment
	groupHasURL := false
	for _, a := range assigns {
		if a.slot > 0 {
			continue
		}
		// A URL opens a block, but only once the current one already has
		// one: keys written above the first URL (a model hint, a name)
		// belong to that block rather than to a block of their own.
		if isURLKey(a.key) && groupHasURL {
			groups = append(groups, nil)
			groupHasURL = false
		}
		if len(groups) == 0 {
			groups = append(groups, nil)
		}
		groups[len(groups)-1] = append(groups[len(groups)-1], a)
		if isURLKey(a.key) {
			groupHasURL = true
		}
	}
	next := 1
	for _, group := range groups {
		for next <= MaxServers && bySlot[next] != nil {
			next++
		}
		if next > MaxServers {
			break
		}
		s := take(next)
		for _, a := range group {
			applyKey(s, a)
		}
		bySlotAssigns[next] = append(bySlotAssigns[next], group...)
		next++
	}

	out := make([]Server, 0, len(order))
	for _, slot := range order {
		out = append(out, *bySlot[slot])
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Slot < out[j].Slot })
	return out, bySlotAssigns
}

func scan(text string) []assignment {
	rawLines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	var out []assignment

	// Join backslash continuations, remembering the first line of each logical
	// line, then split what is left into one assignment per KEY=... segment.
	// The split is what makes the copy-paste shape the Colab notebooks print
	// (two keys joined by a trailing backslash) behave as two servers' keys
	// rather than one long malformed value.
	for i := 0; i < len(rawLines); i++ {
		first := i
		line := rawLines[i]
		for strings.HasSuffix(strings.TrimRight(line, " \t"), "\\") && i+1 < len(rawLines) {
			line = strings.TrimSuffix(strings.TrimRight(line, " \t"), "\\") + " " + strings.TrimSpace(rawLines[i+1])
			i++
		}
		for segIdx, segment := range splitSegments(stripComment(line)) {
			key, value, ok := splitAssignment(segment)
			if !ok {
				continue
			}
			base, slot, _ := splitSlotSuffix(key)
			out = append(out, assignment{key: base, value: value, line: first, end: i, seg: segIdx, slot: slot})
		}
	}
	return out
}

// splitSegments cuts a joined logical line into KEY=VALUE segments. A new
// segment starts at an environment-style key (upper case, digits and
// underscores) preceded by whitespace, which is exactly how a value that
// swallowed the next line looks.
func splitSegments(line string) []string {
	var (
		out   []string
		start int
		quote byte
	)
	for i := 0; i < len(line); i++ {
		// Text inside quotes is one value: a quoted label such as
		// "prod BOX=1" must not be cut at the embedded KEY= shape.
		if quote != 0 {
			if line[i] == quote {
				quote = 0
			}
			continue
		}
		if line[i] == '"' || line[i] == '\'' {
			quote = line[i]
			continue
		}
		if i > 0 && (line[i-1] == ' ' || line[i-1] == '\t') && isEnvKeyStart(line[i]) {
			// Look ahead for the '=' that makes this a key rather than a word.
			j := i
			for j < len(line) && isEnvKeyChar(line[j]) {
				j++
			}
			if j < len(line) && line[j] == '=' {
				out = append(out, line[start:i])
				start = i
			}
		}
	}
	out = append(out, line[start:])
	return out
}

func isEnvKeyStart(c byte) bool {
	return c == '_' || (c >= 'A' && c <= 'Z')
}

func isEnvKeyChar(c byte) bool {
	return isEnvKeyStart(c) || (c >= '0' && c <= '9')
}

func isURLKey(key string) bool {
	switch key {
	case "COLAB_AGENT_URL", "COLAB_URL", "COLAB_SERVER", "COLAB_CLI_URL", "COLAB_ENDPOINT":
		return true
	}
	return false
}

func applyKey(s *Server, a assignment) {
	switch a.key {
	case "COLAB_AGENT_URL", "COLAB_URL", "COLAB_SERVER", "COLAB_CLI_URL", "COLAB_ENDPOINT":
		s.URL = a.value
	case "COLAB_AGENT_MODEL", "COLAB_MODEL", "COLAB_CLI_MODEL":
		s.Model = a.value
	case "COLAB_AGENT_NAME", "COLAB_NAME", "COLAB_LABEL":
		s.Name = a.value
	case "COLAB_AGENT_API_KEY", "COLAB_API_KEY", "COLAB_TOKEN", "COLAB_AGENT_TOKEN":
		s.Key = a.value
	case "COLAB_AGENT_CONTEXT_WINDOW", "COLAB_CONTEXT_WINDOW", "COLAB_AGENT_CONTEXT", "COLAB_N_CTX":
		s.ContextWindow = atoi(a.value)
	case "COLAB_AGENT_MAX_OUTPUT", "COLAB_MAX_OUTPUT", "COLAB_AGENT_MAX_TOKENS", "COLAB_MAX_TOKENS":
		s.MaxOutput = atoi(a.value)
	case "COLAB_AGENT_TAGS", "COLAB_TAGS":
		s.Tags = splitTags(a.value)
	case "COLAB_AGENT_EFFORT", "COLAB_EFFORT", "COLAB_AGENT_REASONING_EFFORT":
		s.Effort = strings.ToLower(strings.TrimSpace(a.value))
	case "COLAB_AGENT_DISABLED", "COLAB_DISABLED":
		s.Disabled = isTruthy(a.value)
	}
}

// splitSlotSuffix pulls a trailing _1.._10 slot number off a key.
func splitSlotSuffix(key string) (base string, slot int, ok bool) {
	i := strings.LastIndex(key, "_")
	if i <= 0 || i == len(key)-1 {
		return key, 0, false
	}
	n, err := strconv.Atoi(key[i+1:])
	if err != nil || n < 1 || n > MaxServers {
		return key, 0, false
	}
	return key[:i], n, true
}

// stripComment removes a trailing comment that is not inside quotes.
func stripComment(line string) string {
	var quote byte
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '\'' || c == '"':
			quote = c
		case c == '#':
			if i == 0 || line[i-1] == ' ' || line[i-1] == '\t' {
				return line[:i]
			}
		}
	}
	return line
}

func splitAssignment(line string) (key, value string, ok bool) {
	line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "export "))
	if line == "" {
		return "", "", false
	}
	eq := strings.IndexByte(line, '=')
	if eq <= 0 {
		return "", "", false
	}
	key = strings.ToUpper(strings.TrimSpace(line[:eq]))
	value = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(line[eq+1:]), "\\"))
	if len(value) >= 2 {
		switch {
		case value[0] == '"' && value[len(value)-1] == '"':
			// quoteValue escapes backslashes and quotes when it writes a
			// value, so undo exactly that here. Without it a value holding a
			// `"` or a `\` gains an escaping level on every save/load cycle
			// ("model\"x" reloads as `model\"x` and grows from there).
			value = unescapeDoubleQuoted(value[1 : len(value)-1])
		case value[0] == '\'' && value[len(value)-1] == '\'':
			// Single quotes are literal in this format.
			value = value[1 : len(value)-1]
		}
	}
	return key, strings.TrimSpace(value), true
}

// unescapeDoubleQuoted reverses quoteValue's escaping of `\` and `"`.
func unescapeDoubleQuoted(s string) string {
	if !strings.ContainsRune(s, '\\') {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) && (s[i+1] == '\\' || s[i+1] == '"') {
			i++
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func atoi(s string) int {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n < 0 {
		return 0
	}
	return n
}

func isTruthy(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "1", "true", "yes", "on", "y":
		return true
	}
	return false
}

func splitTags(s string) []string {
	fields := strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == ';' })
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		if f = strings.TrimSpace(f); f != "" {
			out = append(out, f)
		}
	}
	return out
}

// managedFields lists every key crush-colab writes, in the order a key the
// block does not have yet is appended.
var managedFields = []string{
	"url", "model", "name", "key", "context_window", "max_output",
	"tags", "effort", "disabled",
}

// canonicalField maps every spelling accepted by applyKey to the one field it
// sets, so an edit can find the key however the user wrote it.
var canonicalField = map[string]string{
	"COLAB_AGENT_URL": "url", "COLAB_URL": "url", "COLAB_SERVER": "url",
	"COLAB_CLI_URL": "url", "COLAB_ENDPOINT": "url",
	"COLAB_AGENT_MODEL": "model", "COLAB_MODEL": "model", "COLAB_CLI_MODEL": "model",
	"COLAB_AGENT_NAME": "name", "COLAB_NAME": "name", "COLAB_LABEL": "name",
	"COLAB_AGENT_API_KEY": "key", "COLAB_API_KEY": "key", "COLAB_TOKEN": "key",
	"COLAB_AGENT_TOKEN":          "key",
	"COLAB_AGENT_CONTEXT_WINDOW": "context_window", "COLAB_CONTEXT_WINDOW": "context_window",
	"COLAB_AGENT_CONTEXT": "context_window", "COLAB_N_CTX": "context_window",
	"COLAB_AGENT_MAX_OUTPUT": "max_output", "COLAB_MAX_OUTPUT": "max_output",
	"COLAB_AGENT_MAX_TOKENS": "max_output", "COLAB_MAX_TOKENS": "max_output",
	"COLAB_AGENT_TAGS": "tags", "COLAB_TAGS": "tags",
	"COLAB_AGENT_EFFORT": "effort", "COLAB_EFFORT": "effort",
	"COLAB_AGENT_REASONING_EFFORT": "effort",
	"COLAB_AGENT_DISABLED":         "disabled", "COLAB_DISABLED": "disabled",
}

// insertKey is the spelling used for a key the block does not have yet.
var insertKey = map[string]string{
	"url": "COLAB_AGENT_URL", "model": "COLAB_AGENT_MODEL",
	"name": "COLAB_AGENT_NAME", "key": "COLAB_AGENT_API_KEY",
	"context_window": "COLAB_AGENT_CONTEXT_WINDOW",
	"max_output":     "COLAB_AGENT_MAX_OUTPUT",
	"tags":           "COLAB_AGENT_TAGS",
	"effort":         "COLAB_AGENT_EFFORT",
	"disabled":       "COLAB_AGENT_DISABLED",
}

// hasField reports whether a block has a key for a field in the file.
func (f *File) hasField(slot int, field string) bool {
	for _, a := range f.assigns[slot] {
		if got, ok := canonicalField[a.key]; ok && got == field {
			return true
		}
	}
	return false
}

// quoteValue renders a value for the env-style file, quoting it when a bare
// value would be re-parsed differently (spaces, comment markers, quotes).
func quoteValue(v string) string {
	if v == "" || !strings.ContainsAny(v, " \t#\"'\\") {
		return v
	}
	v = strings.ReplaceAll(v, `\`, `\\`)
	v = strings.ReplaceAll(v, `"`, `\"`)
	return `"` + v + `"`
}

// replaceSegmentValue swaps the value of one KEY=VALUE segment, keeping the
// user's spelling of the key and any "export " prefix.
func replaceSegmentValue(segment, value string) string {
	seg := strings.TrimLeft(segment, " \t")
	eq := strings.IndexByte(seg, '=')
	if eq <= 0 {
		return segment
	}
	return seg[:eq+1] + value
}

// rewriteBlock applies value changes to one block, keyed by field name. Keys
// the block already has are edited where they stand, including keys that share
// a physical line through backslash continuations; keys it does not have are
// inserted after its last line. The file is re-parsed afterwards, so line
// bookkeeping can never drift.
func (f *File) rewriteBlock(slot int, changes map[string]string) {
	if len(changes) == 0 {
		return
	}
	type span struct{ start, end int }
	seen := map[span]bool{}
	var spans []span
	for _, a := range f.assigns[slot] {
		s := span{a.line, a.end}
		if !seen[s] {
			seen[s] = true
			spans = append(spans, s)
		}
	}
	// Edit from the bottom up so earlier line numbers stay valid.
	sort.Slice(spans, func(i, j int) bool { return spans[i].start > spans[j].start })

	applied := map[string]bool{}
	for _, s := range spans {
		joined := f.lines[s.start]
		for i := s.start + 1; i <= s.end && i < len(f.lines); i++ {
			joined = strings.TrimSuffix(strings.TrimRight(joined, " \t"), "\\") + " " + strings.TrimSpace(f.lines[i])
		}
		var out []string
		for _, segment := range splitSegments(stripComment(joined)) {
			key, _, ok := splitAssignment(segment)
			if ok {
				if field, known := canonicalField[key]; known {
					if value, want := changes[field]; want {
						segment = replaceSegmentValue(segment, quoteValue(value))
						applied[field] = true
					}
				}
			}
			if segment = strings.TrimSpace(segment); segment != "" {
				out = append(out, segment)
			}
		}
		if len(out) == 0 {
			out = []string{""}
		}
		rest := append([]string(nil), f.lines[s.end+1:]...)
		f.lines = append(f.lines[:s.start], append(out, rest...)...)
	}
	f.rebuild()

	var missing []string
	for _, field := range managedFields {
		if _, want := changes[field]; want && !applied[field] {
			missing = append(missing, field)
		}
	}
	if len(missing) == 0 {
		return
	}
	explicit := false
	pos := -1
	for _, a := range f.assigns[slot] {
		if a.slot > 0 {
			explicit = true
		}
		if a.end > pos {
			pos = a.end
		}
	}
	if pos < 0 {
		pos = len(f.lines) - 1
	}
	var added []string
	for _, field := range missing {
		key := insertKey[field]
		if explicit {
			key = fmt.Sprintf("%s_%d", key, slot)
		}
		added = append(added, key+"="+quoteValue(changes[field]))
	}
	tail := append([]string(nil), f.lines[pos+1:]...)
	f.lines = append(f.lines[:pos+1], append(added, tail...)...)
	f.rebuild()
}

// blankBlock clears every key crush-colab owns in one block, keeping the block
// (and its slot) in place. Clearing all of them, not just the URL, is what
// stops a removed server's name, token or overrides leaking into the next
// server that reuses the block.
func (f *File) blankBlock(slot int) {
	changes := map[string]string{}
	for _, a := range f.assigns[slot] {
		if field, ok := canonicalField[a.key]; ok {
			changes[field] = ""
		}
	}
	f.rewriteBlock(slot, changes)
}

// sameEndpoint compares two tunnel URLs, ignoring case, a trailing slash and a
// trailing /v1, which llama-server frontends accept in both forms.
func sameEndpoint(a, b string) bool {
	return strings.EqualFold(normalizeEndpoint(a), normalizeEndpoint(b))
}

func normalizeEndpoint(u string) string {
	u = strings.TrimSpace(u)
	u = strings.TrimRight(u, "/")
	if len(u) >= 3 && strings.EqualFold(u[len(u)-3:], "/v1") {
		u = strings.TrimRight(u[:len(u)-3], "/")
	}
	return u
}

// All returns every parsed block, including empty, disabled and malformed ones.
func (f *File) All() []Server { return append([]Server(nil), f.servers...) }

// Configured returns blocks with a URL set, whether or not it is reachable.
func (f *File) Configured() []Server {
	out := make([]Server, 0, len(f.servers))
	for _, s := range f.servers {
		if s.Configured() {
			out = append(out, s)
		}
	}
	return out
}

// Active returns the servers worth talking to: enabled and with a usable URL.
func (f *File) Active() []Server {
	out := make([]Server, 0, len(f.servers))
	for _, s := range f.servers {
		if !s.Active() {
			continue
		}
		out = append(out, s)
	}
	return out
}

// Len is the number of parsed server blocks.
func (f *File) Len() int { return len(f.servers) }

// Path is where this file came from (or would be written to).
func (f *File) Path() string { return f.path }

// SetPath rebinds the file to a different location.
func (f *File) SetPath(p string) { f.path = p }

// Implausible reports why a URL cannot be used, or "" when it looks fine.
func Implausible(u string) string {
	u = strings.TrimSpace(u)
	if u == "" {
		return "empty URL"
	}
	if strings.ContainsAny(u, " \t") {
		return "URL contains whitespace"
	}
	parsed, err := url.Parse(u)
	if err != nil {
		return fmt.Sprintf("not a URL: %v", err)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "URL must start with http:// or https://"
	}
	if parsed.Host == "" {
		return "URL has no host"
	}
	return ""
}

// ValidURL reports whether a URL looks usable.
func ValidURL(u string) bool { return Implausible(u) == "" }

// Find returns the configured server whose URL, host, label, model or slot
// matches key. Matching is loose so users can type a number, a host, a model
// name or a full URL.
func (f *File) Find(key string) (Server, bool) {
	key = strings.TrimSpace(key)
	if key == "" {
		return Server{}, false
	}
	if n, err := strconv.Atoi(key); err == nil {
		for _, s := range f.servers {
			if s.Slot == n && s.Configured() {
				return s, true
			}
		}
	}
	if s, ok := f.exact(key); ok {
		return s, true
	}
	needle := strings.ToLower(key)
	for _, s := range f.servers {
		if !s.Configured() {
			continue
		}
		for _, c := range []string{s.URL, s.Model, s.Name} {
			if strings.Contains(strings.ToLower(c), needle) {
				return s, true
			}
		}
	}
	return Server{}, false
}

// exact matches a configured server on an exact URL, host, model, label or slot.
func (f *File) exact(key string) (Server, bool) {
	trimmed := strings.TrimRight(key, "/")
	for _, s := range f.servers {
		if !s.Configured() {
			continue
		}
		if sameEndpoint(s.URL, key) ||
			strings.EqualFold(s.Host(), trimmed) ||
			strings.EqualFold(strings.TrimSpace(s.Model), trimmed) ||
			strings.EqualFold(strings.TrimSpace(s.Name), trimmed) {
			return s, true
		}
	}
	return Server{}, false
}

// Add writes a URL into the first free block, appending a block if needed, and
// returns the slot it landed in. Adding a URL that is already present is a
// no-op that returns the existing slot.
func (f *File) Add(rawURL string) (int, error) {
	if why := Implausible(rawURL); why != "" {
		return 0, errors.New(why)
	}
	rawURL = strings.TrimSpace(rawURL)
	if existing, ok := f.exact(rawURL); ok {
		return existing.Slot, nil
	}

	// 1. An existing block whose URL key is present but empty.
	for i := range f.servers {
		slot := f.servers[i].Slot
		if !f.servers[i].Configured() && f.hasField(slot, "url") {
			f.rewriteBlock(slot, map[string]string{"url": rawURL})
			return slot, nil
		}
	}

	// 2. A free slot: append a new block.
	used := map[int]bool{}
	for _, s := range f.servers {
		used[s.Slot] = true
	}
	slot := 0
	for i := 1; i <= MaxServers; i++ {
		if !used[i] {
			slot = i
			break
		}
	}
	if slot == 0 {
		return 0, fmt.Errorf("all %d server slots are in use; remove one first (crush-colab model rm <url>)", MaxServers)
	}
	f.lines = append(f.lines,
		"",
		fmt.Sprintf("# %d)", slot),
		"COLAB_AGENT_URL="+rawURL,
		"COLAB_AGENT_MODEL=",
	)
	f.rebuild()
	return slot, nil
}

// SetModel records a model id for a block, adding the key when the block has
// none yet (the template always has one, hand-written blocks may not).
func (f *File) SetModel(key, model string) error {
	idx := f.index(key)
	if idx < 0 {
		return fmt.Errorf("no such server: %s", key)
	}
	if f.servers[idx].Model == model {
		return nil
	}
	f.rewriteBlock(f.servers[idx].Slot, map[string]string{"model": model})
	return nil
}

// SetName records a display label for a block, adding the key when the block
// has none.
func (f *File) SetName(key, name string) error {
	idx := f.index(key)
	if idx < 0 {
		return fmt.Errorf("no such server: %s", key)
	}
	if f.servers[idx].Name == name {
		return nil
	}
	f.rewriteBlock(f.servers[idx].Slot, map[string]string{"name": name})
	return nil
}

// Remove blanks a block, keeping its slot and comments.
func (f *File) Remove(key string) (Server, error) {
	idx := f.index(key)
	if idx < 0 {
		return Server{}, fmt.Errorf("no such server: %s", key)
	}
	before := f.servers[idx]
	f.blankBlock(before.Slot)
	return before, nil
}

// RemoveAll blanks every block and returns how many were configured.
func (f *File) RemoveAll() int {
	n := 0
	for _, s := range f.servers {
		if !s.Configured() {
			continue
		}
		n++
		f.blankBlock(s.Slot)
	}
	return n
}

// RemoveWhere blanks every configured block whose URL satisfies pred.
func (f *File) RemoveWhere(pred func(Server) bool) []Server {
	var removed []Server
	for _, s := range f.servers {
		if !s.Configured() || !pred(s) {
			continue
		}
		removed = append(removed, s)
		f.blankBlock(s.Slot)
	}
	return removed
}

func (f *File) index(key string) int {
	key = strings.TrimSpace(key)
	if key == "" {
		return -1
	}
	if n, err := strconv.Atoi(key); err == nil {
		for i := range f.servers {
			if f.servers[i].Slot == n && f.servers[i].Configured() {
				return i
			}
		}
	}
	if s, ok := f.exact(key); ok {
		for i := range f.servers {
			if f.servers[i].Slot == s.Slot {
				return i
			}
		}
	}
	needle := strings.ToLower(key)
	for i := range f.servers {
		if f.servers[i].Configured() && strings.Contains(strings.ToLower(f.servers[i].URL), needle) {
			return i
		}
	}
	return -1
}

// Save writes the file back atomically, preserving the user's formatting.
func (f *File) Save() error {
	if f.path == "" {
		f.path = Path()
	}
	if err := os.MkdirAll(filepath.Dir(f.path), 0o755); err != nil {
		return err
	}
	body := strings.Join(f.lines, f.eol)
	if !strings.HasSuffix(body, "\n") {
		body += "\n"
	}
	return fsext.AtomicWriteFile(f.path, []byte(body), 0o644)
}

// Ensure creates the servers file with the template when it does not exist.
func (f *File) Ensure() error {
	if _, err := os.Stat(f.path); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if len(f.servers) == 0 {
		extra := NewFile()
		f.lines = append(f.lines, extra.lines...)
		f.rebuild()
	}
	return f.Save()
}
