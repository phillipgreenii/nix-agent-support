package interpret

import (
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/config"
)

// Invented bodies with the structure of a review bot's no-news items; the
// real strings live only in the deployment's configuration.
const (
	botSummaryClean = "<!-- bot-summary -->\n## Bot\n\n:ok: **Decision:** No issues found\n\n### Findings\n\nNo issues found.\n\n### Notes\nx\n"
	botSummaryFound = "<!-- bot-summary -->\n## Bot\n\n:x: **Decision:** Issues found\n\n### Findings\n\n- a defect\n"
	botSummaryMixed = "<!-- bot-summary -->\n## Bot\n\n:ok: **Decision:** No issues found\n\n### Findings\n\nNo issues found.\n- but a defect\n"
	botPointerBody  = "<!-- bot-body -->\nBot - see inline comments below.\n"
)

func botTestRules() []config.InformationalBotRule {
	return []config.InformationalBotRule{
		{
			Login: "review-bot", Kind: config.BotRuleKindReview, State: "APPROVED",
			Match: []config.BotBodyMatch{{BodyPrefix: "Automated approval from Bot"}},
		},
		{
			Login: "review-bot", Kind: config.BotRuleKindReview, State: "COMMENTED",
			Match: []config.BotBodyMatch{{BodyEquals: botPointerBody}},
		},
		{
			Login: "review-bot", Kind: config.BotRuleKindIssueComment,
			Match: []config.BotBodyMatch{
				{BodyPrefix: "<!-- bot-summary -->"},
				{LineEquals: ":ok: **Decision:** No issues found"},
				{SectionEquals: &config.BotSectionMatch{Heading: "### Findings", Text: "No issues found."}},
			},
		},
	}
}

func dispOf(t *testing.T, pr prShow, rules []config.InformationalBotRule, id string) Disposition {
	t.Helper()
	for _, d := range computeDispositions(pr, rules) {
		if d.CommentID == id {
			return d
		}
	}
	t.Fatalf("no disposition for %s", id)
	return Disposition{}
}

func wantDisp(t *testing.T, got Disposition, verdict, reason string) {
	t.Helper()
	if got.Verdict != verdict || got.Reason != reason {
		t.Fatalf("got %+v; want verdict %q reason %q", got, verdict, reason)
	}
}

func TestBotRules_ApprovalVariantsAndPointerAreNoAction(t *testing.T) {
	for name, body := range map[string]string{
		"plain":   "Automated approval from Bot",
		"docs":    "Automated approval from Bot (docs only)",
		"infra":   "Automated approval from Bot: infra-global change",
		"pointer": "",
	} {
		t.Run(name, func(t *testing.T) {
			state := "APPROVED"
			if name == "pointer" {
				state, body = "COMMENTED", botPointerBody
			}
			pr := prShow{Author: "someone", Reviews: []prReview{{ID: "r1", Author: "Review-Bot", State: state, Body: body}}}
			wantDisp(t, dispOf(t, pr, botTestRules(), "r1"), DispositionNoAction, ReasonInformationalBot)
			wantDisp(t, dispOf(t, pr, nil, "r1"), DispositionOpen, "")
		})
	}
}

func TestBotRules_SummaryNoNewsIsNoActionAndFindingsStayOpen(t *testing.T) {
	cases := []struct {
		name, body, verdict string
	}{
		{"clean", botSummaryClean, DispositionNoAction},
		{"issues found decision", botSummaryFound, DispositionOpen},
		{"clean decision but findings text", botSummaryMixed, DispositionOpen},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pr := prShow{Comments: []prComment{{ID: "IC_1", Author: "review-bot", Body: tc.body}}}
			got := dispOf(t, pr, botTestRules(), "IC_1")
			reason := ""
			if tc.verdict == DispositionNoAction {
				reason = ReasonInformationalBot
			}
			wantDisp(t, got, tc.verdict, reason)
		})
	}
}

// A summary that matched and is then edited to report findings reads open on
// the next run: the verdict is computed, never stored.
func TestBotRules_MatchedThenEditedSummaryTurnsOpen(t *testing.T) {
	pr := prShow{Comments: []prComment{{ID: "IC_1", Author: "review-bot", Body: botSummaryClean}}}
	wantDisp(t, dispOf(t, pr, botTestRules(), "IC_1"), DispositionNoAction, ReasonInformationalBot)
	pr.Comments[0].Body = botSummaryFound
	wantDisp(t, dispOf(t, pr, botTestRules(), "IC_1"), DispositionOpen, "")
}

func TestBotRules_InlineAndSecurityCommentsStayOpen(t *testing.T) {
	pr := prShow{Reviews: []prReview{{ID: "r1", Author: "someone-else", State: "COMMENTED", Comments: []prComment{
		{ID: "PRRC_1", Author: "review-bot", ThreadID: "PRRC_1", Body: "<!-- bot-inline -->\nbug here"},
		{ID: "PRRC_2", Author: "review-bot", ThreadID: "PRRC_2", Body: "<!-- bot-security -->\nvuln"},
		// Even an inline comment whose body equals a clean summary is not an issue comment.
		{ID: "PRRC_3", Author: "review-bot", ThreadID: "PRRC_3", Body: botSummaryClean},
	}}}}
	for _, id := range []string{"PRRC_1", "PRRC_2", "PRRC_3"} {
		wantDisp(t, dispOf(t, pr, botTestRules(), id), DispositionOpen, "")
	}
}

func TestBotRules_OtherLoginAndWrongStateStayOpen(t *testing.T) {
	pr := prShow{
		Comments: []prComment{{ID: "IC_1", Author: "a-person", Body: botSummaryClean}},
		Reviews: []prReview{
			{ID: "r1", Author: "a-person", State: "APPROVED", Body: "Automated approval from Bot"},
			{ID: "r2", Author: "review-bot", State: "CHANGES_REQUESTED", Body: "Automated approval from Bot"},
			{ID: "r3", Author: "review-bot", State: "COMMENTED", Body: botPointerBody + "extra finding"},
		},
	}
	for _, id := range []string{"IC_1", "r1", "r2", "r3"} {
		wantDisp(t, dispOf(t, pr, botTestRules(), id), DispositionOpen, "")
	}
}

// A recorded feedback disposition wins over the computed informational-bot
// verdict on every run.
func TestBotRules_RecordedDispositionWins(t *testing.T) {
	pr := prShow{Comments: []prComment{{ID: "IC_1", Author: "review-bot", Body: botSummaryClean}}}
	base := computeDispositions(pr, botTestRules())
	got := ApplyDispositionOverrides(base, map[string]string{"IC_1": DispositionOpen})
	if got[0].Verdict != DispositionOpen || !got[0].Overridden {
		t.Fatalf("got %+v", got[0])
	}
}
