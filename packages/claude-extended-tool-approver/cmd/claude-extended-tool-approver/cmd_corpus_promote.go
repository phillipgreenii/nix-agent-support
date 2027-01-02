package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/asklog"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/goldencorpus"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/shapes"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/trackeradapter"
	"github.com/spf13/cobra"
)

// Provenance recorded at the end of a promoted row's notes.
const (
	provenanceOperator = "operator-reviewed"
	provenanceLLM      = "llm-proposed"
)

// corpusPromoteOpts holds the flags of the corpus-promote subcommand.
type corpusPromoteOpts struct {
	since        string
	db           string
	replay       string
	corpus       string
	reviewQueue  string
	dryRun       bool
	minCoverage  float64
	operatorOnly bool
	redactIDs    string
	src          sourceFlags
}

func newCorpusPromoteCmd() *cobra.Command {
	var o corpusPromoteOpts
	cmd := &cobra.Command{
		Use:   "corpus-promote",
		Short: "Promote operator-reviewed labeled shapes into golden corpus rows",
		Long: `corpus-promote turns each labeled shape of ART/replay.jsonl into one golden corpus
row carrying the reviewed verdict as its expected verdict. ART is
${XDG_STATE_HOME:-$HOME/.local/state}/claude-extended-tool-approver/phase4/.

Labels are the correct_hook_decision of ask-log rows whose explanation begins
operator-reviewed: or LLM-proposed: (operator-reviewed rows take precedence
within a shape). allow becomes approve, deny becomes reject, abstain becomes
not-approve. An LLM-proposed-only shape that still appears in
ART/review-queue.jsonl is skipped as queue-unreviewed; --operator-reviewed-only
additionally ignores every LLM-proposed label.

Shapes are taken in the order of the replay file. Promotion stops once the
shape coverage (a fraction, printed to four places) times 100 is at least
--min-coverage, checked before each promotion. The default, 100, promotes every
reviewed shape. Rows are spliced in before the closing bracket of --corpus,
leaving every existing byte unchanged except the comma after the last row.

The report lists promoted shapes, coverage, one line per skipped shape, one per
promoted row that the new engine grades miss (residual-miss) and one per
promoted Read, Glob or Grep row (not-comparable). --dry-run prints the same
report and writes nothing.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runCorpusPromote(cmd.OutOrStdout(), cmd.ErrOrStderr(), o)
		},
	}
	f := cmd.Flags()
	f.StringVar(&o.since, "since", "", "Only rows on or after this date, YYYY-MM-DD (default: 30 days before today)")
	f.StringVar(&o.db, "db", "", "Ask-log database path for --source ceta (default: the ask log's own default path)")
	f.StringVar(&o.replay, "replay", "", "Replay file (default: ART/replay.jsonl)")
	f.StringVar(&o.corpus, "corpus", "", "Golden corpus file (default: "+defaultReplayCorpus+")")
	f.StringVar(&o.reviewQueue, "review-queue", "", "Review queue file (default: ART/review-queue.jsonl)")
	f.BoolVar(&o.dryRun, "dry-run", false, "Print the report and write nothing")
	f.Float64Var(&o.minCoverage, "min-coverage", 100, "Stop promoting once coverage percent reaches N")
	f.BoolVar(&o.operatorOnly, "operator-reviewed-only", false, "Ignore labels that do not begin operator-reviewed:")
	f.StringVar(&o.redactIDs, "redact-ids", "", "File of tracker ids, one per line; each exact id in a written row becomes "+idPlaceholder)
	addSourceFlags(cmd, &o.src)
	return cmd
}

// promoteLabelRow is one labeled ask-log row, joined to its shape.
type promoteLabelRow struct {
	shapeKey    string
	decision    string // allow, deny, ask or abstain
	explanation string
	excluded    bool
}

// shapeLabels is what selectPromotion needs to know about one shape.
type shapeLabels struct {
	rows []promoteLabelRow
}

// labelVerdict maps a DB decision to the corpus verdict; ok is false for ask.
func labelVerdict(decision string) (goldencorpus.Verdict, bool) {
	switch decision {
	case "allow":
		return goldencorpus.Approve, true
	case "deny":
		return goldencorpus.Reject, true
	case "abstain":
		return goldencorpus.NotApprove, true
	}
	return "", false
}

// resolveLabel reduces a shape's labeled rows to one verdict and provenance,
// or a skip reason. inQueue says the shape is in the review queue.
func resolveLabel(sl shapeLabels, inQueue, operatorOnly bool) (verdict goldencorpus.Verdict, provenance, skip string) {
	var op, llm []promoteLabelRow
	for _, r := range sl.rows {
		switch {
		case r.excluded:
			return "", "", "excluded"
		case strings.HasPrefix(r.explanation, operatorReviewedPrefix):
			op = append(op, r)
		case strings.HasPrefix(r.explanation, llmProposedPrefix) && !operatorOnly:
			llm = append(llm, r)
		}
	}
	use, prov := op, provenanceOperator
	if len(op) == 0 {
		use, prov = llm, provenanceLLM
		if len(use) > 0 && inQueue {
			return "", "", "queue-unreviewed"
		}
	}
	if len(use) == 0 {
		return "", "", "" // unlabeled for this run: not reported
	}
	for _, r := range use[1:] {
		if r.decision != use[0].decision {
			return "", "", "conflicting-labels"
		}
	}
	v, ok := labelVerdict(use[0].decision)
	if !ok {
		return "", "", "ask-label"
	}
	return v, prov, ""
}

// loadPromoteLabels reads the window's rows, recomputes their shapes and joins
// the labeled rows to them. Everything is read-only.
func loadPromoteLabels(o corpusPromoteOpts, since string) (map[string]*shapeLabels, error) {
	byShape := map[string]*shapeLabels{}
	add := func(key string, r promoteLabelRow) {
		sl := byShape[key]
		if sl == nil {
			sl = &shapeLabels{}
			byShape[key] = sl
		}
		r.shapeKey = key
		sl.rows = append(sl.rows, r)
	}
	if o.src.isTracker() {
		a, err := trackeradapter.Open(o.src.trackerPath())
		if err != nil {
			return nil, err
		}
		defer func() { _ = a.Close() }()
		labels, err := shapesTrackerLabels(o.db)
		if err != nil {
			return nil, err
		}
		rows, err := a.Rows(since, labels)
		if err != nil {
			return nil, fmt.Errorf("querying rows: %w", err)
		}
		for _, r := range rows {
			l, ok := labels[asklog.CallKey{SessionID: r.SessionID, ToolUseID: r.ToolUseID}]
			if !ok || l.CorrectDec == nil {
				continue
			}
			add(shapes.Normalize(r.DecisionRow).Key(), promoteLabelRow{
				decision: *l.CorrectDec, explanation: l.CorrectDecExplanation, excluded: l.Excluded || r.Excluded != 0,
			})
		}
		return byShape, nil
	}

	path := o.db
	if path == "" {
		path = asklog.DefaultDBPath()
	}
	store, err := asklog.NewReadOnlyStore(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = store.Close() }()
	rows, err := store.QueryRows(since)
	if err != nil {
		return nil, fmt.Errorf("querying rows: %w", err)
	}
	keyOf := make(map[int]string, len(rows))
	excludedRow := map[int]bool{}
	for _, r := range rows {
		keyOf[r.ID] = shapes.Normalize(r).Key()
		if r.Excluded != 0 {
			excludedRow[r.ID] = true
		}
	}
	ctx := context.Background()
	ex, err := store.DB().QueryContext(ctx, `SELECT id, excluded FROM tool_decisions WHERE excluded = 1`)
	if err != nil {
		return nil, fmt.Errorf("excluded lookup: %w", err)
	}
	for ex.Next() {
		var id, e int
		if err := ex.Scan(&id, &e); err != nil {
			_ = ex.Close()
			return nil, err
		}
		excludedRow[id] = true
	}
	if err := ex.Err(); err != nil {
		_ = ex.Close()
		return nil, err
	}
	_ = ex.Close()

	lr, err := store.DB().QueryContext(ctx, `SELECT id, correct_hook_decision, correct_hook_decision_explanation
		FROM tool_decisions WHERE correct_hook_decision_explanation LIKE 'operator-reviewed:%'
		OR correct_hook_decision_explanation LIKE 'LLM-proposed:%'`)
	if err != nil {
		return nil, fmt.Errorf("label lookup: %w", err)
	}
	defer func() { _ = lr.Close() }()
	for lr.Next() {
		var id int
		var dec, expl sql.NullString
		if err := lr.Scan(&id, &dec, &expl); err != nil {
			return nil, err
		}
		key, ok := keyOf[id]
		if !ok || !dec.Valid {
			continue
		}
		add(key, promoteLabelRow{decision: dec.String, explanation: expl.String, excluded: excludedRow[id]})
	}
	return byShape, lr.Err()
}

// readQueueKeys returns the shape keys of ART/review-queue.jsonl.
func readQueueKeys(path string) (map[string]bool, error) {
	entries, err := readJSONLines[reviewEntry](path)
	if err != nil {
		return nil, fmt.Errorf("read review queue: %w", err)
	}
	out := map[string]bool{}
	for _, e := range entries {
		out[e.ShapeKey] = true
	}
	return out, nil
}

func isFileReadTool(tool string) bool {
	return tool == "Read" || tool == "Glob" || tool == "Grep"
}

func coverageLine(num, den int) string {
	f := 0.0
	if den > 0 {
		f = float64(num) / float64(den)
	}
	return fmt.Sprintf("coverage=%d/%d=%.4f", num, den, f)
}

func runCorpusPromote(stdout, stderr io.Writer, o corpusPromoteOpts) error {
	if err := o.src.validate(); err != nil {
		return usageErrorf("%v", err)
	}
	since := o.since
	if since == "" {
		since = time.Now().AddDate(0, 0, -30).Format("2006-01-02")
	}
	dir, err := artDir()
	if err != nil {
		return err
	}
	replayPath := o.replay
	if replayPath == "" {
		replayPath = filepath.Join(dir, "replay.jsonl")
	}
	corpusPath := o.corpus
	if corpusPath == "" {
		corpusPath = defaultReplayCorpus
	}
	entries, err := readJSONLines[replayEntry](replayPath)
	if err != nil {
		return fmt.Errorf("read replay file: %w", err)
	}
	corpusBytes, err := os.ReadFile(corpusPath)
	if err != nil {
		return fmt.Errorf("read corpus file: %w", err)
	}
	var existing []goldencorpus.Row
	if err := json.Unmarshal(corpusBytes, &existing); err != nil {
		return fmt.Errorf("parse corpus file %s: %w", corpusPath, err)
	}
	claimed, err := readCorpusClaims(corpusBytes)
	if err != nil {
		return err
	}
	cases := map[string]bool{}
	for _, r := range existing {
		cases[r.Case] = true
	}
	queue := map[string]bool{}
	if !o.operatorOnly {
		qp := o.reviewQueue
		if qp == "" {
			qp = filepath.Join(dir, "review-queue.jsonl")
		}
		if queue, err = readQueueKeys(qp); err != nil {
			return err
		}
	}
	var redactor *idRedactor
	if o.redactIDs != "" {
		if redactor, err = loadIDRedactor(o.redactIDs); err != nil {
			return err
		}
	}
	labeled, err := loadPromoteLabels(o, since)
	if err != nil {
		return err
	}

	den, num := 0, 0
	for _, e := range entries {
		den += e.Rows
		if claimed[e.ShapeKey] {
			num += e.Rows
		}
	}
	covered := func() bool { return den > 0 && float64(num)/float64(den)*100 >= o.minCoverage }

	// Representative rows of every labeled shape that could be promoted.
	var ids []int
	for _, e := range entries {
		if _, ok := labeled[e.ShapeKey]; !ok || e.StateDependent || claimed[e.ShapeKey] {
			continue
		}
		if id, ok := minID(e.ExampleRowIDs); ok {
			ids = append(ids, id)
		}
	}
	rep, err := lookupRepRows(replayOpts{since: since, db: o.db, src: o.src}, ids)
	if err != nil {
		return err
	}

	var report []string
	var rows []goldencorpus.Row
	promotedRows := 0
	for _, e := range entries {
		sl, ok := labeled[e.ShapeKey]
		if !ok {
			continue
		}
		skip := func(reason string) {
			report = append(report, fmt.Sprintf("skipped %s reason=%s", e.ShapeKey, reason))
		}
		if e.StateDependent {
			skip("state-dependent")
			continue
		}
		if claimed[e.ShapeKey] {
			skip("already-tagged")
			continue
		}
		verdict, prov, reason := resolveLabel(*sl, queue[e.ShapeKey], o.operatorOnly)
		if reason != "" {
			skip(reason)
			continue
		}
		if verdict == "" {
			continue // no label usable in this run
		}
		id, hasID := minID(e.ExampleRowIDs)
		r, have := rep[id]
		var input map[string]any
		if !hasID || !have || r.input.ToolName == "" ||
			json.Unmarshal([]byte(r.input.ToolInputJSON), &input) != nil || input == nil {
			skip("no-reproducible-input")
			continue
		}
		caseName := "decisiondb-" + shapeHash12(e.ShapeKey)
		if cases[caseName] {
			skip("duplicate-case")
			continue
		}
		if covered() {
			break
		}
		row, err := buildCorpusRow(0, e, r, verdict, "shape "+e.ShapeKey+"; label="+prov)
		if err != nil {
			skip("no-reproducible-input")
			continue
		}
		row.Case = caseName
		row.Tags = []string{"decision-db", "family:" + e.Family, "shape:" + e.ShapeKey}
		// Redaction runs last: a shape key that embeds a tracker id is
		// redacted in its tag and notes too (such a shape no longer matches
		// its replay key; the case name still prevents a duplicate).
		row = redactor.row(row)
		cases[caseName] = true
		rows = append(rows, row)
		num += e.Rows
		promotedRows += e.Rows
	}

	results, _ := evaluateCorpusRows(rows)
	var tail []string
	for i, res := range results {
		if res.Category == "miss" {
			tail = append(tail, "residual-miss "+res.Case)
		}
		if isFileReadTool(rows[i].ToolInput.ToolName) || res.Category == "not-comparable" {
			tail = append(tail, "not-comparable "+res.Case)
		}
	}

	_, _ = fmt.Fprintf(stdout, "promoted shapes=%d rows=%d\n", len(rows), promotedRows)
	_, _ = fmt.Fprintln(stdout, coverageLine(num, den))
	for _, l := range report {
		_, _ = fmt.Fprintln(stdout, l)
	}
	slices.Sort(tail)
	for _, l := range tail {
		_, _ = fmt.Fprintln(stdout, l)
	}

	if o.dryRun || len(rows) == 0 {
		return nil
	}
	out, err := spliceRows(corpusBytes, rows)
	if err != nil {
		return err
	}
	return os.WriteFile(corpusPath, out, 0o644)
}

// idPlaceholder replaces a tracker id in a written corpus row.
const idPlaceholder = "tc-REDACTED"

var idTokenRE = regexp.MustCompile(`tc-[a-z0-9]+(?:\.[0-9]+)*`)

// idRedactor replaces tracker ids (an input list, never committed) in the free
// text of a row. A nil redactor changes nothing.
type idRedactor struct{ ids map[string]bool }

func loadIDRedactor(path string) (*idRedactor, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read --redact-ids file: %w", err)
	}
	r := &idRedactor{ids: map[string]bool{}}
	for _, l := range strings.Split(string(data), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			r.ids[l] = true
		}
	}
	return r, nil
}

// text replaces every word-bounded exact id, longest match first (a dotted
// child id wins over its parent).
func (r *idRedactor) text(s string) string {
	if r == nil {
		return s
	}
	var b strings.Builder
	last := 0
	for _, m := range idTokenRE.FindAllStringIndex(s, -1) {
		start, end := m[0], m[1]
		// A preceding letter or digit is allowed on purpose: a URL-encoded
		// slash (%2F) ends in one, and over-redacting a longer word is safe.
		tok := s[start:end]
		for tok != "" && !r.ids[tok] {
			i := strings.LastIndexByte(tok, '.')
			if i < 0 {
				tok = ""
				break
			}
			tok = tok[:i]
		}
		if tok == "" {
			continue
		}
		end = start + len(tok)
		if end < len(s) && strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789", rune(s[end])) {
			continue
		}
		b.WriteString(s[last:start])
		b.WriteString(idPlaceholder)
		last = end
	}
	b.WriteString(s[last:])
	return b.String()
}

func (r *idRedactor) value(v any) any {
	switch t := v.(type) {
	case string:
		return r.text(t)
	case []any:
		for i := range t {
			t[i] = r.value(t[i])
		}
	case map[string]any:
		for k := range t {
			t[k] = r.value(t[k])
		}
	}
	return v
}

// row redacts the tool input, the cwd and the notes of a corpus row.
func (r *idRedactor) row(row goldencorpus.Row) goldencorpus.Row {
	if r == nil {
		return row
	}
	if m, ok := r.value(row.ToolInput.ToolInput).(map[string]any); ok {
		row.ToolInput.ToolInput = m
	}
	row.CWDPathState.CWD = r.text(row.CWDPathState.CWD)
	row.Notes = r.text(row.Notes)
	for i, tg := range row.Tags {
		row.Tags[i] = r.text(tg)
	}
	return row
}
