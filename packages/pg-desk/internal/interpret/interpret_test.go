package interpret

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/config"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/gather"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/verdict"
)

// --- ownership: ported verbatim from the retired PR tool's internal/ownership/ownership_test.go ---

func TestClassifyOwnership(t *testing.T) {
	tests := []struct {
		name          string
		self          string
		prAuthor      string
		commitAuthors []string
		want          Ownership
	}{
		{"authored-by-me => mine", "me", "me", nil, OwnershipMine},
		{"mine wins even with others' commits", "me", "me", []string{"you"}, OwnershipMine},
		{"teammate + my commit => co-owned", "me", "you", []string{"you", "me"}, OwnershipCoOwned},
		{"teammate + no commit of mine => team", "me", "you", []string{"you"}, OwnershipTeam},
		{"empty self => team", "", "me", []string{"me"}, OwnershipTeam},
		{"nil commits (degrade) teammate => team", "me", "you", nil, OwnershipTeam},
		{"nil commits (degrade) mine => mine", "me", "me", nil, OwnershipMine},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := classifyOwnership(tt.self, tt.prAuthor, tt.commitAuthors); got != tt.want {
				t.Errorf("classifyOwnership(%q,%q,%v) = %q, want %q", tt.self, tt.prAuthor, tt.commitAuthors, got, tt.want)
			}
		})
	}
}

func TestOwnershipActsAsMine(t *testing.T) {
	if !OwnershipMine.ActsAsMine() || !OwnershipCoOwned.ActsAsMine() || OwnershipTeam.ActsAsMine() {
		t.Errorf("ActsAsMine: Mine=%v CoOwned=%v Team=%v; want true true false",
			OwnershipMine.ActsAsMine(), OwnershipCoOwned.ActsAsMine(), OwnershipTeam.ActsAsMine())
	}
}

// --- enrichment: ported verbatim from the retired PR tool's internal/enrich/enrich_test.go ---

func TestBucketSize(t *testing.T) {
	cases := []struct {
		total int
		want  string
	}{
		{0, "XS"},
		{9, "XS"},
		{10, "S"},
		{29, "S"},
		{30, "M"},
		{99, "M"},
		{100, "L"},
		{499, "L"},
		{500, "XL"},
		{5000, "XL"},
	}
	for _, c := range cases {
		if got := bucketSize(c.total); got != c.want {
			t.Errorf("bucketSize(%d) = %q; want %q", c.total, got, c.want)
		}
	}
}

func TestClassifyKind(t *testing.T) {
	cases := []struct {
		name    string
		title   string
		branch  string
		commits []string
		want    string
	}{
		{"title conventional fix", "fix(store): wrong scan", "anything", nil, "bugfix"},
		{"title feat with bang", "feat!: breaking change", "x", nil, "feature"},
		{"branch prefix when title plain", "tidy things up", "refactor/cleanup", nil, "refactor"},
		{"branch feature alias", "stuff", "feature/new-ui", nil, "feature"},
		{"commit majority when title+branch plain", "wip", "wip", []string{"fix: a", "fix: b", "docs: c"}, "bugfix"},
		{"fallback other", "random work", "wip", nil, "other"},
		{"title wins over branch", "docs: readme", "fix/typo", nil, "docs"},
	}
	for _, c := range cases {
		if got := classifyKind(c.title, c.branch, c.commits); got != c.want {
			t.Errorf("%s: classifyKind(%q,%q,%v) = %q; want %q", c.name, c.title, c.branch, c.commits, got, c.want)
		}
	}
}

// --- base urgency: adapted from enrich_test.go's TestScoreUrgency; ---
// --- documented deviation: prShow/ciRollupResult replace api.PR/api.CIRun. ---

func TestScoreUrgency(t *testing.T) {
	t.Run("none -> low", func(t *testing.T) {
		score, reasons := scoreUrgency(prShow{Title: "feat: x", Body: "normal"}, nil, ciRollupResult{State: "success"}, nil)
		if score != 0 || len(reasons) != 0 {
			t.Fatalf("got score=%d reasons=%v; want 0/[]", score, reasons)
		}
	})
	t.Run("urgency label -> high", func(t *testing.T) {
		score, reasons := scoreUrgency(prShow{Title: "x", Labels: []string{"P0"}}, nil, ciRollupResult{}, nil)
		if score != 3 || !reflect.DeepEqual(reasons, []string{"label:p0"}) {
			t.Fatalf("got score=%d reasons=%v; want 3/[label:p0]", score, reasons)
		}
		if levelForScore(score, defaultUrgencyThresholds) != "high" {
			t.Fatalf("levelForScore(%d) = %q; want high", score, levelForScore(score, defaultUrgencyThresholds))
		}
	})
	t.Run("keyword -> medium", func(t *testing.T) {
		score, reasons := scoreUrgency(prShow{Title: "Fix for production incident"}, nil, ciRollupResult{}, nil)
		if !reflect.DeepEqual(reasons, []string{"keyword:production incident"}) {
			t.Fatalf("got reasons=%v; want [keyword:production incident]", reasons)
		}
		if levelForScore(score, defaultUrgencyThresholds) != "medium" {
			t.Fatalf("levelForScore(%d) = %q; want medium", score, levelForScore(score, defaultUrgencyThresholds))
		}
	})
	t.Run("bugfix commit alone -> medium", func(t *testing.T) {
		score, _ := scoreUrgency(prShow{Title: "wip"}, []prCommit{{Message: "fix: a"}}, ciRollupResult{}, nil)
		if score != 1 || levelForScore(score, defaultUrgencyThresholds) != "medium" {
			t.Fatalf("got score=%d; want 1/medium", score)
		}
	})
	t.Run("ci failing -> medium", func(t *testing.T) {
		score, _ := scoreUrgency(prShow{Title: "x"}, nil, ciRollupResult{State: "failure"}, nil)
		if score != 2 || levelForScore(score, defaultUrgencyThresholds) != "medium" {
			t.Fatalf("got score=%d; want 2/medium", score)
		}
	})
	t.Run("keyword + ci failing -> high", func(t *testing.T) {
		score, _ := scoreUrgency(prShow{Title: "hotfix outage"}, nil, ciRollupResult{State: "failure"}, nil)
		if score < 3 || levelForScore(score, defaultUrgencyThresholds) != "high" {
			t.Fatalf("got score=%d; want >=3/high", score)
		}
	})
	t.Run("excluded ci check does not count as failing", func(t *testing.T) {
		raw, _ := json.Marshal(map[string]any{
			"runs": []map[string]any{{"name": "policy-bot: x", "status": "completed", "conclusion": "failure"}},
		})
		ci := computeCIRollup(raw, []config.CheckInterpreterConfig{{Patterns: []string{"^policy-bot"}}}, "", nil, "")
		score, reasons := scoreUrgency(prShow{Title: "x"}, nil, ci, nil)
		if score != 0 || len(reasons) != 0 {
			t.Fatalf("got score=%d reasons=%v; want 0/[] (excluded check must not count)", score, reasons)
		}
	})
	t.Run("config-driven label overrides default vocabulary", func(t *testing.T) {
		cfg := &config.UrgencyConfig{Labels: []string{"my-custom-urgent"}}
		score, reasons := scoreUrgency(prShow{Title: "x", Labels: []string{"p0"}}, nil, ciRollupResult{}, cfg)
		if score != 0 || len(reasons) != 0 {
			t.Fatalf("default label p0 must not fire once config supplies its own list: score=%d reasons=%v", score, reasons)
		}
		score, reasons = scoreUrgency(prShow{Title: "x", Labels: []string{"my-custom-urgent"}}, nil, ciRollupResult{}, cfg)
		if score != 3 || !reflect.DeepEqual(reasons, []string{"label:my-custom-urgent"}) {
			t.Fatalf("configured label did not fire: score=%d reasons=%v", score, reasons)
		}
	})
}

// --- layered urgency: Jira half (docket pg2-2j5ac.40, Phase 13) -----------

// jiraIssueRaw marshals a jiraIssueFields literal to json.RawMessage, this
// test file's own shorthand for building a gather.Facts.JiraIssues-shaped
// map without going through a real gather call.
func jiraIssueRaw(t *testing.T, f jiraIssueFields) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(f)
	if err != nil {
		t.Fatalf("marshal jiraIssueFields: %v", err)
	}
	return raw
}

// TestScoreUrgencyWithHealth_HighPriorityXref_HigherLevelThanNoXref is this
// packet's own pinned acceptance criterion: "scoreUrgencyWithHealth
// returns a higher level for a PR xref'd to an issue whose priority is in
// config.Jira.HighPriorityValues than for an otherwise-identical PR with
// no such xref."
func TestScoreUrgencyWithHealth_HighPriorityXref_HigherLevelThanNoXref(t *testing.T) {
	pr := prShow{Title: "x"}
	ci := ciRollupResult{State: "success"}
	jiraCfg := &config.JiraConfig{HighPriorityValues: []string{"Highest"}}

	withoutXref := scoreUrgencyWithHealth(pr, nil, ci, nil, nil, jiraCfg)
	withXref := scoreUrgencyWithHealth(pr, nil, ci, nil,
		[]jiraIssueFields{{ID: "PROJ-1", Priority: "Highest"}}, jiraCfg)

	if withXref.Score <= withoutXref.Score {
		t.Fatalf("withXref.Score=%d, want strictly greater than withoutXref.Score=%d", withXref.Score, withoutXref.Score)
	}
	if levelRank(withXref.Level) <= levelRank(withoutXref.Level) {
		t.Fatalf("withXref.Level=%q, want strictly higher than withoutXref.Level=%q", withXref.Level, withoutXref.Level)
	}
}

// levelRank orders low < medium < high, for the strict-inequality
// assertion above.
func levelRank(level string) int {
	switch level {
	case "high":
		return 2
	case "medium":
		return 1
	default:
		return 0
	}
}

// TestScoreUrgencyWithHealth_DegradesToBase proves the Binding decisions'
// "MUST degrade to the base computeUrgency/scoreUrgency signal" rule, both
// halves: a nil config.Jira, and a PR with no cross-referenced Jira issue
// at all, each return computeUrgency's own result unchanged.
func TestScoreUrgencyWithHealth_DegradesToBase(t *testing.T) {
	pr := prShow{Title: "hotfix outage"} // fires the base keyword signal, so base itself is non-zero
	ci := ciRollupResult{State: "success"}
	base := computeUrgency(pr, nil, ci, nil)

	t.Run("nil jira config", func(t *testing.T) {
		got := scoreUrgencyWithHealth(pr, nil, ci, nil,
			[]jiraIssueFields{{ID: "PROJ-1", Priority: "Highest"}}, nil)
		if !reflect.DeepEqual(got, base) {
			t.Fatalf("scoreUrgencyWithHealth(nil jiraCfg) = %+v, want computeUrgency's own %+v unchanged", got, base)
		}
	})

	t.Run("no cross-referenced jira issue", func(t *testing.T) {
		jiraCfg := &config.JiraConfig{HighPriorityValues: []string{"Highest"}}
		got := scoreUrgencyWithHealth(pr, nil, ci, nil, nil, jiraCfg)
		if !reflect.DeepEqual(got, base) {
			t.Fatalf("scoreUrgencyWithHealth(no jiraIssues) = %+v, want computeUrgency's own %+v unchanged", got, base)
		}
	})

	t.Run("cross-referenced issue matches no jira criterion", func(t *testing.T) {
		jiraCfg := &config.JiraConfig{HighPriorityValues: []string{"Highest"}, IncidentLabels: []string{"incident"}, IncidentIssueTypes: []string{"Incident"}}
		got := scoreUrgencyWithHealth(pr, nil, ci, nil,
			[]jiraIssueFields{{ID: "PROJ-1", Priority: "Low", Labels: []string{"enhancement"}, IssueType: "Story"}}, jiraCfg)
		if !reflect.DeepEqual(got, base) {
			t.Fatalf("scoreUrgencyWithHealth(non-matching jiraIssue) = %+v, want computeUrgency's own %+v unchanged", got, base)
		}
	})
}

// TestScoreUrgencyWithHealth_IncidentLabelAndIssueType proves the OTHER
// two Jira signal sources jiraIssueSignal recognizes (config.Jira's
// incident_labels and incident_issue_types), not only high_priority_values.
func TestScoreUrgencyWithHealth_IncidentLabelAndIssueType(t *testing.T) {
	pr := prShow{Title: "x"}
	ci := ciRollupResult{State: "success"}
	base := computeUrgency(pr, nil, ci, nil)

	t.Run("incident label", func(t *testing.T) {
		jiraCfg := &config.JiraConfig{IncidentLabels: []string{"incident"}}
		got := scoreUrgencyWithHealth(pr, nil, ci, nil,
			[]jiraIssueFields{{ID: "PROJ-1", Labels: []string{"incident"}}}, jiraCfg)
		if got.Score <= base.Score {
			t.Fatalf("incident-labeled xref did not raise the score: got=%d base=%d", got.Score, base.Score)
		}
	})

	t.Run("incident issue type", func(t *testing.T) {
		jiraCfg := &config.JiraConfig{IncidentIssueTypes: []string{"Incident"}}
		got := scoreUrgencyWithHealth(pr, nil, ci, nil,
			[]jiraIssueFields{{ID: "PROJ-1", IssueType: "Incident"}}, jiraCfg)
		if got.Score <= base.Score {
			t.Fatalf("incident issue_type xref did not raise the score: got=%d base=%d", got.Score, base.Score)
		}
	})
}

// TestDecodeJiraIssues proves the decode helper: a well-formed map decodes
// every entry in sorted-by-key order (deterministic, not map-iteration-order
// dependent), and a malformed entry is skipped rather than erroring the
// whole call.
func TestDecodeJiraIssues(t *testing.T) {
	if got := decodeJiraIssues(nil); got != nil {
		t.Fatalf("decodeJiraIssues(nil) = %v, want nil", got)
	}

	raw := map[string]json.RawMessage{
		"PROJ-2": jiraIssueRaw(t, jiraIssueFields{ID: "PROJ-2", Priority: "Low"}),
		"PROJ-1": jiraIssueRaw(t, jiraIssueFields{ID: "PROJ-1", Priority: "Highest"}),
		"BAD-1":  json.RawMessage(`{not valid json`),
	}
	got := decodeJiraIssues(raw)
	if len(got) != 2 {
		t.Fatalf("decodeJiraIssues returned %d entries, want 2 (malformed entry skipped): %+v", len(got), got)
	}
	if got[0].ID != "PROJ-1" || got[1].ID != "PROJ-2" {
		t.Fatalf("decodeJiraIssues order = [%s, %s], want sorted-by-key [PROJ-1, PROJ-2]", got[0].ID, got[1].ID)
	}
}

// --- CI rollup ---

func TestComputeCIRollup(t *testing.T) {
	mk := func(runs ...map[string]any) json.RawMessage {
		b, _ := json.Marshal(map[string]any{"runs": runs})
		return b
	}
	tests := []struct {
		name string
		raw  json.RawMessage
		// checks is the PR's stored pr show checks_rollup ("" = field absent).
		checks string
		want   string
	}{
		{name: "no runs", raw: mk(), want: "none"},
		{name: "no runs, checks_rollup none -> none", raw: mk(), checks: "none", want: "none"},
		{name: "no runs, checks_rollup success -> unknown", raw: mk(), checks: "success", want: "unknown"},
		{name: "no runs, checks_rollup failure -> unknown", raw: mk(), checks: "failure", want: "unknown"},
		{name: "no runs, checks_rollup pending -> unknown", raw: mk(), checks: "pending", want: "unknown"},
		{name: "no ci payload, checks_rollup success -> unknown", raw: nil, checks: "success", want: "unknown"},
		{name: "counted run wins over checks_rollup none", raw: mk(map[string]any{"status": "completed", "conclusion": "success"}), checks: "none", want: "success"},
		{name: "counted failure wins over checks_rollup success", raw: mk(map[string]any{"status": "completed", "conclusion": "failure"}), checks: "success", want: "failure"},
		{name: "one passing", raw: mk(map[string]any{"status": "completed", "conclusion": "success"}), want: "success"},
		{name: "one failing", raw: mk(map[string]any{"status": "completed", "conclusion": "failure"}), want: "failure"},
		{name: "one pending", raw: mk(map[string]any{"status": "in_progress"}), want: "pending"},
		{name: "failure wins over pending", raw: mk(
			map[string]any{"status": "completed", "conclusion": "failure"},
			map[string]any{"status": "in_progress"},
		), want: "failure"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := computeCIRollup(tt.raw, nil, "", nil, tt.checks).State; got != tt.want {
				t.Errorf("computeCIRollup(%s) = %q; want %q", tt.raw, got, tt.want)
			}
		})
	}
}

// --- languages: new (documented deviation from go-enry) ---

func TestDetectLanguages(t *testing.T) {
	got := detectLanguages([]string{"a.go", "b.go", "c.py", "d.unknownext"})
	want := []string{"Go", "Python"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("detectLanguages = %v; want %v", got, want)
	}
	if got := detectLanguages(nil); got != nil {
		t.Fatalf("detectLanguages(nil) = %v; want nil", got)
	}
}

// TestComputeEnrichment_TitleAndURL pins that Title/URL are copied verbatim
// from the PR — the two display facts a dashboard row needs to be
// human-readable and link back to the real PR (pg2-2j5ac).
func TestComputeEnrichment_TitleAndURL(t *testing.T) {
	pr := prShow{Title: "fix(store): handle nil", URL: "https://example.invalid/o/r/pull/1"}
	got := computeEnrichment(pr, nil, nil)
	if got.Title != pr.Title {
		t.Errorf("Title = %q; want %q", got.Title, pr.Title)
	}
	if got.URL != pr.URL {
		t.Errorf("URL = %q; want %q", got.URL, pr.URL)
	}
}

// TestComputeEnrichment_Author pins that Author is the PR author's login,
// copied verbatim (bot logins included) and "" when the PR has none
// (pg2-cggq0: the Owner column on the dashboard's Team panels).
func TestComputeEnrichment_Author(t *testing.T) {
	tests := []struct {
		name string
		pr   prShow
		want string
	}{
		{"human login copied verbatim", prShow{Author: "alice-dev"}, "alice-dev"},
		{"bot login copied verbatim", prShow{Author: "dependabot[bot]"}, "dependabot[bot]"},
		{"empty stays empty", prShow{}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := computeEnrichment(tt.pr, nil, nil).Author; got != tt.want {
				t.Errorf("Author = %q; want %q", got, tt.want)
			}
		})
	}
}

// TestEnrichment_AuthorKeyAlwaysMarshaled pins that the JSON key "author" is
// NOT omitempty: an empty author serializes as "" (consistent with title and
// url), so buildRow's flat merge gives every row the key.
func TestEnrichment_AuthorKeyAlwaysMarshaled(t *testing.T) {
	for _, e := range []Enrichment{{Author: "alice-dev"}, {}} {
		raw, err := json.Marshal(e)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatalf("unmarshal %s: %v", raw, err)
		}
		v, ok := m["author"]
		if !ok {
			t.Fatalf("marshaled Enrichment %s lacks the key \"author\"", raw)
		}
		if v != e.Author {
			t.Errorf("author = %v; want %q", v, e.Author)
		}
	}
}

// structJSONTags returns the set of JSON keys v's struct tags declare
// (omitempty fields included, so the guard also covers keys that are
// absent from a zero-value marshal).
func structJSONTags(t *testing.T, v any) map[string]bool {
	t.Helper()
	typ := reflect.TypeOf(v)
	keys := map[string]bool{}
	for i := 0; i < typ.NumField(); i++ {
		tag := typ.Field(i).Tag.Get("json")
		name := strings.Split(tag, ",")[0]
		if name == "" || name == "-" {
			continue
		}
		keys[name] = true
	}
	return keys
}

// TestRowBlobKeySetsAreDisjoint is the durable collision guard for
// httpapi.buildRow's later-wins flat merge of the Enrichment, Urgency and
// Approvals blobs: a future field that reused another blob's JSON key would
// silently shadow (or be shadowed by) "author", so the key sets MUST stay
// pairwise disjoint.
func TestRowBlobKeySetsAreDisjoint(t *testing.T) {
	sets := []struct {
		name string
		keys map[string]bool
	}{
		{"Enrichment", structJSONTags(t, Enrichment{})},
		{"Urgency", structJSONTags(t, Urgency{})},
		{"Approvals", structJSONTags(t, Approvals{})},
	}
	if !sets[0].keys["author"] {
		t.Fatal("Enrichment lost its \"author\" key")
	}
	for i := range sets {
		for j := i + 1; j < len(sets); j++ {
			for k := range sets[i].keys {
				if sets[j].keys[k] {
					t.Errorf("JSON key %q appears in both %s and %s; buildRow's later-wins merge would shadow one", k, sets[i].name, sets[j].name)
				}
			}
		}
	}
}

// TestInterpret_EnrichmentAuthor pins the full Interpret path: the PR show
// fixture's author reaches Interpretation.Enrichment.Author, and the
// degraded (no PRShow) case yields "" with no error.
func TestInterpret_EnrichmentAuthor(t *testing.T) {
	facts := factsFor(t, map[string]any{"author": "alice-dev", "title": "x"})
	interp, err := Interpret(facts, FixedClock(time.Unix(0, 0)), &config.Config{SelfLogin: "me"})
	if err != nil {
		t.Fatalf("Interpret: %v", err)
	}
	if interp.Enrichment.Author != "alice-dev" {
		t.Fatalf("Enrichment.Author = %q; want %q", interp.Enrichment.Author, "alice-dev")
	}

	degraded, err := Interpret(gather.Facts{RemovedState: "not_found"}, FixedClock(time.Unix(0, 0)), &config.Config{})
	if err != nil {
		t.Fatalf("Interpret (no PRShow): %v", err)
	}
	if degraded.Enrichment.Author != "" {
		t.Fatalf("degraded Enrichment.Author = %q; want \"\"", degraded.Enrichment.Author)
	}
}

// --- category: new, config-vocabulary-driven ---

func TestClassifyCategory(t *testing.T) {
	vocab := map[string][]string{
		"bug":     {"fix", "bug"},
		"feature": {"add", "feature"},
	}
	if got := classifyCategory(prShow{Title: "fix: fix bug in bug tracker"}, vocab); got != "bug" {
		t.Errorf("classifyCategory = %q; want bug", got)
	}
	if got := classifyCategory(prShow{Title: "add a feature"}, vocab); got != "feature" {
		t.Errorf("classifyCategory = %q; want feature", got)
	}
	if got := classifyCategory(prShow{Title: "nothing matches"}, vocab); got != "" {
		t.Errorf("classifyCategory = %q; want \"\"", got)
	}
	if got := classifyCategory(prShow{Title: "anything"}, nil); got != "" {
		t.Errorf("classifyCategory with empty vocabulary = %q; want \"\"", got)
	}
}

// --- match reasons ---

func TestComputeMatchReasons(t *testing.T) {
	pr := prShow{
		Author:         "teammate",
		ReviewRequests: []string{"me"},
		Reviews:        []prReview{{Author: "me", State: "COMMENTED"}},
		Labels:         []string{"lbl-one", "other"},
	}
	got := computeMatchReasons(pr, []string{"teammate"}, []string{"lbl-one"}, "me")
	want := []string{MatchReasonTeamAuthored, MatchReasonReviewRequested, MatchReasonReviewedByMe, "label:lbl-one"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("computeMatchReasons = %v; want %v", got, want)
	}
}

// A PENDING (unsubmitted) review of mine admits the PR as review-in-progress,
// not reviewed-by-me; DISMISSED and other people's pending reviews admit nothing.
func TestComputeMatchReasons_PendingReview(t *testing.T) {
	tests := []struct {
		name    string
		reviews []prReview
		want    []string
	}{
		{"my pending", []prReview{{Author: "me", State: "PENDING"}}, []string{MatchReasonReviewInProgress}},
		{"my dismissed", []prReview{{Author: "me", State: "DISMISSED"}}, nil},
		{"their pending", []prReview{{Author: "other", State: "PENDING"}}, nil},
		{"my comment + my pending", []prReview{{Author: "me", State: "COMMENTED"}, {Author: "me", State: "PENDING"}}, []string{MatchReasonReviewedByMe, MatchReasonReviewInProgress}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := computeMatchReasons(prShow{Author: "stranger", Reviews: tt.reviews}, nil, nil, "me")
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("computeMatchReasons = %v; want %v", got, tt.want)
			}
		})
	}
}

// --- approvals / bot verdict ---

func TestComputeApprovals(t *testing.T) {
	pr := prShow{Reviews: []prReview{
		{Author: "alice", State: "APPROVED"},
		{Author: "bob", State: "APPROVED"},
		{Author: "policy-bot", State: "CHANGES_REQUESTED"},
	}}
	appr := computeApprovals(pr, "", []string{"policy-bot"}, nil)
	if appr.HumanApprovers != 2 || !appr.HumanApproved {
		t.Fatalf("got HumanApprovers=%d HumanApproved=%v; want 2/true", appr.HumanApprovers, appr.HumanApproved)
	}
	if appr.BotVerdict != BotVerdictDisapproved {
		t.Fatalf("got BotVerdict=%q; want disapproved", appr.BotVerdict)
	}
	if appr.HumanChangesRequested {
		t.Fatalf("got HumanChangesRequested=true; want false (the only CHANGES_REQUESTED review is the allowlisted bot's own, already carried by BotVerdict)")
	}
	if appr.SelfApproved {
		t.Fatalf("got SelfApproved=true; want false (self is \"\", must never match Author: \"\")")
	}

	prApproved := prShow{Reviews: []prReview{{Author: "policy-bot", State: "APPROVED"}}}
	if got := computeApprovals(prApproved, "", []string{"policy-bot"}, nil).BotVerdict; got != BotVerdictApproved {
		t.Fatalf("got BotVerdict=%q; want approved", got)
	}

	prNoDecision := prShow{Reviews: []prReview{{Author: "policy-bot", State: "COMMENTED"}}}
	if got := computeApprovals(prNoDecision, "", []string{"policy-bot"}, nil).BotVerdict; got != BotVerdictNoDecision {
		t.Fatalf("got BotVerdict=%q; want no-decision", got)
	}
}

// TestComputeApprovals_SelfApproved covers the "do I already have a current
// APPROVED review" signal computeApprovals exposes on the served payload.
// (classifyPanel no longer routes a requested reviewer on it: requested &&
// SelfApproved is a re-request and stays team_awaiting_me, pg2-4ajtt.)
func TestComputeApprovals_SelfApproved(t *testing.T) {
	pr := prShow{Reviews: []prReview{
		{Author: "alice", State: "APPROVED"},
		{Author: "me", State: "APPROVED"},
	}}
	if got := computeApprovals(pr, "me", nil, nil).SelfApproved; !got {
		t.Fatalf("got SelfApproved=%v; want true (self has a current APPROVED review)", got)
	}
	if got := computeApprovals(pr, "carol", nil, nil).SelfApproved; got {
		t.Fatalf("got SelfApproved=%v; want false (self never reviewed)", got)
	}
}

// TestComputeApprovals_HumanChangesRequested covers the "a real reviewer,
// not the allowlisted bot, currently disapproves" signal — kept separate
// from BotVerdict so the bot's own disapproval is never double-counted.
func TestComputeApprovals_HumanChangesRequested(t *testing.T) {
	t.Run("non-allowlisted reviewer requests changes", func(t *testing.T) {
		pr := prShow{Reviews: []prReview{{Author: "carol", State: "CHANGES_REQUESTED"}}}
		if got := computeApprovals(pr, "", []string{"policy-bot"}, nil).HumanChangesRequested; !got {
			t.Fatalf("got HumanChangesRequested=%v; want true", got)
		}
	})
	t.Run("only the allowlisted bot requests changes", func(t *testing.T) {
		pr := prShow{Reviews: []prReview{{Author: "policy-bot", State: "CHANGES_REQUESTED"}}}
		if got := computeApprovals(pr, "", []string{"policy-bot"}, nil).HumanChangesRequested; got {
			t.Fatalf("got HumanChangesRequested=%v; want false (that's the bot's own disapproval, already BotVerdict)", got)
		}
	})
	t.Run("no allowlist configured, any CHANGES_REQUESTED counts as human", func(t *testing.T) {
		pr := prShow{Reviews: []prReview{{Author: "carol", State: "CHANGES_REQUESTED"}}}
		if got := computeApprovals(pr, "", nil, nil).HumanChangesRequested; !got {
			t.Fatalf("got HumanChangesRequested=%v; want true (empty allowlist means nobody is exempted)", got)
		}
	})
}

// TestComputeApprovals_CommentVerdictGrammar covers the comment-verdict-
// grammar signal (verdictClassifier): a bot whose disapproval never
// surfaces as a review State (it posts a non-CHANGES_REQUESTED review,
// e.g. COMMENTED, alongside a separate marker-carrying issue comment) —
// observed for a real bot in the wild (pg2-2j5ac), reproduced here with a
// synthetic marker/pattern per this file's own "no real vendor identifiers"
// convention (see the retired PR tool's internal/verdict/verdict_test.go's
// identical note).
func TestComputeApprovals_CommentVerdictGrammar(t *testing.T) {
	classifier, err := verdict.New([]verdict.Generation{
		{
			ID:                "v1",
			BodyMarker:        "X-TEST-REVIEW-BOT-MARKER",
			FindingsPatterns:  []string{`(?im)^DECISION: CLEAN$`, `(?im)^DECISION: ISSUES-FOUND$`},
			AuthorityPatterns: []string{`(?im)^AUTHORITY: AUTO-APPROVED$`},
		},
	})
	if err != nil {
		t.Fatalf("verdict.New: %v", err)
	}

	t.Run("comment reports issues found, review is only COMMENTED", func(t *testing.T) {
		pr := prShow{
			Reviews: []prReview{{Author: "review-bot", State: "COMMENTED"}},
			Comments: []prComment{
				{ID: "c1", Author: "review-bot", Body: "X-TEST-REVIEW-BOT-MARKER\nDECISION: ISSUES-FOUND"},
			},
		}
		got := computeApprovals(pr, "", []string{"review-bot"}, classifier)
		if got.BotVerdict != BotVerdictDisapproved {
			t.Fatalf("got BotVerdict=%q; want disapproved (comment signal must not be masked by a merely-COMMENTED review)", got.BotVerdict)
		}
	})

	t.Run("comment reports clean+auto-approved, review is only COMMENTED", func(t *testing.T) {
		pr := prShow{
			Reviews: []prReview{{Author: "review-bot", State: "COMMENTED"}},
			Comments: []prComment{
				{ID: "c1", Author: "review-bot", Body: "X-TEST-REVIEW-BOT-MARKER\nDECISION: CLEAN\nAUTHORITY: AUTO-APPROVED"},
			},
		}
		got := computeApprovals(pr, "", []string{"review-bot"}, classifier)
		if got.BotVerdict != BotVerdictApproved {
			t.Fatalf("got BotVerdict=%q; want approved", got.BotVerdict)
		}
	})

	t.Run("review-state disapproval wins even when the comment signal reads approved", func(t *testing.T) {
		pr := prShow{
			Reviews: []prReview{{Author: "review-bot", State: "CHANGES_REQUESTED"}},
			Comments: []prComment{
				{ID: "c1", Author: "review-bot", Body: "X-TEST-REVIEW-BOT-MARKER\nDECISION: CLEAN\nAUTHORITY: AUTO-APPROVED"},
			},
		}
		got := computeApprovals(pr, "", []string{"review-bot"}, classifier)
		if got.BotVerdict != BotVerdictDisapproved {
			t.Fatalf("got BotVerdict=%q; want disapproved (disapproved must win across signals, never be silently overridden by an approval elsewhere)", got.BotVerdict)
		}
	})

	t.Run("nil classifier is the pre-existing Reviews-only behavior", func(t *testing.T) {
		pr := prShow{
			Reviews: []prReview{{Author: "review-bot", State: "COMMENTED"}},
			Comments: []prComment{
				{ID: "c1", Author: "review-bot", Body: "X-TEST-REVIEW-BOT-MARKER\nDECISION: ISSUES-FOUND"},
			},
		}
		got := computeApprovals(pr, "", []string{"review-bot"}, nil)
		if got.BotVerdict != BotVerdictNoDecision {
			t.Fatalf("got BotVerdict=%q; want no-decision (nil classifier must not read comments at all)", got.BotVerdict)
		}
	})
}

func TestComputeApprovals_LatestReviewPerAuthorWins(t *testing.T) {
	t.Run("changes requested then approved by the same author reads approved", func(t *testing.T) {
		pr := prShow{Reviews: []prReview{
			{Author: "carol", State: "CHANGES_REQUESTED", SubmittedAt: "2026-10-01T09:00:00Z"},
			{Author: "carol", State: "APPROVED", SubmittedAt: "2026-10-02T09:00:00Z"},
		}}
		appr := computeApprovals(pr, "", nil, nil)
		if !appr.HumanApproved || appr.HumanChangesRequested {
			t.Fatalf("got HumanApproved=%v HumanChangesRequested=%v; want true/false (carol's later APPROVED supersedes her earlier CHANGES_REQUESTED)", appr.HumanApproved, appr.HumanChangesRequested)
		}
	})
	t.Run("approved then changes requested by the same author reads changes requested", func(t *testing.T) {
		pr := prShow{Reviews: []prReview{
			{Author: "carol", State: "APPROVED", SubmittedAt: "2026-10-01T09:00:00Z"},
			{Author: "carol", State: "CHANGES_REQUESTED", SubmittedAt: "2026-10-02T09:00:00Z"},
		}}
		appr := computeApprovals(pr, "", nil, nil)
		if appr.HumanApproved || !appr.HumanChangesRequested {
			t.Fatalf("got HumanApproved=%v HumanChangesRequested=%v; want false/true (carol's later CHANGES_REQUESTED supersedes her earlier APPROVED)", appr.HumanApproved, appr.HumanChangesRequested)
		}
	})
	t.Run("a later COMMENTED review does not erase an earlier APPROVED", func(t *testing.T) {
		pr := prShow{Reviews: []prReview{
			{Author: "carol", State: "APPROVED"},
			{Author: "carol", State: "COMMENTED"},
		}}
		if got := computeApprovals(pr, "", nil, nil).HumanApproved; !got {
			t.Fatalf("got HumanApproved=%v; want true (a later COMMENTED review must not mask carol's standing APPROVED)", got)
		}
	})
	t.Run("self approves then later requests changes: SelfApproved reads false", func(t *testing.T) {
		pr := prShow{Reviews: []prReview{
			{Author: "me", State: "APPROVED", SubmittedAt: "2026-10-01T09:00:00Z"},
			{Author: "me", State: "CHANGES_REQUESTED", SubmittedAt: "2026-10-02T09:00:00Z"},
		}}
		if got := computeApprovals(pr, "me", nil, nil).SelfApproved; got {
			t.Fatalf("got SelfApproved=%v; want false (self's later CHANGES_REQUESTED supersedes the earlier APPROVED)", got)
		}
	})
	t.Run("an empty-author review never counts as a self-approval", func(t *testing.T) {
		pr := prShow{Reviews: []prReview{{Author: "", State: "APPROVED"}}}
		if got := computeApprovals(pr, "", nil, nil).SelfApproved; got {
			t.Fatalf("got SelfApproved=%v; want false (self is \"\", must never match a ghost/empty Author)", got)
		}
	})
}

// --- waiting-on-me: ported from pkg/beads.AllNonClosedHumanLabeled's own semantics ---

func TestComputeWaitingOnMe(t *testing.T) {
	mk := func(entities ...map[string]any) json.RawMessage {
		b, _ := json.Marshal(map[string]any{"entities": entities})
		return b
	}
	tests := []struct {
		name string
		raw  json.RawMessage
		want bool
	}{
		{"empty", nil, false},
		{"no entities", mk(), false},
		{"all closed", mk(map[string]any{"state": "closed", "labels": []string{}}), false},
		{"open, human-labeled", mk(map[string]any{"state": "open", "labels": []string{"human"}}), true},
		{"open, not human-labeled", mk(map[string]any{"state": "open", "labels": []string{}}), false},
		{"mixed: one open unlabeled taints it", mk(
			map[string]any{"state": "open", "labels": []string{"human"}},
			map[string]any{"state": "open", "labels": []string{}},
		), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := computeWaitingOnMe(tt.raw); got != tt.want {
				t.Errorf("computeWaitingOnMe(%s) = %v; want %v", tt.raw, got, tt.want)
			}
		})
	}
}

// --- disposition rule set + override-wins acceptance criterion ---

func TestComputeDispositions(t *testing.T) {
	pr := prShow{
		Comments: []prComment{{ID: "c1", Resolved: false}, {ID: "c2", Resolved: true}},
		Reviews:  []prReview{{Comments: []prComment{{ID: "c3", Resolved: false}}}},
	}
	got := computeDispositions(pr, nil)
	want := []Disposition{
		{CommentID: "c1", Verdict: DispositionOpen},
		{CommentID: "c2", Verdict: DispositionNoAction},
		{CommentID: "c3", Verdict: DispositionOpen},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("computeDispositions = %+v; want %+v", got, want)
	}
}

func TestComputeDispositionsReviewBodies(t *testing.T) {
	pr := prShow{
		Author: "example-author",
		Reviews: []prReview{
			{ID: "PRR_body_only", Author: "example-reviewer", State: "COMMENTED", Body: "please rename this"},
			{
				ID: "PRR_changes", Author: "example-reviewer", State: "CHANGES_REQUESTED", Body: "see notes",
				Comments: []prComment{{ID: "c1"}},
			},
			{ID: "PRR_approved_empty", Author: "example-reviewer", State: "APPROVED", Body: "  \n"},
			{ID: "PRR_approved_body", Author: "example-reviewer", State: "APPROVED", Body: "LGTM with a nit"},
			{ID: "PRR_pending", Author: "example-reviewer", State: "PENDING", Body: "draft"},
			{ID: "PRR_own", Author: "Example-Author", State: "COMMENTED", Body: "reply to myself"},
			{ID: "PRR_dismissed", Author: "example-reviewer", State: "DISMISSED", Body: "stale"},
		},
	}
	want := []Disposition{
		{CommentID: "PRR_approved_body", Verdict: DispositionOpen},
		{CommentID: "PRR_body_only", Verdict: DispositionOpen},
		{CommentID: "PRR_changes", Verdict: DispositionOpen},
		{CommentID: "PRR_dismissed", Verdict: DispositionNoAction},
		{CommentID: "c1", Verdict: DispositionOpen},
	}
	if got := computeDispositions(pr, nil); !reflect.DeepEqual(got, want) {
		t.Fatalf("computeDispositions = %+v; want %+v", got, want)
	}
}

// TestDispositionOverrideSurvivesRerun is this packet's own pinned
// acceptance criterion: "A disposition recorded through pg-desk feedback
// set ... is an override the rule set MUST honor over its own verdict" and
// "Disposition overrides survive a re-run and win over the rule set."
func TestDispositionOverrideSurvivesRerun(t *testing.T) {
	pr := prShow{Comments: []prComment{{ID: "c1", Resolved: false}}}
	overrides := map[string]string{"c1": DispositionWillFix}

	base1 := computeDispositions(pr, nil)
	if base1[0].Verdict != DispositionOpen {
		t.Fatalf("base rule set verdict = %q; want open (precondition for this test)", base1[0].Verdict)
	}
	merged1 := ApplyDispositionOverrides(base1, overrides)

	// Simulate a second pipeline run over the identical facts: the rule set
	// recomputes its verdict from scratch (still "open"), and the override
	// is re-applied on top of it.
	base2 := computeDispositions(pr, nil)
	merged2 := ApplyDispositionOverrides(base2, overrides)

	if !reflect.DeepEqual(merged1, merged2) {
		t.Fatalf("override did not survive a re-run: run1=%+v run2=%+v", merged1, merged2)
	}
	if merged1[0].Verdict != DispositionWillFix || !merged1[0].Overridden {
		t.Fatalf("override did not win over the rule set's own verdict: %+v", merged1[0])
	}

	// The base slice itself must be untouched (ApplyDispositionOverrides
	// must not mutate its input).
	if base1[0].Verdict != DispositionOpen || base1[0].Overridden {
		t.Fatalf("ApplyDispositionOverrides mutated its base input: %+v", base1[0])
	}
}

func TestApplyDispositionOverrides_UnknownCommentIgnored(t *testing.T) {
	base := []Disposition{{CommentID: "c1", Verdict: DispositionOpen}}
	got := ApplyDispositionOverrides(base, map[string]string{"nonexistent": DispositionWontFix})
	if !reflect.DeepEqual(got, base) {
		t.Fatalf("got %+v; want unchanged %+v", got, base)
	}
}

// --- panel placement / ready-to-promote (adapted from
// internal/snapshot/mine_panels.go & panels.go) ---

func TestClassifyPanel(t *testing.T) {
	openPR := prShow{State: "open"}

	t.Run("not open is excluded regardless of ownership", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			pr   prShow
		}{
			{"merged", prShow{State: "closed", Merged: true}},
			{"closed unmerged (rejected/abandoned)", prShow{State: "closed"}},
			{"empty state (never recorded / stale row)", prShow{State: ""}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				if got := classifyPanel(OwnershipMine, tc.pr, ciRollupResult{State: "success"}, Approvals{}, nil); got != PanelNone {
					t.Errorf("mine: classifyPanel = %q; want PanelNone", got)
				}
				if got := classifyPanel(OwnershipTeam, tc.pr, ciRollupResult{State: "success"}, Approvals{}, []string{MatchReasonTeamAuthored}); got != PanelNone {
					t.Errorf("team: classifyPanel = %q; want PanelNone", got)
				}
			})
		}
	})

	t.Run("mine", func(t *testing.T) {
		tests := []struct {
			name string
			pr   prShow
			ci   ciRollupResult
			appr Approvals
			want string
		}{
			{"conflict -> awaiting me", prShow{State: "open", Mergeable: "CONFLICTING"}, ciRollupResult{State: "success"}, Approvals{}, PanelMineAwaitingMe},
			{"ci failure -> awaiting me", openPR, ciRollupResult{State: "failure"}, Approvals{}, PanelMineAwaitingMe},
			{"ci pending, not yet approved -> awaiting team (pending is not blocked)", openPR, ciRollupResult{State: "pending"}, Approvals{}, PanelMineAwaitingTeam},
			{"ci pending + approved -> awaiting me (falls through to approval checks)", openPR, ciRollupResult{State: "pending"}, Approvals{HumanApproved: true}, PanelMineAwaitingMe},
			{"ci pending + merge conflict still blocks -> awaiting me", prShow{State: "open", Mergeable: "CONFLICTING"}, ciRollupResult{State: "pending"}, Approvals{}, PanelMineAwaitingMe},
			{"ci none -> awaiting me (no countable run is not green)", openPR, ciRollupResult{State: "none"}, Approvals{}, PanelMineAwaitingMe},
			{"bot disapproved -> awaiting me", openPR, ciRollupResult{State: "success"}, Approvals{BotVerdict: BotVerdictDisapproved}, PanelMineAwaitingMe},
			{"human changes requested -> awaiting me", openPR, ciRollupResult{State: "success"}, Approvals{HumanChangesRequested: true}, PanelMineAwaitingMe},
			{
				"unresolved thread -> awaiting me, even with zero approvals",
				prShow{State: "open", Comments: []prComment{{ID: "c1", ThreadID: "t1", Resolved: false}}},
				ciRollupResult{State: "success"},
				Approvals{HumanApproved: false},
				PanelMineAwaitingMe,
			},
			{"resolved thread only, no approval -> awaiting team", prShow{State: "open", Comments: []prComment{{ID: "c1", ThreadID: "t1", Resolved: true}}}, ciRollupResult{State: "success"}, Approvals{}, PanelMineAwaitingTeam},
			{"clean + approved -> awaiting me (ready to merge)", openPR, ciRollupResult{State: "success"}, Approvals{HumanApproved: true}, PanelMineAwaitingMe},
			{"clean + not yet approved -> awaiting team", openPR, ciRollupResult{State: "success"}, Approvals{}, PanelMineAwaitingTeam},
			{"own draft, clean, no thread, no human approval -> awaiting me (2026-10-09: nobody else flips a draft)", prShow{State: "open", Draft: true}, ciRollupResult{State: "success"}, Approvals{BotVerdict: BotVerdictApproved}, PanelMineAwaitingMe},
			{"own draft, ci pending -> awaiting me (never awaiting team)", prShow{State: "open", Draft: true}, ciRollupResult{State: "pending"}, Approvals{}, PanelMineAwaitingMe},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				if got := classifyPanel(OwnershipMine, tt.pr, tt.ci, tt.appr, nil); got != tt.want {
					t.Errorf("classifyPanel = %q; want %q", got, tt.want)
				}
			})
		}
		t.Run("co-owned acts as mine", func(t *testing.T) {
			if got := classifyPanel(OwnershipCoOwned, openPR, ciRollupResult{State: "success"}, Approvals{}, nil); got != PanelMineAwaitingTeam {
				t.Errorf("classifyPanel = %q; want %q", got, PanelMineAwaitingTeam)
			}
		})
		t.Run("co-owned draft is awaiting me", func(t *testing.T) {
			if got := classifyPanel(OwnershipCoOwned, prShow{State: "open", Draft: true}, ciRollupResult{State: "success"}, Approvals{}, nil); got != PanelMineAwaitingMe {
				t.Errorf("classifyPanel = %q; want %q", got, PanelMineAwaitingMe)
			}
		})
	})

	t.Run("team", func(t *testing.T) {
		t.Run("draft -> none", func(t *testing.T) {
			if got := classifyPanel(OwnershipTeam, prShow{State: "open", Draft: true}, ciRollupResult{State: "success"}, Approvals{}, []string{MatchReasonTeamAuthored}); got != PanelNone {
				t.Errorf("got %q; want none", got)
			}
		})
		t.Run("no match reasons -> none", func(t *testing.T) {
			if got := classifyPanel(OwnershipTeam, openPR, ciRollupResult{State: "success"}, Approvals{}, nil); got != PanelNone {
				t.Errorf("got %q; want none", got)
			}
		})

		tests := []struct {
			name         string
			pr           prShow
			ci           ciRollupResult
			appr         Approvals
			matchReasons []string
			want         string
		}{
			{"ci failing -> awaiting owner", openPR, ciRollupResult{State: "failure"}, Approvals{}, []string{MatchReasonTeamAuthored}, PanelTeamAwaitingOwner},
			// Operator ruling 2026-10-05 (reverses the team half of 2026-10-01): "none"
			// conflates "no CI exists" with "pg-desk saw no data", so it does not block
			// a reviewer. The MINE side is unchanged ("ci none -> awaiting me" above).
			{"ci none -> awaiting team (no CI data is not a failure; unapproved)", openPR, ciRollupResult{State: "none"}, Approvals{}, []string{MatchReasonTeamAuthored}, PanelTeamAwaitingTeam},
			{"ci pending, no approval -> awaiting team (pending is not blocked)", openPR, ciRollupResult{State: "pending"}, Approvals{}, []string{MatchReasonTeamAuthored}, PanelTeamAwaitingTeam},
			{"ci pending, human approved -> awaiting owner", openPR, ciRollupResult{State: "pending"}, Approvals{HumanApproved: true}, []string{MatchReasonTeamAuthored}, PanelTeamAwaitingOwner},
			{"ci pending, review requested of me -> awaiting me", openPR, ciRollupResult{State: "pending"}, Approvals{}, []string{MatchReasonReviewRequested}, PanelTeamAwaitingMe},
			// Operator ruling 2026-10-05 (reverses 2026-10-01 for the bot only): a bot
			// disapproval is advice to a human reviewer, not a gate, so it no longer
			// hides a PR I was explicitly asked to review.
			{"ci pending + bot disapproved + review requested of me -> awaiting me", openPR, ciRollupResult{State: "pending"}, Approvals{BotVerdict: BotVerdictDisapproved}, []string{MatchReasonReviewRequested}, PanelTeamAwaitingMe},
			{"conflict -> awaiting owner", prShow{State: "open", Mergeable: "CONFLICTING"}, ciRollupResult{State: "success"}, Approvals{}, []string{MatchReasonTeamAuthored}, PanelTeamAwaitingOwner},
			{"bot disapproved -> awaiting owner", openPR, ciRollupResult{State: "success"}, Approvals{BotVerdict: BotVerdictDisapproved}, []string{MatchReasonTeamAuthored}, PanelTeamAwaitingOwner},
			{"human changes requested -> awaiting owner", openPR, ciRollupResult{State: "success"}, Approvals{HumanChangesRequested: true}, []string{MatchReasonTeamAuthored}, PanelTeamAwaitingOwner},
			{
				"blocked wins even if I'm assigned and already approved",
				openPR,
				ciRollupResult{State: "success"},
				Approvals{SelfApproved: true, HumanChangesRequested: true},
				[]string{MatchReasonReviewRequested},
				PanelTeamAwaitingOwner,
			},
			{
				"blocked wins even when I'm assigned and have NOT approved yet",
				openPR,
				ciRollupResult{State: "success"},
				Approvals{HumanChangesRequested: true},
				[]string{MatchReasonReviewRequested},
				PanelTeamAwaitingOwner,
			},
			{"clean, I'm requested, I haven't approved -> awaiting me", openPR, ciRollupResult{State: "success"}, Approvals{}, []string{MatchReasonReviewRequested}, PanelTeamAwaitingMe},
			{"clean, I'm requested, I already approved (re-request) -> awaiting me", openPR, ciRollupResult{State: "success"}, Approvals{SelfApproved: true}, []string{MatchReasonReviewRequested}, PanelTeamAwaitingMe},
			{"clean, I'm requested, I already approved and others approved (re-request) -> awaiting me", openPR, ciRollupResult{State: "success"}, Approvals{SelfApproved: true, HumanApproved: true}, []string{MatchReasonReviewRequested}, PanelTeamAwaitingMe},
			{"clean, NOT requested, I already approved -> awaiting owner", openPR, ciRollupResult{State: "success"}, Approvals{SelfApproved: true, HumanApproved: true}, []string{MatchReasonTeamAuthored}, PanelTeamAwaitingOwner},
			{"clean, not requested, nobody approved -> awaiting team", openPR, ciRollupResult{State: "success"}, Approvals{}, []string{MatchReasonTeamAuthored}, PanelTeamAwaitingTeam},
			{"clean, not requested, someone else approved -> awaiting owner", openPR, ciRollupResult{State: "success"}, Approvals{HumanApproved: true}, []string{MatchReasonTeamAuthored}, PanelTeamAwaitingOwner},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				if got := classifyPanel(OwnershipTeam, tt.pr, tt.ci, tt.appr, tt.matchReasons); got != tt.want {
					t.Errorf("classifyPanel = %q; want %q (matchReasons=%v)", got, tt.want, tt.matchReasons)
				}
			})
		}
	})
}

func TestComputeReadyToPromote(t *testing.T) {
	tests := []struct {
		name string
		own  Ownership
		pr   prShow
		ci   ciRollupResult
		appr Approvals
		want bool
	}{
		{"own draft, checks green -> ready", OwnershipMine, prShow{Draft: true}, ciRollupResult{State: "success"}, Approvals{}, true},
		{"co-owned excluded", OwnershipCoOwned, prShow{Draft: true}, ciRollupResult{State: "success"}, Approvals{}, false},
		{"not draft excluded", OwnershipMine, prShow{Draft: false}, ciRollupResult{State: "success"}, Approvals{}, false},
		{"conflict excluded", OwnershipMine, prShow{Draft: true, Mergeable: "CONFLICTING"}, ciRollupResult{State: "success"}, Approvals{}, false},
		{"ci not green excluded", OwnershipMine, prShow{Draft: true}, ciRollupResult{State: "pending"}, Approvals{}, false},
		{"bot disapproval excluded", OwnershipMine, prShow{Draft: true}, ciRollupResult{State: "success"}, Approvals{BotVerdict: BotVerdictDisapproved}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := computeReadyToPromote(tt.own, tt.pr, tt.ci, tt.appr); got != tt.want {
				t.Errorf("computeReadyToPromote = %v; want %v", got, tt.want)
			}
		})
	}
}

// --- top-level Interpret: degraded passthrough + deterministic clock ---

func factsFor(t *testing.T, pr map[string]any) gather.Facts {
	t.Helper()
	raw, err := json.Marshal(pr)
	if err != nil {
		t.Fatalf("marshal pr show fixture: %v", err)
	}
	return gather.Facts{PRShow: raw, HeadSHA: "deadbeef"}
}

func TestInterpret_RemovedNotFound_Degrades(t *testing.T) {
	facts := gather.Facts{RemovedState: "not_found"}
	interp, err := Interpret(facts, FixedClock(time.Unix(0, 0)), &config.Config{})
	if err != nil {
		t.Fatalf("Interpret returned error for an empty (not_found) Facts: %v", err)
	}
	if interp.Ownership != "" || interp.Panel != "" || len(interp.MatchReasons) != 0 {
		t.Fatalf("expected a near-empty Interpretation, got %+v", interp)
	}
}

func TestInterpret_DegradedPassthrough(t *testing.T) {
	facts := factsFor(t, map[string]any{"author": "me", "title": "x"})
	facts.Degraded = "ci list"
	cfg := &config.Config{SelfLogin: "me"}
	interp, err := Interpret(facts, FixedClock(time.Unix(0, 0)), cfg)
	if err != nil {
		t.Fatalf("Interpret: %v", err)
	}
	if interp.Degraded != "ci list" {
		t.Fatalf("Degraded = %q; want %q (verbatim copy of Facts.Degraded)", interp.Degraded, "ci list")
	}
}

// TestInterpret_TruncatedConnectionsDegrade pins pg2-atp37: decoding a real
// `pr show` JSON carrying a truncated review connection marks the
// interpretation degraded (attention rules then decline to raise from it,
// INV-ATTNEVAL-6) instead of reading as a clean "no unresolved thread"; a
// complete or absent connections report leaves it healthy.
func TestInterpret_TruncatedConnectionsDegrade(t *testing.T) {
	prWith := func(connections string) gather.Facts {
		raw := `{"repo":"o/r","number":1,"title":"x","state":"open","author":"me","head_sha":"deadbeef"`
		if connections != "" {
			raw += `,"connections":` + connections
		}
		raw += `}`
		return gather.Facts{PRShow: json.RawMessage(raw), HeadSHA: "deadbeef"}
	}
	cases := []struct {
		name        string
		connections string
		preDegraded string
		want        string
	}{
		{"threads truncated", `{"threads":{"truncated":true,"total":1500,"returned":1000},"comments":{"truncated":false},"reviews":{"truncated":false}}`, "", "pr show truncated: threads"},
		{"all truncated", `{"threads":{"truncated":true},"comments":{"truncated":true},"reviews":{"truncated":true}}`, "", "pr show truncated: threads, comments, reviews"},
		{"first failure stays named", `{"threads":{"truncated":true}}`, "ci list", "ci list"},
		{"complete", `{"threads":{"truncated":false,"total":2,"returned":2},"comments":{"truncated":false},"reviews":{"truncated":false}}`, "", ""},
		{"absent connections", "", "", ""},
	}
	cfg := &config.Config{SelfLogin: "me"}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			facts := prWith(tc.connections)
			facts.Degraded = tc.preDegraded
			interp, err := Interpret(facts, FixedClock(time.Unix(0, 0)), cfg)
			if err != nil {
				t.Fatalf("Interpret: %v", err)
			}
			if interp.Degraded != tc.want {
				t.Fatalf("Degraded = %q, want %q", interp.Degraded, tc.want)
			}
		})
	}
}

// TestInterpret_DeterministicWithFixedClock is this packet's own pinned
// acceptance criterion: "same input + same injected time => byte-identical
// output across two runs."
func TestInterpret_DeterministicWithFixedClock(t *testing.T) {
	facts := factsFor(t, map[string]any{
		"author":             "me",
		"title":              "fix(store): handle nil",
		"body":               "production incident",
		"branch":             "fix/nil",
		"labels":             []string{"p0"},
		"additions":          40,
		"deletions":          5,
		"mergeable":          "MERGEABLE",
		"merge_state_status": "CLEAN",
		"review_requests":    []string{"teammate"},
		"comments":           []map[string]any{{"id": "c1", "author": "teammate", "resolved": false}},
		"reviews": []map[string]any{
			{"id": "r1", "author": "alice", "state": "APPROVED"},
		},
	})
	facts.PRCommits, _ = json.Marshal(map[string]any{"commits": []map[string]any{{"sha": "abc", "author": "me", "message": "fix: nil deref"}}})
	facts.PRFiles, _ = json.Marshal(map[string]any{"files": []map[string]any{{"path": "a.go"}, {"path": "b.py"}}})
	facts.CI, _ = json.Marshal(map[string]any{"runs": []map[string]any{{"name": "build", "status": "completed", "conclusion": "success"}}})

	cfg := &config.Config{
		SelfLogin:         "me",
		TeamMembers:       []string{"teammate"},
		ApproverAllowlist: []string{"policy-bot"},
	}
	clock := FixedClock(time.Date(2026, 9, 16, 12, 0, 0, 0, time.UTC))

	first, err := Interpret(facts, clock, cfg)
	if err != nil {
		t.Fatalf("Interpret (first run): %v", err)
	}
	second, err := Interpret(facts, clock, cfg)
	if err != nil {
		t.Fatalf("Interpret (second run): %v", err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("Interpret is not deterministic under a fixed clock:\nrun1=%+v\nrun2=%+v", first, second)
	}
	if first.AsOf != "2026-09-16T12:00:00Z" {
		t.Fatalf("AsOf = %q; want the injected clock's own RFC3339 stamp", first.AsOf)
	}
	if first.Ownership != string(OwnershipMine) {
		t.Fatalf("Ownership = %q; want mine", first.Ownership)
	}
	if first.Urgency.Level != "high" {
		t.Fatalf("Urgency.Level = %q; want high (label p0 + keyword)", first.Urgency.Level)
	}
}

func TestInterpret_MalformedPRShow_Errors(t *testing.T) {
	facts := gather.Facts{PRShow: json.RawMessage(`{not valid json`)}
	if _, err := Interpret(facts, SystemClock{}, &config.Config{}); err == nil {
		t.Fatal("expected an error decoding a malformed (but non-empty) PRShow")
	}
}

func TestComputeDispositionsSkipsToolReplies(t *testing.T) {
	pr := prShow{
		Comments: []prComment{
			{ID: "teammate", Author: "example-teammate"},
			{ID: "tool", Author: "example-bot", ToolReply: true},
		},
	}
	want := []Disposition{{CommentID: "teammate", Verdict: DispositionOpen}}
	if got := computeDispositions(pr, nil); !reflect.DeepEqual(got, want) {
		t.Fatalf("computeDispositions = %+v; want %+v", got, want)
	}

	// A person's reply after the tool reply is open.
	pr.Comments = append(pr.Comments, prComment{ID: "person-after", Author: "example-teammate"})
	want = []Disposition{
		{CommentID: "person-after", Verdict: DispositionOpen},
		{CommentID: "teammate", Verdict: DispositionOpen},
	}
	if got := computeDispositions(pr, nil); !reflect.DeepEqual(got, want) {
		t.Fatalf("computeDispositions = %+v; want %+v", got, want)
	}
}

func TestComputeDispositionsBotFindingsCountToolRepliesSkipped(t *testing.T) {
	pr := prShow{
		Reviews: []prReview{
			{ID: "PRR_pub", State: "COMMENTED", Comments: []prComment{
				{ID: "pub-finding", Author: "example-bot", Body: "<!-- pg-fp:0123456789abcdef -->"},
			}},
			{ID: "PRR_pend", State: "PENDING", Comments: []prComment{
				{ID: "pend-finding", Author: "example-bot", Body: "<!-- pg-fp:fedcba9876543210 -->"},
				{ID: "pend-decision", Author: "example-bot", ToolReply: true},
			}},
		},
	}
	want := []Disposition{
		{CommentID: "pend-finding", Verdict: DispositionOpen},
		{CommentID: "pub-finding", Verdict: DispositionOpen},
	}
	if got := computeDispositions(pr, nil); !reflect.DeepEqual(got, want) {
		t.Fatalf("computeDispositions = %+v; want %+v", got, want)
	}
}
