package attention

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/config"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/interpret"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/store"
)

// View is the projection of one entity the rules read: the stored
// interpretation row (decoded) plus, lazily and only for the rules that need
// them, the narrow facts the interpretation does not carry. The projector
// MUST NOT re-implement interpretation: panels, approvals and match reasons
// are read as stored, and the facts it derives go through internal/interpret's
// own helpers.
type View struct {
	Repo string
	Type string
	ID   string

	Ownership    string
	Panel        string
	Approvals    interpret.Approvals
	MatchReasons []string
	// Degraded is true when the stored interpretation is degraded; no rule
	// raises on a degraded view (INV-ATTNEVAL-6).
	Degraded bool
	// AsOf is the interpretation's as-of time (zero when unparsable).
	AsOf time.Time
	// Now is the injected clock's reading (in the clock's own zone), set by Evaluate before any rule
	// runs; it is the clock input of a time-based rule. Zero when the view
	// was projected without an evaluation, and a time-based rule then raises
	// nothing.
	Now time.Time

	// Entity is the stored entity row; nil when the entity has none. Its
	// Facts is the narrow projection (store.ListEntitiesForFocus), not the
	// full facts.
	Entity *store.Entity

	// ciState is the CI rollup state stored with the interpretation row; ""
	// when the row carries none for its as-of time.
	ciState string

	cfg      *config.Config
	factsOK  bool
	factsErr bool
	facts    interpret.PRAttentionFacts

	issueFactsOK  bool
	issueFactsErr bool
	issueFacts    interpret.IssueAttentionFacts
}

// Ref is the view's "<type>:<id>".
func (v *View) Ref() string { return Ref(v.Type, v.ID) }

// OwnPR reports whether the PR is the operator's own (mine or co-owned).
func (v *View) OwnPR() bool { return interpret.Ownership(v.Ownership).ActsAsMine() }

// WaitingOn is the stored result of the single waiting-on decision (who owes
// the next step); empty for a row stored before the decision was stored, which
// no PR rule raises on until the entity is interpreted again.
func (v *View) WaitingOn() interpret.WaitingOn { return interpret.WaitingOn(v.Approvals.WaitingOn) }

// Reason is the stored reason code of the waiting-on decision.
func (v *View) Reason() string { return v.Approvals.Reason }

func (v *View) waitingOnName() string {
	if v.Approvals.WaitingOn == "" {
		return "nobody recorded (not yet interpreted)"
	}
	return v.Approvals.WaitingOn
}

// PRFacts returns the PR's attention facts, computed at most once: open and
// draft from the entity's narrow projection and the CI state stored with the
// interpretation, unless Project already derived them from the full facts
// (the fallback for a row with no stored CI state). ok is false when the
// entity has no stored facts or they do not decode; a rule then raises
// nothing.
func (v *View) PRFacts() (interpret.PRAttentionFacts, bool) {
	if v.factsOK {
		return v.facts, true
	}
	if v.factsErr || v.Entity == nil {
		return interpret.PRAttentionFacts{}, false
	}
	f, err := interpret.PRAttentionFactsFromStored(v.Entity.Facts, v.ciState)
	if err != nil {
		v.factsErr = true
		return interpret.PRAttentionFacts{}, false
	}
	v.facts, v.factsOK = f, true
	return f, true
}

// loadFullCIFacts is the one full-facts read attention makes
// (INV-ATTNEVAL-7): for an own, open, non-draft PR whose interpretation row
// carries no CI state for its as-of time, it reads that PR's full facts and
// derives its attention facts from them, so the CI rule still sees the real
// rollup until the PR is re-interpreted. Every other view (not a pr, not own,
// degraded, closed, draft, no entity row, a stored CI state) reads nothing:
// pr.own-ci-failing decides those without the CI state. A read error is
// returned, so Evaluate fails rather than reporting an all-clear
// (INV-ATTNEVAL-6).
func (v *View) loadFullCIFacts(ctx context.Context, r Reader) error {
	if v.Type != "pr" || v.Entity == nil || v.ciState != "" || v.Degraded || !v.OwnPR() {
		return nil
	}
	narrow, err := interpret.PRAttentionFactsFromStored(v.Entity.Facts, "")
	if err != nil || !narrow.Open || narrow.Draft {
		return nil
	}
	ent, found, err := r.GetEntity(ctx, v.Repo, v.Type, v.ID)
	if err != nil {
		return fmt.Errorf("attention: read facts of %s: %w", v.Ref(), err)
	}
	if !found {
		v.factsErr = true
		return nil
	}
	f, err := interpret.DerivePRAttentionFacts(ent.Facts, v.cfg)
	if err != nil {
		v.factsErr = true
		return nil
	}
	v.facts, v.factsOK = f, true
	return nil
}

// IssueFacts returns the facts derived from an issue entity's narrow
// projection (which carries every issue_show key they read), computed at
// most once. ok is false when the view is not an issue, has no
// stored facts, or they do not decode; a rule then raises nothing.
func (v *View) IssueFacts() (interpret.IssueAttentionFacts, bool) {
	if v.issueFactsOK {
		return v.issueFacts, true
	}
	if v.Type != "issue" || v.issueFactsErr || v.Entity == nil {
		return interpret.IssueAttentionFacts{}, false
	}
	f, err := interpret.DeriveIssueAttentionFacts(v.Entity.Facts, v.cfg)
	if err != nil {
		v.issueFactsErr = true
		return interpret.IssueAttentionFacts{}, false
	}
	v.issueFacts, v.issueFactsOK = f, true
	return f, true
}

func (v *View) candidate(kind string, sev Severity, reason string) Candidate {
	return Candidate{Kind: kind, Type: v.Type, ID: v.ID, Severity: sev, Reason: reason, Since: v.AsOf}
}

// Project builds one View per stored interpretation row of repo, in the
// store's deterministic order, then one View per stored entity of a type other
// than pr that has no interpretation row (an issue or thread hydrated by the
// generic entity pipeline needs none: its rules read its stored facts, and
// such a view has an empty panel, approvals and match reasons). A pr entity
// without an interpretation row is not projected, because a PR rule reads the
// interpretation. An entity the store marks inactive (no longer watched) is
// not projected. A row whose JSON columns do not decode is projected as
// degraded rather than dropped, so it raises nothing but still has an
// explainable trace.
//
// Entities are read through the narrow projection (ListEntitiesForFocus),
// never the full facts, with one exception (INV-ATTNEVAL-7, see
// loadFullCIFacts): a GetEntity for each own, open, non-draft PR whose
// interpretation row carries no CI state. Its read error is Project's error.
func Project(ctx context.Context, r Reader, repo string, cfg *config.Config) ([]*View, error) {
	rows, err := r.ListInterpretations(ctx)
	if err != nil {
		return nil, fmt.Errorf("attention: read interpretations: %w", err)
	}
	// One read of the entity table serves both the per-row lookup below and the
	// entity-only views after it (a GetEntity per interpretation row was a
	// query per row).
	ents, err := r.ListEntitiesForFocus(ctx)
	if err != nil {
		return nil, fmt.Errorf("attention: read entities: %w", err)
	}
	type entKey struct{ repo, typ, id string }
	byKey := make(map[entKey]*store.Entity, len(ents))
	for i := range ents {
		byKey[entKey{ents[i].Repo, ents[i].EntityType, ents[i].EntityID}] = &ents[i]
	}
	var out []*View
	seen := map[string]bool{}
	for _, row := range rows {
		if row.Repo != repo {
			continue
		}
		v := &View{
			Repo: row.Repo, Type: row.EntityType, ID: row.EntityID,
			Ownership: row.Ownership, Panel: row.Panel, Degraded: row.Degraded,
			ciState: row.CIState, cfg: cfg,
		}
		if t, perr := time.Parse(time.RFC3339, row.AsOf); perr == nil {
			v.AsOf = t
		}
		if row.Approvals != "" {
			if jerr := json.Unmarshal([]byte(row.Approvals), &v.Approvals); jerr != nil {
				v.Degraded = true
			}
		}
		if row.MatchReasons != "" {
			if jerr := json.Unmarshal([]byte(row.MatchReasons), &v.MatchReasons); jerr != nil {
				v.Degraded = true
			}
		}
		if ent, found := byKey[entKey{row.Repo, row.EntityType, row.EntityID}]; found {
			if ent.Inactive {
				continue
			}
			c := *ent
			v.Entity = &c
		}
		if err := v.loadFullCIFacts(ctx, r); err != nil {
			return nil, err
		}
		seen[v.Ref()] = true
		out = append(out, v)
	}

	for i := range ents {
		ent := ents[i]
		if ent.Repo != repo || ent.EntityType == "pr" || ent.Inactive || seen[Ref(ent.EntityType, ent.EntityID)] {
			continue
		}
		v := &View{Repo: ent.Repo, Type: ent.EntityType, ID: ent.EntityID, Entity: &ent, cfg: cfg}
		if t, perr := time.Parse(time.RFC3339, ent.AsOf); perr == nil {
			v.AsOf = t
		}
		out = append(out, v)
	}
	return out, nil
}
