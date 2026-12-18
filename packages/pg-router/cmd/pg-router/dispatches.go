package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/phillipgreenii/pg-router/internal/config"
	"github.com/phillipgreenii/pg-router/internal/dispatchlog"
	"github.com/phillipgreenii/pg-router/internal/textsafe"
)

type dispatchesReply struct {
	Records []dispatchlog.Record `json:"records"`
}

type dispatchesSummaryReply struct {
	Roles []dispatchlog.RoleSummary `json:"roles"`
}

// roleFlag collects a repeatable --role.
type roleFlag []string

func (r *roleFlag) String() string     { return strings.Join(*r, ",") }
func (r *roleFlag) Set(v string) error { *r = append(*r, v); return nil }

// runDispatches implements `pg-router dispatches [--role R]... [--since T]
// [--until T] [--outcome O] [--summary] [--json]`: it reads the dispatch rows of
// events.jsonl and its rotations. It only reads files (no lock, no socket), so it
// never starts or contacts a core and works with the daemon running or not.
func runDispatches(args []string) int {
	return dispatches(os.Stdout, os.Stderr, filepath.Join(config.LogDir(), "events.jsonl"), time.Now(), args)
}

// dispatches is runDispatches' testable body.
func dispatches(stdout, stderr io.Writer, path string, now time.Time, args []string) int {
	fs := flag.NewFlagSet("dispatches", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var roles roleFlag
	fs.Var(&roles, "role", "only this role (repeatable)")
	since := fs.String("since", "", "only records at or after this (a duration back from now, or RFC 3339)")
	until := fs.String("until", "", "only records before this (a duration back from now, or RFC 3339)")
	outcome := fs.String("outcome", "", "only this outcome: ok, retried or failed")
	summary := fs.Bool("summary", false, "per-role counts instead of the records")
	asJSON := fs.Bool("json", false, "emit one JSON object")
	pos, code, ok := parseGateFlags(fs, "dispatches", args)
	if !ok {
		return code
	}
	if len(pos) > 0 {
		fmt.Fprintln(stderr, "dispatches: unexpected argument:", pos[0])
		return exitUsage
	}
	f := dispatchlog.Filter{Roles: roles, Outcome: *outcome}
	if *outcome != "" && !dispatchlog.ValidOutcome(*outcome) {
		fmt.Fprintf(stderr, "dispatches: --outcome %q is not ok, retried or failed\n", *outcome)
		return exitUsage
	}
	var err error
	if *since != "" {
		if f.Since, err = dispatchlog.ParseTime(*since, now); err != nil {
			fmt.Fprintln(stderr, "dispatches: --since:", err)
			return exitUsage
		}
	}
	if *until != "" {
		if f.Until, err = dispatchlog.ParseTime(*until, now); err != nil {
			fmt.Fprintln(stderr, "dispatches: --until:", err)
			return exitUsage
		}
	}
	all, err := dispatchlog.Read(path)
	if err != nil {
		fmt.Fprintf(stderr, "dispatches: cannot read %s: %v\n", textsafe.Sanitize(path), err)
		return exitUnavailable
	}
	recs := f.Apply(all)
	if *summary {
		return renderDispatchSummary(stdout, stderr, dispatchlog.Summarize(recs), *asJSON)
	}
	if *asJSON {
		return printJSON(stdout, stderr, dispatchesReply{Records: recs})
	}
	if len(recs) == 0 {
		fmt.Fprintln(stdout, "no dispatches")
		return exitOK
	}
	for _, r := range recs {
		line := fmt.Sprintf("%s role=%s bead=%s outcome=%s", r.Time.Format(time.RFC3339),
			textsafe.Sanitize(r.Role), textsafe.Sanitize(r.Bead), r.Outcome)
		if r.FailureClass != "" {
			line += " class=" + r.FailureClass
		}
		if r.Attempt > 0 {
			line += fmt.Sprintf(" attempt=%d", r.Attempt)
		}
		if len(r.Actions) > 0 {
			verbs := make([]string, 0, len(r.Actions))
			for _, a := range r.Actions {
				verbs = append(verbs, textsafe.Sanitize(a.Verb))
			}
			line += " actions=" + strings.Join(verbs, ",")
		}
		fmt.Fprintln(stdout, line)
	}
	return exitOK
}

func renderDispatchSummary(stdout, stderr io.Writer, sums []dispatchlog.RoleSummary, asJSON bool) int {
	if sums == nil {
		sums = []dispatchlog.RoleSummary{}
	}
	if asJSON {
		return printJSON(stdout, stderr, dispatchesSummaryReply{Roles: sums})
	}
	if len(sums) == 0 {
		fmt.Fprintln(stdout, "no dispatches")
		return exitOK
	}
	for _, s := range sums {
		fmt.Fprintf(stdout, "%s dispatches=%d errors=%d retries=%d errors_by_class=[%s] results=[%s]\n",
			textsafe.Sanitize(s.Role), s.Dispatches, s.ErrorCount, s.Retries, countList(s.Errors), countList(s.Results))
	}
	return exitOK
}

func countList(m map[string]int) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%d", textsafe.Sanitize(k), m[k]))
	}
	return strings.Join(parts, " ")
}

func printJSON(stdout, stderr io.Writer, v any) int {
	b, err := json.Marshal(v)
	if err != nil { // unreachable: plain scalars
		fmt.Fprintln(stderr, "dispatches:", err)
		return exitGeneric
	}
	fmt.Fprintln(stdout, string(b))
	return exitOK
}
