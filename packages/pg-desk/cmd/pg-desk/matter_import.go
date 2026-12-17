package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"strings"

	"github.com/phillipgreenii/x/exitcode"
	"github.com/spf13/cobra"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/config"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/matter"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/store"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/pkg/deskapi"
)

// matter import (docs/behavior/pg-desk/matter.md, "Export and import"):
// write the matters of an export file into the store, keeping their ids, in
// one transaction under the matter lock, after checking the whole file. Any
// problem fails the whole import and writes nothing; the answer
// (pg-desk.matter-import/v1) lists every problem with its own code, and the
// exit is 2 if any line is malformed, else 4 if any target is missing, else
// 11 (INV-MATTER-48). An id with no stored row is inserted at its exported
// version; an id whose stored facts are identical is skipped (its link rows
// are rewritten, nothing else); an id whose facts differ is a conflict.
// --dry-run runs the same transaction and rolls it back.

// matterKindImported is the change-record kind of an imported matter.
const matterKindImported = "matter_imported"

// importLine is one well-formed matter line of an import file.
type importLine struct {
	line    int
	id      matter.ID
	version int64
	facts   matter.Facts
	// canon is the facts marshaled as the store writes them.
	canon []byte
}

// importFile is a parsed import file: the header's counter, the well-formed
// matter lines in file order, every id the file names (well-formed or not)
// and the problems found without the store.
type importFile struct {
	counter  int64
	matters  []importLine
	ids      map[matter.ID]bool
	problems []deskapi.ImportProblem
}

func (f *importFile) add(line int, id matter.ID, field string, code int, msg string) {
	f.problems = append(f.problems, deskapi.ImportProblem{Line: line, ID: int64(id), Field: field, Code: code, Msg: matterOneLine(msg)})
}

// unknownFieldRE finds the field a strict JSON decode refused.
var unknownFieldRE = regexp.MustCompile(`unknown field "([^"]*)"`)

// jsonErrField names the field a JSON decode error concerns, or "".
func jsonErrField(err error) string {
	var te *json.UnmarshalTypeError
	if errors.As(err, &te) {
		return te.Field
	}
	if m := unknownFieldRE.FindStringSubmatch(err.Error()); m != nil {
		return m[1]
	}
	return ""
}

// parseImportFile runs the per-line and the cross-line checks that need no
// store. Lines MAY end in CRLF and the file MAY end with a newline and blank
// lines; a blank line before the last non-blank line is a usage problem
// (INV-MATTER-58). With a nil cfg (a configuration that cannot be loaded)
// the pull-request repository check is skipped.
func parseImportFile(data []byte, cfg *config.Config) *importFile {
	f := &importFile{ids: map[matter.ID]bool{}}
	lines := strings.Split(string(data), "\n")
	for i := range lines {
		lines[i] = strings.TrimSuffix(lines[i], "\r")
	}
	last := -1
	for i, l := range lines {
		if strings.TrimSpace(l) != "" {
			last = i
		}
	}
	if last < 0 {
		f.add(1, 0, "", exitcode.Usage, "the file is empty; its first line must be the pg-desk.matter-export/v1 header")
		return f
	}
	for i := 0; i <= last; i++ {
		n := i + 1
		if strings.TrimSpace(lines[i]) == "" {
			f.add(n, 0, "", exitcode.Usage, "a blank line before the last matter line; remove it")
			continue
		}
		if i == 0 {
			f.parseHeader(lines[i])
			continue
		}
		f.parseMatterLine(n, lines[i], cfg)
	}
	f.crossLineChecks()
	return f
}

func (f *importFile) parseHeader(raw string) {
	var probe map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &probe); err != nil {
		f.add(1, 0, "", exitcode.Usage, "the header is not a JSON object: "+err.Error())
		return
	}
	var contract string
	if c, has := probe["contract"]; !has || json.Unmarshal(c, &contract) != nil {
		f.add(1, 0, "contract", exitcode.Usage, "the first line is not an export header: it has no contract string")
		return
	}
	if contract != deskapi.MatterExportContract {
		f.add(1, 0, "contract", exitcode.Usage, fmt.Sprintf("unknown export contract %q; this pg-desk reads %s", contract, deskapi.MatterExportContract))
		return
	}
	h, err := deskapi.DecodeMatterExportHeader([]byte(raw))
	if err != nil {
		f.add(1, 0, jsonErrField(err), exitcode.Usage, "header: "+err.Error())
		return
	}
	if _, has := probe["counter"]; !has || h.Counter < 0 {
		f.add(1, 0, "counter", exitcode.Usage, "header: counter must be a whole number")
	}
	if h.Counter > store.MatterMaxID {
		f.add(1, 0, "counter", exitcode.Usage, fmt.Sprintf("header: counter %d is above %d, the highest matter id", h.Counter, store.MatterMaxID))
	}
	if h.Verb != deskapi.MatterExportVerb {
		f.add(1, 0, "verb", exitcode.Usage, fmt.Sprintf("header: verb %q, want %q", h.Verb, deskapi.MatterExportVerb))
	}
	f.counter = h.Counter
}

// probeID is the line's id when it is a positive integer, for naming the
// matter in a problem and resolving targets; 0 otherwise.
func probeID(raw string) matter.ID {
	var probe struct {
		ID json.RawMessage `json:"id"`
	}
	if json.Unmarshal([]byte(raw), &probe) != nil {
		return 0
	}
	id, err := matter.ParseID(string(probe.ID))
	if err != nil || id.String() != string(probe.ID) {
		return 0
	}
	return id
}

func (f *importFile) parseMatterLine(n int, raw string, cfg *config.Config) {
	pid := probeID(raw)
	if pid > 0 {
		f.ids[pid] = true
	}
	before := len(f.problems)
	l, err := deskapi.DecodeMatterExportLine([]byte(raw))
	if err != nil {
		f.add(n, pid, jsonErrField(err), exitcode.Usage, "not a matter line: "+err.Error())
		return
	}
	id := matter.ID(l.ID)
	if l.ID <= 0 {
		f.add(n, 0, "id", exitcode.Usage, fmt.Sprintf("id %d is not a positive integer", l.ID))
	}
	if l.ID > store.MatterMaxID {
		f.add(n, 0, "id", exitcode.Usage, fmt.Sprintf("id %d is above %d, the highest matter id", l.ID, store.MatterMaxID))
	}
	if l.Version <= 0 {
		f.add(n, id, "version", exitcode.Usage, fmt.Sprintf("version %d is not a positive integer", l.Version))
	}
	if len(l.Facts) == 0 || string(l.Facts) == "null" {
		f.add(n, id, "facts", exitcode.Usage, "the line has no facts")
		return
	}
	facts, err := matter.DecodeFacts(l.Facts)
	if err != nil {
		f.add(n, id, "facts", exitcode.Usage, err.Error())
		return
	}
	if err := facts.Validate(); err != nil {
		field := "facts"
		var ve *matter.ValidationError
		if errors.As(err, &ve) {
			field = ve.Field
		}
		f.add(n, id, field, exitcode.Usage, "matter facts: "+err.Error())
	}
	for _, lk := range facts.Links {
		switch {
		case lk.Relation == matter.RelRelated && lk.Target.Type == matter.EntityType && lk.Target.ID == id.String():
			f.add(n, id, "links", exitcode.Usage, fmt.Sprintf("%s is related to itself", id.Ref()))
		case lk.Relation == matter.RelIncludes && lk.Target.Type == "pr" && cfg != nil:
			if err := checkImportPR(cfg, id, lk.Target.ID); err != nil {
				f.add(n, id, "links", exitcode.Usage, err.Error())
			}
		}
	}
	if len(f.problems) > before || l.ID <= 0 {
		return
	}
	canon, err := json.Marshal(facts)
	if err != nil {
		f.add(n, id, "facts", exitcode.Usage, err.Error())
		return
	}
	f.matters = append(f.matters, importLine{line: n, id: id, version: l.Version, facts: facts, canon: canon})
}

// checkImportPR refuses a pull-request target outside the primary
// repository, as the verbs do (with the same remedy), and one not in the
// stored form <primary>#<n>.
func checkImportPR(cfg *config.Config, id matter.ID, target string) error {
	t, err := parseMatterTarget(cfg, "pr:"+target)
	if err != nil {
		return withMatterN(err, id)
	}
	if t.ID != target {
		return fmt.Errorf("pr target %q is not in the stored form %s", target, t.ID)
	}
	return nil
}

// crossLineChecks are the conflicts (11) the file shows on its own: an id
// given twice, and a related pair stored on the higher id or on both sides.
func (f *importFile) crossLineChecks() {
	first := map[matter.ID]int{}
	byID := map[matter.ID]importLine{}
	kept := f.matters[:0:0]
	for _, m := range f.matters {
		if at, dup := first[m.id]; dup {
			f.add(m.line, m.id, "id", exitcode.Conflict, fmt.Sprintf("%s is given twice, on lines %d and %d", m.id.Ref(), at, m.line))
			continue
		}
		first[m.id] = m.line
		byID[m.id] = m
		kept = append(kept, m)
	}
	f.matters = kept
	for _, m := range f.matters {
		for _, lk := range m.facts.Links {
			if lk.Relation != matter.RelRelated {
				continue
			}
			other, err := matter.ParseID(lk.Target.ID)
			if err != nil || other >= m.id {
				continue
			}
			if lower, in := byID[other]; in && hasLink(lower.facts, matter.Link{Relation: matter.RelRelated, Target: matter.Target{Type: matter.EntityType, ID: m.id.String()}}) {
				f.add(m.line, m.id, "links", exitcode.Conflict, fmt.Sprintf("the related pair %s and %s is stored on both sides; keep it on %s, the lower id, only", other.Ref(), m.id.Ref(), other.Ref()))
				continue
			}
			f.add(m.line, m.id, "links", exitcode.Conflict, fmt.Sprintf("related %s is stored on the higher id %s; a related pair is stored once, on the lower id", other.Ref(), m.id.Ref()))
		}
	}
}

// storedMatter is one matter the store holds, as the import checks read it.
type storedMatter struct {
	version int64
	canon   []byte // nil when the stored facts cannot be decoded
	parent  matter.ID
}

// importPlan is what a checked import writes: the ids to insert and to skip.
type importPlan struct {
	insert, skip []importLine
}

// checkAgainstStore runs the checks that need the store, inside the import
// transaction: a matter whose facts differ from the stored one (11), a
// parent or related target in neither the file nor the store (4), and a
// parent cycle over the file and the store together (11).
func (f *importFile) checkAgainstStore(t *store.MatterTxn) (importPlan, error) {
	rows, err := t.List()
	if err != nil {
		return importPlan{}, err
	}
	stored := map[matter.ID]storedMatter{}
	for _, e := range rows {
		id, err := matter.ParseID(e.EntityID)
		if err != nil {
			continue
		}
		sm := storedMatter{version: e.Version}
		if facts, err := matter.DecodeFacts([]byte(e.Facts)); err == nil {
			if sm.canon, err = json.Marshal(facts); err != nil {
				return importPlan{}, err
			}
			sm.parent, _ = parentOf(facts)
		}
		stored[id] = sm
	}
	var plan importPlan
	parents := map[matter.ID]matter.ID{}
	for id, sm := range stored {
		if sm.parent != 0 {
			parents[id] = sm.parent
		}
	}
	for _, m := range f.matters {
		delete(parents, m.id)
		if p, ok := parentOf(m.facts); ok {
			parents[m.id] = p
		}
		if sm, in := stored[m.id]; in {
			if sm.canon != nil && string(sm.canon) == string(m.canon) {
				plan.skip = append(plan.skip, m)
			} else {
				f.add(m.line, m.id, "facts", exitcode.Conflict, fmt.Sprintf(
					"%s differs from the stored %s (file version %d, stored version %d); the store already holds a different matter %s; import into an empty store",
					m.id.Ref(), m.id.Ref(), m.version, sm.version, m.id,
				))
			}
		} else {
			plan.insert = append(plan.insert, m)
		}
		for _, lk := range m.facts.Links {
			if lk.Target.Type != matter.EntityType {
				continue
			}
			target, err := matter.ParseID(lk.Target.ID)
			if err != nil {
				continue
			}
			if _, in := stored[target]; !in && !f.ids[target] {
				f.add(m.line, m.id, "links", exitcode.NotFound, fmt.Sprintf("%s target %s is neither in the file nor in the store", lk.Relation, target.Ref()))
			}
		}
	}
	for _, m := range f.matters {
		seen := map[matter.ID]bool{}
		for cur, ok := parents[m.id]; ok && !seen[cur]; cur, ok = parents[cur] {
			if cur == m.id {
				f.add(m.line, m.id, "links", exitcode.Conflict, fmt.Sprintf("the parent of %s makes a cycle: %s is its own ancestor", m.id.Ref(), m.id.Ref()))
				break
			}
			seen[cur] = true
		}
	}
	return plan, nil
}

// errImportRollback rolls back a dry run or a failed import.
var errImportRollback = errors.New("matter import: roll back")

// runMatterImport checks f against the store and, when nothing is wrong and
// it is not a dry run, writes it, all in one transaction under the matter
// lock. A lock wait that times out is 9 and writes nothing.
func runMatterImport(ctx context.Context, st *store.Store, cfg *config.Config, f *importFile, dryRun bool) (deskapi.MatterImport, error) {
	ans := deskapi.MatterImport{Contract: deskapi.MatterImportContract, Verb: "import", DryRun: dryRun}
	repo := cfg.PrimaryRepo()
	unlock, err := lockMatters(st, repo)
	if err != nil {
		return ans, err
	}
	defer unlock()
	var plan importPlan
	err = st.MatterTx(ctx, repo, func(t *store.MatterTxn) error {
		var err error
		if plan, err = f.checkAgainstStore(t); err != nil {
			return err
		}
		if len(f.problems) > 0 {
			return errImportRollback
		}
		now := matterNow()
		top := f.counter
		for _, m := range plan.skip {
			if err := t.ReplaceRows(int64(m.id), matter.LinkRows(m.facts), now); err != nil {
				return err
			}
		}
		for _, m := range plan.insert {
			if _, _, err := t.Write(store.MatterWrite{
				ID: int64(m.id), Facts: m.canon, ImportVersion: m.version, FirstSeenAt: m.facts.CreatedAt,
				Kind: matterKindImported, Active: m.facts.Status == matter.StatusOpen,
				Links: matter.LinkRows(m.facts), At: now,
			}); err != nil {
				return err
			}
		}
		for _, m := range f.matters {
			top = max(top, int64(m.id))
		}
		if top > 0 {
			if err := t.RaiseCounter(top); err != nil {
				return err
			}
		}
		if dryRun {
			return errImportRollback
		}
		return nil
	})
	if err != nil && !errors.Is(err, errImportRollback) {
		return ans, err
	}
	if len(f.problems) > 0 {
		ans.Outcome = deskapi.ImportFailed
		ans.Problems = sortedProblems(f.problems)
		return ans, nil
	}
	ans.Inserted, ans.Skipped = importIDs(plan.insert), importIDs(plan.skip)
	ans.Outcome = deskapi.ImportNothingToDo
	if len(ans.Inserted) > 0 {
		ans.Outcome = deskapi.ImportImported
	}
	return ans, nil
}

func importIDs(ms []importLine) []int64 {
	out := make([]int64, 0, len(ms))
	for _, m := range ms {
		out = append(out, int64(m.id))
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

func sortedProblems(ps []deskapi.ImportProblem) []deskapi.ImportProblem {
	out := append([]deskapi.ImportProblem(nil), ps...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Line < out[j].Line })
	return out
}

// importFailure is the one-line refusal of a failed import: every problem,
// with the most fundamental code present (2, else 4, else 11).
func importFailure(ps []deskapi.ImportProblem) error {
	code := ps[0].Code
	parts := make([]string, 0, len(ps))
	for _, p := range ps {
		if matterCodeRank(p.Code) < matterCodeRank(code) {
			code = p.Code
		}
		parts = append(parts, fmt.Sprintf("line %d: %s", p.Line, p.Msg))
	}
	return &matterError{
		code:   code,
		msg:    fmt.Sprintf("matter import: %d problem(s), nothing was written: %s", len(ps), strings.Join(parts, "; ")),
		remedy: "fix the file and re-run; --json lists every problem",
	}
}

func newMatterImportCmd() *cobra.Command {
	var dryRun bool
	c := &cobra.Command{
		Use:   "import FILE [--dry-run]",
		Short: "Write the matters of an export file into the store, keeping their ids",
		Long: matterUsageText(
			`Write the matters of FILE, a pg-desk matter export, into the store, keeping their`,
			`ids and versions, in one transaction under the matter lock. The whole file is`,
			`checked first: any problem fails the whole import and writes nothing, and the`,
			`answer (pg-desk.matter-import/v1) lists every problem. A matter the store does not`,
			`hold is inserted with one matter_imported record; one whose stored facts are`,
			`identical is skipped (its link rows are rewritten); one whose facts differ is a`,
			`conflict. The counter is raised past the highest id. A missing store is created.`,
			`--dry-run gives the same answer and exit code and writes nothing.`,
			``,
			`Import into the new store before agents resume: a matter created there first`,
			`takes id 1 and makes the import conflict.`,
			``,
			matterExitHelp(matterImportExits, exitcode.Usage, exitcode.Unavailable, exitcode.NotFound, exitcode.Config, exitcode.Busy, exitcode.Conflict),
		),
		Example: `  pg-desk matter import matters.jsonl --dry-run
  pg-desk matter import matters.jsonl`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			data, err := os.ReadFile(args[0])
			if err != nil {
				return matterUsage("matter import: read the file: "+err.Error(), "name a readable export file")
			}
			ctx := cmd.Context()
			cfg, cfgErr := loadMatterConfig(ctx)
			f := parseImportFile(data, cfg)
			if cfgErr != nil {
				if len(f.problems) == 0 {
					return cfgErr
				}
				ans := deskapi.MatterImport{
					Contract: deskapi.MatterImportContract, Verb: "import", DryRun: dryRun,
					Outcome: deskapi.ImportFailed, Problems: sortedProblems(f.problems),
				}
				if err := printMatterImport(cmd, ans); err != nil {
					return err
				}
				return importFailure(ans.Problems)
			}
			st, err := openMatterWriteStore(ctx)
			if err != nil {
				return err
			}
			defer func() { _ = st.Close() }()
			ans, err := runMatterImport(ctx, st, cfg, f, dryRun)
			if err != nil {
				return matterReadErr("import", err)
			}
			if err := printMatterImport(cmd, ans); err != nil {
				return err
			}
			if ans.Outcome == deskapi.ImportFailed {
				return importFailure(ans.Problems)
			}
			return nil
		},
	}
	c.Flags().BoolVar(&dryRun, "dry-run", false, "Check the file and answer as the import would, writing nothing")
	matterLeaf(c)
	c.Flags().Lookup(matterFlagJSON).Usage = "Print the pg-desk.matter-import/v1 answer (also selected by PG_DESK_OUTPUT=json)"
	return c
}

// printMatterImport prints the answer: the pg-desk.matter-import/v1 document
// under --json, else the human text.
func printMatterImport(cmd *cobra.Command, ans deskapi.MatterImport) error {
	if matterJSON(cmd) {
		b, err := deskapi.EncodeMatterImport(ans)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(cmd.OutOrStdout(), "%s\n", b)
		return err
	}
	return renderMatterImport(cmd.OutOrStdout(), ans)
}

// renderMatterImport writes the human form of an import answer.
func renderMatterImport(w io.Writer, ans deskapi.MatterImport) error {
	var b strings.Builder
	if ans.DryRun {
		b.WriteString("dry run, nothing written: ")
	}
	switch ans.Outcome {
	case deskapi.ImportFailed:
		fmt.Fprintf(&b, "import failed, nothing written: %d problem(s)\n", len(ans.Problems))
		for _, p := range ans.Problems {
			fmt.Fprintf(&b, "  line %d (exit %d): %s\n", p.Line, p.Code, p.Msg)
		}
	case deskapi.ImportImported:
		fmt.Fprintf(&b, "imported: inserted %s; skipped %s\n", matterIDList(ans.Inserted), matterIDList(ans.Skipped))
	default:
		fmt.Fprintf(&b, "nothing to do: every matter is already stored (%s)\n", matterIDList(ans.Skipped))
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func matterIDList(ids []int64) string {
	if len(ids) == 0 {
		return "none"
	}
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		out = append(out, matter.ID(id).Ref())
	}
	return strings.Join(out, ", ")
}
