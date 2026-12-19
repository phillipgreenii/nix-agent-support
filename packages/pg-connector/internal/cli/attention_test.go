package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/internal/registry"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/schema"
)

// writeAttentionConfigFor writes a top-level attention.sources registry
// listing backends (in order) and points $PG_PR_CONFIG at it.
// attention.sources is always list-valued and independent of
// connector.<type> (registry.go), mirroring writeCiConfigFor's own
// convention for connector.ci.
func writeAttentionConfigFor(t *testing.T, backends ...string) {
	t.Helper()
	dir := t.TempDir()
	cfg := dir + "/config.yaml"
	var sb strings.Builder
	sb.WriteString("attention:\n  sources:\n")
	for _, b := range backends {
		sb.WriteString("    - " + b + "\n")
	}
	if err := os.WriteFile(cfg, []byte(sb.String()), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	t.Setenv("PG_PR_CONFIG", cfg)
}

// --- mergeAttentionItems: pure algorithm tests, fixed inputs, exact
// output order/via/truncated/total_before_cap asserted per this packet's
// own Validation section. ---

func TestMergeAttentionItems_NoOverlap(t *testing.T) {
	perSource := map[string][]schema.AttentionItem{
		"backend-a": {{Type: "pr", ID: "1", Summary: "needs review", Severity: schema.SeverityHigh}},
		"backend-b": {{Type: "issue", ID: "2", Summary: "stale", Severity: schema.SeverityLow}},
	}
	got := mergeAttentionItems(perSource, []string{"backend-a", "backend-b"})
	if len(got) != 2 {
		t.Fatalf("len(got) = %d, want 2: %+v", len(got), got)
	}
	// severityRank descending: high (backend-a's item) before low
	// (backend-b's item) — no dedup since {type,id} differ.
	if got[0].Type != "pr" || got[0].ID != "1" || len(got[0].Via) != 1 || got[0].Via[0] != "backend-a" {
		t.Fatalf("got[0] = %+v", got[0])
	}
	if got[1].Type != "issue" || got[1].ID != "2" || len(got[1].Via) != 1 || got[1].Via[0] != "backend-b" {
		t.Fatalf("got[1] = %+v", got[1])
	}
}

func TestMergeAttentionItems_DedupSeverityTieBrokenByConfigOrder(t *testing.T) {
	// Both sources report the same {type,id} at the same severity
	// (medium) — the design's own dedup rule says a tie at the same
	// severity is broken by attention.sources config order (earliest
	// wins), so backend-a's own summary must win even though it is
	// registered/queried second in this map's iteration (map order is
	// irrelevant; sourceOrder is what governs).
	perSource := map[string][]schema.AttentionItem{
		"backend-b": {{Type: "pr", ID: "1", Summary: "from b", Severity: schema.SeverityMedium}},
		"backend-a": {{Type: "pr", ID: "1", Summary: "from a", Severity: schema.SeverityMedium}},
	}
	got := mergeAttentionItems(perSource, []string{"backend-a", "backend-b"})
	if len(got) != 1 {
		t.Fatalf("len(got) = %d, want 1 (deduped): %+v", len(got), got)
	}
	item := got[0]
	if item.Summary != "from a" {
		t.Fatalf("Summary = %q, want %q (earliest-configured source wins the tie)", item.Summary, "from a")
	}
	if len(item.Via) != 2 || item.Via[0] != "backend-a" || item.Via[1] != "backend-b" {
		t.Fatalf("Via = %v, want [backend-a backend-b] (config order)", item.Via)
	}
}

func TestMergeAttentionItems_ViaLengthTiebreak(t *testing.T) {
	// item-1 is reported by two sources (backend-a, backend-b) at low
	// severity; item-2 is reported by one source (backend-c) at the SAME
	// (low) severity. Both are the same severityRank, so via.length
	// descending must place the two-source item first.
	perSource := map[string][]schema.AttentionItem{
		"backend-a": {{Type: "pr", ID: "1", Summary: "s1", Severity: schema.SeverityLow}},
		"backend-b": {{Type: "pr", ID: "1", Summary: "s1", Severity: schema.SeverityLow}},
		"backend-c": {{Type: "pr", ID: "2", Summary: "s2", Severity: schema.SeverityLow}},
	}
	got := mergeAttentionItems(perSource, []string{"backend-a", "backend-b", "backend-c"})
	if len(got) != 2 {
		t.Fatalf("len(got) = %d, want 2: %+v", len(got), got)
	}
	if got[0].ID != "1" || len(got[0].Via) != 2 {
		t.Fatalf("got[0] = %+v, want the two-source item first (via.length tiebreak)", got[0])
	}
	if got[1].ID != "2" || len(got[1].Via) != 1 {
		t.Fatalf("got[1] = %+v, want the one-source item second", got[1])
	}
}

func TestMergeAttentionItems_MissingSeveritySortsAsMediumButNotReportedAsMedium(t *testing.T) {
	// backend-a's item has no severity opinion at all (omitted). It must
	// sort as if medium (ahead of an explicit "low" item, behind an
	// explicit "high" one) but its own Severity field must stay empty on
	// the wire — never rewritten to "medium".
	perSource := map[string][]schema.AttentionItem{
		"backend-a": {{Type: "pr", ID: "1", Summary: "no opinion"}}, // Severity omitted.
		"backend-b": {{Type: "pr", ID: "2", Summary: "low", Severity: schema.SeverityLow}},
		"backend-c": {{Type: "pr", ID: "3", Summary: "high", Severity: schema.SeverityHigh}},
	}
	got := mergeAttentionItems(perSource, []string{"backend-a", "backend-b", "backend-c"})
	if len(got) != 3 {
		t.Fatalf("len(got) = %d, want 3: %+v", len(got), got)
	}
	if got[0].ID != "3" {
		t.Fatalf("got[0].ID = %q, want %q (high ranks first)", got[0].ID, "3")
	}
	if got[1].ID != "1" {
		t.Fatalf("got[1].ID = %q, want %q (missing severity ranks as medium, ahead of low)", got[1].ID, "1")
	}
	if got[1].Severity != "" {
		t.Fatalf("got[1].Severity = %q, want empty — missing severity must never be reported as medium", got[1].Severity)
	}
	if got[2].ID != "2" {
		t.Fatalf("got[2].ID = %q, want %q (low ranks last)", got[2].ID, "2")
	}
}

func TestMergeAttentionItems_PreservesEachSourcesOwnItemOrderOnFullTie(t *testing.T) {
	// Two items from the SAME source, same severity, no dedup overlap —
	// tied on every real sort key (severity, via.length==1, config
	// order==same source), so the final tiebreak is that source's own
	// original item order: item-2 (reported first by backend-a) must
	// stay before item-1 (reported second).
	perSource := map[string][]schema.AttentionItem{
		"backend-a": {
			{Type: "pr", ID: "2", Summary: "second-listed but first in source order", Severity: schema.SeverityLow},
			{Type: "pr", ID: "1", Summary: "first-listed but second in source order", Severity: schema.SeverityLow},
		},
	}
	got := mergeAttentionItems(perSource, []string{"backend-a"})
	if len(got) != 2 {
		t.Fatalf("len(got) = %d, want 2: %+v", len(got), got)
	}
	if got[0].ID != "2" || got[1].ID != "1" {
		t.Fatalf("order = [%s %s], want [2 1] (each source's own item order preserved)", got[0].ID, got[1].ID)
	}
}

// --- fanOutAttentionList: sources[] reporting, mirroring
// TestFanOutAuthStatus_*'s own fixture style. ---

func TestFanOutAttentionList_Succeeded(t *testing.T) {
	writeFakeBackend(t, "backend-ok", `{"protocolVersion":1,"schemaVersion":1,"result":[{"type":"pr","id":"1","summary":"s"}]}`)
	perSource, out := fanOutAttentionList(context.Background(), nil, []string{"backend-ok"}, io.Discard)
	if len(out.Sources) != 1 || out.Sources[0].Status != SourceSucceeded || out.Sources[0].Count != 1 {
		t.Fatalf("sources = %+v", out.Sources)
	}
	if len(perSource["backend-ok"]) != 1 {
		t.Fatalf("perSource[backend-ok] = %+v, want 1 raw item", perSource["backend-ok"])
	}
}

func TestFanOutAttentionList_Degraded(t *testing.T) {
	writeFakeBackend(t, "backend-broken", `{"protocolVersion":1,"error":{"code":"unavailable","message":"boom"}}`)
	_, out := fanOutAttentionList(context.Background(), nil, []string{"backend-broken"}, io.Discard)
	if len(out.Sources) != 1 || out.Sources[0].Status != SourceDegraded {
		t.Fatalf("sources = %+v", out.Sources)
	}
}

func TestFanOutAttentionList_DisabledNotApplicable(t *testing.T) {
	writeFakeBackend(t, "backend-noattention", `{"protocolVersion":1,"error":{"code":"unknown_op","message":"unknown op \"list_attention\""}}`)
	_, out := fanOutAttentionList(context.Background(), nil, []string{"backend-noattention"}, io.Discard)
	if len(out.Sources) != 1 {
		t.Fatalf("sources = %+v", out.Sources)
	}
	got := out.Sources[0]
	if got.Status != SourceDisabled || got.Reason != "not applicable" {
		t.Fatalf("source = %+v, want disabled/not applicable", got)
	}
}

// TestFanOutAttentionList_AttachesBackendConfig proves fanOutAttentionList
// (bead pg2-7wqkr) actually attaches a backend's own registered
// backends.<name> config block to the outgoing list_attention request --
// unlike fanOutSearch's own still-nil config, list_attention now needs
// this so a deadline-based backend's configured attention_threshold/
// attention_exclude (home/programs/pg-connector's attention.perBackend
// option) actually reaches it. The fake backend below only answers
// successfully when its own stdin request carries the expected
// attention_threshold value, mirroring writeOpAwareFakeBackend's
// grep-the-request style rather than writeEchoFakeBackend's verbatim
// echo (whose reply shape — the whole request object — cannot itself
// decode as []schema.AttentionItem).
func TestFanOutAttentionList_AttachesBackendConfig(t *testing.T) {
	registerFake(t, "backend-config-aware", func(req string) string {
		if strings.Contains(req, "attention_threshold") && strings.Contains(req, "72h") {
			return `{"protocolVersion":1,"schemaVersion":1,"result":[{"type":"pr","id":"1","summary":"s"}]}` + "\n"
		}
		return `{"protocolVersion":1,"error":{"code":"unavailable","message":"config missing"}}` + "\n"
	})

	reg, err := registry.Parse([]byte(
		"attention:\n  sources:\n    - backend-config-aware\n"+
			"backends:\n  backend-config-aware:\n    attention_threshold: \"72h\"\n",
	), "test.yaml")
	if err != nil {
		t.Fatalf("parseRegistry: %v", err)
	}
	perSource, out := fanOutAttentionList(context.Background(), reg, []string{"backend-config-aware"}, io.Discard)
	if len(out.Sources) != 1 || out.Sources[0].Status != SourceSucceeded {
		t.Fatalf("sources = %+v, want succeeded (backend must have received attention_threshold=72h in its config)", out.Sources)
	}
	if len(perSource["backend-config-aware"]) != 1 {
		t.Fatalf("perSource = %+v, want 1 item", perSource["backend-config-aware"])
	}
}

// TestMergeAttentionItems_GroupPassesThroughUnread pins INV-ATTN-GROUP-1's
// umbrella half: the merge layer never defaults or synthesizes group. An item
// keeps its source's group (or none), and a dedup group carries the winning
// contributor's own group — the one the most-severe source reported, never a
// loser's and never a combination.
func TestMergeAttentionItems_GroupPassesThroughUnread(t *testing.T) {
	perSource := map[string][]schema.AttentionItem{
		"backend-a": {
			{Type: "alert", ID: "x", Summary: "no group", Severity: schema.SeverityMedium},
			{Type: "pr", ID: "o/r#1", Summary: "from a", Severity: schema.SeverityLow, Group: &schema.AttentionGroup{Key: "issue:LOSER-1", Label: "loser"}},
			{Type: "pr", ID: "o/r#2", Summary: "group only on loser", Severity: schema.SeverityHigh},
		},
		"backend-b": {
			{Type: "pr", ID: "o/r#1", Summary: "from b", Severity: schema.SeverityHigh, Group: &schema.AttentionGroup{Key: "issue:WIN-1", Label: "winner"}},
			{Type: "pr", ID: "o/r#2", Summary: "lower severity, has group", Severity: schema.SeverityLow, Group: &schema.AttentionGroup{Key: "issue:ONLY-LOSER", Label: "only loser has one"}},
		},
	}
	got := mergeAttentionItems(perSource, []string{"backend-a", "backend-b"})
	if len(got) != 3 {
		t.Fatalf("len(got) = %d, want 3: %+v", len(got), got)
	}
	byID := map[string]MergedAttentionItem{}
	for _, it := range got {
		byID[it.ID] = it
	}
	if byID["x"].Group != nil {
		t.Fatalf("item with no source group gained %+v; the umbrella MUST NOT default group", byID["x"].Group)
	}
	if g := byID["o/r#1"].Group; g == nil || g.Key != "issue:WIN-1" || g.Label != "winner" {
		t.Fatalf("deduped group = %+v, want the winning (most severe) contributor's own group", g)
	}
	if g := byID["o/r#2"].Group; g != nil {
		t.Fatalf("deduped group = %+v, want nil: the winner reported none and a loser's group MUST NOT be borrowed", g)
	}
	raw, err := json.Marshal(byID["x"])
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(raw), `"group"`) {
		t.Fatalf("item with no group must omit the key, got %s", raw)
	}
	raw, err = json.Marshal(byID["o/r#1"])
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(raw), `"group":{"key":"issue:WIN-1","label":"winner"}`) {
		t.Fatalf("merged item dropped its group on the wire: %s", raw)
	}
}

// TestHumanizeAttentionList_IgnoresGroup: humanizeAttentionList is unaffected
// by the version-3 group (the human line is unchanged and renders no group).
func TestHumanizeAttentionList_IgnoresGroup(t *testing.T) {
	items := []MergedAttentionItem{{
		AttentionItem: schema.AttentionItem{Type: "pr", ID: "o/r#1", Summary: "needs review", Severity: schema.SeverityHigh, Group: &schema.AttentionGroup{Key: "issue:ABC-1", Label: "ABC-1"}},
		Via:           []string{"backend-a"},
	}}
	got := humanizeAttentionList(AttentionOutcome{Items: items})
	if !strings.Contains(got, "[high] pr/o/r#1: needs review (via backend-a)") {
		t.Fatalf("humanize output changed: %s", got)
	}
	if strings.Contains(got, "ABC-1") || strings.Contains(got, "group") {
		t.Fatalf("humanize output MUST NOT render group (it is machine-readable only): %s", got)
	}
}

// TestMergeAttentionItems_URLPassesThroughUnread pins INV-ATTN-URL-1's
// umbrella half: the merge layer never defaults or synthesizes url. An item
// keeps its source's url (or none), and a dedup group carries the winning
// contributor's own item, url included.
func TestMergeAttentionItems_URLPassesThroughUnread(t *testing.T) {
	perSource := map[string][]schema.AttentionItem{
		"backend-a": {
			{Type: "alert", ID: "x", Summary: "no page", Severity: schema.SeverityMedium},
			{Type: "pr", ID: "o/r#1", Summary: "from a", Severity: schema.SeverityLow, URL: "https://example.invalid/a"},
		},
		"backend-b": {{Type: "pr", ID: "o/r#1", Summary: "from b", Severity: schema.SeverityHigh, URL: "https://example.invalid/b"}},
	}
	got := mergeAttentionItems(perSource, []string{"backend-a", "backend-b"})
	if len(got) != 2 {
		t.Fatalf("len(got) = %d, want 2: %+v", len(got), got)
	}
	byID := map[string]MergedAttentionItem{}
	for _, it := range got {
		byID[it.ID] = it
	}
	if byID["x"].URL != "" {
		t.Fatalf("item with no source url gained %q; the umbrella MUST NOT default url", byID["x"].URL)
	}
	if byID["o/r#1"].URL != "https://example.invalid/b" {
		t.Fatalf("deduped url = %q, want the winning (most severe) contributor's url", byID["o/r#1"].URL)
	}
	raw, err := json.Marshal(byID["x"])
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(raw), `"url"`) {
		t.Fatalf("item with no url must omit the key, got %s", raw)
	}
}

// --- CLI-level: "attention list" end-to-end, mirroring pr_test.go's
// executePr helper. ---

func TestRun_AttentionList_MergesAndReportsSources(t *testing.T) {
	writeFakeBackend(t, "backend-a", `{"protocolVersion":1,"schemaVersion":1,"result":[{"type":"pr","id":"1","summary":"needs review","severity":"high"}]}`)
	writeFakeBackend(t, "backend-b", `{"protocolVersion":1,"error":{"code":"unknown_op","message":"unknown op \"list_attention\""}}`)
	writeAttentionConfigFor(t, "backend-a", "backend-b")

	stdout, _, code := executePr(t, []string{"attention", "list"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0, stdout=%s", code, stdout)
	}
	if !strings.Contains(stdout, `"id":"1"`) {
		t.Fatalf("stdout missing merged item: %s", stdout)
	}
	if !strings.Contains(stdout, `"source":"backend-b"`) || !strings.Contains(stdout, `"status":"disabled"`) {
		t.Fatalf("stdout missing disabled sources[] row for backend-b: %s", stdout)
	}
}

func TestRun_AttentionList_PassesURLThrough(t *testing.T) {
	writeFakeBackend(t, "backend-a", `{"protocolVersion":1,"schemaVersion":2,"result":[{"type":"pr","id":"1","summary":"a","severity":"high","url":"https://example.invalid/pull/1"},{"type":"alert","id":"2","summary":"b","severity":"low"}]}`)
	writeAttentionConfigFor(t, "backend-a")

	stdout, _, code := executePr(t, []string{"attention", "list"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0, stdout=%s", code, stdout)
	}
	if !strings.Contains(stdout, `"url":"https://example.invalid/pull/1"`) {
		t.Fatalf("stdout dropped the item's url: %s", stdout)
	}
	if strings.Count(stdout, `"url"`) != 1 {
		t.Fatalf("exactly one item has a url, stdout=%s", stdout)
	}
}

// TestRun_AttentionList_PassesGroupThrough drives the whole verb (fan-out,
// merge, JSON output): a version-3 backend's group survives unread on the item
// that has one, and an item with none emits no group key (INV-ATTN-GROUP-1).
func TestRun_AttentionList_PassesGroupThrough(t *testing.T) {
	writeFakeBackend(t, "backend-a", `{"protocolVersion":1,"schemaVersion":3,"result":[{"type":"pr","id":"1","summary":"a","severity":"high","group":{"key":"issue:ABC-1","label":"ABC-1: fix"}},{"type":"alert","id":"2","summary":"b","severity":"low"}]}`)
	writeAttentionConfigFor(t, "backend-a")

	stdout, _, code := executePr(t, []string{"attention", "list"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0, stdout=%s", code, stdout)
	}
	if !strings.Contains(stdout, `"group":{"key":"issue:ABC-1","label":"ABC-1: fix"}`) {
		t.Fatalf("stdout dropped the item's group: %s", stdout)
	}
	if strings.Count(stdout, `"group"`) != 1 {
		t.Fatalf("exactly one item has a group, stdout=%s", stdout)
	}
}

func TestRun_AttentionList_Cap_TruncatesAndMarksManifest(t *testing.T) {
	writeFakeBackend(t, "backend-a", `{"protocolVersion":1,"schemaVersion":1,"result":[{"type":"pr","id":"1","summary":"a","severity":"high"},{"type":"pr","id":"2","summary":"b","severity":"low"}]}`)
	writeAttentionConfigFor(t, "backend-a")

	stdout, _, code := executePr(t, []string{"attention", "list", "--cap", "1"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0, stdout=%s", code, stdout)
	}
	if !strings.Contains(stdout, `"truncated":true`) {
		t.Fatalf("stdout missing truncated:true: %s", stdout)
	}
	if !strings.Contains(stdout, `"total_before_cap":2`) {
		t.Fatalf("stdout missing total_before_cap:2 (the merged count, not the cap value): %s", stdout)
	}
	if strings.Contains(stdout, `"id":"2"`) {
		t.Fatalf("stdout still contains the capped-away item: %s", stdout)
	}
}

func TestRun_AttentionList_NoCap_NoTruncationMarker(t *testing.T) {
	writeFakeBackend(t, "backend-a", `{"protocolVersion":1,"schemaVersion":1,"result":[{"type":"pr","id":"1","summary":"a","severity":"high"}]}`)
	writeAttentionConfigFor(t, "backend-a")

	stdout, _, code := executePr(t, []string{"attention", "list"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0, stdout=%s", code, stdout)
	}
	if strings.Contains(stdout, "truncated") || strings.Contains(stdout, "total_before_cap") {
		t.Fatalf("stdout carries a truncation marker with no --cap passed: %s", stdout)
	}
}

func TestMergedAttentionItem_RoundTripKeepsViaAndActions(t *testing.T) {
	in := MergedAttentionItem{
		AttentionItem: schema.AttentionItem{Type: "alert", ID: "1", Summary: "s", MatchKey: "k"},
		Via:           []string{"a", "b"},
		Actions:       []schema.AttentionActionOffer{{ID: "x", Label: "L", Agent: schema.AttentionAgentAllowed}},
	}
	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out MergedAttentionItem
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Via) != 2 || len(out.Actions) != 1 || out.Actions[0].ID != "x" || out.MatchKey != "k" {
		t.Fatalf("round trip lost fields: %s -> %+v", raw, out)
	}
}

func TestFanOutAttentionList_TolerantDecode(t *testing.T) {
	writeFakeBackend(t, "backend-tolerant", `{"protocolVersion":1,"schemaVersion":4,"result":[{"type":"pr","id":"1","summary":"a","match_key":9,"action_ids":["x",3]},{"type":"pr","id":"2","summary":"b","action_ids":"nope"}]}`)
	var diag bytes.Buffer
	perSource, out := fanOutAttentionList(context.Background(), nil, []string{"backend-tolerant"}, &diag)
	if len(out.Sources) != 1 || out.Sources[0].Status != SourceSucceeded || out.Sources[0].Count != 2 {
		t.Fatalf("sources = %+v", out.Sources)
	}
	if got := perSource["backend-tolerant"]; len(got) != 2 || got[0].MatchKey != "" || len(got[0].ActionIDs) != 1 {
		t.Fatalf("items = %+v", got)
	}
	if n := strings.Count(strings.TrimRight(diag.String(), "\n"), "\n") + 1; n != 1 || !strings.Contains(diag.String(), "backend-tolerant") {
		t.Fatalf("want exactly one diagnostic line naming the source, got %q", diag.String())
	}
}

func TestFanOutAttentionList_OtherDecodeErrorStillDegrades(t *testing.T) {
	writeFakeBackend(t, "backend-badtype", `{"protocolVersion":1,"schemaVersion":4,"result":[{"type":5,"id":"1","summary":"a"}]}`)
	_, out := fanOutAttentionList(context.Background(), nil, []string{"backend-badtype"}, io.Discard)
	if len(out.Sources) != 1 || out.Sources[0].Status != SourceDegraded {
		t.Fatalf("sources = %+v", out.Sources)
	}
}
