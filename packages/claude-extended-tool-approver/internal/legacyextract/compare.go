package legacyextract

import (
	"encoding/json"
	"fmt"
	"regexp"
	"runtime"
	"strings"
	"sync"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/claudecodeadapter"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/effectpolicy"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/goldencorpus"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
)

// Disagreement is one legacy-tagged row whose expected_verdict (the OLD
// RuleChain's verdict, as extracted) disagrees with what the NEW effect
// engine (claudecodeadapter.Evaluate, driven with DefaultRegistry/
// DefaultPolicies/DefaultGraphPolicies and a zero-value RequestConfig --
// matching the row's own empty Settings/RulesConfig fixture) produces on
// the SAME tool_input today. Per the docket design's own disposition rule
// (Phase 0 item 3): "Legacy rows are an oracle to DISPOSITION, not to
// match" -- every disagreement here is resolved into exactly one of the
// three named buckets, never left open.
type Disagreement struct {
	Case        string
	Family      string
	ToolName    string
	Command     string
	OldVerdict  goldencorpus.Verdict
	NewVerdict  goldencorpus.Verdict
	NewReason   string
	Disposition string
	Rationale   string
}

var evalVerdict = map[evalcontract.Decision]goldencorpus.Verdict{
	evalcontract.Approve: goldencorpus.Approve,
	evalcontract.Reject:  goldencorpus.Reject,
	evalcontract.Abstain: goldencorpus.NotApprove,
	evalcontract.Ask:     goldencorpus.NotApprove,
}

// CompareResult is the comparison pass's own summary counters, alongside
// the disagreement list itself.
type CompareResult struct {
	Comparable    int // rows whose ToolName the new adapter models at all
	NotComparable int // rows using a tool the adapter has no opinion on (Skill/Agent/MCP/etc)
	Agreed        int
	Disagreements []Disagreement
}

// CompareAgainstNewEngine runs every Bash/Write/Edit/MultiEdit legacy row
// through the real, production DefaultPolicies/DefaultGraphPolicies/
// DefaultRegistry chain and reports every disagreement with the row's own
// (extracted, legacy) expected_verdict, dispositioned per
// disagreementDisposition below.
func CompareAgainstNewEngine(rows []goldencorpus.Row) (*CompareResult, error) {
	reg := cmddesc.DefaultRegistry()
	policies := effectpolicy.DefaultPolicies()
	graphPolicies := effectpolicy.DefaultGraphPolicies()

	// Each row's evaluation is independent and dominated by filesystem
	// latency (pathspec stats every ancestor of every operand; on macOS a
	// path under the autofs-backed /home costs ~20ms per stat), so rows are
	// evaluated by a bounded worker pool and merged back IN ROW ORDER below:
	// the result (counters, Disagreements order, first error) is identical
	// to a sequential pass.
	outs := make([]rowOutcome, len(rows))
	workers := runtime.GOMAXPROCS(0) * 4
	if workers > len(rows) {
		workers = len(rows)
	}
	next := make(chan int)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				outs[i] = compareRow(rows[i], reg, policies, graphPolicies)
			}
		}()
	}
	for i := range rows {
		next <- i
	}
	close(next)
	wg.Wait()

	cr := &CompareResult{}
	for _, o := range outs {
		if o.err != nil {
			return nil, o.err
		}
		switch o.kind {
		case rowNotComparable:
			cr.NotComparable++
		case rowAgreed:
			cr.Comparable++
			cr.Agreed++
		case rowDisagreed:
			cr.Comparable++
			cr.Disagreements = append(cr.Disagreements, o.disagreement)
		}
	}
	return cr, nil
}

type rowOutcomeKind int

const (
	rowNotComparable rowOutcomeKind = iota
	rowAgreed
	rowDisagreed
)

// rowOutcome is the per-row result of compareRow, merged in row order by
// CompareAgainstNewEngine.
type rowOutcome struct {
	kind         rowOutcomeKind
	disagreement Disagreement
	err          error
}

// compareRow evaluates ONE legacy row against the new engine.
func compareRow(row goldencorpus.Row, reg cmddesc.Registry, policies []effectpolicy.Policy, graphPolicies []effectpolicy.GraphPolicy) rowOutcome {
	toolName := row.ToolInput.ToolName
	if toolName != "Bash" && !claudecodeadapter.IsFileEditTool(toolName) {
		return rowOutcome{kind: rowNotComparable}
	}
	raw, err := json.Marshal(row.ToolInput.ToolInput)
	if err != nil {
		return rowOutcome{err: fmt.Errorf("legacyextract: marshalling tool_input for %s: %w", row.Case, err)}
	}
	// A row naming workspace_markers is replayed from a real marker directory
	// (the synthetic cwd can never be a trusted exec location).
	tree, err := row.CWDPathState.MaterializeTree()
	if err != nil {
		return rowOutcome{err: fmt.Errorf("legacyextract: %s: %w", row.Case, err)}
	}
	defer tree.Cleanup()
	defer tree.Scope()()
	rowCWD, rowRoot := tree.CWD, tree.ProjectRoot
	raw = []byte(tree.Expand(string(raw)))
	input := &hookio.HookInput{
		ToolName:       toolName,
		ToolInput:      raw,
		CWD:            rowCWD,
		PermissionMode: string(row.Mode),
	}
	cfg := claudecodeadapter.RequestConfig{ProjectRoot: rowRoot, VettedHosts: row.RulesConfig.VettedHosts, BuildToolVerbs: engineBuildToolVerbs(row.RulesConfig.BuildToolVerbs), SSHAllowedUsers: row.RulesConfig.SSHAllowedUsers, SSHPasswordFlagPatterns: row.RulesConfig.SSHPasswordFlagPatterns}
	resp, err := claudecodeadapter.Evaluate(input, cfg, reg, policies, graphPolicies)
	if err != nil {
		// The adapter refused the input outright (e.g. an unparseable
		// command) -- not comparable, not a disagreement.
		return rowOutcome{kind: rowNotComparable}
	}
	newVerdict := evalVerdict[resp.Decision]
	if newVerdict == row.ExpectedVerdict {
		return rowOutcome{kind: rowAgreed}
	}
	cmd, _ := row.ToolInput.ToolInput["command"].(string)
	disposition, rationale := disagreementDisposition(row, newVerdict, resp.Reason)
	return rowOutcome{kind: rowDisagreed, disagreement: Disagreement{
		Case:        row.Case,
		Family:      familyTag(row),
		ToolName:    toolName,
		Command:     cmd,
		OldVerdict:  row.ExpectedVerdict,
		NewVerdict:  newVerdict,
		NewReason:   resp.Reason,
		Disposition: disposition,
		Rationale:   rationale,
	}}
}

func familyTag(row goldencorpus.Row) string {
	for _, t := range row.Tags {
		if len(t) > len("legacy-") && t[:len("legacy-")] == "legacy-" {
			return t[len("legacy-"):]
		}
	}
	return "unknown"
}

// coverageGapReason matches a new-engine Reason string that says, in
// substance, "I have no domain knowledge for this command/operand at all"
// (cmddesc has no CommandSchema registered for it, or a schema exists but
// doesn't model this subcommand/flag). R1 states the effect engine
// REPLACES RuleChain but the actual per-family retarget (porting git/gh/
// docker/kubectl/vault/sqlite3/ssh/nix/... domain knowledge into cmddesc
// schemas and effectpolicy policies) is explicitly LATER work (this
// docket's own Phase 0.5 packet and beyond) -- Phase 0 is the freeze/oracle
// snapshot BEFORE that retarget, so a coverage-gap disagreement is an
// EXPECTED, already-understood gap, not a fact needing individual
// per-command judgement.
var coverageGapReason = regexp.MustCompile(`no schema for|unmodeled|unknown flag|no executable|no operator declaration|all \d+ command nodes? permitted`)

// configArtifactReason matches a new-engine Reason string that depends on
// OPERATOR configuration (VettedHosts, KubeContexts, RemotePaths,
// BuildToolVerbs) this comparison pass deliberately runs with a ZERO-VALUE
// RequestConfig (matching every extracted row's own empty
// Settings/RulesConfig fixture -- see this package's doc comment). A row
// whose new-engine reason cites exactly this kind of unconfigured state
// (e.g. "host is not vetted", a remote target read as a runtime
// expansion) is NOT a genuine legacy-vs-new policy disagreement: the
// legacy RuleChain test that produced it very likely ran against ITS OWN
// hard-coded vetted-host/kube-context fixture that this converter does not
// (and, for a Phase-0 corpus row with an intentionally empty RulesConfig,
// should not) reproduce. These are reported separately as a comparison
// LIMITATION, not dispositioned into one of the three named buckets.
var configArtifactReason = regexp.MustCompile(`host is not vetted|is a runtime expansion|kube`)

// disagreementDisposition resolves ONE legacy-vs-new disagreement.
//
// The docket design names three buckets (Phase 0 item 3, verbatim): "old
// was a hole" (new stricter, keep), "new too strict" (spec/policy work), or
// "accepted change". This function auto-resolves what is MECHANICALLY
// diagnosable from the new engine's own stated Reason and the verdict
// transition, and is explicit about what it does NOT diagnose:
//
//   - "accepted change": same restrictiveness rank, different verdict
//     spelling (e.g. old Reject vs new NotApprove/abstain) -- the
//     permission-gate effect is unchanged.
//   - "comparison artifact (not a genuine disagreement)": the new reason
//     cites operator configuration this comparison pass never populates
//     (see configArtifactReason) -- reported for transparency, excluded
//     from the "needs manual review" remainder count.
//   - "new too strict" (spec/policy work): the new reason cites a
//     registry/policy COVERAGE gap (see coverageGapReason) -- the new
//     engine has not yet been extended with this command/family's domain
//     knowledge (R1's retarget is explicitly later-phase work), REGARDLESS
//     of whether the symptom direction is over- or under-blocking, because
//     the root cause and the remedy (add the missing schema/policy) are
//     identical either way.
//   - "needs manual review": everything else -- a genuine strictness delta
//     with no mechanically-diagnosable cause, left for a human (or a
//     follow-up pass reading each case) to resolve into "old was a hole"
//     vs "new too strict" by judging the command's actual danger.
func disagreementDisposition(row goldencorpus.Row, newVerdict goldencorpus.Verdict, newReason string) (string, string) {
	rank := func(v goldencorpus.Verdict) int {
		switch v {
		case goldencorpus.Approve:
			return 0
		case goldencorpus.NotApprove:
			return 1
		case goldencorpus.Reject:
			return 2
		}
		return 1
	}
	oldRank, newRank := rank(row.ExpectedVerdict), rank(newVerdict)
	if familyTag(row) == "primarycommit" && newVerdict == goldencorpus.NotApprove && strings.Contains(newReason, "ruling D3") {
		return "accepted change", fmt.Sprintf(
			"operator ruling D3 (ruling #4, Phillip, 2026-09-26: an agent commit on the canonical clone's primary branch abstains), implemented as the general commit-on-canonical-primary policy keyed on the commit-creating effect (old=%s -> new=%s; new reason: %s). The row grades not-approve.",
			row.ExpectedVerdict, newVerdict, newReason,
		)
	}
	if (familyTag(row) == "primarycommit" || familyTag(row) == "primarypush") &&
		row.ExpectedVerdict == goldencorpus.Reject && newVerdict == goldencorpus.NotApprove &&
		strings.Contains(newReason, "unmodeled subcommand") {
		return "accepted change", fmt.Sprintf(
			"the legacy rule rejected a git alias (repo-config, shell or injected via -c) that hides a commit or push; the engine abstains (old=%s -> new=%s; new reason: %s). Design P16: an alias.* key without a leading ! has no class, so the verdict is abstain because an alias can hide a forbidden verb; P3: an unknown subcommand is never approved, it abstains; R5. Rejecting the alias would be stricter than the verb it hides (D3: a commit on the canonical primary abstains; R6: a push is approvable). The row grades not-approve and must never approve.",
			row.ExpectedVerdict, newVerdict, newReason,
		)
	}
	if familyTag(row) == "git" && row.ExpectedVerdict == goldencorpus.Reject && isGitPush(row) {
		switch newVerdict {
		case goldencorpus.NotApprove:
			return "accepted change", fmt.Sprintf(
				"the legacy rule rejected this git push; the engine abstains (old=%s -> new=%s; new reason: %s). Ruling D8 (ruling #5, 2026-09-26): a push is approvable only to a configured remote name or with no remote argument, so a URL or path target (including --repo=URL, whose abbreviated spelling git accepts per gitcli(7), \"Abbreviating long options\") abstains; git itself refuses --force=x (\"option force takes no value\"), so that command never pushes. The row grades not-approve and must never approve.",
				row.ExpectedVerdict, newVerdict, newReason,
			)
		case goldencorpus.Approve:
			return "accepted change", fmt.Sprintf(
				"the legacy rule rejected an abbreviated --force-with-lease to a named remote; the engine approves (old=%s -> new=%s; new reason: %s). Ruling R6 (2026-09-25): git push and --force-with-lease are approvable; gitcli(7), \"Abbreviating long options\": a unique prefix of a long option is the fully spelled option, so --force-w and --force-with-leas are --force-with-lease and get the verdict of the full spelling (design P14: a spec fact).",
				row.ExpectedVerdict, newVerdict, newReason,
			)
		}
	}
	if oldRank == newRank {
		return "accepted change", fmt.Sprintf(
			"same restrictiveness rank, different verdict spelling (old=%s -> new=%s; new reason: %s) -- permission-gate effect is unchanged.",
			row.ExpectedVerdict, newVerdict, newReason,
		)
	}
	if familyTag(row) == "secrets" && row.ExpectedVerdict == goldencorpus.NotApprove &&
		newVerdict == goldencorpus.Reject && strings.Contains(newReason, "well-known credential store") &&
		!strings.Contains(newReason, "path:stat") {
		// Narrowed (operator ruling 2026-12-20): only a CONTENT read or a write of
		// a credential store is an accepted ask-to-reject. A metadata-only
		// observation (path:stat) now asks in the engine, so a reject there is a
		// regression and must stay visible instead of being waved through.
		return "accepted change", fmt.Sprintf(
			"the legacy secrets rule asked for confirmation on a credential-store path; the effect engine hard-rejects the same access (old=%s -> new=%s; new reason: %s). This stricter ask-to-reject shape is the already-recorded spike-stricter agreement in internal/effectpolicy/testdata/agreement.txt, not a hole in the old rule and not over-blocking.",
			row.ExpectedVerdict, newVerdict, newReason,
		)
	}
	if configArtifactReason.MatchString(newReason) {
		return "comparison artifact (not a genuine disagreement)", fmt.Sprintf(
			"new reason cites operator configuration (VettedHosts/KubeContexts/RemotePaths) this comparison pass runs with a zero-value RequestConfig (old=%s -> new=%s; new reason: %s) -- re-run with the legacy test's own fixture values to get a real answer.",
			row.ExpectedVerdict, newVerdict, newReason,
		)
	}
	if coverageGapReason.MatchString(newReason) {
		return "new too strict", fmt.Sprintf(
			"new engine has no registry/policy coverage for this command or subcommand yet (old=%s -> new=%s; new reason: %s) -- R1's per-family retarget (porting this domain knowledge into cmddesc/effectpolicy) is later-phase work, not this packet's; needs spec/policy work regardless of symptom direction.",
			row.ExpectedVerdict, newVerdict, newReason,
		)
	}
	direction := "new is STRICTER than the legacy oracle"
	if newRank < oldRank {
		direction = "new is LESS strict than the legacy oracle"
	}
	return "needs manual review", fmt.Sprintf(
		"%s (old=%s -> new=%s; new reason: %s) -- resolve to \"old was a hole\" or \"new too strict\" by judging whether the extra/reduced strictness is correct for this specific command.",
		direction, row.ExpectedVerdict, newVerdict, newReason,
	)
}

// isGitPush reports whether the row's Bash command is a `git push`.
func isGitPush(row goldencorpus.Row) bool {
	cmd, _ := row.ToolInput.ToolInput["command"].(string)
	f := strings.Fields(cmd)
	return len(f) >= 2 && f[0] == "git" && f[1] == "push"
}
