package main

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"
)

var questionTexts = map[string]string{
	"title-file":   "Which store should hold the data?\n",
	"ask-file":     "Pick a store.",
	"context-file": "Why it matters, with `backticks` and $(subshell) and \"quotes\".",
}

func fileArgs(t *testing.T, extra ...string) []string {
	t.Helper()
	args := []string{"file", "--actor", "me", "--blocks", "x-1", "--kind", "question"}
	args = append(args, writeTexts(t, questionTexts)...)
	return append(args, extra...)
}

func blockedBead(b *fakeBD, priority int) {
	b.addIssue("x-1", "task", "in_progress", priority).Assignee = "me"
}

func TestFileRunsExactlyOneCreateWithTheBlocksEdgeAndTheBodyInAFile(t *testing.T) {
	b := newFakeBD(t)
	blockedBead(b, 3)
	b.issues["x-1"].Labels = []string{"agent-support", "p-label"}

	r := runCLI(t, b, "", fileArgs(t)...)

	if r.code != 0 {
		t.Fatalf("exit %d, stderr %q, stdout %q", r.code, r.stderr, r.stdout)
	}
	if want := "outcome=filed id=x-101 blocks=x-1 kind=question rung=escalated priority=3"; r.firstLine() != want {
		t.Fatalf("first line %q, want %q", r.firstLine(), want)
	}
	if len(b.creates) != 1 {
		t.Fatalf("%d bd create calls, want exactly 1", len(b.creates))
	}
	args := b.creates[0].args
	if v, _ := flagVal(args, "--deps"); v != "blocks:x-1" {
		t.Errorf("--deps = %q, want blocks:x-1", v)
	}
	if v, _ := flagVal(args, "--priority"); v != "3" {
		t.Errorf("--priority = %q, want the blocked bead's 3", v)
	}
	if v, _ := flagVal(args, "--labels"); v != "escalated" {
		t.Errorf("--labels = %q, want only the rung's label (nothing copied from the blocked bead)", v)
	}
	if v, _ := flagVal(args, "--metadata"); v != `{"kind":"question"}` {
		t.Errorf("--metadata = %q", v)
	}
	if !slices.Contains(args, "--silent") {
		t.Errorf("argv %v lacks --silent", args)
	}
	for _, a := range args {
		if strings.Contains(a, "backticks") || strings.Contains(a, "Pick a store") {
			t.Errorf("free text rode the command line: %q", a)
		}
	}
	if v, _ := flagVal(args, "--title"); v != "Which store should hold the data?" {
		t.Errorf("--title = %q", v)
	}
	body := b.creates[0].body
	if !strings.HasPrefix(body, "## Ask\n\nPick a store.\n") ||
		!strings.Contains(body, "`backticks` and $(subshell) and \"quotes\".") ||
		!strings.Contains(body, "Blocks x-1; this request stands alone.") {
		t.Errorf("body reached bd through the file as:\n%s", body)
	}
	if len(b.updates)+len(b.closes) != 0 {
		t.Errorf("file wrote more than the create: %v %v (file never releases)", b.updates, b.closes)
	}
	if strings.Contains(strings.ToLower(r.stdout), "release") {
		t.Errorf("file printed an instruction to release: %s", r.stdout)
	}
}

func TestFileReadsBackTheRequestAndTheBlockersAfterTheCreate(t *testing.T) {
	b := newFakeBD(t)
	blockedBead(b, 2)
	runCLI(t, b, "", fileArgs(t)...)
	var verbs []string
	for _, c := range b.calls {
		verbs = append(verbs, strings.Join(c.Args[:min(2, len(c.Args))], " "))
	}
	want := []string{"types --json", "show x-1", "create --type", "show x-101", "dep list"}
	if !slices.Equal(verbs, want) {
		t.Fatalf("bd calls %v, want %v", verbs, want)
	}
}

func TestFileRungHumanWritesHumanAndNotAttention(t *testing.T) {
	b := newFakeBD(t)
	blockedBead(b, 2)
	r := runCLI(t, b, "", fileArgs(t, "--rung", "human", "--label", "extra")...)
	if r.code != 0 {
		t.Fatalf("exit %d: %s %s", r.code, r.stdout, r.stderr)
	}
	labels, _ := flagVal(b.creates[0].args, "--labels")
	if labels != "human,extra" {
		t.Fatalf("--labels = %q, want human,extra (human alone, never attention)", labels)
	}
	if !strings.Contains(r.firstLine(), "rung=human") {
		t.Fatalf("first line %q", r.firstLine())
	}
}

func TestFileRungNoneWritesNoLabels(t *testing.T) {
	b := newFakeBD(t)
	blockedBead(b, 2)
	r := runCLI(t, b, "", fileArgs(t, "--rung", "none")...)
	if r.code != 0 {
		t.Fatalf("exit %d: %s %s", r.code, r.stdout, r.stderr)
	}
	if slices.Contains(b.creates[0].args, "--labels") {
		t.Fatalf("--rung none still passed --labels: %v", b.creates[0].args)
	}
}

func TestFileStoresMetaPairsUnchangedNextToKind(t *testing.T) {
	b := newFakeBD(t)
	blockedBead(b, 2)
	r := runCLI(t, b, "", fileArgs(t, "--meta", "filed_by=drain", "--meta", "note=a=b")...)
	if r.code != 0 {
		t.Fatalf("exit %d: %s %s", r.code, r.stdout, r.stderr)
	}
	var meta map[string]string
	m, _ := flagVal(b.creates[0].args, "--metadata")
	if err := json.Unmarshal([]byte(m), &meta); err != nil {
		t.Fatal(err)
	}
	if meta["kind"] != "question" || meta["filed_by"] != "drain" || meta["note"] != "a=b" || len(meta) != 3 {
		t.Fatalf("metadata %v", meta)
	}
}

func TestFileAcceptsRouterCodeStopMetadata(t *testing.T) {
	causes := []string{
		"budget-stop", "session-died", "session-timeout", "needs-input-stall",
		"unclaimed-end", "pool-eviction", "split-unsplittable", "split-failed",
	}
	for _, cause := range causes {
		t.Run(cause, func(t *testing.T) {
			b := newFakeBD(t)
			blockedBead(b, 2)
			r := runCLI(t, b, "", fileArgs(t,
				"--meta", "filed_by=pg-router-handler",
				"--meta", "stop_cause="+cause,
				"--meta", "stop_session=sess-ext-1")...)
			if r.code != 0 {
				t.Fatalf("exit %d: %s %s", r.code, r.stdout, r.stderr)
			}
			var meta map[string]string
			m, _ := flagVal(b.creates[0].args, "--metadata")
			if err := json.Unmarshal([]byte(m), &meta); err != nil {
				t.Fatal(err)
			}
			want := map[string]string{
				"kind":         "question",
				"filed_by":     "pg-router-handler",
				"stop_cause":   cause,
				"stop_session": "sess-ext-1",
			}
			if !maps.Equal(meta, want) {
				t.Fatalf("metadata %v, want %v", meta, want)
			}
		})
	}
}

func TestFileUsageErrorsMakeNoBdCall(t *testing.T) {
	cases := map[string][]string{
		"label human":                 {"--label", "human"},
		"label escalated":             {"--label", "escalated"},
		"label attention alone":       {"--label", "attention"},
		"label attention other filer": {"--label", "attention", "--meta", "filed_by=drain"},
		"meta kind":                   {"--meta", "kind=action"},
		"meta resolution":             {"--meta", "resolution=done"},
		"meta responder":              {"--meta", "responder=agent"},
		"meta repeated key":           {"--meta", "a=1", "--meta", "a=2"},
		"meta without equals":         {"--meta", "oops"},
		"unknown flag":                {"--nonsense"},
		"rung outside the vocabulary": {"--rung", "loud"},
		"part of another kind":        {"--steps-file", "/dev/null"},
		"stop id that is free text":   {"--stop-filed", "two words"},
		"missing title file on disk":  {"--title-file", "/nonexistent/title"},
		"second stdin":                {"--title-file", "-", "--ask-file", "-"},
	}
	for name, extra := range cases {
		t.Run(name, func(t *testing.T) {
			b := newFakeBD(t)
			blockedBead(b, 2)
			r := runCLI(t, b, "stdin text", fileArgs(t, extra...)...)
			if r.code != 2 || !strings.HasPrefix(r.firstLine(), "outcome=usage") {
				t.Fatalf("exit %d first line %q, want outcome=usage and exit 2", r.code, r.firstLine())
			}
			if len(b.calls) != 0 {
				t.Fatalf("a usage error made %d bd calls", len(b.calls))
			}
		})
	}
}

func TestFileAttentionLabelIsAcceptedOnlyForAConversion(t *testing.T) {
	b := newFakeBD(t)
	blockedBead(b, 2)
	r := runCLI(t, b, "", fileArgs(t, "--label", "attention", "--meta", "filed_by=conversion")...)
	if r.code != 0 {
		t.Fatalf("exit %d: %s %s", r.code, r.stdout, r.stderr)
	}
	if labels, _ := flagVal(b.creates[0].args, "--labels"); labels != "escalated,attention" {
		t.Fatalf("--labels = %q", labels)
	}
}

func TestFileMissingRequiredFlagOrPartIsUsage(t *testing.T) {
	full := map[string]string{
		"--blocks": "x-1", "--kind": "action", "--actor": "me",
	}
	partsAction := map[string]string{
		"title-file": "T", "ask-file": "A", "context-file": "C",
		"steps-file": "S", "where-file": "W", "success-file": "OK", "report-file": "R",
	}
	for _, drop := range []string{"--blocks", "--kind", "--actor"} {
		t.Run("drops "+drop, func(t *testing.T) {
			b := newFakeBD(t)
			blockedBead(b, 2)
			args := []string{"file"}
			for k, v := range full {
				if k != drop {
					args = append(args, k, v)
				}
			}
			args = append(args, writeTexts(t, partsAction)...)
			if r := runCLI(t, b, "", args...); r.code != 2 || len(b.calls) != 0 {
				t.Fatalf("exit %d, %d bd calls, line %q", r.code, len(b.calls), r.firstLine())
			}
		})
	}
	for part := range partsAction {
		t.Run("drops "+part, func(t *testing.T) {
			b := newFakeBD(t)
			blockedBead(b, 2)
			texts := map[string]string{}
			for k, v := range partsAction {
				if k != part {
					texts[k] = v
				}
			}
			args := []string{"file", "--blocks", "x-1", "--kind", "action", "--actor", "me"}
			args = append(args, writeTexts(t, texts)...)
			r := runCLI(t, b, "", args...)
			if r.code != 2 || len(b.calls) != 0 || !strings.Contains(r.firstLine(), part) {
				t.Fatalf("exit %d, %d bd calls, line %q; want usage naming %s", r.code, len(b.calls), r.firstLine(), part)
			}
		})
	}
	t.Run("an empty required file", func(t *testing.T) {
		b := newFakeBD(t)
		blockedBead(b, 2)
		texts := map[string]string{"title-file": "T", "ask-file": " \n", "context-file": "C"}
		args := []string{"file", "--blocks", "x-1", "--kind", "question", "--actor", "me"}
		args = append(args, writeTexts(t, texts)...)
		if r := runCLI(t, b, "", args...); r.code != 2 || len(b.calls) != 0 {
			t.Fatalf("exit %d, %d bd calls", r.code, len(b.calls))
		}
	})
}

func TestFileReadsOneTextFromStdin(t *testing.T) {
	b := newFakeBD(t)
	blockedBead(b, 2)
	texts := map[string]string{"title-file": "T", "context-file": "C"}
	args := []string{"file", "--blocks", "x-1", "--kind", "question", "--actor", "me", "--ask-file", "-"}
	args = append(args, writeTexts(t, texts)...)
	r := runCLI(t, b, "asked on stdin", args...)
	if r.code != 0 || !strings.Contains(b.creates[0].body, "asked on stdin") {
		t.Fatalf("exit %d body %q", r.code, b.creates[0].body)
	}
}

func TestFileUnregisteredTypePrintsTheRunbookAndCreatesNothing(t *testing.T) {
	b := newFakeBD(t)
	b.registered = false
	blockedBead(b, 2)
	r := runCLI(t, b, "", fileArgs(t)...)
	if r.code != 6 {
		t.Fatalf("exit %d, want 6", r.code)
	}
	if want := "outcome=unregistered runbook=docs/runbooks/beads-custom-issue-types.md"; r.firstLine() != want {
		t.Fatalf("first line %q, want %q", r.firstLine(), want)
	}
	if len(b.calls) != 1 || b.calls[0].Args[0] != "types" || len(b.creates) != 0 {
		t.Fatalf("calls after the registration check: %d, creates %d", len(b.calls), len(b.creates))
	}
}

func TestFileOfAnUnknownBeadIsNotFoundAndEveryCallCarriesDashC(t *testing.T) {
	b := newFakeBD(t)
	r := runCLI(t, b, "", fileArgs(t, "--bd-dir", "/trackers/one")...)
	if r.code != 4 || !strings.HasPrefix(r.firstLine(), "outcome=not-found") {
		t.Fatalf("exit %d line %q, want exit 4 outcome=not-found", r.code, r.firstLine())
	}
	if len(b.creates)+len(b.updates)+len(b.closes) != 0 {
		t.Fatal("a write was made for a bead the tracker does not hold")
	}
	for _, c := range b.calls {
		if len(c.Args) < 2 || c.Args[0] != "-C" || c.Args[1] != "/trackers/one" {
			t.Errorf("call without -C /trackers/one: %v", c.Args)
		}
	}
}

func TestFileFailedCreateWithdrawsBothStopFiledRequestsAndReportsThem(t *testing.T) {
	b := newFakeBD(t)
	blockedBead(b, 2)
	b.addIssue("r-1", "support-request", "open", 2)
	b.addIssue("r-2", "support-request", "open", 2)
	b.blockers["x-1"] = []string{"r-1", "r-2"}
	b.failCreate = true

	r := runCLI(t, b, "", fileArgs(t, "--stop-filed", "r-1", "--stop-filed", "r-2")...)

	if r.code != 3 {
		t.Fatalf("exit %d, want 3", r.code)
	}
	if want := "outcome=failed stage=create withdrawn=r-1,r-2 unlinked= kept= stranded="; r.firstLine() != want {
		t.Fatalf("first line %q, want %q", r.firstLine(), want)
	}
	for _, id := range []string{"r-1", "r-2"} {
		i := b.issues[id]
		if i.Status != "closed" || i.Metadata["resolution"] != "withdrawn" || i.Metadata["responder"] != "agent" {
			t.Errorf("%s not closed as withdrawn by agent: %+v", id, i)
		}
	}
}

func TestFileFailedCreateLeavesAlreadyClosedStopFiledAloneAndListsItKept(t *testing.T) {
	b := newFakeBD(t)
	blockedBead(b, 2)
	b.addIssue("r-1", "support-request", "open", 2)
	done := b.addIssue("r-2", "support-request", "closed", 2)
	done.Metadata["resolution"], done.Metadata["responder"], done.CloseReason = "answered", "operator", "the response"
	b.failCreate = true

	r := runCLI(t, b, "", fileArgs(t, "--stop-filed", "r-1", "--stop-filed", "r-2")...)

	if want := "outcome=failed stage=create withdrawn=r-1 unlinked= kept=r-2 stranded="; r.firstLine() != want {
		t.Fatalf("first line %q, want %q", r.firstLine(), want)
	}
	if slices.Contains(b.closes, "r-2") || done.Metadata["resolution"] != "answered" || done.CloseReason != "the response" {
		t.Fatalf("a closed request was rewritten: %+v closes %v", done, b.closes)
	}
}

func TestFileRollbackCloseThatFailsIsStranded(t *testing.T) {
	b := newFakeBD(t)
	blockedBead(b, 2)
	b.addIssue("r-1", "support-request", "open", 2)
	b.failCreate = true
	b.failClose["r-1"] = true
	r := runCLI(t, b, "", fileArgs(t, "--stop-filed", "r-1")...)
	if want := "outcome=failed stage=create withdrawn= unlinked= kept= stranded=r-1"; r.firstLine() != want || r.code != 3 {
		t.Fatalf("exit %d first line %q, want %q", r.code, r.firstLine(), want)
	}
}

func TestFileFailedCreateRemovesTheEdgeToEachStopLinkedRequest(t *testing.T) {
	b := newFakeBD(t)
	blockedBead(b, 2)
	b.addIssue("r-1", "support-request", "open", 2)
	b.blockers["x-1"] = []string{"r-1"}
	b.failCreate = true
	r := runCLI(t, b, "", fileArgs(t, "--stop-linked", "r-1")...)
	if want := "outcome=failed stage=create withdrawn= unlinked=r-1 kept= stranded="; r.firstLine() != want {
		t.Fatalf("first line %q, want %q", r.firstLine(), want)
	}
	if len(b.blockers["x-1"]) != 0 {
		t.Fatalf("edge still present: %v", b.blockers["x-1"])
	}
	if b.issues["r-1"].Status != "open" {
		t.Fatal("a stop-linked request was closed; only its edge goes")
	}
}

func TestFileReadBackMismatchRollsTheNewRequestBackAndExitsFour(t *testing.T) {
	cases := map[string]func(*fakeBD){
		"a label that was not asked for": func(b *fakeBD) { b.extraLabel = "attention" },
		"no blocks edge":                 func(b *fakeBD) { b.skipEdge = true },
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			b := newFakeBD(t)
			blockedBead(b, 2)
			b.addIssue("r-1", "support-request", "open", 2)
			setup(b)
			r := runCLI(t, b, "", fileArgs(t, "--stop-filed", "r-1")...)
			if r.code != 4 {
				t.Fatalf("exit %d, want 4", r.code)
			}
			if want := "outcome=mismatch stage=readback withdrawn=r-1,x-101 unlinked= kept= stranded="; r.firstLine() != want {
				t.Fatalf("first line %q, want %q", r.firstLine(), want)
			}
			if b.issues["x-101"].Status != "closed" {
				t.Fatal("the new request was left open")
			}
		})
	}
}

func TestFileJSONPrintsOneParsableObjectAfterABlankLine(t *testing.T) {
	for _, envelope := range []bool{false, true} {
		b := newFakeBD(t)
		b.envelope = envelope
		blockedBead(b, 2)
		r := runCLI(t, b, "", fileArgs(t, "--json")...)
		if r.code != 0 {
			t.Fatalf("exit %d: %s %s", r.code, r.stdout, r.stderr)
		}
		first, rest, _ := strings.Cut(r.stdout, "\n")
		if !strings.HasPrefix(first, "outcome=filed") || !strings.HasPrefix(rest, "\n") {
			t.Fatalf("stdout %q: want the line, one blank line, then the object", r.stdout)
		}
		var obj map[string]any
		if err := json.Unmarshal([]byte(rest), &obj); err != nil {
			t.Fatalf("object does not parse: %v: %q", err, rest)
		}
		if obj["outcome"] != "filed" || obj["priority"] != float64(2) || obj["id"] != "x-101" {
			t.Fatalf("object %v", obj)
		}
	}
}

func TestFailureLineIsPrintedBeforeTheNonZeroExitUnderJSON(t *testing.T) {
	b := newFakeBD(t)
	blockedBead(b, 2)
	b.failCreate = true
	r := runCLI(t, b, "", fileArgs(t, "--json")...)
	var obj struct {
		Outcome   string   `json:"outcome"`
		Withdrawn []string `json:"withdrawn"`
		Kept      []string `json:"kept"`
	}
	_, rest, _ := strings.Cut(r.stdout, "\n\n")
	if err := json.Unmarshal([]byte(rest), &obj); err != nil || r.code != 3 || obj.Outcome != "failed" ||
		obj.Withdrawn == nil || obj.Kept == nil {
		t.Fatalf("exit %d stdout %q err %v obj %+v", r.code, r.stdout, err, obj)
	}
}

func TestUnknownVerbAndBareCommandAreUsage(t *testing.T) {
	for _, args := range [][]string{{}, {"frobnicate"}, {"file", "extra"}} {
		b := newFakeBD(t)
		r := runCLI(t, b, "", args...)
		if r.code != 2 || !strings.HasPrefix(r.firstLine(), "outcome=usage") || len(b.calls) != 0 {
			t.Errorf("%v: exit %d line %q", args, r.code, r.firstLine())
		}
	}
}
