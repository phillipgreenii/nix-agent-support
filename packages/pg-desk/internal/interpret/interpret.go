// Package interpret implements pg-desk's interpret stage (stage 2 of the
// pipeline; docket pg2-2j5ac.32, Phase 9): a deterministic, injectable-clock,
// NO-LLM function from one entity's gathered Facts (packet 4) to an
// Interpretation — ownership, enrichment, base urgency, category, feedback
// dispositions, approvals, gate state, match reasons, panel placement, and
// ready-to-promote [docs/superpowers/specs/2026-09-09-pg-desk-and-connector-discovery-design.md
// "7.4 Interpret"].
//
// # Porting sources and their limits
//
// This packet's Contract names the retired PR tool's internal/{snapshot,
// freshness,ownership,agentregistry,enrich,beadsbridge} and
// pkg/beads/{mergerequest,processingcycle,feedback}.go as porting sources.
// pg-desk's go.mod does not depend on the retired PR tool at all (only on
// packages/pg-connector, for internal/gather's own test suite) — every
// concept below is therefore RE-IMPLEMENTED against gather.Facts' actual
// (JSON-only, stateless, single-shot) shape, not imported. Several of
// the retired PR tool's ported behaviors depend on data Facts simply does not carry:
//
//   - No revision/approval HISTORY: the retired PR tool's approval/gate-state staleness
//     (store.Approval.IsStale against a PRIOR head SHA) requires a
//     persisted per-approver history (internal/snapshot/builder.go's
//     classifyApprovals, attention.go's NeedsAttention). gather.Facts is one
//     point-in-time read with no history, so approvals/bot-verdict here are
//     computed from the CURRENT pr_show read only. Since bead pg2-w7zai.2
//     schema.PRReview carries the commit each review was submitted against,
//     so the one staleness question that matters (did a push land after my
//     review) IS answered, from the current read alone: Approvals.SelfReviewStale
//     and Approvals.HumanApprovalStanding (review_staleness.go). The waiting-on
//     decision (waiting.go) routes a stale review of the operator's to them; the
//     HumanApproved/SelfApproved counts still carry no staleness axis.
//   - No agent registry, and no account-type field: this packet's pinned
//     Config fields (Contract section) include approver_allowlist but not
//     the full Agents/AgentConfig list agentregistry.Registry classifies
//     from, and schema.PRReview (id/author/state/body/comments, populated by
//     pg-connector-pr-github's ListReviews from `gh pr view --json reviews`)
//     carries only the author's login — no GitHub account type (Bot) — so
//     bots cannot be told from humans by type. Bot detection is therefore
//     login-based (bead pg2-k8lri, operator ruling 2026-10-02: "HumanApproved
//     does not include any bot"): a login is a bot iff it is in
//     approver_allowlist, ends in "[bot]", or is in the small knownBotLogins
//     set of bots GitHub reports without that suffix on review authors
//     (approvals.go's isBotLogin). HumanApprovers/HumanApproved never count
//     such a login; their approvals feed BotVerdict instead. Any other
//     reviewer is treated as human.
//   - No gate-state data: the retired PR tool's GateState is PROJECTED from a persisted
//     revision's gate verdict, written by internal/sync/revision.go
//     (gateStateFromSync) — not a Phase 9 porting source, and not derivable
//     from schema.CIRun either (pkg/schema/ci.go deliberately does not
//     carry over api.CIRun's Description field, which
//     checkinterpret.ClassifyApprovalGate requires to parse a gate
//     fraction). GateState is therefore always "" (unknown) in Phase 9 —
//     matching INV-GATE-2 ("an unmatched/absent gate MUST read as unknown").
//   - No go-enry: enrich.detectLanguages uses the go-enry/go-enry/v2 module,
//     which is not a pg-desk go.mod dependency. Adding it would require
//     `go mod tidy` + gomod2nix regeneration, which needs network access
//     this task must not open on its own initiative. Languages are instead
//     detected via a small built-in file-extension map (urgency.go) — same
//     output shape (sorted by count desc, name asc), coarser recognition.
//   - No WIP: annotation-table WIP is a packet-8 read-time join (design
//     "Hidden and WIP are NOT interpreted"), so ready-to-promote and panel
//     placement omit the WIP clauses the retired PR tool's mine_panels.go carries (the
//     "wip on"/promotion-blocked-by-WIP shapes) — this package computes the
//     D15 predicate as it can see it (own PR, draft, checks green, no bot
//     disapproval, no conflict) and leaves the WIP gate to whatever joins
//     annotation at read time.
//   - Verdict-generation body parsing (superseded, pg2-2j5ac): this packet
//     originally read GitHub's Review.State directly for approver_allowlist
//     logins (APPROVED/CHANGES_REQUESTED) ONLY, treating that as a strictly
//     more reliable signal than regex-classifying a comment body — true when
//     a reviewer's verdict is fully carried by a matching Review State, but
//     not every real bot's is: one observed in the wild disapproves via a
//     COMMENTED (not CHANGES_REQUESTED) review plus a separate marker-
//     carrying issue comment, using a real Review State (APPROVED) only when
//     clean. approvals.go's computeApprovals now ALSO runs
//     internal/verdict's comment-body verdict-marker grammar (ported from
//     the retired PR tool's internal/verdict, config.VerdictGenerations' consumer)
//     over pr.allComments(), merging its Authority reading with the
//     Review-state signal — disapproved wins across BOTH signals, never
//     silently overridden by an approval from the other. See approvals.go's
//     own doc comment for the merge rule.
//   - Category and feedback-disposition RULE SETS ("df-categorize",
//     "df-feedback") have no Go source anywhere in this repo to port from
//     (they are today's LLM/ccpool-prompt-driven classifiers in the private
//     deployment) — category.go and disposition.go are therefore NEW,
//     deterministic, config-vocabulary-driven implementations, not ports.
//
// Every one of the above is a "documented, cited deviation" the packet's own
// Validation section explicitly allows in place of byte-for-byte parity.
package interpret

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/config"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/gather"
)

// Clock supplies "now" to Interpret, injectable so tests can pin it (packet's
// own "clock is injectable ... never time.Now() called directly inside
// interpret logic" binding decision). Only Interpretation.AsOf depends on it
// — no scoring/classification rule in this package is time-dependent.
type Clock interface {
	Now() time.Time
}

// FixedClock is a Clock that always returns the same instant. Exported for
// every caller's tests (this package's own, and packet 6's).
type FixedClock time.Time

// Now implements Clock.
func (c FixedClock) Now() time.Time { return time.Time(c) }

// SystemClock is the production Clock, backed by time.Now().
type SystemClock struct{}

// Now implements Clock.
func (SystemClock) Now() time.Time { return time.Now() }

// Enrichment is the base (LLM-free) PR enrichment: kind, languages, size,
// plus the two display facts (Title, URL) a human-readable dashboard row
// needs to be usable at all. Urgency is scored/reported separately
// (Urgency below) even though the retired PR tool's own enrich.Result bundles all four —
// the store's interpretation table (and this Contract) keeps "enrichment"
// and "urgency" as two distinct columns.
//
// Title/URL are copied verbatim from pr.Title/pr.URL (the pg-connector `pr
// show` read this package already decodes for every other field) rather
// than re-fetched or re-derived: httpapi/server.go's buildRow flattens
// every Enrichment key straight onto the dashboard payload's row object, so
// this is the one place those two fields need to be captured to reach it —
// they were decoded into prShow already but, before this, went no further
// (pg2-2j5ac, "no human-readable columns" gap).
//
// Author is the PR author's login (prShow.Author), copied verbatim — bot
// logins included — and "" when the PR facts are absent. It is NOT omitempty,
// consistent with Title and URL, so every row carries the key. The JSON key is
// "author" (not "owner", which issue entities use, and not "ownership", the
// mine/team/co-owned class buildRow already emits); a Grafana panel shows it
// as the Owner column (pg2-cggq0).
type Enrichment struct {
	Kind      string   `json:"kind"`
	Languages []string `json:"languages,omitempty"`
	Size      string   `json:"size"`
	Title     string   `json:"title"`
	URL       string   `json:"url"`
	Author    string   `json:"author"`
}

// Urgency is the base-urgency scoring result (labels, keywords, checks
// rollup, bugfix commits — the layered project-health/Jira signals are
// Phase 13, pg2-jpfw.5, and are never computed here).
type Urgency struct {
	Level   string   `json:"level"` // low | medium | high
	Score   int      `json:"score"`
	Reasons []string `json:"reasons,omitempty"`
}

// Disposition is one comment/thread's feedback disposition: the rule set's
// own verdict, or an operator/agent-recorded override that has won over it
// (Overridden true). See disposition.go's ApplyDispositionOverrides — this
// package's own Interpret computes only the RULE SET's base verdict; the
// override merge is a separate, exported step (see that function's doc for
// why: Interpret's pinned signature is (facts, clock, cfg) with no place to
// thread the store's annotation-table overrides through, so packet 6 — which
// alone reads the store — is expected to call ApplyDispositionOverrides
// itself, once per run, after calling Interpret).
type Disposition struct {
	CommentID  string `json:"comment_id"`
	Verdict    string `json:"verdict"` // open | will-fix | wont-fix | no-action
	Overridden bool   `json:"overridden,omitempty"`
	// Reason is set only on a computed no-action verdict that an
	// informational-bot rule produced (ReasonInformationalBot).
	Reason string `json:"reason,omitempty"`
}

// Approvals bundles approvals, bot verdict, and waiting-on-me — the design's
// own "Approvals, gate state, waiting-on-me, panel placement" grouping
// (section 7.4), minus gate state and panel (which are Interpretation's own
// top-level fields, since packet 3's store table carries them as separate
// columns).
type Approvals struct {
	// HumanApprovers is the count of distinct NON-BOT logins with a currently
	// APPROVED review: approver_allowlist logins and logins isBotLogin
	// recognizes ("[bot]" suffix, known suffix-less bots) are excluded — they
	// feed BotVerdict, never the human count (see this package's doc comment
	// on bot detection). HumanApproved is HumanApprovers > 0, so a bot-only
	// approval reads false.
	HumanApprovers int  `json:"human_approvers"`
	HumanApproved  bool `json:"human_approved"`
	// SelfApproved is true iff SelfLogin has a currently APPROVED review on
	// this PR. classifyPanel's team branch no longer routes on it (operator
	// ruling 2026-10-02, pg2-4ajtt: a requested reviewer who has already
	// approved is a RE-REQUEST and stays team_awaiting_me), but it remains
	// part of the served Approvals payload. No staleness axis in THIS field: a
	// self-approval standing from before the PR's latest push still reads
	// true here; SelfReviewStale carries that answer instead.
	SelfApproved bool `json:"self_approved"`
	// HumanChangesRequested is true iff any non-bot reviewer (not in the
	// configured approver_allowlist and not isBotLogin) currently carries a
	// CHANGES_REQUESTED review. Deliberately excludes bot reviewers so a bot's own
	// disapproval — already carried by BotVerdict — is never double-counted
	// here as if a second, independent human rejection existed.
	HumanChangesRequested bool `json:"human_changes_requested"`
	// BotVerdict is one of BotVerdictApproved/BotVerdictDisapproved/
	// BotVerdictNoDecision (approvals.go), read from approver_allowlist
	// logins' Review.State only.
	BotVerdict string `json:"bot_verdict"`
	// WaitingOnMe is true iff the anchor work bead's dependency tree
	// (Facts.Deps, `issue deps --full`) has at least one non-closed
	// dependency and every non-closed dependency carries the `human` label
	// — ported from pkg/beads.AllNonClosedHumanLabeled.
	WaitingOnMe bool `json:"waiting_on_me"`
	// SelfReviewStale is true iff the operator has submitted a review of this
	// PR and none of the operator's reviews was made against the PR's current
	// head: new commits landed after the operator last looked (bead
	// pg2-w7zai.2). False when the answer is unknown (the connector reported
	// no review commit, or the head is unknown), so it is omitted from the
	// stored JSON when false and a row written before this field existed
	// reads false.
	SelfReviewStale bool `json:"self_review_stale,omitempty"`
	// HumanApprovalStanding is true iff a human other than the operator has an
	// APPROVED review made against the current head (no later-withdrawn
	// approval, no bot). Informational: it no longer silences a stale
	// review of the operator's (waiting.go, stale-review).
	HumanApprovalStanding bool `json:"human_approval_standing,omitempty"`
	// SelfUnansweredThread is true iff the operator took part in an unresolved,
	// non-outdated review thread that holds no comment by the PR author (see
	// selfHasUnansweredThread). It excludes comments of PENDING (unsent)
	// reviews; an author comment anywhere in the thread counts as an answer
	// (comments carry no timestamps); an unknown operator or PR author reads
	// false. It routes a team PR to the author ahead of stale-review. Omitted
	// from the stored JSON when false, so a row written before this field
	// existed reads false until it is interpreted again.
	SelfUnansweredThread bool `json:"self_unanswered_thread,omitempty"`
	// SelfReviewInProgress is true iff the operator has a submitted COMMENTED
	// review on this PR and no APPROVED review of their own standing (operator
	// ruling 2026-10-12, bead pg2-tgq8o; a PENDING draft stopped counting by
	// the 2026-11-02 ruling, since the owner is not waiting on an unsent
	// draft). Such an operator is the acting reviewer: classifyPanel treats
	// them like a requested reviewer, because the originally requested reviewer
	// will likely not review once the operator has. An own CHANGES_REQUESTED
	// review is a hard blocker instead; DISMISSED reviews never count. Omitted
	// from the stored JSON when false, so a row written before this field
	// existed reads false.
	SelfReviewInProgress bool `json:"self_review_in_progress,omitempty"`
	// OtherChangesRequested is true iff a non-bot reviewer other than the
	// operator carries a CHANGES_REQUESTED review. SelfChangesRequestedStale is
	// true iff the operator's own standing CHANGES_REQUESTED was made against an
	// older head (a reported commit that is not the current head; unknown is
	// not stale). Together with HumanChangesRequested they let the waiting-on
	// decision exempt the operator's own stale change request from the hard
	// blocker. Omitted when false.
	OtherChangesRequested     bool `json:"other_changes_requested,omitempty"`
	SelfChangesRequestedStale bool `json:"self_changes_requested_stale,omitempty"`
	// WaitingOn and Reason are the stored result of the single waiting-on
	// decision (waiting.go): who owes the next step (me, author, others, none)
	// and the one reason code naming why. The panel and the attention rules are
	// derived from this pair and never recompute it. Empty on a row written
	// before the decision was stored, until the entity is interpreted again.
	WaitingOn string `json:"waiting_on,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

// Interpretation is this package's own return type: the same set of concepts
// packet 3's interpretation table persists (design section 7.6), in
// ergonomic Go shapes for packet 6 to JSON-encode into that table's columns.
// It carries no sync_error field (this packet MUST NOT write it — packet
// 6/10's concern) and no hidden/WIP field (packet 8's read-time join).
type Interpretation struct {
	Ownership      string        `json:"ownership"`
	Enrichment     Enrichment    `json:"enrichment"`
	Urgency        Urgency       `json:"urgency"`
	Category       string        `json:"category"`
	Dispositions   []Disposition `json:"dispositions"`
	Approvals      Approvals     `json:"approvals"`
	GateState      string        `json:"gate_state"`
	MatchReasons   []string      `json:"match_reasons"`
	Panel          string        `json:"panel"`
	ReadyToPromote bool          `json:"ready_to_promote"`
	// Degraded is copied VERBATIM from Facts.Degraded (packet 4) — empty
	// means healthy, non-empty names the failing gather input.
	Degraded string `json:"degraded"`
	// CIState is the CI rollup state (none, unknown, pending, success or
	// failure) the attention CI rule reads: computed after the
	// check_interpreters exclusions and never softened by
	// review_exempt_checks, so it equals DerivePRAttentionFacts' CIState for
	// the same facts and config. Empty for an interpretation with no pr_show.
	CIState string `json:"ci_state"`
	// AsOf is this interpretation's own as-of time (RFC3339, UTC), stamped
	// from the injected Clock — not part of the Contract's bulleted field
	// list, but required for the packet's own deterministic-fixed-clock
	// test (same input + same injected time => byte-identical output) to
	// mean anything, and mirrored by store.Interpretation.AsOf.
	AsOf string `json:"as_of"`
	// ReviewRequestedAt is the time (RFC 3339, UTC) the connector reports the
	// operator's own login was last asked to review, set only while the
	// waiting-on reason is review-requested and the time is well formed;
	// empty otherwise. It is an input to the store writer's waiting_on_since
	// and is not part of the stored interpretation JSON.
	ReviewRequestedAt string `json:"-"`
}

// Interpret computes Interpretation for one entity from its gathered facts.
// Pure and deterministic: the only external input is clock.Now(), used
// solely to stamp AsOf.
//
// A facts value carrying no PRShow at all (gather's removedFacts not_found
// branch — see gather.Facts.RemovedState's doc) degrades gracefully to a
// near-empty Interpretation rather than erroring: gather's own doc treats
// not_found as an expected outcome, not a hard error, and this package must
// not reintroduce a hard failure gather deliberately avoided. A non-empty
// but malformed PRShow IS an error — everything downstream needs it.
func Interpret(facts gather.Facts, clock Clock, cfg *config.Config) (Interpretation, error) {
	now := clock.Now().UTC().Format(time.RFC3339)

	if len(facts.PRShow) == 0 {
		return Interpretation{Degraded: facts.Degraded, AsOf: now}, nil
	}

	pr, err := decodePRShow(facts.PRShow)
	if err != nil {
		return Interpretation{}, fmt.Errorf("interpret: decode pr show: %w", err)
	}
	pr.stack = facts.StackParents

	// A truncated review read is a partial-data degradation. Gather already
	// names it in Facts.Degraded; re-derive it from the stored pr show so an
	// interpret-only re-run over facts gathered without that mark (older
	// stored facts) is degraded too. The first failure stays the one named.
	degraded := facts.Degraded
	if names := pr.truncatedConnections(); len(names) > 0 && degraded == "" {
		degraded = "pr show truncated: " + strings.Join(names, ", ")
	}

	commits := decodePRCommits(facts.PRCommits)
	files := decodePRFiles(facts.PRFiles)

	var selfLogin string
	var teamMembers, watchLabels, approverAllowlist []string
	var categoryVocab map[string][]string
	var urgencyCfg *config.UrgencyConfig
	var jiraCfg *config.JiraConfig
	var checkInterpreters []config.CheckInterpreterConfig
	var reviewExempt []string
	var verdictGenerations []config.VerdictGeneration
	var botRules []config.InformationalBotRule
	if cfg != nil {
		selfLogin = cfg.SelfLogin
		teamMembers = cfg.TeamMembers
		watchLabels = cfg.WatchLabels
		approverAllowlist = cfg.ApproverAllowlist
		categoryVocab = cfg.CategoryVocabulary
		urgencyCfg = cfg.Urgency
		jiraCfg = cfg.Jira
		checkInterpreters = cfg.CheckInterpreters
		reviewExempt = cfg.ReviewExemptChecks
		verdictGenerations = cfg.VerdictGenerations
		botRules = cfg.InformationalBotRules
	}

	commitAuthors := make([]string, 0, len(commits))
	for _, c := range commits {
		commitAuthors = append(commitAuthors, c.Author)
	}
	ownership := classifyPROwnership(selfLogin, pr.Author, commitAuthors, teamMembers)

	ci := computeCIRollup(facts.CI, checkInterpreters, pr.HeadSHA, reviewExempt, pr.ChecksRollup)

	enrichment := computeEnrichment(pr, files, commits)
	// scoreUrgencyWithHealth fully replaces the base-only computeUrgency
	// call here (docket pg2-2j5ac.40, Phase 13's own freedom-boundary
	// choice — see urgency.go's doc comment): it degrades to
	// computeUrgency's own output byte-for-byte when there is no
	// cross-referenced Jira issue for this PR (facts.JiraIssues empty) or
	// jiraCfg is nil.
	jiraIssues := decodeJiraIssues(facts.JiraIssues)
	urgency := scoreUrgencyWithHealth(pr, commits, ci, urgencyCfg, jiraIssues, jiraCfg)
	category := classifyCategory(pr, categoryVocab)
	dispositions := computeDispositions(pr, botRules)
	approvals := computeApprovals(pr, selfLogin, approverAllowlist, buildVerdictClassifier(verdictGenerations))
	approvals.WaitingOnMe = computeWaitingOnMe(facts.Deps)
	matchReasons := computeMatchReasons(pr, teamMembers, watchLabels, selfLogin)
	waitingOn, reason := decideWaitingOn(ownership, pr, ci, approvals, matchReasons)
	approvals.WaitingOn, approvals.Reason = string(waitingOn), reason
	panel := PanelFor(ownership, waitingOn)
	readyToPromote := computeReadyToPromote(ownership, pr, ci, approvals)

	return Interpretation{
		Ownership:      string(ownership),
		Enrichment:     enrichment,
		Urgency:        urgency,
		Category:       category,
		Dispositions:   dispositions,
		Approvals:      approvals,
		GateState:      "", // see package doc: no gate-state data source in Phase 9
		MatchReasons:   matchReasons,
		Panel:          panel,
		ReadyToPromote: readyToPromote,
		Degraded:       degraded,
		CIState:        ci.State,
		AsOf:           now,

		ReviewRequestedAt: selfReviewRequestTime(pr, selfLogin, reason),
	}, nil
}

// selfReviewRequestTime is the connector's request time for the operator's own
// login, normalized to UTC RFC 3339, when the waiting-on reason is
// review-requested; "" when the reason differs, there is no self login, the
// connector stated no time for it (a team or another login has none that
// counts), or the time does not parse.
func selfReviewRequestTime(pr prShow, selfLogin, reason string) string {
	if reason != ReasonReviewRequested || selfLogin == "" {
		return ""
	}
	raw, ok := pr.ReviewRequestedAt[selfLogin]
	if !ok {
		return ""
	}
	t, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// --- minimal decode shapes for gather.Facts' JSON payloads -----------------
//
// Mirrors gather.go's own decision to hand-decode a minimal field subset
// rather than importing packages/pg-connector/pkg/schema (see that file's
// prShowFields doc comment) — this package is not in the "no pkg/schema
// import" D10 chokepoint gather.go describes, but staying decoupled from
// pg-connector's Go API keeps this package testable with plain literals and
// consistent with the sibling packet's own precedent.

type prComment struct {
	ID     string `json:"id"`
	Author string `json:"author"`
	Body   string `json:"body"`
	// ThreadID is non-empty for an inline review comment. pg-connector sets it
	// to the comment's OWN id, so it does not group a thread's comments.
	ThreadID string `json:"thread_id,omitempty"`
	// ReviewThreadID is the real review-thread id every comment of one thread
	// shares; empty from a connector that predates it (pg-connector schema).
	ReviewThreadID string `json:"review_thread_id,omitempty"`
	// Resolved is the resolved flag of the comment's thread.
	Resolved bool `json:"resolved"`
	// ThreadOutdated is the outdated flag of the comment's thread: the lines it
	// anchors to have since changed.
	ThreadOutdated bool `json:"thread_outdated,omitempty"`
	// ToolReply is true for a reply pg-connector itself posted (stamped with its
	// reply marker); such a comment is never an open feedback item.
	ToolReply bool `json:"tool_reply,omitempty"`
}

type prReview struct {
	ID       string      `json:"id"`
	Author   string      `json:"author"`
	State    string      `json:"state"`
	Body     string      `json:"body,omitempty"`
	Comments []prComment `json:"comments,omitempty"`
	// SubmittedAt is the review's RFC3339 submission time (pg-connector
	// schema 9+); empty from an older connector or for a pending review.
	SubmittedAt string `json:"submitted_at,omitempty"`
	// CommitOID is the commit the review was submitted against (bead
	// pg2-w7zai.2, pg-connector schema 10+). nil is "the connector did not
	// report it" (unknown, for example facts stored before the connector did),
	// distinct from a pointer to "" which is GitHub's null commit (the commit
	// is gone).
	CommitOID *string `json:"commit_oid,omitempty"`
}

type prShow struct {
	Repo             string   `json:"repo"`
	Number           int      `json:"number"`
	Title            string   `json:"title"`
	State            string   `json:"state"`
	Branch           string   `json:"branch"`
	Base             string   `json:"base"`
	HeadSHA          string   `json:"head_sha,omitempty"`
	Author           string   `json:"author"`
	URL              string   `json:"url"`
	Draft            bool     `json:"draft"`
	Merged           bool     `json:"merged"`
	Body             string   `json:"body,omitempty"`
	Labels           []string `json:"labels,omitempty"`
	Additions        int      `json:"additions,omitempty"`
	Deletions        int      `json:"deletions,omitempty"`
	Mergeable        string   `json:"mergeable,omitempty"`
	MergeStateStatus string   `json:"merge_state_status,omitempty"`
	// ChecksRollup is pg-connector's folded statusCheckRollup (success |
	// failure | pending | none). It only splits an empty CI rollup into none vs
	// unknown (computeCIRollup); the per-run rollup stays the CI authority.
	ChecksRollup   string   `json:"checks_rollup,omitempty"`
	ReviewRequests []string `json:"review_requests,omitempty"`
	// ReviewRequestedAt is pg-connector's optional per-login review-request
	// time (RFC 3339): the latest request event for that login not followed
	// by a removal. Absent when the connector did not state it.
	ReviewRequestedAt map[string]string `json:"review_requested_at,omitempty"`
	Comments          []prComment       `json:"comments,omitempty"`
	Reviews           []prReview        `json:"reviews,omitempty"`
	// Connections is pg-connector's per-connection truncation report. A
	// truncated threads/comments/reviews connection means the comment set
	// above is PARTIAL, so no "no unresolved thread" conclusion may be drawn
	// from it (pg2-atp37).
	Connections struct {
		Threads  prConnectionReport `json:"threads"`
		Comments prConnectionReport `json:"comments"`
		Reviews  prConnectionReport `json:"reviews"`
	} `json:"connections"`

	// stack is the chain of open PRs this PR is stacked on (Facts.StackParents).
	// Not part of the pr show wire shape: Interpret sets it from the gathered
	// facts after decoding.
	stack []gather.StackParent
}

type prConnectionReport struct {
	Truncated bool `json:"truncated"`
}

// truncatedConnections names every review-context connection that came back
// partial, in a fixed order.
func (p prShow) truncatedConnections() []string {
	var out []string
	if p.Connections.Threads.Truncated {
		out = append(out, "threads")
	}
	if p.Connections.Comments.Truncated {
		out = append(out, "comments")
	}
	if p.Connections.Reviews.Truncated {
		out = append(out, "reviews")
	}
	return out
}

// allComments returns every top-level and review-thread comment on the PR —
// "every comment and thread of the PR" (design's Interpret bullet for
// feedback dispositions).
func (p prShow) allComments() []prComment {
	out := append([]prComment{}, p.Comments...)
	for _, r := range p.Reviews {
		out = append(out, r.Comments...)
	}
	return out
}

// hasConflict ports api.PR.HasConflict() exactly: either mergeability enum
// (CONFLICTING) or merge-state status (DIRTY). UNKNOWN is not a conflict.
func (p prShow) hasConflict() bool {
	return p.Mergeable == "CONFLICTING" || p.MergeStateStatus == "DIRTY"
}

// stackParentDepthCap bounds the parent chain hasStackParentConflict follows.
const stackParentDepthCap = 16

// hasStackParentConflict reports that a PR this one is stacked on (its base
// branch is the parent's head branch, followed up the chain) is OPEN and
// conflicts (CONFLICTING or DIRTY): the stack cannot land even though this PR
// reads clean against its base. A merged or closed parent is not a blocker and
// ends the walk; a parent whose own CI fails does not block (conflict only).
// The walk has a depth cap and a visited set, so a cycle terminates.
func (p prShow) hasStackParentConflict() bool {
	visited := map[string]bool{}
	base := p.Base
	for depth := 0; depth < stackParentDepthCap && base != ""; depth++ {
		var parent *gather.StackParent
		for i := range p.stack {
			c := &p.stack[i]
			if c.Branch == base && !visited[c.ID] {
				parent = c
				break
			}
		}
		if parent == nil || parent.State != "open" {
			return false
		}
		visited[parent.ID] = true
		if parent.Mergeable == "CONFLICTING" || parent.MergeStateStatus == "DIRTY" {
			return true
		}
		base = parent.Base
	}
	return false
}

func decodePRShow(raw json.RawMessage) (prShow, error) {
	var p prShow
	if err := json.Unmarshal(raw, &p); err != nil {
		return prShow{}, err
	}
	return p, nil
}

type prCommit struct {
	SHA     string `json:"sha"`
	Author  string `json:"author"`
	Message string `json:"message,omitempty"`
}

type prCommitsResult struct {
	Commits []prCommit `json:"commits"`
}

// decodePRCommits soft-fails: a malformed/absent payload degrades to no
// commits rather than erroring the whole Interpret call — Facts.Degraded
// already names any gather-side failure; this stage never re-derives a hard
// error from data gather itself treated as a soft degradation.
func decodePRCommits(raw json.RawMessage) []prCommit {
	if len(raw) == 0 {
		return nil
	}
	var r prCommitsResult
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil
	}
	return r.Commits
}

type prFile struct {
	Path string `json:"path"`
}

type prFilesResult struct {
	Files []prFile `json:"files"`
}

func decodePRFiles(raw json.RawMessage) []prFile {
	if len(raw) == 0 {
		return nil
	}
	var r prFilesResult
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil
	}
	return r.Files
}

// toSet turns a string slice into a lookup set. nil/empty input yields a nil
// map — a nil map's zero-cost membership test (`_, ok := m[x]`) always
// reports false, matching every "absent config list disables this clause"
// default this package relies on.
func toSet(items []string) map[string]struct{} {
	if len(items) == 0 {
		return nil
	}
	out := make(map[string]struct{}, len(items))
	for _, i := range items {
		out[i] = struct{}{}
	}
	return out
}

// hasLabel reports whether want is present in labels. Ported from
// pkg/beads.hasLabel.
func hasLabel(labels []string, want string) bool {
	for _, l := range labels {
		if l == want {
			return true
		}
	}
	return false
}

// sortedKeys returns the keys of m, sorted ascending — used wherever a map
// (config vocabulary) must be walked in a deterministic order.
func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
