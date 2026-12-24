package cmdparse

import (
	"path"
	"strings"
)

// Markers ResolveEnvValue splices into a resolved PATH/HOME value text. Both
// are control bytes that LiteralAssignmentValueText can never produce from
// real shell source (a value carrying one is refused up front), so a consumer
// can tell them from literal text without ambiguity.
const (
	// EnvFreshTempMarker stands for a `mktemp -d` fresh directory (an
	// in-command variable bound to exactly that idiom). The directory is
	// created empty by this very command, so nothing could have been
	// pre-staged in it; its actual path is unknowable and irrelevant.
	EnvFreshTempMarker = "\x00"
	// EnvSelfRefMarker stands for a plain reference to the variable being
	// assigned ($PATH inside the PATH value): the caller's own value.
	EnvSelfRefMarker = "\x01"
)

// IsAssignmentBuiltin reports whether name is a builtin whose assignment
// operands persist in the shell (export, declare, ...), as opposed to a real
// command a prefix assignment is scoped to.
func IsAssignmentBuiltin(name string) bool {
	_, ok := assignmentBuiltinReads[name]
	return ok
}

// ResolveEnvValue resolves a PATH/HOME assignment's value text against the
// in-command bindings in vars (InCommandEnvVars) and returns the value with
// every reference replaced: a reference to name itself becomes
// EnvSelfRefMarker, a bound variable becomes its literal (or
// EnvFreshTempMarker), and a `$(dirname /literal/abs/path)` substitution
// becomes the computed directory. ok is false for ANYTHING else: an ambient
// variable ($PWD, $HOME, $TMPDIR, ...), any other command substitution, a
// single-quoted or mixed-quoted value, an append (`NAME+=`), or a
// parameter form other than plain $NAME/${NAME}. Fail-closed by design: the
// caller must treat !ok as "value not provable".
func ResolveEnvValue(ev EnvAssignment, vars map[string]string) (string, bool) {
	if strings.HasPrefix(ev.Raw, ev.Name+"+=") {
		return "", false
	}
	text, ok := LiteralAssignmentValueText(ev.Value)
	if !ok {
		return "", false
	}
	// At most one substitution per ':'-component: adjacent substitutions
	// (`$(dirname /a)$(dirname /b)/bin`) are the legacy rule's hazard shape
	// and stay unrelieved.
	for _, component := range strings.Split(text, ":") {
		if strings.Count(component, "$(")+strings.Count(component, "`")/2 > 1 {
			return "", false
		}
	}
	return resolveText(text, ev.Name, vars)
}

func resolveText(text, self string, vars map[string]string) (string, bool) {
	if strings.ContainsAny(text, "\x00\x01") {
		return "", false
	}
	var b strings.Builder
	for i := 0; i < len(text); {
		switch c := text[i]; c {
		case '$':
			rest := text[i+1:]
			switch {
			case strings.HasPrefix(rest, "("):
				if strings.HasPrefix(rest, "((") {
					return "", false
				}
				end := strings.IndexByte(rest, ')')
				if end < 0 {
					return "", false
				}
				out, ok := evalDirnameBody(rest[1:end])
				if !ok {
					return "", false
				}
				b.WriteString(out)
				i += 1 + end + 1
			case strings.HasPrefix(rest, "{"):
				end := strings.IndexByte(rest, '}')
				if end < 0 {
					return "", false
				}
				name := rest[1:end]
				if !isPlainVarName(name) {
					return "", false
				}
				val, ok := resolveVarName(name, self, vars)
				if !ok || !bareUseOK(name, vars, rest[end+1:]) {
					return "", false
				}
				b.WriteString(val)
				i += 1 + end + 1
			default:
				n := 0
				for n < len(rest) && isVarNameByte(rest[n], n == 0) {
					n++
				}
				if n == 0 {
					return "", false
				}
				val, ok := resolveVarName(rest[:n], self, vars)
				if !ok || !bareUseOK(rest[:n], vars, rest[n:]) {
					return "", false
				}
				b.WriteString(val)
				i += 1 + n
			}
		case '`':
			end := strings.IndexByte(text[i+1:], '`')
			if end < 0 {
				return "", false
			}
			out, ok := evalDirnameBody(text[i+1 : i+1+end])
			if !ok {
				return "", false
			}
			b.WriteString(out)
			i += 1 + end + 1
		default:
			b.WriteByte(c)
			i++
		}
	}
	return b.String(), true
}

// bareSubPrefix keys, in the vars map, a name bound to a bare substitution
// with no literal affix (`bindir=$(dirname /x/y)`). Its value is exact, but a
// reference to it is only accepted when a '/' follows immediately, matching the
// legacy rule's worst-case-empty discipline for such a binding.
const bareSubPrefix = "\x02"

func bareUseOK(name string, vars map[string]string, after string) bool {
	if _, bare := vars[bareSubPrefix+name]; !bare {
		return true
	}
	return strings.HasPrefix(after, "/")
}

func isPlainVarName(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !isVarNameByte(s[i], i == 0) {
			return false
		}
	}
	return true
}

func resolveVarName(name, self string, vars map[string]string) (string, bool) {
	if name == self {
		return EnvSelfRefMarker, true
	}
	v, ok := vars[name]
	return v, ok
}

// evalDirnameBody evaluates a command-substitution body that is EXACTLY
// `dirname <literal absolute path>`: a pure string function of a literal, so
// its value is computed here rather than trusted. Anything else is refused,
// including every other command the substitution allowlist clears (`date`,
// `git rev-parse`, ...), whose output is unknowable and may contain ':' or be
// relative or empty.
func evalDirnameBody(body string) (string, bool) {
	fields := strings.Split(strings.TrimSpace(body), " ")
	if len(fields) != 2 || fields[0] != "dirname" {
		return "", false
	}
	p := fields[1]
	if !strings.HasPrefix(p, "/") || strings.Contains(p, "//") || len(p) > 1 && strings.HasSuffix(p, "/") {
		return "", false
	}
	for i := 0; i < len(p); i++ {
		c := p[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case c == '_', c == '.', c == '/', c == '+', c == '-':
		default:
			return "", false
		}
	}
	return path.Dir(p), true
}

// InCommandEnvVars returns the shell variables leaf `at` of `leaves` can rely
// on, for ResolveEnvValue: each maps to a LITERAL value, or to
// EnvFreshTempMarker for a `mktemp -d` binding. It is deliberately strict
// (stricter than InCommandVars, whose tolerance suits path judging but not a
// "provably this value" decision): nil unless the leaf is on the spine, no
// leaf of the expression is a data leaf, and EVERY earlier leaf is an
// always-running bare assignment statement (a command-less leaf or a plain
// `export NAME=VALUE`), outside any pipeline. A later write that is not itself
// provable revokes the name. PATH and HOME are never bound: they are the
// variables being judged.
func InCommandEnvVars(leaves []ParsedCommand, at int) map[string]string {
	if at < 0 || at >= len(leaves) || !leaves[at].OnSpine {
		return nil
	}
	for _, l := range leaves {
		if l.Data != DataNone {
			return nil
		}
	}
	vars := map[string]string{}
	for i := 0; i < at; i++ {
		l := leaves[i]
		if !l.AlwaysRuns || (l.Executable != "" && l.Executable != "export") || len(l.Args) > 0 ||
			len(l.Redirections) > 0 || l.HasHeredoc || len(l.Heredocs) > 0 ||
			len(l.ProcessSubstitutions) > 0 || len(l.EnvVars) == 0 || inMultiStagePipeline(leaves, i) {
			return nil
		}
		for _, ev := range l.EnvVars {
			if ev.Name == "" || ev.Name == "PATH" || ev.Name == "HOME" {
				continue
			}
			delete(vars, bareSubPrefix+ev.Name)
			if v, bare, ok := bindableValue(ev, vars); ok {
				vars[ev.Name] = v
				if bare {
					vars[bareSubPrefix+ev.Name] = ""
				}
			} else {
				delete(vars, ev.Name)
			}
		}
	}
	if len(vars) == 0 {
		return nil
	}
	return vars
}

func bindableValue(ev EnvAssignment, vars map[string]string) (value string, bare, ok bool) {
	v, bare, ok := bindableValue1(ev, vars)
	return v, bare, ok
}

func bindableValue1(ev EnvAssignment, vars map[string]string) (string, bool, bool) {
	if strings.HasPrefix(ev.Raw, ev.Name+"+=") {
		return "", false, false
	}
	if IsFreshTempDirAssignment(ev) {
		return EnvFreshTempMarker, false, true
	}
	// A variable bound to a bare substitution with no literal affix
	// (`bindir=$(dirname /x/y)`) is flagged bare: a reference to it is only
	// accepted with a '/' right after (bareUseOK), as in the legacy rule.
	skeleton, isSub := safeSubstitutionSkeleton(ev)
	bare := isSub && skeleton == ""
	v, ok := ResolveEnvValue(ev, vars)
	if !ok || strings.Contains(v, EnvSelfRefMarker) {
		return "", false, false
	}
	// The value is spliced into an unquoted word later, so it must survive
	// word splitting and globbing unchanged: path-ish bytes only (fresh-temp
	// markers aside).
	plain := strings.ReplaceAll(v, EnvFreshTempMarker, "")
	if plain == "" && !strings.Contains(v, EnvFreshTempMarker) {
		return "", false, false
	}
	if plain != "" && !StraightLineSafeValue(plain) {
		return "", false, false
	}
	return v, bare, true
}
