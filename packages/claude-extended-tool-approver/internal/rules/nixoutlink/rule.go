// Package nixoutlink rejects a Nix build whose GC-root out-link would land
// outside a swept tmp-root unit (rule L-6 of the agent rules).
//
// # Why
//
// `nix build`, `darwin-rebuild build` and friends leave a `result` symlink that
// is a GC root: the closure it names is pinned until somebody deletes the link.
// A link under a directory nothing sweeps is pinned forever. The rule keeps
// every such link inside a directory a sweeper removes whole.
//
// # What it judges
//
// Every leaf of these shapes, found by the nix rule's own parsers:
//
//	nix build | nix bundle        -o X, --out-link X, --out-link=X, else <cwd>/result;
//	                              none with --no-link, --dry-run, --help
//	nix build|develop --profile X X
//	nix-build                     -o X, --out-link X, else <cwd>/result;
//	                              none with --no-out-link, --dry-run
//	darwin-rebuild|nixos-rebuild build, nixos-rebuild build-vm   <cwd>/result
//	home-manager build            <cwd>/result; none with --no-out-link
//	nix-store|nix-instantiate --add-root X   X
//
// The roots come from CETA_SWEPT_ROOTS (internal/sweptroots, which holds the one
// definition of an allowed link). With no active root the rule is not applicable.
//
// # Verdicts
//
//	every link allowed                    not applicable (the chain decides as before)
//	any link determinably not allowed     Reject
//	any link undetermined (unknown $VAR,  hookio.Refused: a NoOpinion floor no later
//	$(...), unresolved cd)                Approve can lift; never an approval
//
// # The exception marker
//
// PG_NIX_OUTLINK_EXCEPTION='<reason>' as an assignment in front of the command
// (the leaf it prefixes) makes the rule step aside: the exception is appended to
// exceptions.jsonl and counted (observe.go). An empty or whitespace reason is a
// Reject saying the reason is empty. Through a wrapper the honoured spelling is
// the marker in front of the wrapper, which the unwrapped leaf carries:
// `PG_NIX_OUTLINK_EXCEPTION=r bgrun n -- nix build ...` (pinned by the hook test).
package nixoutlink

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmdparse"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/knownenv"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/nix"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/primarycommit"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/sweptroots"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/temproot"
)

// ExceptionEnv is the exception marker's name.
const ExceptionEnv = "PG_NIX_OUTLINK_EXCEPTION"

// ModuleName is the rule's module name.
const ModuleName = "nix-out-link"

// snapshotNames are the hook process variables the operand expansion may use
// (the default knownenv allowlist, spelled out because getenv cannot glob).
var snapshotNames = []string{
	"HOME", "TMPDIR", "CLAUDE_CODE_TMPDIR",
	"XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME",
}

// Rule is the nix-out-link rule.
type Rule struct {
	stateDir string
	getenv   func(string) string
	lstat    func(string) (fs.FileInfo, error)
	glob     func(string) ([]string, error)
	uid      func() int
	warnTo   io.Writer
	clock    func() time.Time
}

// New builds the production rule.
func New() *Rule {
	return &Rule{
		stateDir: defaultStateDir(),
		getenv:   os.Getenv,
		lstat:    os.Lstat,
		glob:     filepath.Glob,
		uid:      os.Getuid,
		warnTo:   os.Stderr,
	}
}

// NewWith builds a rule with explicit dependencies (tests). Nil getenv reads
// nothing, nil lstat finds nothing, nil glob matches nothing, nil uid is 0, nil
// warnTo discards warnings, empty stateDir disables the log.
func NewWith(stateDir string, getenv func(string) string, lstat func(string) (fs.FileInfo, error),
	glob func(string) ([]string, error), uid func() int, warnTo io.Writer, clock func() time.Time,
) *Rule {
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	if lstat == nil {
		lstat = func(string) (fs.FileInfo, error) { return nil, fs.ErrNotExist }
	}
	if glob == nil {
		glob = func(string) ([]string, error) { return nil, nil }
	}
	if uid == nil {
		uid = func() int { return 0 }
	}
	if warnTo == nil {
		warnTo = io.Discard
	}
	return &Rule{stateDir: stateDir, getenv: getenv, lstat: lstat, glob: glob, uid: uid, warnTo: warnTo, clock: clock}
}

func (r *Rule) Name() string { return ModuleName }

func (r *Rule) warn(format string, a ...any) {
	fmt.Fprintf(r.warnTo, "nix-out-link: warning: "+format+"\n", a...)
}

// linkSpec is one out-link a leaf would create.
type linkSpec struct {
	operand string // as written; "" with isDefault
	// isDefault: <cwd>/result.
	isDefault bool
	// flagName names the flag that placed it, for the reason text.
	flagName string
}

// plan is what a leaf would link.
type plan struct {
	tool  string // label for logs and counters
	kind  string // fix family: build, rebuild, nixbuild, hm, root
	links []linkSpec
}

func (r *Rule) Evaluate(input *hookio.HookInput) (hookio.RuleResult, error) {
	if input.ToolName != "Bash" {
		return hookio.NotApplicable()
	}
	leaves, err := hookio.LeavesOf(input)
	if err != nil {
		return hookio.RuleResult{}, fmt.Errorf("nix-out-link: read bash command: %w", err)
	}
	roots := sweptroots.Parse(r.getenv(sweptroots.EnvName), func(p string) bool {
		_, err := r.lstat(p)
		return err == nil
	})
	if len(roots) == 0 {
		return hookio.NotApplicable()
	}
	var floor string
	for i, pc := range leaves {
		p := leafPlan(pc)
		if p == nil {
			continue
		}
		res, floorReason, decided := r.judgeLeaf(input, leaves, i, pc, p, roots)
		if decided {
			return res, nil
		}
		if floorReason != "" && floor == "" {
			floor = floorReason
		}
	}
	if floor != "" {
		return hookio.Refused(ModuleName, floor)
	}
	return hookio.NotApplicable()
}

// leafPlan classifies one leaf; nil when it creates no out-link this rule judges.
func leafPlan(pc cmdparse.ParsedCommand) *plan {
	base := filepath.Base(pc.Executable)
	switch base {
	case "nix":
		sub, ok := nix.NixSubcommand(pc.Args)
		if !ok {
			return nil
		}
		switch sub {
		case "build", "bundle":
			p := &plan{tool: "nix " + sub, kind: "build"}
			scanNixBuild(pc.Args, p)
			return p
		case "develop":
			p := &plan{tool: "nix develop", kind: "root"}
			p.links = append(p.links, profileLinks(argsBeforeCommand(pc.Args))...)
			if len(p.links) == 0 {
				return nil
			}
			return p
		}
	case "nix-build":
		p := &plan{tool: "nix-build", kind: "nixbuild"}
		scanOutLink(pc.Args, "--no-out-link", p)
		return p
	case "darwin-rebuild", "nixos-rebuild":
		verb, _ := nix.RebuildVerb(pc.Args)
		if verb == "build" || (base == "nixos-rebuild" && verb == "build-vm") {
			return &plan{tool: base + " " + verb, kind: "rebuild", links: []linkSpec{{isDefault: true}}}
		}
	case "home-manager":
		verb, _ := nix.RebuildVerb(pc.Args)
		if verb == "build" {
			p := &plan{tool: "home-manager build", kind: "hm"}
			scanOutLink(pc.Args, "--no-out-link", p)
			return p
		}
	case "nix-store", "nix-instantiate":
		p := &plan{tool: base, kind: "root"}
		for i := 0; i < len(pc.Args); i++ {
			a := pc.Args[i]
			switch {
			case a == "--add-root" && i+1 < len(pc.Args):
				p.links = append(p.links, linkSpec{operand: pc.Args[i+1], flagName: "--add-root"})
				i++
			case strings.HasPrefix(a, "--add-root="):
				p.links = append(p.links, linkSpec{operand: strings.TrimPrefix(a, "--add-root="), flagName: "--add-root"})
			}
		}
		if len(p.links) == 0 {
			return nil
		}
		return p
	}
	return nil
}

// argsBeforeCommand returns args up to a -c/--command (the inner command's own
// flags are judged when the inner command re-enters the chain).
func argsBeforeCommand(args []string) []string {
	for i, a := range args {
		if a == "-c" || a == "--command" {
			return args[:i]
		}
	}
	return args
}

func profileLinks(args []string) []linkSpec {
	var out []linkSpec
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--profile" && i+1 < len(args):
			out = append(out, linkSpec{operand: args[i+1], flagName: "--profile"})
			i++
		case strings.HasPrefix(a, "--profile="):
			out = append(out, linkSpec{operand: strings.TrimPrefix(a, "--profile="), flagName: "--profile"})
		}
	}
	return out
}

// scanNixBuild fills the links of `nix build`/`nix bundle`.
func scanNixBuild(args []string, p *plan) {
	noLink := false
	var outs []linkSpec
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case (a == "-o" || a == "--out-link") && i+1 < len(args):
			outs = append(outs, linkSpec{operand: args[i+1], flagName: a})
			i++
		case strings.HasPrefix(a, "--out-link="):
			outs = append(outs, linkSpec{operand: strings.TrimPrefix(a, "--out-link="), flagName: "--out-link"})
		case a == "--no-link" || a == "--dry-run" || a == "--help":
			noLink = true
		}
	}
	p.links = append(p.links, profileLinks(args)...)
	if noLink {
		return
	}
	if len(outs) == 0 {
		outs = []linkSpec{{isDefault: true}}
	}
	p.links = append(p.links, outs...)
}

// scanOutLink fills the links of nix-build and home-manager build.
func scanOutLink(args []string, noFlag string, p *plan) {
	var outs []linkSpec
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case (a == "-o" || a == "--out-link") && i+1 < len(args):
			outs = append(outs, linkSpec{operand: args[i+1], flagName: a})
			i++
		case strings.HasPrefix(a, "--out-link="):
			outs = append(outs, linkSpec{operand: strings.TrimPrefix(a, "--out-link="), flagName: "--out-link"})
		case a == noFlag || a == "--dry-run":
			return
		}
	}
	if len(outs) == 0 {
		outs = []linkSpec{{isDefault: true}}
	}
	p.links = outs
}

// judgeLeaf returns (result, "", true) for a Reject, ("", floorReason, false)
// for an undetermined link, and zero values when the leaf is fine or an
// exception stepped aside.
func (r *Rule) judgeLeaf(input *hookio.HookInput, leaves []cmdparse.ParsedCommand, i int, pc cmdparse.ParsedCommand,
	p *plan, roots []sweptroots.Root,
) (hookio.RuleResult, string, bool) {
	vars := r.leafVars(input, leaves, i)
	cwd := primarycommit.ResolveDir(input.CWD, nil, vars)

	var rejected []string // resolved paths that are not allowed
	var undetermined []string
	for _, l := range p.links {
		link, ok := r.resolveLink(cwd, vars, l)
		switch {
		case !ok:
			what := l.operand
			if l.isDefault {
				what = "<cwd>/result (cwd " + input.CWD + ")"
			}
			undetermined = append(undetermined, what)
		case !sweptroots.Allowed(roots, link):
			rejected = append(rejected, link)
		}
	}
	if len(rejected) == 0 && len(undetermined) == 0 {
		return hookio.RuleResult{}, "", false
	}

	marked, reason := false, ""
	for _, ev := range pc.EnvVars {
		if ev.Name == ExceptionEnv {
			marked, reason = true, unquoteShell(ev.Value)
		}
	}
	shown := ""
	if len(rejected) > 0 {
		shown = rejected[0]
	} else {
		shown = undetermined[0]
	}
	if marked && strings.TrimSpace(reason) != "" {
		r.recordException(exceptionRecord{
			TS: r.now(), SessionID: input.SessionID, Tool: p.tool, Link: shown, Reason: strings.TrimSpace(reason), CWD: input.CWD,
		})
		return hookio.RuleResult{}, "", false
	}
	if len(rejected) > 0 || marked {
		link := shown
		r.recordDeny()
		return hookio.RuleResult{
			Decision: hookio.Reject,
			Reason:   r.denyMessage(input, roots, p, link, marked),
			Module:   ModuleName,
		}, "", true
	}
	return hookio.RuleResult{}, fmt.Sprintf(
		"L-6: cannot determine where %s would put its GC-root out-link (%s); use --no-link (or --no-out-link) or a literal path inside a swept unit",
		p.tool, strings.Join(undetermined, ", "),
	), false
}

// leafVars is the variable environment for expanding operands: the vetted
// snapshot of the hook process's environment, overlaid by the in-command
// assignments (the nearer assignment wins).
func (r *Rule) leafVars(input *hookio.HookInput, leaves []cmdparse.ParsedCommand, i int) map[string]string {
	snap := map[string]string{}
	for _, n := range snapshotNames {
		if v := r.getenv(n); v != "" {
			snap[n] = v
		}
	}
	known := knownenv.Filter(snap, knownenv.Names(nil))
	return cmdparse.OverlayVars(known, primarycommit.LeafVars(input.InCommandVars, leaves, i))
}

// resolveLink returns the absolute link path and whether it is determined.
func (r *Rule) resolveLink(cwd primarycommit.DirResolution, vars map[string]string, l linkSpec) (string, bool) {
	if l.isDefault {
		if cwd.Unresolved() || !filepath.IsAbs(cwd.Dir) {
			return "", false
		}
		return filepath.Join(temproot.ResolveOperand(cwd.Dir, "."), "result"), true
	}
	v := l.operand
	if strings.Contains(v, "$") {
		exp, ok := cmdparse.ExpandInCommand(v, vars)
		if !ok {
			return "", false
		}
		v = exp
	}
	if strings.ContainsAny(v, "$`*?") || v == "" {
		return "", false
	}
	if strings.HasPrefix(v, "~") && v != "~" && !strings.HasPrefix(v, "~/") {
		return "", false
	}
	relative := !filepath.IsAbs(v) && !strings.HasPrefix(v, "~")
	if relative && (cwd.Unresolved() || !filepath.IsAbs(cwd.Dir)) {
		return "", false
	}
	dir := temproot.ResolveOperand(cwd.Dir, path.Dir(v))
	if dir == "" {
		return "", false
	}
	return filepath.Join(dir, path.Base(v)), true
}

// unquoteShell strips one pair of surrounding shell quotes (cmdparse keeps an
// assignment's value as written).
func unquoteShell(v string) string {
	if len(v) >= 2 && (v[0] == '\'' || v[0] == '"') && v[len(v)-1] == v[0] {
		return v[1 : len(v)-1]
	}
	return v
}

func (r *Rule) denyMessage(input *hookio.HookInput, roots []sweptroots.Root, p *plan, link string, emptyReason bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Denied (L-6): %s would create a Nix GC-root out-link at %s, outside a swept tmp-root unit, so nothing ever removes it and its closure stays pinned. ", p.tool, link)
	switch p.kind {
	case "build":
		b.WriteString("Fix: add --no-link (use --print-out-paths to get the store path). ")
	case "rebuild":
		b.WriteString("Fix: run nix build --no-link <flake>#darwinConfigurations.<host>.system (or nixosConfigurations.<host>.config.system.build.toplevel) instead; the rebuild tool has no flag to skip the result link. ")
	case "hm", "nixbuild":
		b.WriteString("Fix: add --no-out-link (--no-link is the nix build spelling). ")
	default:
		b.WriteString("Fix: drop --add-root/--profile (a build needs --no-link, or --no-out-link for nix-build and home-manager build), or point it inside a unit. ")
	}
	fmt.Fprintf(&b, "If a link is truly needed it MUST live inside %s. ", r.allowedDir(input, roots))
	fmt.Fprintf(&b, "Exception: prefix the command with %s='<reason>'.", ExceptionEnv)
	if emptyReason {
		fmt.Fprintf(&b, " (%s is set but its reason is empty (empty reason); an empty reason is a deny.)", ExceptionEnv)
	}
	return b.String()
}

// allowedDir names the concrete directory a link may live in: the session
// directory when one glob of <deep root>/claude-<uid>/*/<session_id> finds it,
// else the first root's <path>/<name>/.
func (r *Rule) allowedDir(input *hookio.HookInput, roots []sweptroots.Root) string {
	if input.SessionID != "" {
		for _, root := range roots {
			if root.Depth < 3 {
				continue
			}
			pat := filepath.Join(root.Path, fmt.Sprintf("claude-%d", r.uid()), "*", input.SessionID)
			if m, err := r.glob(pat); err == nil && len(m) > 0 {
				return m[0] + "/"
			}
		}
	}
	for _, root := range roots {
		if root.Depth == 1 {
			return filepath.Join(root.Path, "<name>") + "/"
		}
	}
	root := roots[0]
	return filepath.Join(append([]string{root.Path}, placeholders(root.Depth)...)...) + "/"
}

func placeholders(depth int) []string {
	out := make([]string, depth)
	for i := range out {
		out[i] = "<dir>"
	}
	return out
}
