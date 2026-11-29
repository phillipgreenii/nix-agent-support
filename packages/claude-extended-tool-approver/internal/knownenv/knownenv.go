// Package knownenv decides which environment variables the effect engine may
// substitute into a command's words, and with which values.
//
// Operator rulings (Phillip, 2026-11-26, verbatim): "we can have a default set
// of envars, but config can override them"; "command substitution is never
// evaluated"; "it should not autoapprove an undetermined path as write or
// delete. it should not block it." So a path word is resolved only from a
// NAMED, vetted variable of an explicit snapshot; everything else (an unknown
// name, an unset or empty value, command substitution) leaves the word
// undetermined, and the existing undetermined-path handling abstains.
//
// The package never reads the process environment: the caller (the adapter,
// the I/O boundary) hands in the snapshot, so tests inject their own.
package knownenv

import (
	"path"
	"strings"
)

// DefaultNames is the default allowlist of variable names that may be
// substituted. Entries are path.Match patterns. PWD is deliberately absent:
// a preceding cd changes it, so the hook's snapshot of it does not describe
// the command's runtime value.
var DefaultNames = []string{"HOME", "TMPDIR", "CLAUDE_CODE_TMPDIR", "XDG_*_HOME"}

// Names returns the effective allowlist: configured when non-nil (config
// REPLACES the default; an explicit empty list disables substitution), else
// DefaultNames. To extend the default, a config appends to DefaultNames.
func Names(configured []string) []string {
	if configured == nil {
		return DefaultNames
	}
	return configured
}

// Filter returns the subset of snapshot that is allowed by names (see Names)
// AND whose value is safe to splice into a path word: non-empty, absolute,
// no whitespace, glob or expansion characters, no ".." component (an empty
// or unset variable collapsing `$DIR/x` to `/x` is exactly what the
// non-empty guard prevents). A nil snapshot yields an empty (non-nil) map.
func Filter(snapshot map[string]string, names []string) map[string]string {
	out := map[string]string{}
	for k, v := range snapshot {
		if matchesAny(k, names) && SafeValue(v) {
			out[k] = v
		}
	}
	return out
}

// SafeValue reports whether v may be substituted for a known variable.
func SafeValue(v string) bool {
	if v == "" || v[0] != '/' {
		return false
	}
	for i := 0; i < len(v); i++ {
		c := v[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case c == '_', c == '.', c == '/', c == ':', c == '@', c == '%', c == '+', c == ',', c == '=', c == '-':
		default:
			return false
		}
	}
	for _, comp := range strings.Split(v, "/") {
		if comp == ".." {
			return false
		}
	}
	return true
}

func matchesAny(name string, patterns []string) bool {
	for _, p := range patterns {
		if ok, err := path.Match(p, name); err == nil && ok {
			return true
		}
	}
	return false
}
