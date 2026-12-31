//go:build integration

package realbd

import (
	"strings"
	"testing"
	"time"
)

// The command lines rule SR-14 of the beads-lifecycle skill's
// support-requests reference prints, with the same placeholders. The test runs
// each one against the real bd, so the rule can only print a form that works.
const (
	recordLine = `bd create --type decision --title "Ruling: <what>" --body-file <body-file> --labels ruling --status closed --deps discovered-from:<work-bead> --silent`
	rulingList = `bd list --type decision --label ruling --status closed --created-after <YYYY-MM-DD>`
	answerList = `bd list --type support-request --status closed --closed-after <YYYY-MM-DD> --metadata-field responder=<agent|triager>`
)

// srLine fills the placeholders of an SR-14 line and splits it into the
// arguments after the leading bd (a double-quoted title stays one argument).
func srLine(t *testing.T, line string, repl map[string]string) []string {
	t.Helper()
	for k, v := range repl {
		line = strings.ReplaceAll(line, k, v)
	}
	rest, ok := strings.CutPrefix(line, "bd ")
	if !ok {
		t.Fatalf("not a bd line: %s", line)
	}
	var args []string
	var cur strings.Builder
	inQuote, started := false, false
	for _, r := range rest {
		switch {
		case r == '"':
			inQuote, started = !inQuote, true
		case r == ' ' && !inQuote:
			if started {
				args = append(args, cur.String())
				cur.Reset()
				started = false
			}
		default:
			cur.WriteRune(r)
			started = true
		}
	}
	if started {
		args = append(args, cur.String())
	}
	return args
}

// answer files a request that blocks bead and closes it with the responder.
func (fx *fixture) answer(t *testing.T, bead, responder string) string {
	t.Helper()
	req := fx.fileRequest(t, bead)
	p, r := fx.helper(t, "respond", "--request", req, "--responder", responder,
		"--resolution", "answered", "--response-file", fx.textFile(t, "resp-"+responder, "Done."))
	if r.Code != 0 || p["outcome"] != "closed" {
		t.Fatalf("respond as %s: exit %d\n%s%s", responder, r.Code, r.Stdout, r.Stderr)
	}
	return req
}

func TestRealBD_TheRulingRecordAndTheListsOfSR14(t *testing.T) {
	fx := sharedFixture(t)
	since := time.Now().UTC().AddDate(0, 0, -1).Format("2006-01-02")

	work := fx.create(t, "task", "work with a ruling")
	body := fx.textFile(t, "ruling", "Ruling: use the sibling's format — the repo already does — one rename if wrong\n")
	args := srLine(t, recordLine, map[string]string{
		"<what>": "use the sibling's format", "<body-file>": body, "<work-bead>": work,
	})
	ruling := strings.TrimSpace(fx.bd(t, args...))
	if ruling == "" || strings.ContainsAny(ruling, " \n") {
		t.Fatalf("the record line printed %q; want one id", ruling)
	}

	rec := fx.show(t, ruling)
	if got := str(rec, "issue_type"); got != "decision" {
		t.Errorf("issue_type = %q; want decision", got)
	}
	if got := str(rec, "status"); got != "closed" {
		t.Errorf("status = %q; want closed", got)
	}
	if !contains(labelsOf(t, rec), "ruling") {
		t.Errorf("labels = %v; want ruling", labelsOf(t, rec))
	}
	if !strings.Contains(str(rec, "description"), "Ruling: use the sibling's format — ") {
		t.Errorf("description = %q; want the Ruling: lines", str(rec, "description"))
	}
	if !contains(fx.ids(t, "ready"), work) {
		t.Errorf("%s is not in bd ready after the record was linked to it", work)
	}

	// The ruling list returns the record, and not a bead that is no ruling.
	other := fx.create(t, "decision", "an operator question")
	listed := fx.ids(t, srLine(t, rulingList, map[string]string{"<YYYY-MM-DD>": since})...)
	if !contains(listed, ruling) {
		t.Errorf("the ruling list %v lacks %s", listed, ruling)
	}
	if contains(listed, other) {
		t.Errorf("the ruling list %v holds %s, which is no ruling", listed, other)
	}

	// The request lines return agent and triager answers, not an operator's.
	bead := fx.create(t, "task", "work with answered requests")
	asTriager := fx.answer(t, bead, "triager")
	asAgent := fx.answer(t, bead, "agent")
	asOperator := fx.answer(t, bead, "operator")
	var answered []string
	for _, who := range []string{"agent", "triager"} {
		answered = append(answered, fx.ids(t, srLine(t, answerList, map[string]string{
			"<YYYY-MM-DD>": since, "<agent|triager>": who,
		})...)...)
	}
	for _, want := range []string{asTriager, asAgent} {
		if !contains(answered, want) {
			t.Errorf("the request lines return %v; want %s", answered, want)
		}
	}
	if contains(answered, asOperator) {
		t.Errorf("the request lines return %v, which holds the operator's answer %s", answered, asOperator)
	}
	if contains(answered, ruling) {
		t.Errorf("the request lines return the ruling %s", ruling)
	}
}
