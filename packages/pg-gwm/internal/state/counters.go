package state

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"time"
)

// LeasePhaseBuckets are the upper bounds, in seconds, of the lease-phase
// histograms; the exporter renders them unchanged. The largest is 1800.
var LeasePhaseBuckets = []float64{0.5, 1, 2, 5, 10, 30, 60, 120, 300, 600, 1800}

const countersWait = time.Second

// Histogram is a Prometheus-style histogram: Buckets[i] counts observations
// <= LeasePhaseBuckets[i] (cumulative); Count is the +Inf bucket.
type Histogram struct {
	Buckets []int64 `json:"buckets"`
	Sum     float64 `json:"sum"`
	Count   int64   `json:"count"`
}

// RepoCounters are one repository's counters.
type RepoCounters struct {
	Refusals    map[string]int64      `json:"refusals"`
	ReapRemoved int64                 `json:"reap_removed"`
	ReapKept    int64                 `json:"reap_kept"`
	LeasePhases map[string]*Histogram `json:"lease_phases"` // wait, create, switch
	// GitCancels counts git calls ended by their own timeout or by the
	// caller's context; GitKills counts those pg-gwm had to SIGKILL.
	GitCancels int64 `json:"git_cancels"`
	GitKills   int64 `json:"git_kills"`
}

// Snapshot is the content of counters.json, keyed by repo label.
type Snapshot struct {
	SchemaVersion int                      `json:"schema_version"`
	Repos         map[string]*RepoCounters `json:"repos"`
}

// Counters is the one store of every counter and histogram the exporter
// serves ($XDG_STATE_HOME/pg-gwm/counters.json). It has its own flock and is
// best effort: a failure to count is swallowed and never changes a command's
// exit code.
type Counters struct{ Path string }

func (c Counters) read() (Snapshot, error) {
	b, err := os.ReadFile(c.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return Snapshot{SchemaVersion: SchemaVersion, Repos: map[string]*RepoCounters{}}, nil
	}
	if err != nil {
		return Snapshot{}, err
	}
	var s Snapshot
	if err := json.Unmarshal(b, &s); err != nil {
		return Snapshot{}, err
	}
	if s.Repos == nil {
		s.Repos = map[string]*RepoCounters{}
	}
	return s, nil
}

// Read returns the counters without the lock (writes are rename-atomic); a
// missing file reads as empty.
func (c Counters) Read() (Snapshot, error) { return c.read() }

func (c Counters) update(ctx context.Context, label string, fn func(*RepoCounters)) {
	unlock, err := flockFile(ctx, c.Path+".lock", countersWait)
	if err != nil {
		return
	}
	defer unlock()
	s, err := c.read()
	if err != nil {
		s = Snapshot{Repos: map[string]*RepoCounters{}}
	}
	rc := s.Repos[label]
	if rc == nil {
		rc = &RepoCounters{}
		s.Repos[label] = rc
	}
	if rc.Refusals == nil {
		rc.Refusals = map[string]int64{}
	}
	if rc.LeasePhases == nil {
		rc.LeasePhases = map[string]*Histogram{}
	}
	fn(rc)
	s.SchemaVersion = SchemaVersion
	b, err := json.MarshalIndent(&s, "", "  ")
	if err != nil {
		return
	}
	_ = writeAtomic(c.Path, append(b, '\n'), nil)
}

// Refusal counts one refusal (every error exit, including busy and internal)
// by error name. Call it outside the repo lock.
func (c Counters) Refusal(ctx context.Context, label, errorName string) {
	c.update(ctx, label, func(rc *RepoCounters) { rc.Refusals[errorName]++ })
}

// Reaped adds one reap's removed and kept worktree counts.
func (c Counters) Reaped(ctx context.Context, label string, removed, kept int) {
	c.update(ctx, label, func(rc *RepoCounters) {
		rc.ReapRemoved += int64(removed)
		rc.ReapKept += int64(kept)
	})
}

// GitCancel counts one git call ended by its timeout or the caller's context.
func (c Counters) GitCancel(ctx context.Context, label string) {
	c.update(ctx, label, func(rc *RepoCounters) { rc.GitCancels++ })
}

// GitKill counts one git call that had to be SIGKILLed.
func (c Counters) GitKill(ctx context.Context, label string) {
	c.update(ctx, label, func(rc *RepoCounters) { rc.GitKills++ })
}

// LeasePhase records one observation of phase ("wait", "create" or "switch").
func (c Counters) LeasePhase(ctx context.Context, label, phase string, seconds float64) {
	c.update(ctx, label, func(rc *RepoCounters) {
		h := rc.LeasePhases[phase]
		if h == nil {
			h = &Histogram{}
			rc.LeasePhases[phase] = h
		}
		if len(h.Buckets) != len(LeasePhaseBuckets) {
			h.Buckets = make([]int64, len(LeasePhaseBuckets))
		}
		for i, ub := range LeasePhaseBuckets {
			if seconds <= ub {
				h.Buckets[i]++
			}
		}
		h.Sum += seconds
		h.Count++
	})
}

// RepoReap is one repository's entry in the reaper record.
type RepoReap struct {
	Label     string    `json:"label"`
	At        time.Time `json:"at"`
	Outcome   string    `json:"outcome"`
	Removed   int       `json:"removed"`
	Kept      int       `json:"kept"`
	Preserved int       `json:"preserved"`
	Broken    int       `json:"broken"`
	Created   int       `json:"created"`
	// Started is the start of the run that wrote the entry. It keys the
	// count: one scheduled run writes a repository's entry twice, and At differs
	// between the two writes. A zero Started (an entry written before it
	// existed) never equals a stored one.
	Started time.Time `json:"started,omitempty"`
	// IncompleteRuns is the number of consecutive runs of the repository that
	// ended without the outcome completed. Both writers compute it under the
	// record's file lock; a value the caller sets is replaced.
	IncompleteRuns int `json:"incomplete_runs"`
}

// ReaperRecord is the one record of reap runs (reaper.json).
type ReaperRecord struct {
	Started time.Time `json:"started"`
	Ended   time.Time `json:"ended"`
	Outcome string    `json:"outcome"`
	// LastSuccess is the end of the last successful run. A write that leaves
	// it nil keeps the stored value, so later failed runs do not erase it.
	LastSuccess *time.Time          `json:"last_success"`
	Repos       map[string]RepoReap `json:"repos"`
}

// ReadReaperRecord reads path; a missing file reads as an empty record.
func ReadReaperRecord(path string) (ReaperRecord, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return ReaperRecord{Repos: map[string]RepoReap{}}, nil
	}
	if err != nil {
		return ReaperRecord{}, err
	}
	var r ReaperRecord
	if err := json.Unmarshal(b, &r); err != nil {
		return ReaperRecord{}, err
	}
	if r.Repos == nil {
		r.Repos = map[string]RepoReap{}
	}
	return r, nil
}

// WriteReaperRecord merges r into the record at path atomically: r's run
// fields replace the stored ones, its Repos entries replace the stored entries
// of the same repo label and never drop other repositories' entries, and a nil
// LastSuccess keeps the stored one.
func WriteReaperRecord(ctx context.Context, path string, r ReaperRecord) error {
	unlock, err := flockFile(ctx, path+".lock", userLockWait)
	if err != nil {
		return err
	}
	defer unlock()
	old, err := ReadReaperRecord(path)
	if err != nil {
		old = ReaperRecord{Repos: map[string]RepoReap{}}
	}
	for k, v := range r.Repos {
		v.IncompleteRuns = nextIncompleteRuns(old.Repos, k, v)
		old.Repos[k] = v
	}
	r.Repos = old.Repos
	if r.LastSuccess == nil {
		r.LastSuccess = old.LastSuccess
	}
	b, err := json.MarshalIndent(&r, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(path, append(b, '\n'), nil)
}

// UpdateRepoReap replaces one repository's entry in the record at path and
// leaves every other field, the run fields and the last-success time
// included, as it was. A single-repository reap uses it.
func UpdateRepoReap(ctx context.Context, path string, e RepoReap) error {
	unlock, err := flockFile(ctx, path+".lock", userLockWait)
	if err != nil {
		return err
	}
	defer unlock()
	rec, err := ReadReaperRecord(path)
	if err != nil {
		rec = ReaperRecord{Repos: map[string]RepoReap{}}
	}
	e.IncompleteRuns = nextIncompleteRuns(rec.Repos, e.Label, e)
	rec.Repos[e.Label] = e
	b, err := json.MarshalIndent(&rec, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(path, append(b, '\n'), nil)
}

// nextIncompleteRuns is the count the entry e of repository label carries once
// written over the stored entries. The same run written again (equal, non-zero
// Started) keeps the stored count; otherwise completed resets it, skipped keeps
// it, and any other outcome (deadline, error, unreachable) adds one.
func nextIncompleteRuns(stored map[string]RepoReap, label string, e RepoReap) int {
	old := stored[label]
	if !e.Started.IsZero() && old.Started.Equal(e.Started) {
		return old.IncompleteRuns
	}
	switch e.Outcome {
	case "completed":
		return 0
	case "skipped":
		return old.IncompleteRuns
	default:
		return old.IncompleteRuns + 1
	}
}
