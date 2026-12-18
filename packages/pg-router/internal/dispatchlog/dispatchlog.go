// Package dispatchlog reads pg-router's own dispatch records (the "dispatch"
// rows of events.jsonl and its rotations) for the read-only `dispatches` verb. It
// never contacts a core and never writes.
package dispatchlog

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/phillipgreenii/pg-router/internal/eventlog"
	"github.com/phillipgreenii/pg-router/internal/transient"
)

// Outcomes of one dispatch attempt.
const (
	OutcomeOK      = "ok"      // no error
	OutcomeRetried = "retried" // failed, handed back for a re-run
	OutcomeFailed  = "failed"  // failed with no re-run left
)

// ClassDeterministic is the failure class of any error that is not one of the
// router's transient classes (the dead-letter class of the same name).
const ClassDeterministic = "deterministic"

// Action is one result verb a handler reported, with its refs.
type Action struct {
	Verb string `json:"verb"`
	Refs []Ref  `json:"refs"`
}

// Ref names what an action applied to.
type Ref struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}

// Record is one dispatch attempt.
type Record struct {
	Time         time.Time `json:"time"`
	Role         string    `json:"role"`
	Bead         string    `json:"bead"`
	EventType    string    `json:"eventType,omitempty"`
	EventID      string    `json:"eventId,omitempty"`
	Attempt      int       `json:"attempt,omitempty"`
	WillRetry    bool      `json:"willRetry"`
	DurationMS   int64     `json:"durationMs,omitempty"`
	Outcome      string    `json:"outcome"`
	Error        string    `json:"error,omitempty"`
	FailureClass string    `json:"failureClass,omitempty"`
	Actions      []Action  `json:"actions"`
}

type rawRow struct {
	Kind       string   `json:"kind"`
	Time       string   `json:"time"`
	Role       string   `json:"role"`
	Bead       string   `json:"bead"`
	EventType  string   `json:"event_type"`
	EventID    string   `json:"event_id"`
	Attempt    int      `json:"attempt"`
	WillRetry  bool     `json:"will_retry"`
	DurationMS int64    `json:"duration_ms"`
	Error      string   `json:"error"`
	Actions    []Action `json:"actions"`
}

// Read returns every dispatch record of the log at path and its rotations, oldest
// first (rotated generations, then the live file). A missing log reads as empty;
// non-dispatch rows, malformed lines and a torn last line are skipped.
func Read(path string) ([]Record, error) {
	files, err := eventlog.Paths(path)
	if err != nil {
		return nil, err
	}
	var out []Record
	for _, f := range files {
		recs, err := readFile(f)
		if err != nil {
			return nil, err
		}
		out = append(out, recs...)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Time.Before(out[j].Time) })
	return out, nil
}

func readFile(path string) ([]Record, error) {
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil // rotated away between listing and opening
		}
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var out []Record
	br := bufio.NewReaderSize(f, 64*1024)
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 {
			if r, ok := parse(line); ok {
				out = append(out, r)
			}
		}
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
	}
}

func parse(line []byte) (Record, bool) {
	var raw rawRow
	if json.Unmarshal(line, &raw) != nil || raw.Kind != "dispatch" {
		return Record{}, false
	}
	ts, err := time.Parse(time.RFC3339Nano, raw.Time)
	if err != nil {
		return Record{}, false
	}
	r := Record{
		Time: ts.UTC(), Role: raw.Role, Bead: raw.Bead, EventType: raw.EventType, EventID: raw.EventID,
		Attempt: raw.Attempt, WillRetry: raw.WillRetry, DurationMS: raw.DurationMS, Error: raw.Error,
		Actions: raw.Actions, Outcome: OutcomeOK,
	}
	if r.Actions == nil {
		r.Actions = []Action{}
	}
	for i := range r.Actions {
		if r.Actions[i].Refs == nil {
			r.Actions[i].Refs = []Ref{}
		}
	}
	if raw.Error != "" {
		r.Outcome = OutcomeFailed
		if raw.WillRetry {
			r.Outcome = OutcomeRetried
		}
		r.FailureClass = ClassDeterministic
		if c, ok := transient.Classify(errors.New(raw.Error)); ok {
			r.FailureClass = c
		}
	}
	return r, true
}

// Filter selects records. Zero fields select everything. Since is inclusive,
// Until exclusive.
type Filter struct {
	Roles        []string
	Since, Until time.Time
	Outcome      string
}

// Apply returns the records f selects, in order.
func (f Filter) Apply(recs []Record) []Record {
	out := []Record{}
	for _, r := range recs {
		if len(f.Roles) > 0 && !contains(f.Roles, r.Role) {
			continue
		}
		if !f.Since.IsZero() && r.Time.Before(f.Since) {
			continue
		}
		if !f.Until.IsZero() && !r.Time.Before(f.Until) {
			continue
		}
		if f.Outcome != "" && r.Outcome != f.Outcome {
			continue
		}
		out = append(out, r)
	}
	return out
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

// ValidOutcome reports whether o is a value of --outcome.
func ValidOutcome(o string) bool {
	return o == OutcomeOK || o == OutcomeRetried || o == OutcomeFailed
}

// RoleSummary counts one role's dispatch attempts. Retries counts attempts
// handed back for a re-run; ErrorCount counts every failed attempt (retried or
// not), and Errors splits that count by failure class.
type RoleSummary struct {
	Role       string         `json:"role"`
	Dispatches int            `json:"dispatches"`
	ErrorCount int            `json:"errorCount"`
	Errors     map[string]int `json:"errors"`
	Retries    int            `json:"retries"`
	Results    map[string]int `json:"results"`
}

// Summarize groups recs by role, sorted by role name.
func Summarize(recs []Record) []RoleSummary {
	by := map[string]*RoleSummary{}
	for _, r := range recs {
		s := by[r.Role]
		if s == nil {
			s = &RoleSummary{Role: r.Role, Errors: map[string]int{}, Results: map[string]int{}}
			by[r.Role] = s
		}
		s.Dispatches++
		if r.Error != "" {
			s.ErrorCount++
			s.Errors[r.FailureClass]++
		}
		if r.WillRetry {
			s.Retries++
		}
		for _, a := range r.Actions {
			s.Results[a.Verb]++
		}
	}
	out := make([]RoleSummary, 0, len(by))
	for _, s := range by {
		out = append(out, *s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Role < out[j].Role })
	return out
}

// ParseTime reads a --since/--until value: a duration back from now (Go syntax,
// or Nd for days) or an RFC 3339 instant.
func ParseTime(s string, now time.Time) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.UTC(), nil
	}
	if n, ok := strings.CutSuffix(s, "d"); ok {
		if days, err := strconv.ParseFloat(n, 64); err == nil && days >= 0 {
			return now.Add(-time.Duration(days * float64(24*time.Hour))), nil
		}
	}
	if d, err := time.ParseDuration(s); err == nil && d >= 0 {
		return now.Add(-d), nil
	}
	return time.Time{}, fmt.Errorf("%q is neither a duration (2h, 3d) nor an RFC 3339 time", s)
}
