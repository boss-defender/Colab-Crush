package permission

import (
	"strconv"
	"strings"
)

// escalationPrograms are the commands that ask the operating system to run
// something as another user, root above all. Full access mode stops at these:
// the user asked for an agent that can do anything except decide on its own to
// become root.
var escalationPrograms = map[string]bool{
	"sudo":     true,
	"sudoedit": true,
	"su":       true,
	"doas":     true,
	"pkexec":   true,
	"run0":     true, // systemd's sudo replacement
	"gsudo":    true,
	"please":   true,
	"dzdo":     true,
	"pbrun":    true,
	"pfexec":   true,
	"setpriv":  true,
}

// shells are the programs whose -c argument is itself a command line.
var shells = map[string]bool{
	"sh": true, "bash": true, "zsh": true, "dash": true, "ksh": true,
	"mksh": true, "ash": true, "fish": true, "csh": true, "tcsh": true,
}

// shellSeparators split a command line into the commands it actually runs, so
// `ls && sudo rm -rf /` is recognised as escalating and `echo sudo` is not.
var shellSeparators = []string{"&&", "||", ";", "|", "\n", "&"}

// escalationWrappers run another program named later on the line. Skipping
// them is what makes `env FOO=1 sudo …` and `nice -n 10 sudo …` visible.
var escalationWrappers = map[string]bool{
	"command": true, "exec": true, "nohup": true, "env": true,
	"nice": true, "ionice": true, "time": true, "xargs": true,
	"timeout": true, "setsid": true, "stdbuf": true, "chrt": true,
	"taskset": true, "unbuffer": true, "builtin": true,
}

// EscalatesPrivileges reports whether a shell command would run something as
// another user. It looks at the first word of every command in the line, after
// skipping leading environment assignments, wrappers and `command`/`exec`, and
// it looks inside `sh -c '…'`, `eval '…'` and `find -exec …` instead of
// trusting the outer program name.
func EscalatesPrivileges(command string) bool {
	for _, part := range splitCommands(command) {
		if programEscalates(part) {
			return true
		}
	}
	return false
}

func splitCommands(command string) []string {
	parts := []string{command}
	for _, sep := range shellSeparators {
		var next []string
		for _, p := range parts {
			next = append(next, strings.Split(p, sep)...)
		}
		parts = next
	}
	return parts
}

func programEscalates(part string) bool {
	// Command and process substitutions run a command line of their own:
	// `echo $(sudo whoami)` becomes root just as surely as `sudo whoami`.
	for _, inner := range substitutionContents(part) {
		if programEscalates(inner) {
			return true
		}
	}

	fields := cleanFields(part)
	if len(fields) == 0 {
		return false
	}

	// `find … -exec sudo …` hides the program behind find's argument.
	for i, word := range fields {
		if word == "-exec" || word == "-execdir" {
			return programEscalates(strings.Join(fields[i+1:], " "))
		}
	}

	// Skip `VAR=value` prefixes and the wrappers that only exist to run
	// another command, including the flags and numeric operands they take
	// (nice -n 10, timeout 5s, env -i FOO=1).
	for len(fields) > 0 {
		word := fields[0]
		if isAssignment(word) {
			fields = fields[1:]
			continue
		}
		if !escalationWrappers[strings.ToLower(word)] {
			break
		}
		fields = fields[1:]
		for len(fields) > 0 && (strings.HasPrefix(fields[0], "-") || isNumberish(fields[0]) || isAssignment(fields[0])) {
			fields = fields[1:]
		}
	}
	if len(fields) == 0 {
		return false
	}

	program := bareProgram(fields[0])
	if escalationPrograms[program] {
		return true
	}

	// A shell runs its -c argument as a fresh command line; so does eval.
	if shells[program] {
		for i := 1; i < len(fields); i++ {
			flag := fields[i]
			// A here-string feeds the next word to the shell as its input
			// script, so `bash <<< "sudo id"` runs sudo just like `-c`.
			if flag == "<<<" && i+1 < len(fields) {
				return programEscalates(unquote(fields[i+1]))
			}
			if !strings.HasPrefix(flag, "-") || strings.HasPrefix(flag, "--") {
				continue
			}
			if strings.Contains(flag, "c") && i+1 < len(fields) {
				return programEscalates(unquote(fields[i+1]))
			}
		}
	}
	if program == "eval" {
		return programEscalates(strings.Join(fields[1:], " "))
	}
	return false
}

// cleanFields splits a command into words the way the shell does for the
// parts this check cares about: quotes group a phrase into one word (so
// `sh -c 'sudo id'` keeps its script together), and parentheses and braces
// separate words (so `(sudo id)` starts with sudo).
func cleanFields(part string) []string {
	var (
		out   []string
		word  strings.Builder
		quote byte
	)
	flush := func() {
		if word.Len() > 0 {
			out = append(out, word.String())
			word.Reset()
		}
	}
	for i := 0; i < len(part); i++ {
		c := part[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
				continue
			}
			word.WriteByte(c)
		case c == '\'' || c == '"':
			quote = c
		case c == '\\' && i+1 < len(part):
			i++
			word.WriteByte(part[i])
		case c == ' ' || c == '\t' || c == '\n':
			flush()
		case c == '(' || c == ')' || c == '{' || c == '}':
			flush()
		default:
			word.WriteByte(c)
		}
	}
	flush()
	return out
}

func bareProgram(word string) string {
	word = strings.TrimLeft(strings.TrimSpace(word), `\`)
	if i := strings.LastIndexAny(word, `/\`); i >= 0 {
		word = word[i+1:]
	}
	return strings.ToLower(strings.TrimSuffix(word, ".exe"))
}

func unquote(word string) string {
	word = strings.TrimSpace(word)
	if len(word) >= 2 {
		first, last := word[0], word[len(word)-1]
		if (first == '\'' && last == '\'') || (first == '"' && last == '"') {
			return word[1 : len(word)-1]
		}
	}
	return word
}

// substitutionContents returns the command lines inside $( … ), ` … ` and
// <( … ), the places where a shell runs a program that is not the word at the
// start of the segment. Nesting is handled by the recursion in
// programEscalates.
func substitutionContents(part string) []string {
	var out []string
	for i := 0; i < len(part); i++ {
		var closer byte
		switch {
		case part[i] == '$' && i+1 < len(part) && (part[i+1] == '(' || part[i+1] == '{'):
			closer = ')'
			if part[i+1] == '{' {
				closer = '}'
			}
			if inner, end, ok := balanced(part, i+2, openerFor(closer), closer); ok {
				out = append(out, inner)
				i = end
			}
		case part[i] == '`':
			if j := strings.IndexByte(part[i+1:], '`'); j >= 0 {
				out = append(out, part[i+1:i+1+j])
				i += j + 1
			}
		case (part[i] == '<' || part[i] == '>') && i+1 < len(part) && part[i+1] == '(':
			if inner, end, ok := balanced(part, i+2, '(', ')'); ok {
				out = append(out, inner)
				i = end
			}
		}
	}
	return out
}

func openerFor(closer byte) byte {
	if closer == '}' {
		return '{'
	}
	return '('
}

// balanced returns the text between start and its matching closer, honouring
// nesting and quotes.
func balanced(s string, start int, open, close byte) (string, int, bool) {
	depth := 1
	var quote byte
	for i := start; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '\'', '"':
			quote = c
		case open:
			depth++
		case close:
			depth--
			if depth == 0 {
				return s[start:i], i, true
			}
		}
	}
	return "", 0, false
}

func isAssignment(word string) bool {
	return strings.Contains(word, "=") && !strings.HasPrefix(word, "=")
}

// isNumberish reports whether a word is a count, duration or signal number,
// the kind of operand wrappers such as timeout, nice and ionice take before
// the command they run.
func isNumberish(word string) bool {
	if word == "" {
		return false
	}
	if _, err := strconv.Atoi(word); err == nil {
		return true
	}
	// Durations: 500ms, 2s, 1m30s.
	seen := false
	for _, r := range word {
		switch {
		case r >= '0' && r <= '9':
			seen = true
		case strings.ContainsRune("smhd.", r):
		default:
			return false
		}
	}
	return seen
}
