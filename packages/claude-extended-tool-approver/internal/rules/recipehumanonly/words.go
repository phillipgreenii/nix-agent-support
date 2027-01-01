package recipehumanonly

import (
	"path"
	"strconv"
	"strings"
)

// base is the command basename of a word. The part after '#' of a flake
// reference (nixpkgs#just) names the program as well.
func base(w string) string {
	if w == "" {
		return ""
	}
	return path.Base(w[strings.LastIndexByte(w, '#')+1:])
}

// isTool reports whether w, in command position, runs the runner.
func (a *analysis) isTool(w string) bool { return w != "" && base(w) == a.tool }

// isToolArg is isTool for an argument, which may as well be a path: only the bare
// name, a flake reference or a file in a bin directory counts.
func (a *analysis) isToolArg(w string) bool {
	return w == a.tool || (a.isTool(w) && (strings.HasSuffix(w, "/bin/"+a.tool) || strings.HasSuffix(w, "#"+a.tool)))
}

// plain removes shell quoting: quote characters are dropped, a backslash yields
// the next character, a line continuation disappears and $'...' is decoded. It is
// for recognition only. It is deliberately loose, so that `--i-am-"a"-human` and
// `ju\st` read as what the shell makes of them.
func plain(s string) string {
	if !strings.ContainsAny(s, `\'"`) {
		return s
	}
	var b strings.Builder
	ansi := false
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '\\' && i+1 < len(s):
			i++
			switch {
			case s[i] == '\n':
			case ansi:
				r, n := ansiEscape(s[i:])
				b.WriteString(r)
				i += n - 1
			default:
				b.WriteByte(s[i])
			}
		case c == '$' && i+1 < len(s) && s[i+1] == '\'' && !ansi:
			ansi = true
			i++
		case c == '$' && i+1 < len(s) && s[i+1] == '"' && !ansi:
		case c == '\'':
			ansi = false
		case c == '"':
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// ansiEscape decodes the escape at the start of s (past its backslash) and
// returns the text and the number of bytes read.
func ansiEscape(s string) (string, int) {
	number := func(from, most, radix int) (string, int) {
		end := from
		for end < len(s) && end < from+most {
			if _, err := strconv.ParseUint(s[end:end+1], radix, 8); err != nil {
				break
			}
			end++
		}
		if end == from {
			return s[:1], 1
		}
		v, err := strconv.ParseInt(s[from:end], radix, 32)
		if err != nil {
			return s[:1], 1
		}
		return string(rune(v)), end
	}
	switch s[0] {
	case 'n', 'r':
		return "\n", 1
	case 't':
		return "\t", 1
	case 'x':
		return number(1, 2, 16)
	case 'u':
		return number(1, 4, 16)
	case 'U':
		return number(1, 8, 16)
	case '0', '1', '2', '3', '4', '5', '6', '7':
		return number(0, 3, 8)
	}
	return s[:1], 1
}

// scriptText is the text a shell reads from an argument. The lowering has removed
// a quote pair around the whole word; a word it left quoted is glued from parts.
func scriptText(raw string) string {
	if strings.HasPrefix(raw, "'") || strings.HasPrefix(raw, `"`) || strings.HasPrefix(raw, "$'") {
		return plain(raw)
	}
	return strings.NewReplacer(`\$`, "$", "\\`", "`").Replace(raw)
}

// joined is argv as one line, the way eval and ssh build it. Arguments with
// several possible texts give several lines.
func joined(argv []word) []string {
	n := 1
	for _, w := range argv {
		n = max(n, len(w.raws))
	}
	out := make([]string, n)
	for i := range out {
		parts := make([]string, len(argv))
		for j, w := range argv {
			parts[j] = scriptText(w.raws[min(i, len(w.raws)-1)])
		}
		out[i] = strings.Join(parts, " ")
	}
	return out
}
