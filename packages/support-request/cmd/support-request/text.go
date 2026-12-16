package main

import (
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
)

// textFlag is one --<name>-file flag's value.
type textFlag struct {
	flag string // e.g. "title-file"
	path string
}

// readTexts reads each text flag that was given: a path, or - for stdin (at
// most one - per call). It returns the raw contents by flag name. A second -,
// or a file that cannot be read, is a usage message.
func (a *app) readTexts(flags []textFlag) (map[string]string, string) {
	stdinUsers := 0
	for _, f := range flags {
		if f.path == "-" {
			stdinUsers++
		}
	}
	if stdinUsers > 1 {
		return nil, "at most one --*-file flag may be - (stdin)"
	}
	out := map[string]string{}
	for _, f := range flags {
		if f.path == "" {
			continue
		}
		var raw []byte
		var err error
		if f.path == "-" {
			raw, err = io.ReadAll(a.Stdin)
		} else {
			raw, err = os.ReadFile(f.path)
		}
		if err != nil {
			return nil, fmt.Sprintf("cannot read --%s: %v", f.flag, err)
		}
		out[f.flag] = string(raw)
	}
	return out, ""
}

var plainToken = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@+-]*$`)

// token checks that a flag value is a plain token, never free text.
func token(flag, v string) string {
	if !plainToken.MatchString(v) {
		return fmt.Sprintf("--%s %q is not a plain token", flag, v)
	}
	return ""
}

// oneLine trims a title read from a file and requires a single line.
func oneLine(s string) (string, bool) {
	t := strings.TrimSpace(s)
	return t, t != "" && !strings.ContainsAny(t, "\r\n")
}
