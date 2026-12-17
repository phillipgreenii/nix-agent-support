package interpret

import (
	"sort"
	"strings"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/config"
)

// ReasonInformationalBot is the Disposition.Reason of an item an
// informational_bot_rules entry matched.
const ReasonInformationalBot = "informational-bot"

// matchesBotRule reports whether any rule of the given kind matches an item
// written by author (case-insensitively) with the given review state and body.
// It is computed on every run, so a body that later stops matching reads open.
func matchesBotRule(rules []config.InformationalBotRule, kind, author, state, body string) bool {
	for _, r := range rules {
		if r.Kind != kind || !strings.EqualFold(r.Login, author) {
			continue
		}
		if kind == config.BotRuleKindReview && !strings.EqualFold(r.State, state) {
			continue
		}
		all := len(r.Match) > 0
		for _, m := range r.Match {
			if !botBodyMatches(m, body) {
				all = false
				break
			}
		}
		if all {
			return true
		}
	}
	return false
}

func botBodyMatches(m config.BotBodyMatch, body string) bool {
	switch {
	case m.BodyPrefix != "":
		return strings.HasPrefix(body, m.BodyPrefix)
	case m.BodyEquals != "":
		return strings.TrimSpace(body) == strings.TrimSpace(m.BodyEquals)
	case m.LineEquals != "":
		want := strings.TrimSpace(m.LineEquals)
		for _, l := range strings.Split(body, "\n") {
			if strings.TrimSpace(l) == want {
				return true
			}
		}
		return false
	case m.SectionEquals != nil:
		heading := strings.TrimSpace(m.SectionEquals.Heading)
		var sec []string
		in := false
		for _, l := range strings.Split(body, "\n") {
			t := strings.TrimSpace(l)
			if in && strings.HasPrefix(t, "#") {
				break
			}
			if in {
				sec = append(sec, l)
			} else if t == heading {
				in = true
			}
		}
		return in && strings.TrimSpace(strings.Join(sec, "\n")) == strings.TrimSpace(m.SectionEquals.Text)
	}
	return false
}

// Feedback disposition verdicts — the section 7.7 vocabulary
// (`pg-desk feedback set <pr> <comment-id> --disposition open|will-fix|
// wont-fix|no-action`).
const (
	DispositionOpen     = "open"
	DispositionWillFix  = "will-fix"
	DispositionWontFix  = "wont-fix"
	DispositionNoAction = "no-action"
)

// computeDispositions evaluates the base disposition rule set over every
// comment and thread of the PR (top-level comments, every review's
// inline comments, and each submitted review's non-empty body) — "live recompute, idempotent" per the design's Interpret
// bullet. There is no Go source in this repo to port "df-feedback's rule
// set" from (see interpret.go's package doc) — this is a documented, cited
// deviation, not a port: a comment/thread the code host has already marked
// Resolved needs no further action (DispositionNoAction); everything else
// starts DispositionOpen. Recorded overrides are NOT applied here — see
// ApplyDispositionOverrides.
//
// A comment pg-connector reports with tool_reply: true is the tool's own reply
// and is never a feedback item; people's comments, people's replies after it
// and the bot's review findings (pending or published) still count.
//
// Sorted by CommentID for determinism (the packet's own
// deterministic-with-fixed-clock acceptance criterion requires byte-identical
// output across runs with the same input; map iteration order is not
// stable, so every comment is appended in the PR's own fixed order and then
// sorted).
func computeDispositions(pr prShow, botRules []config.InformationalBotRule) []Disposition {
	var out []Disposition
	add := func(c prComment, issueLevel bool) {
		if c.ID == "" || c.ToolReply {
			return
		}
		verdict := DispositionOpen
		if c.Resolved {
			verdict = DispositionNoAction
		}
		d := Disposition{CommentID: c.ID, Verdict: verdict}
		if issueLevel && verdict == DispositionOpen && c.ThreadID == "" &&
			matchesBotRule(botRules, config.BotRuleKindIssueComment, c.Author, "", c.Body) {
			d.Verdict, d.Reason = DispositionNoAction, ReasonInformationalBot
		}
		out = append(out, d)
	}
	for _, c := range pr.Comments {
		add(c, true)
	}
	for _, r := range pr.Reviews {
		if v, ok := reviewBodyVerdict(pr, r); ok {
			d := Disposition{CommentID: r.ID, Verdict: v}
			if v == DispositionOpen && matchesBotRule(botRules, config.BotRuleKindReview, r.Author, r.State, r.Body) {
				d.Verdict, d.Reason = DispositionNoAction, ReasonInformationalBot
			}
			out = append(out, d)
		}
		for _, c := range r.Comments {
			add(c, false)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CommentID < out[j].CommentID })
	return out
}

// reviewBodyVerdict decides whether a review's own body is a feedback item,
// keyed by the review id. Only a SUBMITTED review with a non-blank body counts:
// a PENDING review (the reviewer's unsubmitted draft, including the review-pr
// role's own) and a review with an empty body (the usual APPROVED case) yield
// no item, and neither does a review by the PR's own author. A DISMISSED
// review's body is DispositionNoAction; every other state (COMMENTED,
// CHANGES_REQUESTED, APPROVED with a body) is DispositionOpen. A review has no
// resolved flag, so it stays open until an override dispositions it.
func reviewBodyVerdict(pr prShow, r prReview) (string, bool) {
	if r.ID == "" || strings.TrimSpace(r.Body) == "" {
		return "", false
	}
	if strings.EqualFold(r.State, "PENDING") {
		return "", false
	}
	if r.Author != "" && strings.EqualFold(r.Author, pr.Author) {
		return "", false
	}
	if strings.EqualFold(r.State, "DISMISSED") {
		return DispositionNoAction, true
	}
	return DispositionOpen, true
}

// ApplyDispositionOverrides merges recorded operator/agent overrides
// (annotation-table rows, keyed by comment id -> disposition verdict) onto
// base, returning a NEW slice — base is never mutated. An override always
// wins over the rule set's own verdict, on every call (the binding
// decision's "on every re-run" — see interpret.go's Disposition doc for why
// this is a separate exported step rather than folded into Interpret
// itself: Interpret's pinned signature is (facts, clock, cfg), which has no
// parameter carrying the store's annotation overrides — only packet 6, which
// reads the store, can supply them. Calling this after every Interpret run
// is what makes an override survive a re-run: the rule set recomputes its
// own verdict from scratch every time, and this function reapplies the same
// override on top of it every time, so the two calls together are
// idempotent and the override's value never drifts.
//
// An override entry naming a comment id absent from base (e.g. the comment
// no longer exists) is silently ignored — there is no row in base to carry
// it.
func ApplyDispositionOverrides(base []Disposition, overrides map[string]string) []Disposition {
	out := make([]Disposition, len(base))
	copy(out, base)
	if len(overrides) == 0 {
		return out
	}
	for i, d := range out {
		if v, ok := overrides[d.CommentID]; ok {
			d.Verdict = v
			d.Overridden = true
			out[i] = d
		}
	}
	return out
}
