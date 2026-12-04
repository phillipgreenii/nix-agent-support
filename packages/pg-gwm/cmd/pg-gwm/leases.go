package main

import (
	"encoding/json"
	"math"
	"net/http"
	"sort"
	"time"

	"github.com/phillipgreenii/pg-gwm/internal/manager"
	"github.com/phillipgreenii/pg-gwm/internal/metrics"
	"github.com/phillipgreenii/pg-gwm/internal/state"
	"github.com/phillipgreenii/x/scrapesnap"
)

// leasesSchemaVersion is the /leases body's schema_version. It changes only on
// a breaking change to the body; adding a field is not one.
const leasesSchemaVersion = 1

// statusRank is the server-side order of /leases records: what needs a look
// first (an elapsed lease, a broken worktree), then live leases, then the
// transient states, then the idle ones. Every status in metrics.Statuses MUST
// have a rank (a test enforces it).
var statusRank = map[state.Status]int{
	state.LeaseExpired: 0,
	state.Broken:       1,
	state.Leased:       2,
	state.Preparing:    3,
	state.Creating:     4,
	state.Reclaiming:   5,
	state.Released:     6,
	state.Available:    7,
}

// leaseRecord is one /leases record: the INV-GWM-4 record without head (the
// snapshot never runs git, and an empty head would break "absent is null")
// plus the lease's acquisition time and the seconds derived at request time.
type leaseRecord struct {
	manager.Record
	// NoHead hides the embedded Record's head: the shallower field wins and,
	// being nil, is omitted.
	NoHead           *struct{} `json:"head,omitempty"`
	LeaseAcquired    *string   `json:"lease_acquired"`
	LeaseAgeSeconds  *int64    `json:"lease_age_seconds"`
	ExpiresInSeconds *int64    `json:"expires_in_seconds"`
}

type repoError struct {
	Repo string `json:"repo"`
	Kind string `json:"kind"`
}

type leasesBody struct {
	SchemaVersion int           `json:"schema_version"`
	CollectedAt   string        `json:"collected_at"`
	Records       []leaseRecord `json:"records"`
	RepoErrors    []repoError   `json:"repo_errors"`
}

// wholeSeconds floors d to seconds, so an overdue lease is negative from its
// first instant.
func wholeSeconds(d time.Duration) *int64 {
	s := int64(math.Floor(d.Seconds()))
	return &s
}

// leasesOf builds the /leases body from snap as of now. It reads nothing but
// snap: no git, no state file.
func leasesOf(snap metrics.Snapshot, now time.Time) leasesBody {
	body := leasesBody{
		SchemaVersion: leasesSchemaVersion,
		CollectedAt:   snap.CollectedAt.UTC().Format(time.RFC3339),
		Records:       []leaseRecord{},
		RepoErrors:    []repoError{},
	}
	for _, r := range snap.Repos {
		switch {
		case r.Unreachable:
			body.RepoErrors = append(body.RepoErrors, repoError{Repo: r.Label, Kind: "unreachable"})
			continue
		case !r.HaveState:
			body.RepoErrors = append(body.RepoErrors, repoError{Repo: r.Label, Kind: "state-unreadable"})
			continue
		}
		for _, w := range r.Entries {
			rec := leaseRecord{Record: manager.RecordOf(w, r.Label, "", now)}
			if l := w.Lease; l != nil {
				acq := l.Acquired.UTC().Format(time.RFC3339)
				rec.LeaseAcquired = &acq
				rec.LeaseAgeSeconds = wholeSeconds(now.Sub(l.Acquired))
				if l.Expiry != nil {
					rec.ExpiresInSeconds = wholeSeconds(l.Expiry.Sub(now))
				}
			}
			body.Records = append(body.Records, rec)
		}
	}
	sort.SliceStable(body.Records, func(i, j int) bool {
		a, b := body.Records[i], body.Records[j]
		if ra, rb := rank(a.Status), rank(b.Status); ra != rb {
			return ra < rb
		}
		switch ea, eb := a.ExpiresInSeconds, b.ExpiresInSeconds; {
		case ea != nil && eb != nil && *ea != *eb:
			return *ea < *eb
		case ea != nil && eb == nil:
			return true
		case ea == nil && eb != nil:
			return false
		}
		return a.ID < b.ID
	})
	sort.SliceStable(body.RepoErrors, func(i, j int) bool { return body.RepoErrors[i].Repo < body.RepoErrors[j].Repo })
	return body
}

// rank is s's sort rank; a status without one sorts last.
func rank(s state.Status) int {
	if r, ok := statusRank[s]; ok {
		return r
	}
	return len(statusRank)
}

// leasesHandler serves GET /leases from the Poller's last snapshot, with
// status and the derived seconds computed at request time from the app clock.
// Before the first snapshot it answers 503.
func (a *app) leasesHandler(p *scrapesnap.Poller[metrics.Snapshot]) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		snap, ok := p.Holder().Load()
		if !ok {
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "no snapshot yet"})
			return
		}
		_ = json.NewEncoder(w).Encode(leasesOf(snap, a.clock()))
	}
}
