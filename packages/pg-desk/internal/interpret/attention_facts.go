package interpret

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/config"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/gather"
)

// PRAttentionFacts is the narrow set of facts the attention evaluator's
// pr.own-ci-failing rule needs that the stored interpretation row does not
// carry: whether the PR is open and non-draft, and the raw CI rollup. They are
// derived by the SAME helper Interpret uses (computeCIRollup), so the attention
// feed, the dashboard panels and `pg-desk links` cannot disagree about what is
// failing. Who owes the next step is NOT here: it is the stored waiting-on
// decision (docs/behavior/pg-desk/interpret.md, "Waiting-on: the single
// decision").
type PRAttentionFacts struct {
	Open  bool
	Draft bool
	// CIState is the rollup display state (none, unknown, pending, success
	// or failure) after the check_interpreters exclusions. It is NEVER softened
	// by review_exempt_checks: that softening only decides the panels.
	CIState string
}

// DerivePRAttentionFacts decodes a stored entity's facts JSON (a gather.Facts
// document) and derives PRAttentionFacts under cfg. It is pure and reads no
// clock. A document with no pr_show, or one that does not decode, is an
// error: the caller treats such an entity as not evaluable.
func DerivePRAttentionFacts(factsJSON string, cfg *config.Config) (PRAttentionFacts, error) {
	facts, pr, err := decodeStoredPR(factsJSON)
	if err != nil {
		return PRAttentionFacts{}, err
	}
	var interps []config.CheckInterpreterConfig
	var exempt []string
	if cfg != nil {
		interps = cfg.CheckInterpreters
		exempt = cfg.ReviewExemptChecks
	}
	ci := computeCIRollup(facts.CI, interps, pr.HeadSHA, exempt, pr.ChecksRollup)
	return PRAttentionFacts{
		Open:    pr.State == "open",
		Draft:   pr.Draft,
		CIState: ci.State,
	}, nil
}

// errNoPRShow is the error of a facts document that carries no pr_show; the
// caller treats such an entity as not evaluable.
var errNoPRShow = errors.New("interpret: stored facts carry no pr_show")

// PRAttentionFactsFromStored builds PRAttentionFacts from an entity's stored
// narrow projection (store.ListEntitiesForFocus, a document of the facts'
// shape) and the CI rollup state stored with its interpretation. Open and
// Draft are decoded from pr_show exactly as DerivePRAttentionFacts decodes
// them; CIState is ciState as given ("" when the interpretation row carries
// no CI state for its as-of time). The projection always writes a pr_show
// object, with JSON null members for what the facts lack, so a pr_show that is
// absent, null, or whose members are all null is the missing-section error.
// It also accepts the full facts (the store falls back to them before the
// projection reaches the current shape).
func PRAttentionFactsFromStored(projectedFacts string, ciState string) (PRAttentionFacts, error) {
	_, pr, err := decodeStoredPR(projectedFacts)
	if err != nil {
		return PRAttentionFacts{}, err
	}
	return PRAttentionFacts{Open: pr.State == "open", Draft: pr.Draft, CIState: ciState}, nil
}

// decodeStoredPR decodes a stored facts document and its pr_show section, the
// sequence both attention-facts builders share. A pr_show that is sectionAbsent
// is errNoPRShow.
func decodeStoredPR(factsJSON string) (gather.Facts, prShow, error) {
	var facts gather.Facts
	if err := json.Unmarshal([]byte(factsJSON), &facts); err != nil {
		return facts, prShow{}, fmt.Errorf("interpret: decode stored facts: %w", err)
	}
	if sectionAbsent(facts.PRShow) {
		return facts, prShow{}, errNoPRShow
	}
	pr, err := decodePRShow(facts.PRShow)
	if err != nil {
		return facts, prShow{}, fmt.Errorf("interpret: decode pr show: %w", err)
	}
	return facts, pr, nil
}

// sectionAbsent reports whether a facts section reads as missing: empty, JSON
// null, or an object whose members are all null (the narrow projection writes
// every section it carries, with null members for absent keys). A section
// that is not an object is not absent; its decoder reports it.
func sectionAbsent(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return true
	}
	var members map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &members); err != nil {
		return false
	}
	for _, m := range members {
		if !bytes.Equal(bytes.TrimSpace(m), []byte("null")) {
			return false
		}
	}
	return true
}
