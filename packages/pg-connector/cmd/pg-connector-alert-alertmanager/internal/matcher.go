// matcher.go: parses one query element (an Alertmanager matcher set,
// `{name op "value", ...}`) and evaluates it client-side against an alert's
// labels. Operators are =, !=, =~ and !~; comma-joined matchers are ANDed.
package internal

import (
	"fmt"
	"regexp"
	"strings"
)

// matcherParts strips the optional surrounding braces from one query element
// and returns its comma-separated matcher strings (trimmed, empties dropped).
// An empty element or `{}` yields none.
func matcherParts(element string) ([]string, error) {
	s := strings.TrimSpace(element)
	if s == "" {
		return nil, nil
	}
	hasOpen, hasClose := strings.HasPrefix(s, "{"), strings.HasSuffix(s, "}")
	if hasOpen != hasClose {
		return nil, fmt.Errorf("matcher set %q has unbalanced braces", element)
	}
	if hasOpen {
		s = strings.TrimSpace(s[1 : len(s)-1])
	}
	if s == "" {
		return nil, nil
	}
	raw, err := splitMatchers(s)
	if err != nil {
		return nil, fmt.Errorf("matcher set %q: %w", element, err)
	}
	var parts []string
	for _, p := range raw {
		if p = strings.TrimSpace(p); p != "" {
			parts = append(parts, p)
		}
	}
	return parts, nil
}

// splitMatchers splits s on commas that are outside double quotes (a quoted
// value may itself contain commas, e.g. a regex alternation).
func splitMatchers(s string) ([]string, error) {
	var (
		parts   []string
		cur     strings.Builder
		inQuote bool
		escaped bool
	)
	for _, r := range s {
		switch {
		case escaped:
			escaped = false
			cur.WriteRune(r)
		case inQuote && r == '\\':
			escaped = true
			cur.WriteRune(r)
		case r == '"':
			inQuote = !inQuote
			cur.WriteRune(r)
		case r == ',' && !inQuote:
			parts = append(parts, cur.String())
			cur.Reset()
		default:
			cur.WriteRune(r)
		}
	}
	if inQuote {
		return nil, fmt.Errorf("unterminated quoted value")
	}
	parts = append(parts, cur.String())
	return parts, nil
}

// parseMatcher splits one `name op value` matcher into its parts.
func parseMatcher(m string) (name, op, value string, err error) {
	nameEnd := strings.IndexAny(m, "=!~")
	if nameEnd <= 0 {
		return "", "", "", fmt.Errorf("matcher %q has no label name or operator", m)
	}
	name = strings.TrimSpace(m[:nameEnd])
	if name == "" || strings.ContainsAny(name, " \t\"") {
		return "", "", "", fmt.Errorf("matcher %q has an invalid label name", m)
	}
	rest := m[nameEnd:]

	for _, cand := range []string{"=~", "!~", "!=", "="} {
		if strings.HasPrefix(rest, cand) {
			op = cand
			break
		}
	}
	if op == "" {
		return "", "", "", fmt.Errorf("matcher %q has an unrecognized operator (want =, !=, =~ or !~)", m)
	}

	value, err = parseMatcherValue(strings.TrimSpace(rest[len(op):]))
	if err != nil {
		return "", "", "", fmt.Errorf("matcher %q: %w", m, err)
	}
	return name, op, value, nil
}

// parseMatcherValue unquotes a double-quoted value (honouring \" and \\
// escapes) or returns an unquoted value verbatim.
func parseMatcherValue(v string) (string, error) {
	if !strings.HasPrefix(v, `"`) {
		if strings.Contains(v, `"`) {
			return "", fmt.Errorf("stray quote in unquoted value")
		}
		return v, nil
	}
	if len(v) < 2 || !strings.HasSuffix(v, `"`) {
		return "", fmt.Errorf("unterminated quoted value")
	}
	inner := v[1 : len(v)-1]
	var b strings.Builder
	escaped := false
	for _, r := range inner {
		switch {
		case escaped:
			b.WriteRune(r)
			escaped = false
		case r == '\\':
			escaped = true
		case r == '"':
			return "", fmt.Errorf("unescaped quote inside quoted value")
		default:
			b.WriteRune(r)
		}
	}
	if escaped {
		return "", fmt.Errorf("dangling backslash in quoted value")
	}
	return b.String(), nil
}

// labelMatcher is one parsed matcher, evaluated client-side against a label
// set (used by list_history, whose episodes come from per-rule history text
// rather than the Alertmanager alerts API, so Grafana cannot filter them).
type labelMatcher struct {
	name  string
	op    string
	value string
	re    *regexp.Regexp // set for =~ and !~; anchored like Alertmanager
}

// parseMatcherSet parses one query element into its ANDed matchers. It
// accepts a matcher set (an empty element or `{}`
// yields no matchers, i.e. matches everything).
func parseMatcherSet(element string) ([]labelMatcher, error) {
	parts, err := matcherParts(element)
	if err != nil {
		return nil, err
	}
	var out []labelMatcher
	for _, p := range parts {
		name, op, value, err := parseMatcher(p)
		if err != nil {
			return nil, fmt.Errorf("matcher set %q: %w", element, err)
		}
		m := labelMatcher{name: name, op: op, value: value}
		if op == "=~" || op == "!~" {
			re, err := regexp.Compile("^(?:" + value + ")$")
			if err != nil {
				return nil, fmt.Errorf("matcher set %q: bad regex %q: %w", element, value, err)
			}
			m.re = re
		}
		out = append(out, m)
	}
	return out, nil
}

// matches reports whether labels satisfy the matcher; a missing label reads
// as the empty string (Alertmanager semantics).
func (m labelMatcher) matches(labels map[string]string) bool {
	v := labels[m.name]
	switch m.op {
	case "=":
		return v == m.value
	case "!=":
		return v != m.value
	case "=~":
		return m.re.MatchString(v)
	default: // "!~"
		return !m.re.MatchString(v)
	}
}

// matchesAll reports whether labels satisfy every matcher in the set.
func matchesAll(set []labelMatcher, labels map[string]string) bool {
	for _, m := range set {
		if !m.matches(labels) {
			return false
		}
	}
	return true
}
