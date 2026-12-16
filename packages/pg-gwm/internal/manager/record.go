package manager

import (
	"time"

	"github.com/phillipgreenii/pg-gwm/internal/state"
)

// Record is what lease, renew and info return (INV-GWM-4). Absent values are
// null; Metadata is always an object.
type Record struct {
	ID              string            `json:"id"`
	WorktreePath    string            `json:"worktree_path"`
	Repo            string            `json:"repo"`
	Owner           *string           `json:"owner"`
	Branch          *string           `json:"branch"`
	Head            string            `json:"head"`
	Status          state.Status      `json:"status"`
	LeaseID         *string           `json:"lease_id"`
	LeaseTTL        *string           `json:"lease_ttl"`
	LeaseExpiration *string           `json:"lease_expiration"`
	Name            *string           `json:"name"`
	Metadata        map[string]string `json:"metadata"`
	CreatedAt       string            `json:"created_at"`
	Managed         bool              `json:"managed"`
	// Renewed is set only by lease --or-renew.
	Renewed *bool `json:"renewed,omitempty"`
	// BranchRemoved and BranchKeptReason are set only by release: whether the
	// released branch was deleted and, when it was not, why (not-landed,
	// flag-not-given, checked-out-elsewhere, tip-moved, no-branch).
	BranchRemoved    *bool  `json:"branch_removed,omitempty"`
	BranchKeptReason string `json:"branch_kept_reason,omitempty"`
	// BranchFreed is set only by release, when the lease held a branch: true
	// when the branch was detached from or removed, false when the detach
	// failed and the branch stays checked out until a reap frees it.
	BranchFreed *bool `json:"branch_freed,omitempty"`
	// Restored is set by a lease that put saved work from an earlier reap of
	// the branch back into the worktree as staged changes.
	Restored *Restored `json:"restored,omitempty"`
	// PreservedUnrestored lists preserved branches of the leased branch that
	// were not restored, with context for resolving them.
	PreservedUnrestored []PreservedContext `json:"preserved_unrestored,omitempty"`
	// Warnings are for standard error; they are not part of the output.
	Warnings []string `json:"-"`
}

func strPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func rfc3339(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// record renders w, whose head commit is head, as a Record.
func (m *Manager) record(w state.Worktree, head string) Record {
	return RecordOf(w, m.Repo.Label, head, m.now())
}

// RecordOf renders w of the repository labelled label, whose head commit is
// head, as a Record with its status as of now. It is the one record builder:
// the commands and the exporter's /leases route both use it.
func RecordOf(w state.Worktree, label, head string, now time.Time) Record {
	r := Record{
		ID:           w.ID,
		WorktreePath: w.Path,
		Repo:         label,
		Branch:       strPtr(w.Branch),
		Head:         head,
		Status:       w.Effective(now),
		Metadata:     map[string]string{},
		CreatedAt:    rfc3339(w.CreatedAt),
		Managed:      true,
	}
	if l := w.Lease; l != nil {
		r.Owner = strPtr(l.Owner)
		r.LeaseID = strPtr(l.ID)
		r.Name = strPtr(l.Name)
		if !l.TTL.IsZero() {
			s := l.TTL.String()
			r.LeaseTTL = &s
		}
		if l.Expiry != nil {
			s := rfc3339(*l.Expiry)
			r.LeaseExpiration = &s
		}
		for k, v := range l.Metadata {
			r.Metadata[k] = v
		}
	}
	return r
}
