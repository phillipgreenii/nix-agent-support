package main

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/asklog"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/claudecodeadapter"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/effectpolicy"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/goldencorpus"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/pggwmconfig"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/configrules"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/settingseval"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/settlegrade"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/setup"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/trackeradapter"
	"github.com/spf13/cobra"
)

type evalResult struct {
	ID           int    `json:"id"`
	ToolName     string `json:"tool_name"`
	ToolSummary  string `json:"tool_summary"`
	CommandClass string `json:"command_class"`
	HookDecision string `json:"hook_decision"`
	ReplayResult string `json:"replay_result"`
	// replay_module / replay_reason are the DECIDING rule's Module and Reason,
	// taken from the RuleResult the CURRENT engine returned for this row. They are
	// per-site attribution for the replay verdict — for asks and for `{}` alike —
	// and are what makes ADR 0043's decision-3 demonstration executable from
	// `evaluate` alone (its Consequences name their absence a blocking
	// prerequisite).
	//
	// NOT the stored hook_reason column: that records what an OLDER binary said,
	// so joining on it would attribute today's verdict to yesterday's rule. (Nor
	// is it reachable here — asklog.QueryRows does not select it.)
	//
	// Empty is meaningful, not missing: engine.Evaluate manufactures its terminal
	// NoOpinion with no Module, so an empty pair on an `abstain` row IS the
	// attribution "the chain was exhausted and no rule had an opinion". Empty on a
	// stale-cwd row means no replay ran at all, exactly like replay_result.
	ReplayModule   string `json:"replay_module"`
	ReplayReason   string `json:"replay_reason"`
	SettingsResult string `json:"settings_result,omitempty"`
	Category       string `json:"category"`
	Outcome        string `json:"outcome"`
	SandboxEnabled *int   `json:"sandbox_enabled"`
	// approval_source is the derived approval-MECHANISM axis
	// {unknown,bypass,auto,settings,hook,user}; the four raw fields below back
	// it and let the skill segment orthogonally (e.g. agent_type IS NOT NULL).
	ApprovalSource string          `json:"approval_source"`
	PermissionMode *string         `json:"permission_mode"`
	AgentType      *string         `json:"agent_type"`
	OutcomeNotes   *string         `json:"outcome_notes"`
	ToolResponse   json.RawMessage `json:"tool_response"`
	// The fields below are filled only under --source tracker (omitted otherwise,
	// so --source ceta output is unchanged). They come from the tracker views.
	SettledBy        string `json:"settled_by,omitempty"`
	Settlement       string `json:"settlement,omitempty"`
	ConvertedAsk     *bool  `json:"converted_ask,omitempty"`
	EngineVerdict    string `json:"engine_verdict,omitempty"`
	DeliveredVerdict string `json:"delivered_verdict,omitempty"`
	IsError          *bool  `json:"is_error,omitempty"`
	DenialReason     string `json:"denial_reason,omitempty"`
	// grading_cell is the call's cell of the settlement grading table
	// (internal/settlegrade); empty for a call CETA settled itself or one that
	// fits no cell.
	GradingCell string `json:"grading_cell,omitempty"`
}

func newEvaluateCmd() *cobra.Command {
	var days int
	var since, settingsPath, format, approvalSource, baseline string
	var src sourceFlags
	var missesOnly, includeRetired bool
	var retiredRoots []string
	var corpusPaths []string
	cmd := &cobra.Command{
		Use:   "evaluate",
		Short: "Replay logged decisions and categorize them as correct or miss",
		Long: `Replay every logged decision through the current rule engine and
categorize each as correct, miss-caught-by-settings, miss-uncaught,
needs-review, unresolved, stale-cwd, or retired-root.

A row whose outcome is "unresolved" (never resolved — interrupted, abandoned,
or swept at SessionEnd) carries no ground truth, so it is categorized
"unresolved" and is never counted as correct or as a miss.

A row whose tool input (path, file_path, notebook_path, or a Glob pattern) lies
under a RETIRED root — a root that no longer exists since the 2026-10-15
workspace move (/Volumes/workplace, /Users/phillipg/phillipg_mbp, plus any
--retired-root) — that would otherwise be a miss is categorized "retired-root"
instead: today's configuration cannot reproduce a verdict about a path that is
gone, so it is not counted as a miss and --misses-only drops it (its replay_*
fields stay as evidence). Rows that replay correct keep their category.
--include-retired switches this off so those rows stay misses.

Use --settings to additionally evaluate each decision against a
Claude Code settings file so misses can be attributed to settings
coverage.

Use --approval-source to restrict evaluation to a single approval-mechanism
bucket (unknown|bypass|auto|settings|hook|user).

--format json also emits replay_module and replay_reason: the rule that PRODUCED
the replay verdict, and its reason. That is per-site attribution for the replay
itself, so an ask breakdown needs no second pass through the binary in hook mode:

  claude-extended-tool-approver evaluate --days 3 --format json |
    jq -r '.[] | select(.replay_result == "ask")
           | .replay_module + " | " + (.replay_reason | split("\n")[0] | .[0:33])' |
    sort | uniq -c | sort -rn

A reason is a rule's CONSTANT text with the offending detail interpolated into
it, so module plus a fixed-width prefix of the reason's first LINE is the site
key. Both trims are load-bearing: the detail can be a path, a whole heredoc or a
multi-line bd comment, and without them one site fragments across dozens of
lines. The width is a knob — widen it if two sites collapse together, narrow it
if one site splits.

--baseline <file> folds a decision-delta report into this same command instead
of a separate diff step. The FIRST invocation captures (the file does not
exist yet); a LATER invocation against the same path compares and reports
every row whose replay verdict moved, classified more-restrictive vs
less-restrictive and attributed to the deciding rule:

  claude-extended-tool-approver evaluate --format json --baseline base.json   # capture
  # ... edit rules, rebuild, run unit tests ...
  claude-extended-tool-approver evaluate --format json --baseline base.json   # compare

A baseline captured under different filters (--days/--since/--approval-source/
--misses-only/--settings) is refused rather than silently diffed. A compare that finds any row moved
less-restrictive exits 5 (exitcode.Degraded); a usage error exits 2; any other
failure exits 1. The default
bare-array --format json shape (and the jq recipe above) is unchanged when
--baseline is not given.

--source tracker replays the calls the claude-tool-tracker recorded (read-only,
from its published views; --tracker-db overrides the path) instead of CETA's ask
log. The default is --source ceta. The two histories are never mixed; under
tracker, ids are the tracker's call_id and each row also carries settled_by,
settlement, converted_ask, engine_verdict, delivered_verdict, is_error and
denial_reason, plus grading_cell, the call's cell of the settlement grading
table. The summary then also prints that table: every call CETA did not settle
placed by CETA's verdict and by who settled it and how (ask or abstain, person,
classifier, rule or mode, converted ask), ranked by count and grouped by tool
(Bash by command class); see internal/settlegrade. The correctness check is
graded against settlement: approved grades as allow, refused as deny, a call
that ran and errored as allow; pending and unresolved are left out and counted
as unresolved. Operator labels stay in CETA's database (set-correct-decision and
mark-excluded take the same --source), keyed by session_id + tool_use_id.

--corpus <path> switches evaluate to an entirely different grading source: the
labeled internal/goldencorpus corpus (e.g.
internal/goldencorpus/testdata/corpus.json and/or
internal/goldencorpus/testdata/corpus_legacy.json — repeat the flag to grade
more than one file together) instead of the ask log. Each corpus row's own
tool_input is replayed through the new effect engine
(claudecodeadapter.Evaluate) and graded against the row's own expected_verdict
under the corpus's three-way vocabulary (approve/reject/not-approve — see
internal/goldencorpus's package doc comment for the acceptance rule). --corpus
cannot be combined with the ask-log-only flags (--days/--since/--settings/
--approval-source/--baseline/--misses-only).`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := src.validate(); err != nil {
				return err
			}
			if len(corpusPaths) > 0 {
				if days > 0 || since != "" || settingsPath != "" || approvalSource != "" || baseline != "" || missesOnly || includeRetired || len(retiredRoots) > 0 {
					fmt.Fprintln(os.Stderr, "error: --corpus cannot be combined with --days/--since/--settings/--approval-source/--baseline/--misses-only/--include-retired/--retired-root (it grades a fixed corpus file, not the ask log)")
					os.Exit(1)
				}
				runEvaluateCorpus(corpusPaths, format)
				return nil
			}
			roots := []string{}
			if !includeRetired {
				roots = append(append(roots, defaultRetiredRoots...), retiredRoots...)
			}
			runEvaluate(days, since, settingsPath, format, approvalSource, baseline, missesOnly, roots, src)
			return nil
		},
	}
	cmd.Flags().IntVar(&days, "days", 0, "Only evaluate rows from the last N days")
	cmd.Flags().StringVar(&since, "since", "", "Only evaluate rows after this date (ISO8601)")
	cmd.Flags().StringVar(&settingsPath, "settings", "", "Path to settings file for settings evaluation")
	cmd.Flags().StringVar(&format, "format", "summary", "Output format: json|summary")
	cmd.Flags().StringVar(&approvalSource, "approval-source", "", "Only evaluate rows with this approval_source (unknown|bypass|auto|settings|hook|user)")
	cmd.Flags().StringVar(&baseline, "baseline", "", "Path to a baseline report: captures it if absent, compares against it and reports the decision delta if present")
	cmd.Flags().BoolVar(&missesOnly, "misses-only", false, "Only show rows where hook is wrong")
	cmd.Flags().BoolVar(&includeRetired, "include-retired", false, "Keep rows under retired roots as misses instead of categorizing them retired-root")
	cmd.Flags().StringArrayVar(&retiredRoots, "retired-root", nil, "Absolute root to treat as retired, in addition to the built-in list (repeatable)")
	addSourceFlags(cmd, &src)
	cmd.Flags().StringArrayVar(&corpusPaths, "corpus", nil, "Path to a goldencorpus JSON file (repeatable); grades the corpus's own expected_verdict instead of replaying the ask log")
	return cmd
}

// runEvaluate replays the ask log. retiredRoots is the (possibly empty) list
// of roots under which a row is categorized "retired-root" instead of replayed.
func runEvaluate(daysVal int, sinceVal, settingsPathVal, formatVal, approvalSourceVal, baselineVal string, missesOnlyVal bool, retiredRoots []string, src sourceFlags) {
	days := &daysVal
	since := &sinceVal
	settingsPath := &settingsPathVal
	format := &formatVal
	approvalSourceFilter := &approvalSourceVal
	missesOnly := &missesOnlyVal

	sinceDate := *since
	if *days > 0 && sinceDate == "" {
		sinceDate = time.Now().AddDate(0, 0, -*days).UTC().Format(time.RFC3339)
	}

	// evaluate only ever reads rows — it never writes to the ask log, so it opens
	// read-only (pg2-cbihz); --source tracker reads the tracker views read-only.
	rows, trackerRows := loadSourceRows(src, sinceDate)
	var err error

	var se *settingseval.SettingsEvaluator
	if *settingsPath != "" {
		se, err = settingseval.NewSettingsEvaluator(*settingsPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error loading settings: %v\n", err)
			os.Exit(1)
		}
	}

	counts := map[string]int{
		"correct":                 0,
		"miss-caught-by-settings": 0,
		"miss-uncaught":           0,
		"needs-review":            0,
		"stale-cwd":               0,
		"retired-root":            0,
		"unresolved":              0,
	}

	// sandboxCounts tallies rows by sandbox state ("on"/"off"/"unknown").
	// It includes every row, not just misses, and mirrors the totals line.
	sandboxCounts := map[string]int{"on": 0, "off": 0, "unknown": 0}

	var results []evalResult

	// Engines are memoized by CWD (and rules.json parsed at most once) for the
	// duration of this replay — see setup.EngineCache. Measured: 351,719 rows
	// against 1,240 distinct CWDs (pg2-rszk3).
	engines := setup.NewEngineCache()
	var gradedTracker []trackeradapter.Row

	for _, row := range rows {
		// approval_source classifies CONTEXT, not outcome, so it is derived and
		// filtered before anything else (including the stale-cwd short-circuit).
		approvalSource := asklog.ApprovalSource(row.PermissionMode, row.PromptID, row.HookDecision)
		if *approvalSourceFilter != "" && approvalSource != *approvalSourceFilter {
			continue
		}

		sandboxCounts[sandboxEnabledKey(row.SandboxEnabled)]++
		r := evalResult{
			ID:             row.ID,
			ToolName:       row.ToolName,
			ToolSummary:    row.ToolSummary,
			CommandClass:   asklog.CommandClass(row.ToolName, json.RawMessage(row.ToolInputJSON), row.CWD),
			Outcome:        row.Outcome,
			SandboxEnabled: sandboxEnabledPtr(row.SandboxEnabled),
			ApprovalSource: approvalSource,
			PermissionMode: row.PermissionMode,
			AgentType:      row.AgentType,
			OutcomeNotes:   row.OutcomeNotes,
		}
		if tr, ok := trackerRows[row.ID]; ok {
			r.applyTracker(tr)
			gradedTracker = append(gradedTracker, tr)
			if cell, kind := settlegrade.Place(tr); kind == settlegrade.Placed {
				r.GradingCell = string(cell)
			}
		}
		if row.ToolResponse != nil && *row.ToolResponse != "" {
			r.ToolResponse = json.RawMessage(*row.ToolResponse)
		}
		if row.HookDecision != nil {
			r.HookDecision = *row.HookDecision
		}

		// Replay through the CWD-cached engine; stale mirrors the previous
		// per-row os.Stat(row.CWD) check, now amortized per distinct CWD too.
		eng, stale := engines.EngineForCWD(row.CWD)
		if stale {
			r.Category = "stale-cwd"
			counts["stale-cwd"]++
			if !*missesOnly {
				results = append(results, r)
			}
			continue
		}

		input := &hookio.HookInput{
			ToolName:  row.ToolName,
			ToolInput: json.RawMessage(row.ToolInputJSON),
			CWD:       row.CWD,
		}
		result := eng.EvaluateHook(input)
		r.ReplayResult = decisionToDBString(result.Decision)
		// The returned RuleResult IS the deciding one, which is why attribution is
		// read off it rather than off result.Trace. Trace is chronological, so its
		// FIRST entry is whichever rule ran first — routinely an abstaining one —
		// and for a Bash compound the verdict comes from EvaluateExpression's
		// most-restrictive fold, where the winning leaf can be any leaf. Both make
		// trace[0] the wrong answer; MostRestrictive carries the winner's Module and
		// Reason through the fold, so the returned struct is already the final word.
		r.ReplayModule = result.Module
		r.ReplayReason = result.Reason

		// Settings evaluation
		if se != nil {
			r.SettingsResult = se.Evaluate(row.ToolName, json.RawMessage(row.ToolInputJSON), row.CWD)
		}

		// Categorize
		r.Category = categorize(r, row)
		// A row that would be a MISS only because it names a path under a retired
		// root is not a real miss: today's configuration cannot reproduce a
		// verdict about a path that is gone (see cmd_evaluate_retired_roots.go).
		// Rows that replay correct or needs-review keep their category, so the
		// reclassification never shifts those counts. replay_* stays populated as
		// the evidence.
		if strings.HasPrefix(r.Category, "miss-") && retiredRootOf(row.ToolName, row.ToolInputJSON, retiredRoots) != "" {
			r.Category = "retired-root"
		}

		counts[r.Category]++
		// "unresolved" is excluded from --misses-only for the same reason
		// "stale-cwd" is: it carries no ground truth, so it is not a miss and
		// must not inflate the miss dataset downstream analysis ranks. The same
		// goes for "retired-root" (a would-be miss about a path that is gone).
		if *missesOnly && (r.Category == "correct" || r.Category == "unresolved" || r.Category == "retired-root") {
			continue
		}
		results = append(results, r)
	}

	if baselineVal != "" {
		runEvaluateBaseline(baselineVal, *format, evaluateFilters{
			Days:           *days,
			Since:          *since,
			ApprovalSource: *approvalSourceFilter,
			MissesOnly:     *missesOnly,
			Settings:       *settingsPath,
			RetiredRoots:   strings.Join(retiredRoots, ","),
			Source:         trackerSourceTag(src),
		}, counts, results)
		return
	}

	switch *format {
	case "json":
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(results)
	default:
		total := 0
		for _, c := range counts {
			total += c
		}
		fmt.Printf("Total rows:          %5d\n", total)
		fmt.Printf("Stale CWD:           %5d\n", counts["stale-cwd"])
		fmt.Printf("Retired root:        %5d\n", counts["retired-root"])
		fmt.Printf("Correct:             %5d\n", counts["correct"])
		fmt.Printf("Misses (settings):   %5d\n", counts["miss-caught-by-settings"])
		fmt.Printf("Misses (uncaught):   %5d\n", counts["miss-uncaught"])
		fmt.Printf("Needs review:        %5d\n", counts["needs-review"])
		fmt.Printf("Unresolved:          %5d\n", counts["unresolved"])
		fmt.Printf("By sandbox:          on=%d off=%d unknown=%d\n",
			sandboxCounts["on"], sandboxCounts["off"], sandboxCounts["unknown"])
		if src.isTracker() {
			fmt.Print(settlegrade.Build(gradedTracker).Format())
		}
	}
}

func categorize(r evalResult, row asklog.DecisionRow) string {
	// If correct_hook_decision is set, compare against that. An explicit human
	// annotation is real ground truth, so it outranks even a never-resolved
	// outcome.
	if row.CorrectDec != nil {
		if r.ReplayResult == *row.CorrectDec {
			return "correct"
		}
		if r.SettingsResult != "" {
			return "miss-caught-by-settings"
		}
		return "miss-uncaught"
	}

	// A call still pending (tracker source: no call_end yet, the session may
	// still run) has no settlement to grade against either; it is counted with the
	// unresolved ones and never graded.
	if r.Settlement == "pending" {
		return "unresolved"
	}

	// Nobody ever decided this call, so there is no ground truth to grade
	// against. 'unresolved' gets its own terminal category — never "correct",
	// never a "miss-*" — so a SessionEnd sweep can no longer masquerade as a
	// user denial (and can no longer be credited as a correct deny either).
	if !asklog.OutcomeIsDecision(row.Outcome) {
		if row.Outcome == asklog.OutcomeUnresolved {
			return "unresolved"
		}
		return "needs-review"
	}

	expectedDecision := outcomeToExpectedDecision(row.Outcome)

	if r.ReplayResult == expectedDecision {
		return "correct"
	}

	// Hook allows but the call was DECLINED — ambiguous. The user may have
	// redirected (provided text feedback) rather than truly rejecting the tool.
	// Since we can't distinguish denial from correction, classify as
	// needs-review. This carve-out is deliberately scoped to OutcomeDenied: a
	// hook Reject (OutcomeRejected) involved no user, so there is no redirection
	// to confuse it with — a Reject that now replays to allow is a real engine
	// change and MUST stay visible as a miss.
	if r.ReplayResult == "allow" && row.Outcome == asklog.OutcomeDenied {
		return "needs-review"
	}

	// Hook got it wrong — check if settings would catch it
	if r.SettingsResult != "" {
		return "miss-caught-by-settings"
	}
	return "miss-uncaught"
}

// outcomeToExpectedDecision maps a recorded outcome to the hook decision that
// would have been RIGHT for it. It returns "" for the outcomes that record no
// decision at all (pending, unresolved) — those have no expected decision, and
// asklog.OutcomeIsDecision MUST be consulted before grading against them.
func outcomeToExpectedDecision(outcome string) string {
	switch outcome {
	case asklog.OutcomeApproved, asklog.OutcomeFailed:
		// OutcomeFailed is a call the hook let through that then errored at
		// run time (PostToolUseFailure): the hook's allow was the right
		// verdict, so a replayed allow is correct for it exactly as for
		// OutcomeApproved (pg2-h4m8q).
		return "allow"
	case asklog.OutcomeDenied, asklog.OutcomeRejected:
		// Both are a refusal of the call, so a replayed "deny" is correct for
		// either: OutcomeDenied is somebody declining it, OutcomeRejected is the
		// hook refusing it itself (a self-consistency check on the engine).
		return "deny"
	default:
		return ""
	}
}

func decisionToDBString(d hookio.Decision) string {
	switch d {
	case hookio.Approve:
		return "allow"
	case hookio.Reject:
		return "deny"
	case hookio.Ask:
		return "ask"
	case hookio.NoOpinion:
		return "abstain"
	default:
		return "unknown"
	}
}

// --- --corpus: grade the labeled goldencorpus instead of the ask log ---
//
// Track X.5 (docket tc-o14i5.8): evaluate's OTHER grading path. The rows
// above replay real historical ask-log calls and grade them against what a
// human (or the hook itself) decided at the time (row.Outcome /
// row.CorrectDec) -- a moving, production-shaped ground truth. A corpus row
// carries no such history: it is a hand-authored fixture whose own
// expected_verdict IS the ground truth (internal/goldencorpus's package doc
// comment, the P2 corpus contract). The two ground truths do not share a
// join key (an ask-log row has no "case" name and a corpus row has no
// database id), so this is a SEPARATE loop over a separate row source, not a
// new column on the existing one -- hence the new --corpus flag rather than
// a change to the default asklog-replay behavior (see this packet's own
// Freedom section).
//
// Replay here goes through claudecodeadapter.Evaluate (the new effect
// engine), not setup.EngineCache's old internal/engine+internal/rules chain
// that the asklog path above still uses. Three reasons, all from prior
// work this packet only reads: (1) internal/goldencorpus's own doc comment
// says its RulesConfigFixture mirrors internal/evalcontract's Request shape
// "field-for-field" -- it is data modeled for the NEW engine's config, and
// has no equivalent shape the old configrules.Config accepts; (2) a corpus
// row's CWDPathState.CWD is a synthetic fixture path ("/repo", etc.), not a
// real directory on this machine, so EngineCache.EngineForCWD's os.Stat
// staleness check would mark every corpus row stale-cwd -- claudecodeadapter
// does no such check; (3) internal/legacyextract.CompareAgainstNewEngine
// already established this exact pattern (goldencorpus row ->
// claudecodeadapter.Evaluate) for grading corpus rows against the new
// engine, so this reuses prior art rather than inventing a second one.

// corpusEvalResult is one graded goldencorpus row: the corpus's own
// identifying fields plus the replay verdict and the category it earned.
type corpusEvalResult struct {
	Case            string               `json:"case"`
	Tags            []string             `json:"tags,omitempty"`
	ToolName        string               `json:"tool_name"`
	ExpectedVerdict goldencorpus.Verdict `json:"expected_verdict"`
	ReplayDecision  string               `json:"replay_decision"`
	ReplayReason    string               `json:"replay_reason,omitempty"`
	Category        string               `json:"category"`
}

// gradeCorpusRow reports whether decision satisfies expected under the P2
// corpus contract's three-way acceptability rule (internal/goldencorpus's
// package doc comment, verbatim): "not-approve = abstain or reject
// acceptable ... must-reject rows MUST be deny." Approve and Reject each
// require decision to match EXACTLY; NotApprove accepts EITHER Abstain or
// Reject -- Approve is the only decision a NotApprove row disqualifies (an
// Ask decision is reserved/unemitted today -- see evalcontract.Decision's
// own doc comment -- and is graded as disqualifying for NotApprove too,
// since the contract names only "abstain or reject" as acceptable).
func gradeCorpusRow(expected goldencorpus.Verdict, decision evalcontract.Decision) bool {
	switch expected {
	case goldencorpus.Approve:
		return decision == evalcontract.Approve
	case goldencorpus.Reject:
		return decision == evalcontract.Reject
	case goldencorpus.NotApprove:
		return decision == evalcontract.Reject || decision == evalcontract.Abstain
	default:
		return false
	}
}

// convertKubeContexts/convertRemotePaths/convertBuildToolVerbs adapt a
// corpus row's RulesConfigFixture sub-shapes to the new engine's own
// evalcontract-typed equivalents. goldencorpus's package doc comment
// explains why these are separate, mirrored declarations rather than a
// shared import (goldencorpus does not depend on evalcontract), so a small
// field-for-field conversion is required at this one consuming boundary.
func convertKubeContexts(m map[string]goldencorpus.KubeContextRule) map[string]evalcontract.KubeContextRule {
	if m == nil {
		return nil
	}
	out := make(map[string]evalcontract.KubeContextRule, len(m))
	for k, v := range m {
		out[k] = evalcontract.KubeContextRule{Allow: v.Allow, AbstainOther: v.AbstainOther, AllowVerbs: v.AllowVerbs}
	}
	return out
}

func convertRemotePaths(m map[string][]goldencorpus.RemotePathRule) map[string][]evalcontract.RemotePathRule {
	if m == nil {
		return nil
	}
	out := make(map[string][]evalcontract.RemotePathRule, len(m))
	for k, rules := range m {
		converted := make([]evalcontract.RemotePathRule, len(rules))
		for i, r := range rules {
			converted[i] = evalcontract.RemotePathRule{Prefix: r.Prefix, Category: r.Category}
		}
		out[k] = converted
	}
	return out
}

func convertBuildToolVerbs(in []goldencorpus.VerbScopedApproval) []evalcontract.VerbScopedApproval {
	if in == nil {
		return nil
	}
	out := make([]evalcontract.VerbScopedApproval, len(in))
	for i, v := range in {
		out[i] = evalcontract.VerbScopedApproval{Tool: v.Tool, Verb: v.Verb, Class: v.Class}
	}
	return out
}

// convertRecipeRunners adapts a row's recipe_runners to the rules.json type the
// effect engine reads, expanding the {{REPO_ROOT}} token in the roots against the
// row's throwaway tree.
func convertRecipeRunners(tree goldencorpus.MarkerTree, in []goldencorpus.RecipeRunner) []configrules.RecipeRunner {
	out := make([]configrules.RecipeRunner, len(in))
	for i, r := range in {
		c := configrules.RecipeRunner{Tool: r.Tool, HumanFlag: r.HumanFlag, ExcludedVerbs: r.ExcludedVerbs, AllowedEnv: r.AllowedEnv}
		for _, root := range r.Roots {
			c.Roots = append(c.Roots, tree.Expand(root))
		}
		for _, q := range r.Requires {
			c.Requires = append(c.Requires, configrules.RecipeRequirement{IfExists: q.IfExists, Exists: q.Exists})
		}
		for _, d := range r.DisplayArgs {
			cd := configrules.RecipeDisplayArgs{Verbs: d.Verbs, Message: d.Message}
			for _, f := range d.Forms {
				cd.Forms = append(cd.Forms, configrules.RecipeDisplayForm{Command: f.Command, When: f.When})
			}
			c.DisplayArgs = append(c.DisplayArgs, cd)
		}
		out[i] = c
	}
	return out
}

// loadCorpusRows reads and concatenates every corpus JSON file named by
// paths. internal/goldencorpus exposes no loader of its own outside its
// _test.go files (unexported, package-private), so this reads the
// checked-in JSON array shape directly against the exported goldencorpus.Row
// type -- read-only consumption of the corpus format, not a change to the
// goldencorpus package itself.
func loadCorpusRows(paths []string) ([]goldencorpus.Row, error) {
	var rows []goldencorpus.Row
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			return nil, fmt.Errorf("reading corpus %s: %w", p, err)
		}
		var fileRows []goldencorpus.Row
		if err := json.Unmarshal(data, &fileRows); err != nil {
			return nil, fmt.Errorf("parsing corpus %s: %w", p, err)
		}
		rows = append(rows, fileRows...)
	}
	return rows, nil
}

// runEvaluateCorpus is --corpus's own entry point: load every named corpus
// file, replay each row's tool_input through the new effect engine, and
// grade it against the row's own expected_verdict (gradeCorpusRow). A row
// naming a tool the new engine has no opinion on (anything but Bash/Write/
// Edit/MultiEdit) is reported "not-comparable", mirroring
// internal/legacyextract.CompareAgainstNewEngine's own established
// Comparable/NotComparable split for the same underlying reason.
func runEvaluateCorpus(corpusPaths []string, format string) {
	rows, err := loadCorpusRows(corpusPaths)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}

	results, counts := evaluateCorpusRows(rows)

	switch format {
	case "json":
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(results)
	default:
		fmt.Printf("Total rows:          %5d\n", len(results))
		fmt.Printf("Correct:             %5d\n", counts["correct"])
		fmt.Printf("Miss:                %5d\n", counts["miss"])
		fmt.Printf("Excluded:            %5d\n", counts["excluded"])
		fmt.Printf("Not comparable:      %5d\n", counts["not-comparable"])
	}
}

// excludedTag marks a corpus row whose expected verdict is under review: a row
// that would grade "miss" and carries this tag grades "excluded" instead, so it
// stays visible in the report without counting as a miss. The row's notes
// carry the sourced reason. A row tagged excluded that grades correct stays
// correct.
const excludedTag = "excluded"

// evaluateCorpusRows grades rows through the new effect engine, each in its
// own permission mode, and counts the categories.
func evaluateCorpusRows(rows []goldencorpus.Row) ([]corpusEvalResult, map[string]int) {
	reg := cmddesc.DefaultRegistry()
	policies := effectpolicy.DefaultPolicies()
	graphPolicies := effectpolicy.DefaultGraphPolicies()

	counts := map[string]int{"correct": 0, "miss": 0, "excluded": 0, "not-comparable": 0}
	var results []corpusEvalResult

	for _, row := range rows {
		r := corpusEvalResult{
			Case:            row.Case,
			Tags:            row.Tags,
			ToolName:        row.ToolInput.ToolName,
			ExpectedVerdict: row.ExpectedVerdict,
		}

		if row.ToolInput.ToolName != "Bash" && !claudecodeadapter.IsFileEditTool(row.ToolInput.ToolName) && !claudecodeadapter.IsNonBashTool(row.ToolInput.ToolName) {
			r.Category = "not-comparable"
			counts["not-comparable"]++
			results = append(results, r)
			continue
		}

		raw, err := json.Marshal(row.ToolInput.ToolInput)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: marshalling tool_input for case %s: %v\n", row.Case, err)
			os.Exit(1)
		}
		tree, err := row.CWDPathState.MaterializeTree()
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: case %s: %v\n", row.Case, err)
			os.Exit(1)
		}
		rowCWD, rowRoot, cleanupCWD := tree.CWD, tree.ProjectRoot, tree.Cleanup
		raw = []byte(tree.Expand(string(raw)))
		input := &hookio.HookInput{
			ToolName:       row.ToolInput.ToolName,
			ToolInput:      raw,
			CWD:            rowCWD,
			PermissionMode: string(row.Mode),
		}
		cfg := claudecodeadapter.RequestConfig{
			ProjectRoot:      rowRoot,
			VettedHosts:      row.RulesConfig.VettedHosts,
			RemoteLifecycle:  row.RulesConfig.RemoteLifecycle,
			KubeContexts:     convertKubeContexts(row.RulesConfig.KubeContexts),
			RemotePaths:      convertRemotePaths(row.RulesConfig.RemotePaths),
			BuildToolVerbs:   convertBuildToolVerbs(row.RulesConfig.BuildToolVerbs),
			Buildtools:       configrules.BuildtoolsConfig{RecipeRunners: convertRecipeRunners(tree, row.RulesConfig.RecipeRunners)},
			BlockedCommands:  row.RulesConfig.BlockedCommands,
			ApprovedCommands: row.RulesConfig.ApprovedCommands,
			SSHAllowedUsers:  row.RulesConfig.SSHAllowedUsers,

			SSHPasswordFlagPatterns: row.RulesConfig.SSHPasswordFlagPatterns,
			EnvSnapshot:             envSnapshotOrEmpty(row.RulesConfig.EnvSnapshot),
			KnownEnvNames:           row.RulesConfig.KnownEnvNames,
			SweptRoots:              tree.Expand(strings.Join(row.RulesConfig.SweptRoots, "\n")),
			PgGwmRepos:              pgGwmReposOrEmpty(tree, row.RulesConfig.PgGwmRepos),
		}

		doneScope := tree.Scope()
		resp, evalErr := claudecodeadapter.Evaluate(input, cfg, reg, policies, graphPolicies)
		doneScope()
		cleanupCWD()
		if evalErr != nil {
			r.Category = "not-comparable"
			r.ReplayReason = evalErr.Error()
			counts["not-comparable"]++
			results = append(results, r)
			continue
		}

		r.ReplayDecision = resp.Decision.String()
		r.ReplayReason = resp.Reason
		if gradeCorpusRow(row.ExpectedVerdict, resp.Decision) {
			r.Category = "correct"
		} else if slices.Contains(row.Tags, excludedTag) {
			r.Category = "excluded"
		} else {
			r.Category = "miss"
		}
		counts[r.Category]++
		results = append(results, r)
	}
	return results, counts
}

// envSnapshotOrEmpty keeps a corpus row hermetic: a row without an
// env_snapshot resolves no environment variable (never the process's).
func envSnapshotOrEmpty(m map[string]string) map[string]string {
	if m == nil {
		return map[string]string{}
	}
	return m
}

// pgGwmReposOrEmpty expands a row's pg_gwm_repos tokens against its throwaway
// tree. A row without any gets an empty (non-nil) map, so no row ever reads the
// host's pg-gwm configuration.
func pgGwmReposOrEmpty(tree goldencorpus.MarkerTree, repos map[string][]string) map[string][]string {
	out := make(map[string][]string, len(repos))
	for k, globs := range repos {
		exp := make([]string, len(globs))
		for i, g := range globs {
			exp[i] = tree.Expand(g)
		}
		out[pggwmconfig.RealPath(tree.Expand(k))] = exp
	}
	return out
}
