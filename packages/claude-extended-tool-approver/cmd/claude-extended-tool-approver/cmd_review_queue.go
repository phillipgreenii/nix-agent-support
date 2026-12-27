package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/asklog"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/shapes"
	"github.com/spf13/cobra"
)

// auditSamplePerFamily is decision D4: the all-agree audit samples 20 shapes
// per family, or all shapes of a family that has fewer.
const auditSamplePerFamily = 20

// reviewFreshnessPaths are the module-relative paths whose last commit time
// the replay file must not predate.
var reviewFreshnessPaths = []string{
	"embeddedspecs/data", "claudecodeadapter", "effectpolicy", "cmddesc", "pathspec",
	"effectgraph", "patheval", "secretpath", "temproot", "evalcontract", "cmdparse",
}

const reviewModuleDir = "packages/claude-extended-tool-approver"

// Family classes. The strictness order for a multi-program Bash shape is
// exec, remote, write, other.
const (
	classExec   = "exec"
	classRemote = "remote"
	classWrite  = "write"
	classOther  = "other"
)

// programClass is the program-to-class table used identically by all three
// queues. A Bash program absent from this table is class exec; only programs
// on the explicit read-only allowlist (class other) are not gated by queue
// (b). Wrappers (shapes.IsWrapper) are skipped before the lookup.
var programClass = map[string]string{
	// remote: reaches another host or the network.
	"curl": classRemote, "wget": classRemote, "ssh": classRemote, "scp": classRemote,
	"rsync": classRemote, "sftp": classRemote, "nc": classRemote, "ncat": classRemote,
	"telnet": classRemote, "ftp": classRemote, "kubectl": classRemote, "gh": classRemote,
	"docker": classRemote, "aws": classRemote, "gcloud": classRemote, "vault": classRemote,
	// write: changes files but does not itself run other code.
	"cp": classWrite, "mv": classWrite, "rm": classWrite, "rmdir": classWrite,
	"mkdir": classWrite, "touch": classWrite, "tee": classWrite, "chmod": classWrite,
	"chown": classWrite, "ln": classWrite, "truncate": classWrite, "install": classWrite,
	"dd": classWrite, "mktemp": classWrite,
	// exec: runs other code (also the default for unlisted programs).
	"sh": classExec, "bash": classExec, "zsh": classExec, "eval": classExec, "xargs": classExec,
	"python": classExec, "python3": classExec, "node": classExec, "git": classExec,
	"nix": classExec, "make": classExec, "go": classExec, "find": classExec, "bd": classExec,
	"sqlite3": classExec, "awk": classExec, "sed": classExec, "kill": classExec,
	// read-only allowlist.
	"ls": classOther, "cat": classOther, "head": classOther, "tail": classOther,
	"grep": classOther, "rg": classOther, "fd": classOther, "wc": classOther,
	"sort": classOther, "uniq": classOther, "echo": classOther, "printf": classOther,
	"pwd": classOther, "true": classOther, "false": classOther, "test": classOther,
	"[": classOther, "stat": classOther, "file": classOther, "which": classOther,
	"diff": classOther, "jq": classOther, "date": classOther, "basename": classOther,
	"dirname": classOther, "realpath": classOther, "tr": classOther, "cut": classOther,
	"du": classOther, "df": classOther, "id": classOther, "whoami": classOther,
	"uname": classOther, "hostname": classOther, "sleep": classOther, "ps": classOther,
}

var classStrictness = map[string]int{classExec: 0, classRemote: 1, classWrite: 2, classOther: 3}

// nonBashClass is the class of a non-Bash tool.
func nonBashClass(tool string) string {
	switch tool {
	case "Write", "Edit", "MultiEdit", "NotebookEdit":
		return classWrite
	case "WebFetch", "WebSearch":
		return classRemote
	}
	if strings.HasPrefix(tool, "mcp__") {
		return classRemote
	}
	return classOther
}

// shapeClass is the family class of a replayed shape.
func shapeClass(e replayEntry) string {
	if e.Tool != "Bash" {
		return nonBashClass(e.Tool)
	}
	best, seen := classOther, false
	for _, p := range e.Programs {
		if shapes.IsWrapper(p) {
			continue
		}
		c, ok := programClass[p]
		if !ok {
			c = classExec
		}
		if !seen || classStrictness[c] < classStrictness[best] {
			best, seen = c, true
		}
	}
	return best
}

// reviewEntry is one line of ART/review-queue.jsonl.
type reviewEntry struct {
	Queue          string `json:"queue"`
	ShapeKey       string `json:"shape_key"`
	Family         string `json:"family"`
	Rows           int    `json:"rows"`
	Proposed       string `json:"proposed"`
	OldDecision    string `json:"old_decision"`
	NewDecision    string `json:"new_decision"`
	ExampleCommand string `json:"example_command"`
	RowIDs         []int  `json:"row_ids"`
	ConfirmCommand string `json:"confirm_command,omitempty"`
}

type reviewQueueOpts struct {
	since   string
	db      string
	replay  string
	props   string
	seed    int64
	out     string
	outMD   string
	gitRoot string
	src     sourceFlags
}

func newReviewQueueCmd() *cobra.Command {
	var o reviewQueueOpts
	cmd := &cobra.Command{
		Use:   "review-queue",
		Short: "Build the operator review queues from the replay and proposals files (read-only)",
		Long: `review-queue reads ART/replay.jsonl and ART/proposals.jsonl and writes
ART/review-queue.jsonl and ART/review-queue.md, where ART is
${XDG_STATE_HOME:-$HOME/.local/state}/claude-extended-tool-approver/phase4/.

Queue (a): shapes whose proposed verdict, new-engine verdict and old-engine
decision (ask counted as abstain; unrecorded shapes skipped) are not all equal.
Queue (b): shapes in the write, exec or remote family classes the new engine
approves and the old engine did not. Queue (c): a seeded random audit of 20
shapes per family (or all of a smaller family) where the proposal, the new
engine and the old engine all approve. State-dependent shapes are listed only
under their own heading of the Markdown file.

Nothing is written when ART/replay.jsonl is older than the last commit that
touched the engine or spec paths (the freshness gate). The ask log is opened
read-only.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runReviewQueue(cmd.OutOrStdout(), cmd.ErrOrStderr(), o)
		},
	}
	cmd.Flags().StringVar(&o.since, "since", "", "Only rows on or after this date, YYYY-MM-DD (default: 30 days before today)")
	cmd.Flags().StringVar(&o.db, "db", "", "Ask-log database path (default: the ask log's own default path)")
	cmd.Flags().StringVar(&o.replay, "replay", "", "Replay file (default: ART/replay.jsonl)")
	cmd.Flags().StringVar(&o.props, "proposals", "", "Proposals file (default: ART/proposals.jsonl)")
	cmd.Flags().Int64Var(&o.seed, "seed", 1, "Seed of the all-agree audit sample")
	cmd.Flags().StringVar(&o.out, "out", "", "JSONL output (default: ART/review-queue.jsonl)")
	cmd.Flags().StringVar(&o.outMD, "out-md", "", "Markdown output (default: ART/review-queue.md)")
	cmd.Flags().StringVar(&o.gitRoot, "git-root", "", "Git root for the freshness gate (default: git rev-parse --show-toplevel)")
	addSourceFlags(cmd, &o.src)
	return cmd
}

func readReplayEntries(path string) ([]replayEntry, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read replay file (run the replay subcommand first): %w", err)
	}
	var out []replayEntry
	for i, line := range bytes.Split(b, []byte("\n")) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var e replayEntry
		if err := json.Unmarshal(line, &e); err != nil {
			return nil, fmt.Errorf("parse %s line %d: %w", path, i+1, err)
		}
		out = append(out, e)
	}
	return out, nil
}

func gitOut(root string, args ...string) (string, error) {
	cmd := exec.CommandContext(context.Background(), "git", append([]string{"-C", root}, args...)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(string(out)), nil
}

// freshnessGate fails when the replay file is older than the last commit
// touching a watched path. It returns the git HEAD for the Markdown header.
func freshnessGate(gitRoot string, mtime time.Time) (string, error) {
	if gitRoot == "" {
		wd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		gitRoot, err = gitOut(wd, "rev-parse", "--show-toplevel")
		if err != nil {
			return "", err
		}
	}
	args := []string{"log", "-1", "--format=%ct", "--"}
	for _, p := range reviewFreshnessPaths {
		args = append(args, reviewModuleDir+"/internal/"+p)
	}
	ct, err := gitOut(gitRoot, args...)
	if err != nil {
		return "", err
	}
	if ct != "" {
		var secs int64
		if _, err := fmt.Sscanf(ct, "%d", &secs); err != nil {
			return "", fmt.Errorf("parse commit time %q: %w", ct, err)
		}
		if mtime.Unix() < secs {
			return "", fmt.Errorf("replay file is stale: modified %s, before the last engine/spec commit at %s; re-run replay",
				mtime.UTC().Format(time.RFC3339), time.Unix(secs, 0).UTC().Format(time.RFC3339))
		}
	}
	return gitOut(gitRoot, "rev-parse", "HEAD")
}

func normOld(s string) string {
	if s == "ask" {
		return "abstain"
	}
	return s
}

func shellEscapeReason(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r == '\\' || r == '"' || r == '$' || r == '`' {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

func confirmCommand(ids []int, proposed, reason string, trackerSrc bool) string {
	dec := "<allow|deny|abstain>"
	if d, ok := proposalVerdicts[proposed]; ok {
		dec = d
	}
	if reason == "" {
		reason = "<operator reason>"
	} else {
		reason = shellEscapeReason(reason)
	}
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = fmt.Sprint(id)
	}
	s := fmt.Sprintf("set-correct-decision %s --decision %s --explanation \"operator-reviewed: %s\"",
		strings.Join(parts, " "), dec, reason)
	if trackerSrc {
		s += " --source tracker"
	}
	return s
}

// buildReviewQueues applies the queue rules. It returns the gated entries in
// queue order a, b, c, the state-dependent shapes and the unproposed ones.
func buildReviewQueues(reps []replayEntry, props map[string]proposalEntry, seed int64,
	idsByShape map[string][]int, trackerSrc bool,
) (gated []reviewEntry, stateDep, unprop []replayEntry) {
	mk := func(q string, e replayEntry) reviewEntry {
		p, has := props[e.ShapeKey]
		re := reviewEntry{
			Queue: q, ShapeKey: e.ShapeKey, Family: e.Family, Rows: e.Rows, Proposed: "none",
			OldDecision: e.OldDecision, NewDecision: e.NewDecision, RowIDs: idsByShape[e.ShapeKey],
		}
		if re.RowIDs == nil {
			re.RowIDs = []int{}
		}
		if has {
			re.Proposed = p.Proposed
		}
		if !has || p.Proposed != proposalExclude {
			re.ConfirmCommand = confirmCommand(re.RowIDs, re.Proposed, p.Reason, trackerSrc)
		}
		return re
	}
	var a, b []reviewEntry
	famPool := map[string][]replayEntry{}
	inB := map[string]bool{}
	for _, e := range reps {
		if e.StateDependent {
			stateDep = append(stateDep, e)
			continue
		}
		p, has := props[e.ShapeKey]
		if e.NewDecision == "approve" && e.OldDecision != "approve" && shapeClass(e) != classOther {
			b = append(b, mk("b", e))
			inB[e.ShapeKey] = true
		}
		verdict := has && p.Proposed != proposalExclude
		if verdict && e.OldDecision != "unrecorded" {
			o := normOld(e.OldDecision)
			if p.Proposed != e.NewDecision || e.NewDecision != o {
				a = append(a, mk("a", e))
			}
		}
		if verdict && p.Proposed == "approve" && e.NewDecision == "approve" && e.OldDecision == "approve" {
			famPool[e.Family] = append(famPool[e.Family], e)
		}
		if !inB[e.ShapeKey] && !verdict {
			unprop = append(unprop, e)
		}
	}
	var c []reviewEntry
	fams := make([]string, 0, len(famPool))
	for f := range famPool {
		fams = append(fams, f)
	}
	sort.Strings(fams)
	for _, f := range fams {
		pool := famPool[f]
		sort.Slice(pool, func(i, j int) bool { return pool[i].ShapeKey < pool[j].ShapeKey })
		r := rand.New(rand.NewSource(seed))
		r.Shuffle(len(pool), func(i, j int) { pool[i], pool[j] = pool[j], pool[i] })
		if len(pool) > auditSamplePerFamily {
			pool = pool[:auditSamplePerFamily]
		}
		for _, e := range pool {
			c = append(c, mk("c", e))
		}
	}
	sort.SliceStable(c, func(i, j int) bool {
		if c[i].Rows != c[j].Rows {
			return c[i].Rows > c[j].Rows
		}
		return c[i].ShapeKey < c[j].ShapeKey
	})
	gated = append(append(append(gated, a...), b...), c...)
	return gated, stateDep, unprop
}

func fence(s string) string {
	n := 3
	for strings.Contains(s, strings.Repeat("`", n)) {
		n++
	}
	return strings.Repeat("`", n)
}

func writeEntryMD(w *strings.Builder, e reviewEntry) {
	fmt.Fprintf(w, "### %s\n\n", e.ShapeKey)
	fmt.Fprintf(w, "- family: %s; rows: %d; proposed: %s; old: %s; new: %s\n", e.Family, e.Rows, e.Proposed, e.OldDecision, e.NewDecision)
	f := fence(e.ExampleCommand)
	fmt.Fprintf(w, "- example:\n\n%s\n%s\n%s\n\n", f, e.ExampleCommand, f)
	if e.ConfirmCommand != "" {
		f = fence(e.ConfirmCommand)
		fmt.Fprintf(w, "- confirm:\n\n%s\n%s\n%s\n\n", f, e.ConfirmCommand, f)
	} else {
		fmt.Fprintf(w, "- confirm: none (proposed exclude)\n\n")
	}
}

func renderReviewMD(header string, gated []reviewEntry, stateDep, unprop []replayEntry) string {
	var w strings.Builder
	w.WriteString(header + "\n\n")
	for _, q := range []struct{ id, title string }{{"a", "Queue (a)"}, {"b", "Queue (b)"}, {"c", "Queue (c)"}} {
		fmt.Fprintf(&w, "## %s\n\n", q.title)
		for _, e := range gated {
			if e.Queue == q.id {
				writeEntryMD(&w, e)
			}
		}
	}
	w.WriteString("## State-dependent (not gated)\n\n")
	for _, e := range stateDep {
		fmt.Fprintf(&w, "- `%s` rows=%d old=%s new=%s\n", e.ShapeKey, e.Rows, e.OldDecision, e.NewDecision)
	}
	w.WriteString("\n## Unproposed\n\n")
	for _, e := range unprop {
		fmt.Fprintf(&w, "- `%s` rows=%d old=%s new=%s\n", e.ShapeKey, e.Rows, e.OldDecision, e.NewDecision)
	}
	return w.String()
}

func runReviewQueue(stdout, stderr io.Writer, o reviewQueueOpts) error {
	if err := o.src.validate(); err != nil {
		return err
	}
	since := o.since
	if since == "" {
		since = time.Now().AddDate(0, 0, -30).Format("2006-01-02")
	}
	dir, err := artDir()
	if err != nil {
		return err
	}
	pick := func(v, name string) string {
		if v != "" {
			return v
		}
		return filepath.Join(dir, name)
	}
	replayPath, propsPath := pick(o.replay, "replay.jsonl"), pick(o.props, "proposals.jsonl")
	outPath, outMD := pick(o.out, "review-queue.jsonl"), pick(o.outMD, "review-queue.md")

	st, err := os.Stat(replayPath)
	if err != nil {
		return fmt.Errorf("replay file (run the replay subcommand first): %w", err)
	}
	head, err := freshnessGate(o.gitRoot, st.ModTime())
	if err != nil {
		return err
	}
	reps, err := readReplayEntries(replayPath)
	if err != nil {
		return err
	}
	manifest, err := readManifest(propsPath)
	if err != nil {
		return err
	}
	props := map[string]proposalEntry{}
	for _, p := range manifest {
		props[p.ShapeKey] = p
	}
	rows, err := loadShapeRows(shapesOpts{since: since, db: o.db, src: o.src}, since)
	if err != nil {
		return err
	}
	idsByShape := map[string][]int{}
	for _, r := range rows {
		k := shapes.Normalize(r).Key()
		idsByShape[k] = append(idsByShape[k], r.ID)
	}
	for _, ids := range idsByShape {
		sort.Ints(ids)
	}

	gated, stateDep, unprop := buildReviewQueues(reps, props, o.seed, idsByShape, o.src.isTracker())

	// Example commands: the representative (lowest-id) row of each entry.
	byKey := map[string]replayEntry{}
	for _, e := range reps {
		byKey[e.ShapeKey] = e
	}
	var repIDs []int
	for _, e := range gated {
		if ids := byKey[e.ShapeKey].ExampleRowIDs; len(ids) > 0 {
			repIDs = append(repIDs, ids[0])
		}
	}
	rep, err := lookupRepRows(replayOpts{db: o.db, src: o.src}, repIDs)
	if err != nil {
		return err
	}
	for i := range gated {
		ids := byKey[gated[i].ShapeKey].ExampleRowIDs
		if len(ids) == 0 {
			continue
		}
		in := rep[ids[0]].input
		gated[i].ExampleCommand = in.ToolInputJSON
		if in.ToolName == "Bash" {
			var m map[string]any
			if json.Unmarshal([]byte(in.ToolInputJSON), &m) == nil {
				if c, ok := m["command"].(string); ok {
					gated[i].ExampleCommand = c
				}
			}
		}
	}

	var jb bytes.Buffer
	enc := json.NewEncoder(&jb)
	enc.SetEscapeHTML(false)
	for _, e := range gated {
		if err := enc.Encode(e); err != nil {
			return err
		}
	}
	header := fmt.Sprintf("replay-mtime=%s git-head=%s", st.ModTime().UTC().Format(time.RFC3339), head)
	md := renderReviewMD(header, gated, stateDep, unprop)

	for _, p := range []string{outPath, outMD} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return fmt.Errorf("create output directory: %w", err)
		}
	}
	if err := os.WriteFile(outPath, jb.Bytes(), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(outMD, []byte(md), 0o644); err != nil {
		return err
	}
	counts := map[string]int{}
	for _, e := range gated {
		counts[e.Queue]++
	}
	_, _ = fmt.Fprintf(stdout, "wrote %s and %s a=%d b=%d c=%d state_dependent=%d unproposed=%d\n",
		outPath, outMD, counts["a"], counts["b"], counts["c"], len(stateDep), len(unprop))
	_ = asklog.DecisionRow{}
	return nil
}
