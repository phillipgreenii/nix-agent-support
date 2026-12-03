package main

import (
	"fmt"
	"regexp"
	"strings"
)

// strictBeadIDRe is the bead-id shape of the newer drain verbs: no leading
// dash (a leading "-" would read as a flag).
var strictBeadIDRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// kv renders one key=value pair; a value with whitespace, a quote or nothing
// at all is %q-quoted.
func kv(k, v string) string {
	if v == "" || strings.ContainsAny(v, " \t\n\"") {
		return fmt.Sprintf("%s=%q", k, v)
	}
	return k + "=" + v
}

// kvLine joins pairs with single spaces and a newline. Pairs whose value is
// empty and whose key starts with "?" are dropped (the "?" is stripped).
func kvLine(pairs ...[2]string) string {
	parts := make([]string, 0, len(pairs))
	for _, p := range pairs {
		if strings.HasPrefix(p[0], "?") {
			if p[1] == "" {
				continue
			}
			p[0] = p[0][1:]
		}
		parts = append(parts, kv(p[0], p[1]))
	}
	return strings.Join(parts, " ") + "\n"
}
