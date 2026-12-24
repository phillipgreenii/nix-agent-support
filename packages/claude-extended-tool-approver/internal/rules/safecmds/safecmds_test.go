package safecmds

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmdparse"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/patheval"
)

func mustJSON(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

// mockEvaluator is a minimal hookio.Evaluator for exercising safecmds'
// `xargs sh|bash -c` I13 structural delegation (pg2-1zrup) without pulling in
// the real engine — mirrors internal/rules/docker's own mockEvaluator
// (map-keyed lookup on the exact source text, falling back to defaultResult).
type mockEvaluator struct {
	results       map[string]hookio.RuleResult
	defaultResult hookio.RuleResult
}

func (m *mockEvaluator) EvaluateExpression(expr string, stack []hookio.StackFrame, origin *hookio.HookInput) hookio.RuleResult {
	if r, ok := m.results[strings.TrimSpace(expr)]; ok {
		return r
	}
	return m.defaultResult
}

// EvaluateStructure satisfies hookio.Evaluator's I13 structural delegate
// method — the one safecmds' xargs sh/bash -c branch actually calls — reusing
// EvaluateExpression's map lookup keyed on `source` (the exact -c script
// text), same idiom as internal/rules/docker's mockEvaluator.
func (m *mockEvaluator) EvaluateStructure(source string, leaves []cmdparse.ParsedCommand, stack []hookio.StackFrame, origin *hookio.HookInput, _, _ map[string]string) hookio.RuleResult {
	return m.EvaluateExpression(source, stack, origin)
}

// capturingEvaluator records exactly what safecmds' xargs sh/bash -c branch
// hands to EvaluateStructure, so a test can assert on the LEAVES themselves
// (not just the final decision) — the precise way to pin "no extra top-level
// leaf was promoted" (pg2-1zrup).
type capturingEvaluator struct {
	lastSource string
	lastLeaves any
	result     hookio.RuleResult
}

func (c *capturingEvaluator) EvaluateExpression(expr string, stack []hookio.StackFrame, origin *hookio.HookInput) hookio.RuleResult {
	c.lastSource = expr
	return c.result
}

func (c *capturingEvaluator) EvaluateStructure(source string, leaves []cmdparse.ParsedCommand, stack []hookio.StackFrame, origin *hookio.HookInput, _, _ map[string]string) hookio.RuleResult {
	c.lastSource = source
	c.lastLeaves = leaves
	return c.result
}

func TestSafecmds_DynamicWritePath_Abstain(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	// Write commands whose path arg is dynamically expanded ($VAR / $(...) /
	// backtick) hide their real target from path evaluation — defer to prompt
	// (pg2-t4uyx). looksLikePath does not match a bare $VAR.
	abstain := []string{
		"rm -rf $HOME/.ssh",
		"cp secret $HOME/exfil",
		"tee $HOME/.bashrc",
		"mv a ${TARGET}/b",
		"touch $BUILD_DIR/marker",
		"chmod 700 $DIR",
		"mkdir $HOME/x",
	}
	for _, cmd := range abstain {
		input := &hookio.HookInput{ToolName: "Bash", CWD: "/home/user/project", ToolInput: mustJSON(map[string]string{"command": cmd})}
		got := hookio.Verdict(r.Evaluate(input))
		if got.Decision != hookio.NoOpinion {
			t.Errorf("cmd %q: got %s, want abstain (dynamic write path)", cmd, got.Decision)
		}
	}

	// A literal in-project write path (no expansion) must be unchanged (Approve),
	// proving the guard is scoped to dynamic args, not all writes.
	input := &hookio.HookInput{ToolName: "Bash", CWD: "/home/user/project", ToolInput: mustJSON(map[string]string{"command": "rm -rf ./build"})}
	if got := hookio.Verdict(r.Evaluate(input)); got.Decision != hookio.Approve {
		t.Errorf("literal in-project `rm -rf ./build`: got %s (%s), want approve", got.Decision, got.Reason)
	}
}

func TestSafecmds_Pg2_5k6pu_Commands(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	cases := []struct {
		cmd  string
		want hookio.Decision
	}{
		// sw_vers: read-only macOS version query (alwaysSafe)
		{"sw_vers", hookio.Approve},
		{"sw_vers -productVersion", hookio.Approve},
		// xxd: reads file contents — path in a readable zone approves
		{"xxd /home/user/project/data.bin", hookio.Approve},
		{"xxd -l 64 /home/user/project/data.bin", hookio.Approve},
		// xxd on an out-of-zone path defers
		{"xxd /etc/shadow", hookio.NoOpinion},
		// log: show/stream/stats are read-only; erase/config/collect mutate
		{"log show --last 5m", hookio.Approve},
		{"log stream --level debug", hookio.Approve},
		{"log stats", hookio.Approve},
		{"log erase --all", hookio.NoOpinion},
		{"log config --status", hookio.NoOpinion},
		{"log collect", hookio.NoOpinion},
	}
	for _, c := range cases {
		input := &hookio.HookInput{ToolName: "Bash", CWD: "/home/user/project", ToolInput: mustJSON(map[string]string{"command": c.cmd})}
		if got := hookio.Verdict(r.Evaluate(input)); got.Decision != c.want {
			t.Errorf("cmd %q: got %s (%s), want %s", c.cmd, got.Decision, got.Reason, c.want)
		}
	}
}

func TestSafecmds_AlwaysSafe_Approve(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	commands := []string{
		"echo hello",
		// "test -f foo" still Approves post-pg2-4k7yd, but via test's OWN
		// dedicated zone-checked branch, not the alwaysSafe map ("test" was
		// removed from it) — "foo" IS now path-shaped (pg2-ujuda) and the zone
		// check genuinely runs on it, resolving relative to CWD into this
		// project's own ReadWrite zone, so it stays Approve for the CORRECT
		// reason instead of skipping the check outright. See
		// TestSafecmds_Pg2_4k7yd_BrowsingAndTest for the cases that exercise the
		// zone check against an out-of-zone path instead.
		"test -f foo",
		"true",
		"false",
		// ":" (tc-72gq): the POSIX/bash null-command builtin — same risk class
		// as true/false (zero filesystem/network access), added to alwaysSafe
		// alongside them.
		":",
		"printf '%s' foo",
		// uptime: bare, no args — read-only system info, no filesystem access
		// (grouped in alwaysSafe alongside date/uname/hostname).
		"uptime",
	}
	for _, cmd := range commands {
		input := &hookio.HookInput{
			ToolName:  "Bash",
			CWD:       "/home/user/project",
			ToolInput: mustJSON(map[string]string{"command": cmd}),
		}
		got := hookio.Verdict(r.Evaluate(input))
		if got.Decision != hookio.Approve {
			t.Errorf("cmd %q: got %s, want approve", cmd, got.Decision)
		}
	}
}

// TestSafecmds_Cd_Approve is the pg2-trh3z regression guard for `cd`'s
// membership in the alwaysSafe set (safecmds.go:21), which was previously
// untested. A bare `cd <abs-path>` MUST Approve — and because `cd` is in NO
// other command map (browsingCmds/safeReadCmds/safeWriteCmds), that Approve can
// only come from the alwaysSafe branch: drop "cd" from alwaysSafe and every case
// here falls through to the "Unknown command" Abstain. The cd target is
// irrelevant (alwaysSafe short-circuits before any path check), so an
// out-of-zone absolute path still Approves.
func TestSafecmds_Cd_Approve(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	commands := []string{
		"cd /home/user/project",
		"cd /tmp",
		"cd /some/other/absolute/path",
	}
	for _, cmd := range commands {
		input := &hookio.HookInput{
			ToolName:  "Bash",
			CWD:       "/home/user/project",
			ToolInput: mustJSON(map[string]string{"command": cmd}),
		}
		got := hookio.Verdict(r.Evaluate(input))
		if got.Decision != hookio.Approve {
			t.Errorf("cmd %q: got %s (%s), want approve (cd is alwaysSafe)", cmd, got.Decision, got.Reason)
		}
	}
}

// TestSafecmds_Bgcheck_Approve pins bgcheck's membership in the alwaysSafe set
// (safecmds.go): it is a status probe (ps + tail only) designed for blanket
// approval, the same class as ps/pgrep. Every args shape below Approves
// because alwaysSafe short-circuits before any argument inspection.
func TestSafecmds_Bgcheck_Approve(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	commands := []string{
		"bgcheck",
		"bgcheck -n 20 NAME",
		"bgcheck --dir /tmp/x NAME",
	}
	for _, cmd := range commands {
		input := &hookio.HookInput{
			ToolName:  "Bash",
			CWD:       "/home/user/project",
			ToolInput: mustJSON(map[string]string{"command": cmd}),
		}
		got := hookio.Verdict(r.Evaluate(input))
		if got.Decision != hookio.Approve {
			t.Errorf("cmd %q: got %s (%s), want approve (bgcheck is alwaysSafe)", cmd, got.Decision, got.Reason)
		}
	}
}

// TestSafecmds_Bgwait_Approve pins bgwait's membership in the alwaysSafe set
// (pg2-027m0): the blocking, read-only sibling of bgcheck, approved wherever
// bgcheck is.
func TestSafecmds_Bgwait_Approve(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	commands := []string{
		"bgwait NAME",
		"bgwait --timeout 120 NAME",
		"bgwait -t 60 -n 40 NAME",
		"bgwait --dir /tmp/x NAME",
	}
	for _, cmd := range commands {
		input := &hookio.HookInput{
			ToolName:  "Bash",
			CWD:       "/home/user/project",
			ToolInput: mustJSON(map[string]string{"command": cmd}),
		}
		got := hookio.Verdict(r.Evaluate(input))
		if got.Decision != hookio.Approve {
			t.Errorf("cmd %q: got %s (%s), want approve (bgwait is alwaysSafe)", cmd, got.Decision, got.Reason)
		}
	}
}

// TestSafecmds_Set_Approve pins `set`'s membership in the alwaysSafe set
// (pg2-uejmb, root-caused from a real corpus row where a `set -e` preamble
// leaf had no rule claim it, dragging an otherwise-safe compound command to
// abstain and on to an auto-mode classifier denial). Unlike declare/typeset
// (deliberately excluded, pg2-c2non), bash's `set` has no NAME=VALUE
// assignment form, so there is no env-var-injector-guard bypass to reopen.
func TestSafecmds_Set_Approve(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	commands := []string{
		"set",
		"set -e",
		"set -eu",
		"set -euo pipefail",
		"set -x",
		"set +H",
		"set --",
		"set -- a b c",
	}
	for _, cmd := range commands {
		input := &hookio.HookInput{
			ToolName:  "Bash",
			CWD:       "/home/user/project",
			ToolInput: mustJSON(map[string]string{"command": cmd}),
		}
		got := hookio.Verdict(r.Evaluate(input))
		if got.Decision != hookio.Approve {
			t.Errorf("cmd %q: got %s (%s), want approve (set is alwaysSafe)", cmd, got.Decision, got.Reason)
		}
	}
}

// TestSafecmds_Shift_Approve is the pg2-xu4aq regression guard for shift's
// membership in alwaysSafe: it only mutates the invoking shell's own
// positional-parameter list, and its sole optional operand is a shift COUNT,
// never a file/path — so it is unconditionally safe, the same class as
// break/continue/return/exit (TestSafecmds_ReadAndControlFlow_AlwaysSafe).
// Covers a bare form, an explicit count, and an if/then/fi control-flow
// context (mirroring TestSafecmds_ReadAndControlFlow_AlwaysSafe's choice of
// if/then/fi over case/while, which this rule engine's leaf-walker does not
// see into — a pre-existing, unrelated cmdparse gap, not in scope here). The
// bare form is the exact shape pg2-amzvw's plugin-conformance-check flagged,
// extracted from the case-in-while argument-parsing loop this repo's
// bash-scripting skill prescribes
// (claude-marketplace/bash-scripting/skills/bash-scripting/SKILL.md).
func TestSafecmds_Shift_Approve(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	commands := []string{
		"shift",
		"shift 2",
		"if true; then shift; fi",
	}
	for _, cmd := range commands {
		input := &hookio.HookInput{
			ToolName:  "Bash",
			CWD:       "/home/user/project",
			ToolInput: mustJSON(map[string]string{"command": cmd}),
		}
		got := hookio.Verdict(r.Evaluate(input))
		if got.Decision != hookio.Approve {
			t.Errorf("cmd %q: got %s (%s), want approve (shift is alwaysSafe)", cmd, got.Decision, got.Reason)
		}
	}
}

// TestSafecmds_Bgrun_NotSafe confirms bgrun — the launcher bgcheck probes,
// which unwraps at the cmdparse layer instead (commandRunnerPrefixes) — is
// deliberately absent from every map this rule consults. If it were added
// here, safe-commands would approve `bgrun x -- <payload>` UNCONDITIONALLY
// before cmdparse's own unwrap of the payload could ever be reached by a
// downstream rule, which is exactly the permission-laundering hole this file
// must not open. A bare `bgrun` (no payload, so cmdparse cannot unwrap it —
// see TestUnwrapCommand_CommandRunnerPrefixes's conservative cases) must fall
// through to the unknown-command abstain, not Approve.
func TestSafecmds_Bgrun_NotSafe(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	input := &hookio.HookInput{
		ToolName:  "Bash",
		CWD:       "/home/user/project",
		ToolInput: mustJSON(map[string]string{"command": "bgrun name"}),
	}
	got := hookio.Verdict(r.Evaluate(input))
	if got.Decision == hookio.Approve {
		t.Errorf("cmd %q: got approve, want NOT approve (bgrun must not be in the safe set)", "bgrun name")
	}
}

// TestSafecmds_DataLeavesAreNeverJudgedAsCommands is the pg2-0h53n regression
// guard: cmdparse's emitDataSpan produces DATA leaves (PipelineID -1, no
// Executable) for a `for` word list, a `case` subject word, and an
// arithmetic/test/let command's embedded substitution — these are merged into
// the SAME ParsedCommand slice safecmds walks (shellparse.go:150), and MUST
// be skipped rather than treated as an unrecognized command. Before this fix,
// filepath.Base("") == "." missed every safe-command map and fell through to
// the "unknown command" abstain, dragging the WHOLE compound down even when
// every real command leaf was safe-listed — verified pre-fix: `for i in 1;
// do true; done` abstained despite `true` being alwaysSafe.
func TestSafecmds_DataLeavesAreNeverJudgedAsCommands(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	commands := []string{
		// for: the word list ("1", "a b c") is the data leaf.
		"for i in 1; do true; done",
		"for i in a b c; do echo $i; done",
		"for i in 1 2; do true; true; done",
		// case: the subject word ("$x") is the data leaf.
		"case $x in a) true;; *) false;; esac",
		// arithmetic/test/let: pure data leaves, no command of their own.
		"(( 1 + 1 )); true",
		"[[ -n foo ]] && true",
	}
	for _, cmd := range commands {
		input := &hookio.HookInput{
			ToolName:  "Bash",
			CWD:       "/home/user/project",
			ToolInput: mustJSON(map[string]string{"command": cmd}),
		}
		got := hookio.Verdict(r.Evaluate(input))
		if got.Decision != hookio.Approve {
			t.Errorf("cmd %q: got %s (%s), want approve (data leaf must not abstain the compound)", cmd, got.Decision, got.Reason)
		}
	}
}

// TestSafecmds_ReadAndControlFlow_AlwaysSafe is the pg2-lpcpn regression guard
// for read/break/continue/return/exit's membership in alwaysSafe: none of the
// five has a file-operand form (read only ever consumes stdin or an fd via
// -u; the other four are pure shell control-flow keywords), so all five are
// unconditionally safe rather than needing safeReadCmds' zone check. Covers
// both a bare form and a control-flow context (an if/then/fi wrapping the
// leaf), mirroring TestSafecmds_AlwaysSafe_Approve's table shape.
//
// Uses if/then/fi, NOT for/do/done, for the control-flow cases: a `for`
// loop's body is opaque to this rule engine's leaf-walker regardless of
// content — verified independently that even the long-established alwaysSafe
// members `true`/`echo` abstain when wrapped in `for i in 1; do ...; done`,
// while the identical wrapping in `if true; then ...; fi` walks correctly.
// That is a pre-existing, unrelated gap in cmdparse's control-flow handling,
// not something this change introduces or is in scope to fix (tracked
// separately, same "own investigation, don't bundle" treatment this bead
// already gives the quoted-argument parser issue) — filed as pg2-1m8en
// (closed; root cause folded into pg2-0h53n).
func TestSafecmds_ReadAndControlFlow_AlwaysSafe(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	commands := []string{
		// read: bare and piped from stdin — no file operand.
		"read x",
		"read -r x",
		"echo hi | read x",
		// break/continue/return/exit: bare.
		"break",
		"continue",
		"return",
		"exit",
		"exit 0",
		// Same five in a control-flow context.
		"true; break",
		"if true; then break; fi",
		"if true; then continue; fi",
		"if true; then read x; fi",
		"if true; then return; fi",
		"if true; then exit 1; fi",
	}
	for _, cmd := range commands {
		input := &hookio.HookInput{
			ToolName:  "Bash",
			CWD:       "/home/user/project",
			ToolInput: mustJSON(map[string]string{"command": cmd}),
		}
		got := hookio.Verdict(r.Evaluate(input))
		if got.Decision != hookio.Approve {
			t.Errorf("cmd %q: got %s (%s), want approve", cmd, got.Decision, got.Reason)
		}
	}
}

// TestSafecmds_Paste_Commands is the pg2-lpcpn regression guard for paste's
// membership in safeReadCmds (a pure stdin/stdout transform like base64/xxd/jq,
// but one that also accepts file operands and prints their content — so it
// needs the same zone check base64 already gets, not alwaysSafe). Mirrors
// TestSafecmds_Base64_Commands' table shape exactly.
func TestSafecmds_Paste_Commands(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	cases := []struct {
		cmd  string
		want hookio.Decision
	}{
		// paste with a project-zone file operand approves, same as base64/xxd/cat.
		{"paste /home/user/project/a.txt /home/user/project/b.txt", hookio.Approve},
		{"paste -d, /home/user/project/a.txt /home/user/project/b.txt", hookio.Approve},
		// paste on an out-of-zone path defers, same as base64/xxd/cat on /etc/shadow.
		{"paste /etc/shadow", hookio.NoOpinion},
		{"paste /home/user/project/a.txt /etc/shadow", hookio.NoOpinion},
	}
	for _, c := range cases {
		input := &hookio.HookInput{ToolName: "Bash", CWD: "/home/user/project", ToolInput: mustJSON(map[string]string{"command": c.cmd})}
		if got := hookio.Verdict(r.Evaluate(input)); got.Decision != c.want {
			t.Errorf("cmd %q: got %s (%s), want %s", c.cmd, got.Decision, got.Reason, c.want)
		}
	}
}

// TestSafecmds_Base64_Commands is the pg2-51v0k regression guard for base64's
// membership in safeReadCmds (safecmds.go's `alwaysSafe`-vs-`safeReadCmds`
// doc on the "base64" entry explains why it landed in THIS map, not
// alwaysSafe: unlike a zero-filesystem-access command, base64 accepts a file
// operand and prints that file's content, so it needs the same zone check
// cat/xxd/jq already get). Mirrors TestSafecmds_Pg2_5k6pu_Commands' table
// shape for xxd, which is the closest existing precedent for a safeReadCmds
// member with the same "no-operand vs. project-path vs. out-of-zone-path"
// cases.
func TestSafecmds_Base64_Commands(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	cases := []struct {
		cmd  string
		want hookio.Decision
	}{
		// base64 with no file operand (encode or decode) reads only stdin —
		// no path candidate for readPathIssue to check at all.
		{"base64", hookio.Approve},
		{"base64 -d", hookio.Approve},
		{"echo hi | base64", hookio.Approve},
		{"echo aGkK | base64 -d", hookio.Approve},
		// base64 with a project-zone file operand approves, same as xxd/cat.
		{"base64 /home/user/project/data.bin", hookio.Approve},
		{"base64 -d /home/user/project/data.b64", hookio.Approve},
		// base64 on an out-of-zone path defers, same as xxd/cat on /etc/shadow.
		{"base64 /etc/shadow", hookio.NoOpinion},
		{"base64 -d /etc/shadow", hookio.NoOpinion},
	}
	for _, c := range cases {
		input := &hookio.HookInput{ToolName: "Bash", CWD: "/home/user/project", ToolInput: mustJSON(map[string]string{"command": c.cmd})}
		if got := hookio.Verdict(r.Evaluate(input)); got.Decision != c.want {
			t.Errorf("cmd %q: got %s (%s), want %s", c.cmd, got.Decision, got.Reason, c.want)
		}
	}
}

// TestSafecmds_Compound_JqAndBase64_Approve covers the idiom pg2-51v0k was
// filed for — decoding a GitHub API file-content response
// (`gh api ... --jq .content && base64 -d`) — mirroring
// TestSafecmds_Compound_JqAndYq_ProjectPaths_Approve's two-safe-leaves shape.
//
// The literal `gh api ... && base64 -d` string is NOT used here: safecmds'
// Evaluate walks every leaf of a compound command and returns NotApplicable
// as soon as ONE leaf is outside its own jurisdiction (safecmds does not
// recognize "gh" at all — that leaf belongs to the separate gh rule module),
// so this rule in isolation would report NotApplicable for that exact string
// regardless of whether base64 is safe-listed, proving nothing about this
// change. The overall multi-module chain verdict for a `gh ... && base64 -d`
// command is an ENGINE-level aggregation across rule modules, out of this
// package's test scope — matching this ticket's own fallback guidance to
// test the base64 leaf's resolution within safecmds' actual jurisdiction.
// jq is the stand-in leaf here because, like "gh api ... --jq .content", it
// is a safecmds-recognized read command producing the text base64 decodes.
func TestSafecmds_Compound_JqAndBase64_Approve(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	input := &hookio.HookInput{
		ToolName:  "Bash",
		CWD:       "/home/user/project",
		ToolInput: mustJSON(map[string]string{"command": "jq -r '.content' /home/user/project/response.json && base64 -d"}),
	}
	got := hookio.Verdict(r.Evaluate(input))
	if got.Decision != hookio.Approve {
		t.Errorf("jq --jq-style-content && base64 -d: got %s (%s), want approve", got.Decision, got.Reason)
	}
}

func TestSafecmds_JqWithProjectPath_Approve(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	input := &hookio.HookInput{
		ToolName:  "Bash",
		CWD:       "/home/user/project",
		ToolInput: mustJSON(map[string]string{"command": "jq . /home/user/project/package.json"}),
	}
	got := hookio.Verdict(r.Evaluate(input))
	if got.Decision != hookio.Approve {
		t.Errorf("jq with project path: got %s, want approve", got.Decision)
	}
}

func TestSafecmds_JqWithNoPaths_Approve(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	input := &hookio.HookInput{
		ToolName:  "Bash",
		CWD:       "/home/user/project",
		ToolInput: mustJSON(map[string]string{"command": "jq ."}),
	}
	got := hookio.Verdict(r.Evaluate(input))
	if got.Decision != hookio.Approve {
		t.Errorf("jq with no paths: got %s, want approve", got.Decision)
	}
}

func TestSafecmds_CatEtcPasswd_Abstain(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	input := &hookio.HookInput{
		ToolName:  "Bash",
		CWD:       "/home/user/project",
		ToolInput: mustJSON(map[string]string{"command": "cat /etc/passwd"}),
	}
	got := hookio.Verdict(r.Evaluate(input))
	if got.Decision != hookio.NoOpinion {
		t.Errorf("cat /etc/passwd: got %s, want abstain", got.Decision)
	}
}

func TestSafecmds_Rm_Abstain(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	input := &hookio.HookInput{
		ToolName:  "Bash",
		CWD:       "/home/user/project",
		ToolInput: mustJSON(map[string]string{"command": "rm -rf /"}),
	}
	got := hookio.Verdict(r.Evaluate(input))
	if got.Decision != hookio.NoOpinion {
		t.Errorf("rm -rf /: got %s, want abstain", got.Decision)
	}
}

// TestSafecmds_LooksLikePath_TildeUser is the tc-fielf regression: a "~user"
// argument (tilde + username, no slash) is path-shaped and MUST be classified so
// the zone check runs. Before this bead looksLikePath matched bare "~" and "~/..."
// (tc-sfpto) but NOT "~user", so `rm -rf ~someuser` was never classified and
// slipped through as safe. Bare "~" and "~/..." MUST stay path-shaped too.
func TestSafecmds_LooksLikePath_TildeUser(t *testing.T) {
	t.Parallel()
	tests := []struct {
		arg  string
		want bool
	}{
		{"~someuser", true},        // tc-fielf: the gap
		{"~someuser/config", true}, // ~user with a trailing path
		{"~root", true},
		{"~", true},           // bare ~ (tc-sfpto) still path-shaped
		{"~/x", true},         // ~/... still path-shaped
		{"/etc/passwd", true}, // sanity: absolute path
		// pg2-ujuda: a bare relative filename IS now path-shaped too — cleanPath
		// resolves it against CWD exactly like a prefixed path, so the
		// zone/writability check now actually runs on it (see looksLikePath's
		// delegate, cmdparse.LooksLikePath, for the full rationale).
		{"README.md", true},
	}
	for _, tt := range tests {
		if got := looksLikePath(tt.arg); got != tt.want {
			t.Errorf("looksLikePath(%q) = %v, want %v", tt.arg, got, tt.want)
		}
	}
}

// TestSafecmds_RmTildeUser_Abstain pins the end-to-end tc-fielf behavior: because
// "~someuser" is now path-shaped and resolves to an UNKNOWN zone (unknown user ->
// cleanPath returns "" -> PathUnknown; a known user's home is also outside every
// writable zone), `rm -rf ~someuser` is NOT auto-approved.
func TestSafecmds_RmTildeUser_Abstain(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	input := &hookio.HookInput{
		ToolName:  "Bash",
		CWD:       "/home/user/project",
		ToolInput: mustJSON(map[string]string{"command": "rm -rf ~someuser"}),
	}
	got := hookio.Verdict(r.Evaluate(input))
	if got.Decision != hookio.NoOpinion {
		t.Errorf("rm -rf ~someuser: got %s (%s), want abstain", got.Decision, got.Reason)
	}
}

func TestSafecmds_Ls_Approve(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	input := &hookio.HookInput{
		ToolName:  "Bash",
		CWD:       "/home/user/project",
		ToolInput: mustJSON(map[string]string{"command": "ls"}),
	}
	got := hookio.Verdict(r.Evaluate(input))
	if got.Decision != hookio.Approve {
		t.Errorf("ls: got %s, want approve", got.Decision)
	}
}

func TestSafecmds_HeadProjectFile_Approve(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	input := &hookio.HookInput{
		ToolName:  "Bash",
		CWD:       "/home/user/project",
		ToolInput: mustJSON(map[string]string{"command": "head -20 /home/user/project/README.md"}),
	}
	got := hookio.Verdict(r.Evaluate(input))
	if got.Decision != hookio.Approve {
		t.Errorf("head -20 project README: got %s, want approve", got.Decision)
	}
}

// TestSafecmds_WholeCompoundDirectAbstainsAtAssignmentLeaf pins the boundary that
// makes the in-command-literal tests below set InCommandVars explicitly rather
// than feed a raw "D=/x; cmd $D/y" compound straight to Evaluate. Unlike
// envvars'/primarycommit's own loops — which `continue` past a leaf they don't
// own — this rule's loop treats EVERY leaf as a command it must recognize or defer
// on, and a bare assignment leaf's Executable is "" (filepath.Base("") == "."),
// which matches none of this file's command maps and falls through to the
// unconditional "Unknown command" NotApplicable. So a direct multi-leaf compound
// abstains on the FIRST (assignment) leaf and never even reaches the read command
// on the second — proven here so a future reader does not "fix" the tests below to
// use the more obviously-realistic compound and then wonder why they pass for the
// wrong reason (the read leaf was never evaluated at all).
//
// In production this never matters: the ENGINE splits an expression into leaves
// itself and only ever calls a rule's Evaluate with ONE leaf's raw text at a time
// (internal/engine/engine.go's EvaluateExpression), with InCommandVars already
// computed from the OTHER leaves and attached to that single-leaf synthetic
// HookInput — exactly what the tests below simulate directly.
func TestSafecmds_WholeCompoundDirectAbstainsAtAssignmentLeaf(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	input := &hookio.HookInput{
		ToolName:  "Bash",
		CWD:       "/home/user/project",
		ToolInput: mustJSON(map[string]string{"command": `D=/home/user/project; cat $D/README.md`}),
	}
	got := hookio.Verdict(r.Evaluate(input))
	if got.Decision != hookio.NoOpinion {
		t.Errorf("whole compound fed directly: got %s (%s), want abstain (bails at the bare-assignment leaf, never reaches `cat`)", got.Decision, got.Reason)
	}
}

// TestSafecmds_InCommandLiteralRelief_Approve is pg2-yeli3's fix: readPathIssue's
// $VAR/${VAR}/$D-prefixed-path refusal is no longer unconditional when the SAME
// command's own earlier text assigns that name a fully-literal value (the
// pg2-wq3ki InCommandVars/ExpandInCommand seam, threaded in via
// primarycommit.LeafVars exactly as envvars' preservesCallerValue (pg2-qhhil) and
// primarycommit's own inspectCommit (pg2-eqacu) already do it).
//
// Each case sets InCommandVars directly and hands ToolInput ONLY the read leaf —
// precisely what the real engine synthesizes per leaf (see
// TestSafecmds_WholeCompoundDirectAbstainsAtAssignmentLeaf for why the whole
// compound cannot be fed directly here instead).
func TestSafecmds_InCommandLiteralRelief_Approve(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	vars := map[string]string{
		"D": "/home/user/project",
		"S": "/home/user/project",
	}
	// The measured idiom, across several of the safeReadCmds family — proof this
	// lands at the shared choke point (readPathIssue), not one tool.
	cases := []struct {
		name string
		cmd  string
	}{
		{"sed, embedded path", `sed -n '1,5p' "$D/scripts/foo.sh"`},
		{"sed, the bead's scratchpad idiom", `sed -n '1,5p' $S/flakecheck.final.log`},
		{"cat, embedded path", `cat $D/README.md`},
		{"cat, bare var", `cat $S`},
		{"head, embedded path", `head -5 $D/go.mod`},
		{"tail, embedded path", `tail -5 $D/go.mod`},
		{"grep, embedded path", `grep -n module $D/go.mod`},
		{"wc, embedded path", `wc -l $D/go.mod`},
		{"braced form", `cat ${D}/go.mod`},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			input := &hookio.HookInput{
				ToolName:      "Bash",
				CWD:           "/home/user/project",
				ToolInput:     mustJSON(map[string]string{"command": tt.cmd}),
				InCommandVars: vars,
			}
			got := hookio.Verdict(r.Evaluate(input))
			if got.Decision != hookio.Approve {
				t.Errorf("cmd %q: got %s (%s), want approve (in-command literal should resolve)", tt.cmd, got.Decision, got.Reason)
			}
		})
	}
}

// TestSafecmds_InCommandLiteralRelief_AmbientStaysAbstain is the required
// companion: a variable NOT assigned anywhere in this command's own text (the
// ordinary case, InCommandVars absent or simply missing that name) MUST keep
// abstaining exactly as pg2-2ke04 left it — this relief must not widen into a
// blanket "trust any $VAR" shape.
func TestSafecmds_InCommandLiteralRelief_AmbientStaysAbstain(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	cases := []struct {
		name string
		cmd  string
		vars map[string]string
	}{
		{"no InCommandVars at all", "cat $PWD/foo", nil},
		{"sed, ambient var", "sed -n '1,5p' $PWD/foo", nil},
		{"name simply never assigned", "cat $F", map[string]string{"OTHER": "/home/user/project"}},
		// pg2-wq3ki's seam is deliberately ONE-HOP: S=$D (D itself a literal) is
		// NOT a literal scalar assignment (its own RHS is an expansion), so
		// cmdparse.InCommandVars never binds S at all — this is the documented,
		// fail-safe scope boundary, not a bug, and it must stay unresolved.
		{"chained var-to-var is out of scope", "cat $S/README.md", map[string]string{"D": "/home/user/project"}},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			input := &hookio.HookInput{
				ToolName:      "Bash",
				CWD:           "/home/user/project",
				ToolInput:     mustJSON(map[string]string{"command": tt.cmd}),
				InCommandVars: tt.vars,
			}
			got := hookio.Verdict(r.Evaluate(input))
			if got.Decision != hookio.NoOpinion {
				t.Errorf("cmd %q: got %s (%s), want abstain (unresolvable in-command)", tt.cmd, got.Decision, got.Reason)
			}
			if !strings.Contains(got.Reason, "dynamically-expanded path arg") {
				t.Errorf("cmd %q: reason %q does not name the dynamic-expansion refusal", tt.cmd, got.Reason)
			}
		})
	}
}

// TestSafecmds_InCommandLiteralRelief_ResolvedDangerousLiteralStillAbstains
// proves the relief cannot become a bypass: a $VAR that DOES resolve, to a path
// this rule would refuse if it had been spelled literally, MUST reach the exact
// same verdict — same Decision, same reason — as the literal spelling. The
// resolved value is routed through readPathIssue's ordinary
// looksLikePath+CanRead() check, not a weaker one.
func TestSafecmds_InCommandLiteralRelief_ResolvedDangerousLiteralStillAbstains(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)

	literalInput := &hookio.HookInput{ToolName: "Bash", CWD: "/home/user/project", ToolInput: mustJSON(map[string]string{"command": "cat /etc/shadow"})}
	literalGot := hookio.Verdict(r.Evaluate(literalInput))
	if literalGot.Decision != hookio.NoOpinion {
		t.Fatalf("sanity: cat /etc/shadow got %s, want abstain", literalGot.Decision)
	}

	resolvedInput := &hookio.HookInput{
		ToolName:      "Bash",
		CWD:           "/home/user/project",
		ToolInput:     mustJSON(map[string]string{"command": "cat $V"}),
		InCommandVars: map[string]string{"V": "/etc/shadow"},
	}
	resolvedGot := hookio.Verdict(r.Evaluate(resolvedInput))
	if resolvedGot.Decision != literalGot.Decision {
		t.Errorf("V=/etc/shadow; cat $V got %s (%s), want the SAME verdict as literal `cat /etc/shadow` (%s)",
			resolvedGot.Decision, resolvedGot.Reason, literalGot.Decision)
	}
	if resolvedGot.Reason != literalGot.Reason {
		t.Errorf("V=/etc/shadow; cat $V reason %q, want the IDENTICAL reason text literal `cat /etc/shadow` gets (%q) — the relief must judge the resolved literal through the same check, not a bespoke one",
			resolvedGot.Reason, literalGot.Reason)
	}
}

// TestSafecmds_InCommandLiteralRelief_WritePathUnaffected pins the bead's other
// explicit "MUST NOT change": the relief is scoped to the READ guard
// (readPathIssue) only. The WRITE guard (argsHaveDynamicExpansion /
// hasUnsafeWritePath) never receives `vars` and stays exactly as it was — a
// write's dynamically-expanded path arg must keep abstaining even when the SAME
// variable is fully resolvable in-command.
func TestSafecmds_InCommandLiteralRelief_WritePathUnaffected(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	input := &hookio.HookInput{
		ToolName:      "Bash",
		CWD:           "/home/user/project",
		ToolInput:     mustJSON(map[string]string{"command": "rm $D/build"}),
		InCommandVars: map[string]string{"D": "/home/user/project"},
	}
	got := hookio.Verdict(r.Evaluate(input))
	if got.Decision != hookio.NoOpinion {
		t.Errorf("rm $D/build (D resolvable in-command): got %s (%s), want abstain — the write guard must stay unaffected by this bead", got.Decision, got.Reason)
	}
}

func TestSafecmds_Name(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	if got := r.Name(); got != "safe-commands" {
		t.Errorf("Name() = %q, want safe-commands", got)
	}
}

func TestSafecmds_Compound_EchoAndRm_Abstain(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	input := &hookio.HookInput{
		ToolName:  "Bash",
		CWD:       "/home/user/project",
		ToolInput: mustJSON(map[string]string{"command": "echo hello && rm -rf /"}),
	}
	got := hookio.Verdict(r.Evaluate(input))
	if got.Decision != hookio.NoOpinion {
		t.Errorf("echo hello && rm -rf /: got %s, want abstain (rm is unknown)", got.Decision)
	}
}

func TestSafecmds_Compound_EchoAndCatEtcPasswd_Abstain(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	input := &hookio.HookInput{
		ToolName:  "Bash",
		CWD:       "/home/user/project",
		ToolInput: mustJSON(map[string]string{"command": "echo hello && cat /etc/passwd"}),
	}
	got := hookio.Verdict(r.Evaluate(input))
	if got.Decision != hookio.NoOpinion {
		t.Errorf("echo hello && cat /etc/passwd: got %s, want abstain (cat with unsafe path)", got.Decision)
	}
}

func TestSafecmds_Compound_EchoAndLs_Approve(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	input := &hookio.HookInput{
		ToolName:  "Bash",
		CWD:       "/home/user/project",
		ToolInput: mustJSON(map[string]string{"command": "echo hello && ls"}),
	}
	got := hookio.Verdict(r.Evaluate(input))
	if got.Decision != hookio.Approve {
		t.Errorf("echo hello && ls: got %s, want approve", got.Decision)
	}
}

func TestSafecmds_Compound_JqAndYq_ProjectPaths_Approve(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	input := &hookio.HookInput{
		ToolName:  "Bash",
		CWD:       "/home/user/project",
		ToolInput: mustJSON(map[string]string{"command": "jq '.name' /home/user/project/file.json && yq '.v' /home/user/project/other.yaml"}),
	}
	got := hookio.Verdict(r.Evaluate(input))
	if got.Decision != hookio.Approve {
		t.Errorf("jq+yq with project paths: got %s, want approve", got.Decision)
	}
}

func TestSafecmds_RmProjectPath_Approve(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	input := &hookio.HookInput{
		ToolName:  "Bash",
		CWD:       "/home/user/project",
		ToolInput: mustJSON(map[string]string{"command": "rm /home/user/project/tmp/file.txt"}),
	}
	got := hookio.Verdict(r.Evaluate(input))
	if got.Decision != hookio.Approve {
		t.Errorf("rm project path: got %s, want approve", got.Decision)
	}
}

func TestSafecmds_RmNixStore_Abstain(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	input := &hookio.HookInput{
		ToolName:  "Bash",
		CWD:       "/home/user/project",
		ToolInput: mustJSON(map[string]string{"command": "rm /nix/store/abc123/bin/foo"}),
	}
	got := hookio.Verdict(r.Evaluate(input))
	if got.Decision != hookio.NoOpinion {
		t.Errorf("rm nix store (read-only): got %s, want abstain", got.Decision)
	}
}

func TestSafecmds_CatNixStore_Approve(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	input := &hookio.HookInput{
		ToolName:  "Bash",
		CWD:       "/home/user/project",
		ToolInput: mustJSON(map[string]string{"command": "cat /nix/store/abc123/bin/foo"}),
	}
	got := hookio.Verdict(r.Evaluate(input))
	if got.Decision != hookio.Approve {
		t.Errorf("cat nix store (read-only): got %s, want approve", got.Decision)
	}
}

func TestSafecmds_CpReadToWrite_Approve(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	input := &hookio.HookInput{
		ToolName:  "Bash",
		CWD:       "/home/user/project",
		ToolInput: mustJSON(map[string]string{"command": "cp /nix/store/abc123/file.txt /home/user/project/dest.txt"}),
	}
	got := hookio.Verdict(r.Evaluate(input))
	if got.Decision != hookio.Approve {
		t.Errorf("cp read-only source to writable dest: got %s, want approve", got.Decision)
	}
}

func TestSafecmds_CpWriteToReadOnly_Abstain(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	input := &hookio.HookInput{
		ToolName:  "Bash",
		CWD:       "/home/user/project",
		ToolInput: mustJSON(map[string]string{"command": "cp /home/user/project/file.txt /nix/store/abc123/dest.txt"}),
	}
	got := hookio.Verdict(r.Evaluate(input))
	if got.Decision != hookio.NoOpinion {
		t.Errorf("cp to read-only dest: got %s, want abstain", got.Decision)
	}
}

func TestSafecmds_MvProjectPath_Approve(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	input := &hookio.HookInput{
		ToolName:  "Bash",
		CWD:       "/home/user/project",
		ToolInput: mustJSON(map[string]string{"command": "mv /home/user/project/old.txt /home/user/project/new.txt"}),
	}
	got := hookio.Verdict(r.Evaluate(input))
	if got.Decision != hookio.Approve {
		t.Errorf("mv within project: got %s, want approve", got.Decision)
	}
}

func TestSafecmds_TouchProjectPath_Approve(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	input := &hookio.HookInput{
		ToolName:  "Bash",
		CWD:       "/home/user/project",
		ToolInput: mustJSON(map[string]string{"command": "touch /home/user/project/newfile.txt"}),
	}
	got := hookio.Verdict(r.Evaluate(input))
	if got.Decision != hookio.Approve {
		t.Errorf("touch project path: got %s, want approve", got.Decision)
	}
}

func TestSafecmds_SedInPlace_WritePath_Approve(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	input := &hookio.HookInput{
		ToolName:  "Bash",
		CWD:       "/home/user/project",
		ToolInput: mustJSON(map[string]string{"command": "sed -i 's/foo/bar/' /home/user/project/file.txt"}),
	}
	got := hookio.Verdict(r.Evaluate(input))
	if got.Decision != hookio.Approve {
		t.Errorf("sed -i project path: got %s, want approve", got.Decision)
	}
}

func TestSafecmds_SedInPlace_ReadOnlyPath_Abstain(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	input := &hookio.HookInput{
		ToolName:  "Bash",
		CWD:       "/home/user/project",
		ToolInput: mustJSON(map[string]string{"command": "sed -i 's/foo/bar/' /nix/store/abc123/file.txt"}),
	}
	got := hookio.Verdict(r.Evaluate(input))
	if got.Decision != hookio.NoOpinion {
		t.Errorf("sed -i read-only path: got %s, want abstain", got.Decision)
	}
}

func TestSafecmds_SedNoInPlace_ReadOnlyPath_Approve(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	input := &hookio.HookInput{
		ToolName:  "Bash",
		CWD:       "/home/user/project",
		ToolInput: mustJSON(map[string]string{"command": "sed 's/foo/bar/' /nix/store/abc123/file.txt"}),
	}
	got := hookio.Verdict(r.Evaluate(input))
	if got.Decision != hookio.Approve {
		t.Errorf("sed (no -i) read-only path: got %s, want approve", got.Decision)
	}
}

func TestSafecmds_RmTmpPath_Approve(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	input := &hookio.HookInput{
		ToolName:  "Bash",
		CWD:       "/home/user/project",
		ToolInput: mustJSON(map[string]string{"command": "rm /tmp/scratch.txt"}),
	}
	got := hookio.Verdict(r.Evaluate(input))
	if got.Decision != hookio.Approve {
		t.Errorf("rm /tmp (writable): got %s, want approve", got.Decision)
	}
}

func TestSafecmds_NewCommands(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/tmp/project")
	r := New(pe)
	tests := []struct {
		name    string
		command string
		want    hookio.Decision
	}{
		{"df", "df -h", hookio.Approve},
		{"du in project", "du -sh /tmp/project/src", hookio.Approve},
		{"where", "where go", hookio.Approve},
		{"readlink in project", "readlink /tmp/project/link", hookio.Approve},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			input := &hookio.HookInput{ToolName: "Bash", ToolInput: mustJSON(map[string]string{"command": tt.command})}
			got := hookio.Verdict(r.Evaluate(input))
			if got.Decision != tt.want {
				t.Errorf("Decision = %v, want %v", got.Decision, tt.want)
			}
		})
	}
}

func TestSafecmds_GrepNixVarProfiles_Approve(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	input := &hookio.HookInput{
		ToolName:  "Bash",
		CWD:       "/home/user/project",
		ToolInput: mustJSON(map[string]string{"command": `grep -rn "vscodeProfiles" /nix/var/nix/profiles/system-461-link/user/ 2>/dev/null | head -10`}),
	}
	got := hookio.Verdict(r.Evaluate(input))
	if got.Decision != hookio.Approve {
		t.Errorf("grep on /nix/var/nix/profiles: got %s, want approve", got.Decision)
	}
}

func TestSafecmds_LsNixVarProfiles_Approve(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	input := &hookio.HookInput{
		ToolName:  "Bash",
		CWD:       "/home/user/project",
		ToolInput: mustJSON(map[string]string{"command": "ls /nix/var/nix/profiles/system-461-link/user/"}),
	}
	got := hookio.Verdict(r.Evaluate(input))
	if got.Decision != hookio.Approve {
		t.Errorf("ls on /nix/var/nix/profiles: got %s, want approve", got.Decision)
	}
}

func TestSafecmds_HeadNixVarProfiles_Approve(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	input := &hookio.HookInput{
		ToolName:  "Bash",
		CWD:       "/home/user/project",
		ToolInput: mustJSON(map[string]string{"command": "head -20 /nix/var/nix/profiles/system-461-link/user/some-file"}),
	}
	got := hookio.Verdict(r.Evaluate(input))
	if got.Decision != hookio.Approve {
		t.Errorf("head on /nix/var/nix/profiles: got %s, want approve", got.Decision)
	}
}

func TestSafecmds_Pgrep_Approve(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	input := &hookio.HookInput{
		ToolName:  "Bash",
		CWD:       "/home/user/project",
		ToolInput: mustJSON(map[string]string{"command": "pgrep -f claude"}),
	}
	got := hookio.Verdict(r.Evaluate(input))
	if got.Decision != hookio.Approve {
		t.Errorf("pgrep: got %s, want approve", got.Decision)
	}
}

func TestSafecmds_ReadlinkNixVar_Approve(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	input := &hookio.HookInput{
		ToolName:  "Bash",
		CWD:       "/home/user/project",
		ToolInput: mustJSON(map[string]string{"command": "readlink /nix/var/nix/profiles/system-461-link"}),
	}
	got := hookio.Verdict(r.Evaluate(input))
	if got.Decision != hookio.Approve {
		t.Errorf("readlink on /nix/var: got %s, want approve", got.Decision)
	}
}

func TestSafecmds_RmNixVar_Abstain(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	input := &hookio.HookInput{
		ToolName:  "Bash",
		CWD:       "/home/user/project",
		ToolInput: mustJSON(map[string]string{"command": "rm /nix/var/nix/profiles/some-link"}),
	}
	got := hookio.Verdict(r.Evaluate(input))
	if got.Decision != hookio.NoOpinion {
		t.Errorf("rm on /nix/var (read-only): got %s, want abstain", got.Decision)
	}
}

func TestSafecmds_Help_CommandOnly_Approve(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	approve := []string{
		"unknowncmd --help",
		"docker --help",
		"nix --help",
		"kubectl --help",
	}
	for _, cmd := range approve {
		input := &hookio.HookInput{
			ToolName:  "Bash",
			CWD:       "/home/user/project",
			ToolInput: mustJSON(map[string]string{"command": cmd}),
		}
		got := hookio.Verdict(r.Evaluate(input))
		if got.Decision != hookio.Approve {
			t.Errorf("cmd %q: got %s, want approve", cmd, got.Decision)
		}
	}
}

func TestSafecmds_Help_SubcommandKnown_Approve(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	approve := []string{
		"kubectl apply --help",
		"git rebase --help",
		"docker build --help",
		"nix flake --help",
		"gradle build --help",
		"gh pr --help",
		"cargo test --help",
		"npm install --help",
		"bd create --help",
		// pg2-r848s: pg-connector's own subcommand groups (issue, pr, ci, scm,
		// ...) are the same "$command $subcommand" shape as the entries above.
		"pg-connector issue --help",
		"pg-connector pr --help",
	}
	for _, cmd := range approve {
		input := &hookio.HookInput{
			ToolName:  "Bash",
			CWD:       "/home/user/project",
			ToolInput: mustJSON(map[string]string{"command": cmd}),
		}
		got := hookio.Verdict(r.Evaluate(input))
		if got.Decision != hookio.Approve {
			t.Errorf("cmd %q: got %s, want approve", cmd, got.Decision)
		}
	}
}

func TestSafecmds_Help_SubcommandForm_Approve(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	approve := []string{
		"go help",                 // known command, bare help
		"go help build",           // known command, help + subcommand
		"cargo help test",         // known command, help + subcommand
		"kubectl help apply",      // known command, help + subcommand
		"git help rebase",         // known command, help + subcommand
		"npm help install",        // known command, help + subcommand
		"bd help",                 // known command, bare help
		"pg-connector help",       // pg2-r848s: known command, bare help
		"pg-connector help issue", // pg2-r848s: known command, help + subcommand
	}
	for _, cmd := range approve {
		input := &hookio.HookInput{
			ToolName:  "Bash",
			CWD:       "/home/user/project",
			ToolInput: mustJSON(map[string]string{"command": cmd}),
		}
		got := hookio.Verdict(r.Evaluate(input))
		if got.Decision != hookio.Approve {
			t.Errorf("cmd %q: got %s, want approve", cmd, got.Decision)
		}
	}
}

func TestSafecmds_Jq_ArgFlags_Approve(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	approve := []string{
		// --arg value should not be treated as a path
		`echo '{}' | jq --arg dir "/app/src" '.additionalIncludes = [$dir]'`,
		// --argjson value should not be treated as a path
		`echo '{}' | jq --argjson count 42 '.count = $count'`,
		// Multiple --arg flags
		`echo '{}' | jq --arg a "/foo" --arg b "/bar" '. + {a: $a, b: $b}'`,
	}
	for _, cmd := range approve {
		input := &hookio.HookInput{
			ToolName:  "Bash",
			CWD:       "/home/user/project",
			ToolInput: mustJSON(map[string]string{"command": cmd}),
		}
		got := hookio.Verdict(r.Evaluate(input))
		if got.Decision != hookio.Approve {
			t.Errorf("cmd %q: got %s, want approve", cmd, got.Decision)
		}
	}
}

func TestSafecmds_Help_NotApproved(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	notApproved := []string{
		"unknowncmd help",          // unknown command, help not recognized
		"unknowncmd --help -r",     // --help not last
		"unknowncmd -r --help",     // flag before --help, not a subcommand
		"unknowncmd sub --help -v", // --help not last
		"unknowncmd sub --help",    // unknown command with subcommand
		"go help -v build",         // help with flag, not clean
	}
	for _, cmd := range notApproved {
		input := &hookio.HookInput{
			ToolName:  "Bash",
			CWD:       "/home/user/project",
			ToolInput: mustJSON(map[string]string{"command": cmd}),
		}
		got := hookio.Verdict(r.Evaluate(input))
		if got.Decision == hookio.Approve {
			t.Errorf("cmd %q: got approve, want non-approve", cmd)
		}
	}
}

func TestEvaluateCp_Comprehensive(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)

	tests := []struct {
		name    string
		command string
		want    hookio.Decision
	}{
		{"multi-source writable dest", "cp ./a.txt ./b.txt /tmp/dest/", hookio.Approve},
		{"mixed-access sources", "cp /nix/store/foo ./local.txt /tmp/dest/", hookio.Approve},
		{"unknown source", "cp /etc/shadow /tmp/dest/", hookio.NoOpinion},
		{"-t with multiple sources", "cp -t /tmp/dest/ ./a.txt ./b.txt", hookio.Approve},
		{"--target-directory= style", "cp --target-directory=/tmp/dest/ ./a.txt", hookio.Approve},
		{"-t to non-writable dest", "cp -t /etc/ ./a.txt", hookio.NoOpinion},
		{"no path-like args", "cp fileA fileB", hookio.Approve},
		{"single path arg", "cp ./only-one", hookio.Approve},
		{"-r flag with directory", "cp -r ./src/ /tmp/dest/", hookio.Approve},
		{"dest is read-only", "cp ./a.txt /nix/store/out", hookio.NoOpinion},
		{"-a flag recursive", "cp -a /home/user/project/src/ /tmp/backup/", hookio.Approve},
		{"multiple flags then paths", "cp -rv /home/user/project/a.txt /home/user/project/b.txt /tmp/out/", hookio.Approve},
		{"unknown source with -t", "cp -t /tmp/dest/ /etc/shadow", hookio.NoOpinion},
		{"all sources in project", "cp /home/user/project/a /home/user/project/b /home/user/project/dest/", hookio.Approve},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			input := &hookio.HookInput{
				ToolName:  "Bash",
				CWD:       "/home/user/project",
				ToolInput: mustJSON(map[string]string{"command": tt.command}),
			}
			got := hookio.Verdict(r.Evaluate(input))
			if got.Decision != tt.want {
				t.Errorf("Decision = %v, want %v (reason: %s)", got.Decision, tt.want, got.Reason)
			}
		})
	}
}

// TestEvaluateCp_TargetDirectoryGluedQuoteParity is pg2-6f2gu's relation-fixture
// requirement for the cp side: `--target-directory='X'` (glued AND quoted) must
// reach the SAME verdict as `--target-directory=X` (glued, unquoted) and
// `-t X` (space-separated) — all three are identical to the shell.
//
// /etc/ is the existing out-of-zone fixture this file already uses ("-t to
// non-writable dest" above; also internal/patheval's own zone model treats it
// as outside every writable zone for this evaluator). /home/user/project/dest/
// is the in-zone control, so the relation is checked in BOTH directions: a
// quoted glued destination must not gain a bypass it shouldn't have, and must
// not lose an approval it should keep.
func TestEvaluateCp_TargetDirectoryGluedQuoteParity(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)

	cases := []struct {
		dest string
		want hookio.Decision
	}{
		{"/etc/", hookio.NoOpinion},
		{"/home/user/project/dest/", hookio.Approve},
	}
	for _, c := range cases {
		spaced := "cp ./a.txt -t " + c.dest
		gluedPlain := "cp ./a.txt --target-directory=" + c.dest
		gluedQuoted := "cp ./a.txt --target-directory='" + c.dest + "'"

		verdictFor := func(cmd string) hookio.RuleResult {
			input := &hookio.HookInput{
				ToolName:  "Bash",
				CWD:       "/home/user/project",
				ToolInput: mustJSON(map[string]string{"command": cmd}),
			}
			return hookio.Verdict(r.Evaluate(input))
		}
		sv, gv, qv := verdictFor(spaced), verdictFor(gluedPlain), verdictFor(gluedQuoted)

		if gv.Decision != sv.Decision {
			t.Errorf("GLUED-SPELLING DISAGREEMENT: %q is %s but %q is %s (pg2-wxbr9)",
				gluedPlain, gv.Decision, spaced, sv.Decision)
		}
		if qv.Decision != sv.Decision {
			t.Errorf("GLUED-QUOTE DISAGREEMENT: %q is %s (%s) but %q is %s (%s) — both are identical to the shell and MUST reach the same verdict (pg2-6f2gu)",
				gluedQuoted, qv.Decision, qv.Reason, spaced, sv.Decision, sv.Reason)
		}
		for _, got := range []hookio.RuleResult{sv, gv, qv} {
			if got.Decision != c.want {
				t.Errorf("dest %q: got %s (%s), want %s", c.dest, got.Decision, got.Reason, c.want)
			}
		}
	}
}

// TestEvaluateCp_TargetDirectoryMalformedGluedQuotingAbstains pins pg2-mp9oq's
// fail-closed fix on top of pg2-6f2gu: a `--target-directory=` value whose
// quoting is MALFORMED (UnwrapGluedQuotes declines it — returns it unchanged)
// must no longer fall through to the unconditional Approve at the end of the
// -t/--target-directory branch.
//
// BEFORE this fix (still on this tree immediately after pg2-6f2gu), the
// multi-segment, adjacent-glued-quote, and double-wrapped forms below all
// APPROVED regardless of destination: a declined value stays quote-wrapped,
// so it never starts with an unquoted `/`/`./`/`../`/`~`, looksLikePath is
// false, and the destination zone/writability check was skipped entirely —
// the same "unclassifiable value defaults to the wrong thing" shape as
// pg2-9zgso/pg2-6f2gu, just for the malformed subset UnwrapGluedQuotes itself
// declines to touch. MEASURED on this tree before this fix: with cwd
// /home/user/project, the multi-segment form
// (`cp ./a.txt --target-directory='/etc/'x'/etc/'`), the double-single-quote
// wrapped form (the "double-wrapped" case below), and the adjacent-glued-quote
// form (`cp ./a.txt --target-directory='/etc'"'"'/passwd'`) all APPROVED.
//
// NOTE ON THIS COMMENT: gofumpt's doc-comment reformatter rewrites a literal
// pair of adjacent single-quote characters in DOC COMMENT prose into a curly
// Unicode quote (even inside a backtick code span), silently corrupting the
// exact byte sequence a "double-wrapped" example needs to show — which is why
// that one case is described in prose above instead of spelled out with
// backticks. The test table below is a Go STRING LITERAL, not a comment, so
// gofumpt leaves it untouched and it is authoritative.
//
// AFTER this fix they Abstain (NoOpinion) — the same "can't tell, won't clear
// it" verdict this file already uses for "destination is not writable" one
// line below and throughout readPathIssue.
//
// The genuinely UNTERMINATED case is different in kind and is UNCHANGED by
// this fix: a single quote with no closing pair ANYWHERE in the command is
// not a value-shaping quirk, it is invalid shell syntax (real bash would keep
// reading for the missing close), so cmdparse cannot even tokenize a `cp`
// invocation out of it — the whole command abstains via NotApplicable before
// evaluateCp (and this fix's check) ever runs.
func TestEvaluateCp_TargetDirectoryMalformedGluedQuotingAbstains(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)

	tests := []struct {
		name string
		cmd  string
		want hookio.Decision
	}{
		{
			"interior contains the wrapper character (multi-segment concatenation)",
			"cp ./a.txt --target-directory='/etc/'x'/etc/'",
			hookio.NoOpinion,
		},
		{
			"interior contains the wrapper character (adjacent glued quotes, no literal middle)",
			`cp ./a.txt --target-directory='/etc'"'"'/passwd'`,
			hookio.NoOpinion,
		},
		{
			"unterminated single quote makes the whole command unparseable",
			"cp ./a.txt --target-directory='/etc/",
			hookio.NoOpinion,
		},
		{
			"double-wrapped: outer pair around an already-quoted inner value",
			"cp ./a.txt --target-directory=''/etc/''",
			hookio.NoOpinion,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			input := &hookio.HookInput{
				ToolName:  "Bash",
				CWD:       "/home/user/project",
				ToolInput: mustJSON(map[string]string{"command": tt.cmd}),
			}
			got := hookio.Verdict(r.Evaluate(input))
			if got.Decision != tt.want {
				t.Errorf("cmd %q: got %s (%s), want %s", tt.cmd, got.Decision, got.Reason, tt.want)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// pg2-1xq3m: LONG-FLAG ABBREVIATION AWARENESS, WIDENED BEYOND `git` (pg2-os1kq).
// ---------------------------------------------------------------------------
//
// pg2-os1kq's bug class: an exact-token long-flag test is bypassable whenever
// the underlying program accepts unambiguous PREFIX abbreviations, and the
// bypass direction is toward Approve. This bead MEASURED which of that class's
// two suspected sites in THIS package are actually reachable on a real binary
// — see the doc comments on isSedInPlace, isYqInPlace,
// minAbbrevTargetDirectory, and (in the curl package) effectiveMethod for the
// verbatim measurements. The upshot: cp's `--target-directory` (fixed below,
// GNU coreutils 9.11) and sed's `--in-place` (fixed, GNU sed 4.9) are real;
// yq's `--inplace` and curl's `--request` are NOT (both parsers reject every
// abbreviation outright).
//
// DECISION: NOT GENERALIZING git's THREE-LAYER AST-GUARD HERE (pg2-1xq3m). git's
// TestGit_LongFlagTests_AreAbbreviationAware walks git.go's OWN AST for every
// exact-token long-flag test, because git.go gates DOZENS of long flags across
// an actively-edited ~3000-line file — the guard's value is catching a FUTURE
// exact-token regression among many. safecmds.go and curl.go, by contrast, gate
// exactly ONE long-flag test whose value is load-bearing
// (`--target-directory`) and two boolean ones (`--in-place`, `--inplace`) —
// there is no comparable population of existing gates for a mechanical AST
// walk to protect, and building the three-layer machinery (an exemptions list,
// a "which matcher for which flag" pinning test, and a package-scoped AST
// parser) for a single call site is disproportionate to what it would catch
// beyond what the behavioral tests below already pin. If a THIRD long-flag
// gate is added to safecmds.go or curl.go — or if either file's flag-testing
// surface grows toward git.go's scale — this decision should be revisited: at
// that point the AST guard's cost (one parser, one exemptions list) is repaid
// by the same "can't silently regress" property it gives git.go today.
// ---------------------------------------------------------------------------

// TestEvaluateCp_TargetDirectoryAbbrev_NeverApproved pins pg2-1xq3m's fix: every
// abbreviated spelling of `--target-directory` GNU coreutils accepts (measured
// on cp (GNU coreutils) 9.11 — see minAbbrevTargetDirectory) must be recognised
// and its VALUE checked for writability, exactly like the full spelling.
//
// /etc/ is not writable under this evaluator's zone model. BEFORE this fix, the
// abbreviated rows below fell through to "standard mode" (the last path-like
// arg is destination): `/etc/` was scanned as an ordinary positional, still
// caught the write check by accident in this single-destination shape, so the
// live bug this test actually forecloses is the standard-mode MISATTRIBUTION
// case pinned separately below
// (TestEvaluateCp_TargetDirectoryAbbrev_MisattributionWithoutFix) — this test's
// job is to pin that the intended CODE PATH (the -t/--target-directory arm,
// not the standard-mode fallback) is what fires for every spelling, which the
// reason string demonstrates.
func TestEvaluateCp_TargetDirectoryAbbrev_NeverApproved(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)

	spellings := []string{"--t", "--ta", "--tar", "--target-d", "--target-director", "--target-directory"}
	for _, flag := range spellings {
		for _, form := range []string{
			flag + " /etc/",   // separate-token
			flag + "=/etc/",   // glued
			flag + "='/etc/'", // glued and quoted
		} {
			cmd := "cp ./a.txt " + form
			input := &hookio.HookInput{
				ToolName:  "Bash",
				CWD:       "/home/user/project",
				ToolInput: mustJSON(map[string]string{"command": cmd}),
			}
			got := hookio.Verdict(r.Evaluate(input))
			if got.Decision != hookio.NoOpinion {
				t.Errorf("cmd %q: got %s (%s), want abstain — /etc/ is not writable, and this spelling is a real GNU coreutils abbreviation of --target-directory", cmd, got.Decision, got.Reason)
			}
			if !strings.Contains(got.Reason, "target directory") {
				t.Errorf("cmd %q: reason %q does not mention the target directory — the abbreviation may not have been recognised as --target-directory at all (fell through to a different code path)", cmd, got.Reason)
			}
		}
	}
}

// TestEvaluateCp_TargetDirectoryAbbrev_MisattributionWithoutFix pins the
// SPECIFIC live bypass pg2-1xq3m measured: with the pre-fix exact-token test,
// an abbreviated `--target-directory` whose value is NOT the last path-like
// token gets treated as an ordinary positional by "standard mode"'s
// last-path-arg-is-destination heuristic — attributing the WRITE check to the
// wrong argument and approving a write to an unwritable zone.
//
// `cp --t /etc/cron.d /home/user/project/payload` really means (GNU coreutils,
// abbreviation accepted): copy `payload` INTO `/etc/cron.d`. Pre-fix, the
// exact-token test never recognised `--t`, so evaluateCp's fallback treated
// `/home/user/project/payload` (the LAST path-like arg, and NOT a real
// destination at all) as the destination — writable, so it approved — while
// `/etc/cron.d` (the REAL destination, and unwritable under this zone model)
// was checked only for READABILITY, which /etc/ typically passes. That is an
// APPROVE for a write GNU coreutils actually sends to an unwritable path — the
// same "exact-token miss defaults toward Approve" shape as pg2-os1kq's `git
// reset --har`.
func TestEvaluateCp_TargetDirectoryAbbrev_MisattributionWithoutFix(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)

	cmd := "cp --t /etc/cron.d /home/user/project/payload"
	input := &hookio.HookInput{
		ToolName:  "Bash",
		CWD:       "/home/user/project",
		ToolInput: mustJSON(map[string]string{"command": cmd}),
	}
	got := hookio.Verdict(r.Evaluate(input))
	if got.Decision == hookio.Approve {
		t.Errorf("cmd %q: got APPROVE (%s) — GNU coreutils reads --t as --target-directory and would write payload into /etc/cron.d, which this zone model must not approve", cmd, got.Reason)
	}
	if got.Decision != hookio.NoOpinion {
		t.Errorf("cmd %q: got %s (%s), want abstain (destination not writable)", cmd, got.Decision, got.Reason)
	}
}

// TestSafecmds_SedInPlaceAbbrev_ReadOnlyPath_Abstain is the sed twin of the cp
// abbreviation fix (pg2-1xq3m). BEFORE the fix, an abbreviated --in-place spelling
// was invisible to isSedInPlace, so the command fell through to the READ-ONLY
// branch (readPathIssue, which checks READABILITY, not writability) — and
// /nix/store/abc123/file.txt IS readable under this evaluator's zone model, so
// this would have APPROVED a command GNU sed actually executes as an in-place
// EDIT of a file this zone model correctly refuses to let anything WRITE to
// (see TestSafecmds_SedInPlace_ReadOnlyPath_Abstain for the exact-spelling
// twin this mirrors).
func TestSafecmds_SedInPlaceAbbrev_ReadOnlyPath_Abstain(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)

	for _, flag := range []string{"--i", "--in", "--in-plac", "--in-place"} {
		cmd := "sed " + flag + " 's/foo/bar/' /nix/store/abc123/file.txt"
		input := &hookio.HookInput{
			ToolName:  "Bash",
			CWD:       "/home/user/project",
			ToolInput: mustJSON(map[string]string{"command": cmd}),
		}
		got := hookio.Verdict(r.Evaluate(input))
		if got.Decision == hookio.Approve {
			t.Errorf("cmd %q: got APPROVE (%s) — GNU sed 4.9 performs the in-place edit for this spelling (measured down to --i), so it must not be treated as a read", cmd, got.Reason)
		}
		if got.Decision != hookio.NoOpinion {
			t.Errorf("cmd %q: got %s (%s), want abstain (write path not writable)", cmd, got.Decision, got.Reason)
		}
	}
}

// TestSafecmds_SedInPlaceAbbrev_WritePath_Approve is the positive control: an
// abbreviated --in-place spelling targeting a genuinely writable path must
// still Approve, exactly like the full spelling does
// (TestSafecmds_SedInPlace_WritePath_Approve) — the fix must not turn every
// abbreviation into a blanket refusal.
func TestSafecmds_SedInPlaceAbbrev_WritePath_Approve(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)

	for _, flag := range []string{"--i", "--in", "--in-plac", "--in-place"} {
		cmd := "sed " + flag + " 's/foo/bar/' /home/user/project/file.txt"
		input := &hookio.HookInput{
			ToolName:  "Bash",
			CWD:       "/home/user/project",
			ToolInput: mustJSON(map[string]string{"command": cmd}),
		}
		got := hookio.Verdict(r.Evaluate(input))
		if got.Decision != hookio.Approve {
			t.Errorf("cmd %q: got %s (%s), want approve (writable path)", cmd, got.Decision, got.Reason)
		}
	}
}

// TestSafecmds_YqInplaceAbbrev_NotRecognised pins the NOT-AFFECTED measurement
// for yq (see isYqInPlace's doc): mikefarah/yq's pflag-based parser rejects every
// abbreviation of --inplace outright, so an abbreviated spelling here is not a
// live bypass — it is simply an argument yq itself would refuse, and this rule
// correctly does not treat it as in-place (it falls to the ordinary read path,
// which is where it belongs since yq would error out and touch nothing).
func TestSafecmds_YqInplaceAbbrev_NotRecognised(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)

	// The distinguishing case is a READ-ONLY path. If an abbreviation were
	// wrongly recognised as --inplace, this would Abstain (write check) instead
	// of Approve (read check) — but yq itself rejects every abbreviation of
	// --inplace, so there is nothing to recognise, and this remains a plain
	// read regardless of spelling.
	for _, flag := range []string{"--i", "--in", "--inplac"} {
		cmd := "yq " + flag + " '.a = 2' /nix/store/abc123/file.yaml"
		input := &hookio.HookInput{
			ToolName:  "Bash",
			CWD:       "/home/user/project",
			ToolInput: mustJSON(map[string]string{"command": cmd}),
		}
		got := hookio.Verdict(r.Evaluate(input))
		if got.Decision != hookio.Approve {
			t.Errorf("cmd %q: got %s (%s), want approve — a read-only path is fine for a plain READ; if this abstained, the abbreviation was wrongly recognised as --inplace", cmd, got.Decision, got.Reason)
		}
	}
}

func TestSafecmds_Sqlite3Removed(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/tmp/project")
	r := New(pe)
	input := &hookio.HookInput{ToolName: "Bash", ToolInput: mustJSON(map[string]string{"command": "sqlite3 /tmp/project/test.db 'SELECT 1'"})}
	got := hookio.Verdict(r.Evaluate(input))
	if got.Decision != hookio.NoOpinion {
		t.Errorf("Decision = %v, want Abstain (sqlite3 removed from safecmds)", got.Decision)
	}
}

func TestSafecmds_Xargs(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	// The "xargs sh -c echo" case now delegates its `-c` script through the
	// I13 structural entry point (pg2-1zrup), so this rule needs an Evaluator
	// wired in — the mock approves the exact script text "echo {}" (the sole
	// -c argument) and abstains on anything else, matching what a real engine
	// would do for a bare `echo {}` (alwaysSafe) without depending on one.
	mockEval := &mockEvaluator{
		results: map[string]hookio.RuleResult{
			"echo {}":   {Decision: hookio.Approve, Reason: "ok", Module: "mock"},
			`echo "$1"`: {Decision: hookio.Approve, Reason: "ok", Module: "mock"},
		},
		defaultResult: hookio.RuleResult{Decision: hookio.NoOpinion, Module: "mock"},
	}
	r := NewWithEvaluator(mockEval, pe)
	tests := []struct {
		name    string
		command string
		want    hookio.Decision
	}{
		{"find pipe xargs cat", "find /home/user/project | xargs cat", hookio.Approve},
		{"find pipe xargs ls", "find /home/user/project | xargs ls -la", hookio.Approve},
		// pg2-imjrv: a replacement string inside the -c script splices each stdin
		// item into shell code, so it is refused (the mock would approve the
		// static text "echo {}"; the refusal must happen before delegation).
		{"xargs sh -c replacement in script", "xargs -I {} sh -c 'echo {}'", hookio.NoOpinion},
		{"xargs sh -c replacement in script glued", "xargs -I{} sh -c 'echo {}'", hookio.NoOpinion},
		{"xargs sh -c replacement in script percent", "xargs -I % sh -c 'echo %'", hookio.NoOpinion},
		{"xargs sh -c replacement via -J", "xargs -J % sh -c 'echo %'", hookio.NoOpinion},
		{"xargs sh -c replacement via GNU -i default", "xargs -i sh -c 'echo {}'", hookio.NoOpinion},
		{"xargs sh -c replacement via GNU -i glued", "xargs -iXX sh -c 'echo XX'", hookio.NoOpinion},
		{"xargs sh -c replacement via --replace default", "xargs --replace sh -c 'echo {}'", hookio.NoOpinion},
		{"xargs sh -c replacement via --replace=R", "xargs --replace=R sh -c 'echo R'", hookio.NoOpinion},
		{"xargs replacement in command name", "xargs -I echo echo hi", hookio.NoOpinion},
		{"xargs sh -c positional form keeps approve", `xargs -I{} sh -c 'echo "$1"' _ {}`, hookio.Approve},
		{"xargs sh -c positional form spaced", `xargs -I {} sh -c 'echo "$1"' _ {}`, hookio.Approve},
		{"xargs write cmd replacement in args", "xargs -I{} cp {} sub", hookio.NoOpinion},
		{"xargs write cmd no replacement keeps approve", "xargs cp -t sub", hookio.Approve},
		{"xargs sh -c no replacement string", `xargs sh -c 'echo {}'`, hookio.Approve},
		{"xargs -n1 echo", "xargs -n1 echo hi", hookio.Approve},
		{"xargs -n 1 echo", "xargs -n 1 echo hi", hookio.Approve},
		// pg2-imjrv: the value of a value flag is never the inner command.
		{"xargs -E value not command", "xargs -E echo rm -rf /etc/x", hookio.NoOpinion},
		{"xargs -J value not command", "xargs -J echo rm -rf /etc/x echo", hookio.NoOpinion},
		{"xargs -a value not command", "xargs -a echo rm -rf /etc/x", hookio.NoOpinion},
		{"xargs --arg-file= value not command", "xargs --arg-file=echo rm -rf /etc/x", hookio.NoOpinion},
		{"xargs unrecognised flag not applicable", "xargs --bogus echo hi", hookio.NoOpinion},
		{"xargs unknown cmd", "xargs curl http://example.com", hookio.NoOpinion},
		{"xargs no command", "xargs -I {}", hookio.NoOpinion},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			input := &hookio.HookInput{
				ToolName:  "Bash",
				CWD:       "/home/user/project",
				ToolInput: mustJSON(map[string]string{"command": tt.command}),
			}
			got := hookio.Verdict(r.Evaluate(input))
			if got.Decision != tt.want {
				t.Errorf("Decision = %v, want %v (reason: %s)", got.Decision, tt.want, got.Reason)
			}
		})
	}
}

// TestExtractXargsCommand pins pg2-imjrv: every value-taking xargs flag, in each
// spelling it accepts, consumes its value so the value is never read as the
// inner command, the replacement strings are returned, and a dash token in no
// table yields NO inner command (never a guessed one).
func TestExtractXargsCommand(t *testing.T) {
	t.Parallel()
	type xargsCase struct {
		name     string
		args     []string
		wantExec string
		wantArgs []string
		wantRepl []string
	}
	tests := []xargsCase{
		{name: "plain", args: []string{"ls", "-la"}, wantExec: "ls", wantArgs: []string{"-la"}},
		{name: "no value flags", args: []string{"-0", "-r", "-t", "-p", "-x", "-o", "echo"}, wantExec: "echo", wantArgs: []string{}},
		{name: "no value long flags", args: []string{"--null", "--no-run-if-empty", "--verbose", "--interactive", "--exit", "--open-tty", "echo", "x"}, wantExec: "echo", wantArgs: []string{"x"}},
		{name: "cluster no value", args: []string{"-0rt", "echo"}, wantExec: "echo", wantArgs: []string{}},
		{name: "cluster ending in value", args: []string{"-0n", "2", "echo"}, wantExec: "echo", wantArgs: []string{}},
		{name: "cluster glued value", args: []string{"-0n2", "echo"}, wantExec: "echo", wantArgs: []string{}},
		{name: "double dash ends options", args: []string{"--", "echo", "x"}, wantExec: "echo", wantArgs: []string{"x"}},
		{name: "double dash nothing after", args: []string{"--"}},
		{name: "-I separate", args: []string{"-I", "R", "echo"}, wantExec: "echo", wantArgs: []string{}, wantRepl: []string{"R"}},
		{name: "-I glued", args: []string{"-IR", "echo"}, wantExec: "echo", wantArgs: []string{}, wantRepl: []string{"R"}},
		{name: "-J separate", args: []string{"-J", "R", "echo"}, wantExec: "echo", wantArgs: []string{}, wantRepl: []string{"R"}},
		{name: "-J glued", args: []string{"-JR", "echo"}, wantExec: "echo", wantArgs: []string{}, wantRepl: []string{"R"}},
		{name: "-i bare default", args: []string{"-i", "echo"}, wantExec: "echo", wantArgs: []string{}, wantRepl: []string{"{}"}},
		{name: "-i glued", args: []string{"-iR", "echo"}, wantExec: "echo", wantArgs: []string{}, wantRepl: []string{"R"}},
		{name: "--replace bare default", args: []string{"--replace", "echo"}, wantExec: "echo", wantArgs: []string{}, wantRepl: []string{"{}"}},
		{name: "--replace=R", args: []string{"--replace=R", "echo"}, wantExec: "echo", wantArgs: []string{}, wantRepl: []string{"R"}},
		{name: "-e bare does not consume", args: []string{"-e", "echo"}, wantExec: "echo", wantArgs: []string{}},
		{name: "-e glued", args: []string{"-eEND", "echo"}, wantExec: "echo", wantArgs: []string{}},
		{name: "-l bare does not consume", args: []string{"-l", "echo"}, wantExec: "echo", wantArgs: []string{}},
		{name: "-l glued", args: []string{"-l2", "echo"}, wantExec: "echo", wantArgs: []string{}},
		{name: "--eof bare does not consume", args: []string{"--eof", "echo"}, wantExec: "echo", wantArgs: []string{}},
		{name: "--eof=", args: []string{"--eof=END", "echo"}, wantExec: "echo", wantArgs: []string{}},
		{name: "--max-lines bare does not consume", args: []string{"--max-lines", "echo"}, wantExec: "echo", wantArgs: []string{}},
		{name: "--max-lines=", args: []string{"--max-lines=2", "echo"}, wantExec: "echo", wantArgs: []string{}},
		{name: "missing value", args: []string{"-I"}},
		{name: "missing long value", args: []string{"--arg-file"}},
		{name: "no command", args: []string{"-n1"}},
		{name: "unrecognised short flag", args: []string{"-Z", "echo", "x"}},
		{name: "unrecognised cluster letter", args: []string{"-0Z", "echo", "x"}},
		{name: "unrecognised long flag", args: []string{"--bogus", "echo", "x"}},
		{name: "long flag abbreviation not guessed", args: []string{"--arg", "echo", "x"}},
		{name: "no-value long flag with value", args: []string{"--null=1", "echo"}},
		{name: "lone dash", args: []string{"-", "echo"}},
	}
	// Every value-taking short flag, in separate and glued spelling: the value
	// must be consumed and `echo` stays the command.
	for _, f := range []string{"a", "d", "E", "I", "J", "L", "n", "P", "R", "S", "s"} {
		repl := []string(nil)
		if f == "I" || f == "J" {
			repl = []string{"VAL"}
		}
		tests = append(
			tests,
			xargsCase{"-" + f + " separate", []string{"-" + f, "VAL", "echo", "x"}, "echo", []string{"x"}, repl},
			xargsCase{"-" + f + " glued", []string{"-" + f + "VAL", "echo", "x"}, "echo", []string{"x"}, repl},
		)
	}
	// Every value-taking long flag: `--flag value` and `--flag=value`.
	for _, f := range []string{"arg-file", "delimiter", "max-args", "max-procs", "max-chars", "process-slot-var"} {
		tests = append(
			tests,
			xargsCase{"--" + f + " separate", []string{"--" + f, "echo", "rm", "-rf"}, "rm", []string{"-rf"}, nil},
			xargsCase{"--" + f + "=value", []string{"--" + f + "=echo", "rm", "-rf"}, "rm", []string{"-rf"}, nil},
		)
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			gotExec, gotArgs, gotRepl, _ := extractXargsCommand(tt.args)
			if gotExec != tt.wantExec {
				t.Fatalf("exec = %q, want %q (args %q)", gotExec, tt.wantExec, tt.args)
			}
			if gotExec == "" {
				if gotArgs != nil || gotRepl != nil {
					t.Errorf("not-applicable result must carry no args/repl, got %q / %q", gotArgs, gotRepl)
				}
				return
			}
			if !reflect.DeepEqual(append([]string{}, gotArgs...), append([]string{}, tt.wantArgs...)) {
				t.Errorf("args = %q, want %q", gotArgs, tt.wantArgs)
			}
			if !reflect.DeepEqual(append([]string{}, gotRepl...), append([]string{}, tt.wantRepl...)) {
				t.Errorf("repl = %q, want %q", gotRepl, tt.wantRepl)
			}
		})
	}
}

// TestExtractXargsCommand_ArgFiles pins pg2-b0qcjc: every spelling of -a /
// --arg-file reports its FILE so the caller can read-check it.
func TestExtractXargsCommand_ArgFiles(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		args []string
		want []string
	}{
		{"-a separate", []string{"-a", "f.txt", "cat"}, []string{"f.txt"}},
		{"-a glued", []string{"-af.txt", "cat"}, []string{"f.txt"}},
		{"cluster -0a separate", []string{"-0a", "f.txt", "cat"}, []string{"f.txt"}},
		{"--arg-file separate", []string{"--arg-file", "f.txt", "cat"}, []string{"f.txt"}},
		{"--arg-file=", []string{"--arg-file=f.txt", "cat"}, []string{"f.txt"}},
		{"both spellings", []string{"-a", "a.txt", "--arg-file=b.txt", "cat"}, []string{"a.txt", "b.txt"}},
		{"other value flags report none", []string{"-n", "1", "-d", "x", "cat"}, nil},
		{"after the command is not an xargs flag", []string{"cat", "-a", "f.txt"}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, _, _, got := extractXargsCommand(tt.args)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("argFiles = %q, want %q (args %q)", got, tt.want, tt.args)
			}
		})
	}
}

// TestSafecmds_XargsShC_NilEvaluator pins the New() (no evaluator) construction
// path for the xargs sh/bash -c branch specifically: it MUST fail closed to
// NotApplicable (abstain), not panic on a nil r.exprEval and not silently
// approve (pg2-1zrup).
func TestSafecmds_XargsShC_NilEvaluator(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	input := &hookio.HookInput{
		ToolName:  "Bash",
		CWD:       "/home/user/project",
		ToolInput: mustJSON(map[string]string{"command": "xargs sh -c 'echo hi'"}),
	}
	got := hookio.Verdict(r.Evaluate(input))
	if got.Decision != hookio.NoOpinion {
		t.Errorf("Decision = %v, want abstain (no evaluator wired, construction state, not a judgement)", got.Decision)
	}
}

// TestSafecmds_XargsShC_NoQuoteDestroyingJoin is the pg2-1zrup regression test:
// the `-c` argument's SOLE script text ("echo safe") must be the only thing
// delegated — a trailing token after it is a POSITIONAL PARAMETER the shell
// binds to $0/$1/… inside the script and never executes as code. The deleted
// `strings.Join(innerArgs[1:], " ")` glued that trailing token onto the script
// text with a space and re-parsed the result, which could promote it into a
// SECOND top-level leaf the script never contained (here, the ";"-prefixed
// token would have become its own command). This asserts directly on what
// gets handed to EvaluateStructure: exactly one leaf, and the exact script
// source — not on the final decision, which a coincidence elsewhere could
// make pass for the wrong reason.
func TestSafecmds_XargsShC_NoQuoteDestroyingJoin(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	cap := &capturingEvaluator{result: hookio.RuleResult{Decision: hookio.Approve, Reason: "ok", Module: "mock"}}
	r := NewWithEvaluator(cap, pe)

	command := `xargs sh -c 'echo safe' '; rm -rf /tmp/evil'`
	input := &hookio.HookInput{
		ToolName:  "Bash",
		CWD:       "/home/user/project",
		ToolInput: mustJSON(map[string]string{"command": command}),
	}
	_ = hookio.Verdict(r.Evaluate(input))

	if cap.lastSource != "echo safe" {
		t.Errorf("source = %q, want %q (the sole -c script text, not the trailing positional arg joined onto it)", cap.lastSource, "echo safe")
	}
	leaves, ok := cap.lastLeaves.([]cmdparse.ParsedCommand)
	if !ok {
		t.Fatalf("leaves = %T, want []cmdparse.ParsedCommand", cap.lastLeaves)
	}
	if len(leaves) != 1 {
		t.Fatalf("leaves = %d, want exactly 1 (the trailing positional arg must not be promoted into an extra leaf): %+v", len(leaves), leaves)
	}
	if leaves[0].Executable != "echo" {
		t.Errorf("leaves[0].Executable = %q, want %q", leaves[0].Executable, "echo")
	}
}

func TestSafecmds_Jar(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	tests := []struct {
		name    string
		command string
		want    hookio.Decision
	}{
		{"jar tf readable path", "jar tf /home/user/project/lib/file.jar", hookio.Approve},
		{"jar xf readable path", "jar xf /home/user/project/lib/file.jar", hookio.Approve},
		{"jar tf unknown path", "jar tf /etc/secret.jar", hookio.NoOpinion},
		{"jar create", "jar cf /home/user/project/out.jar", hookio.NoOpinion},
		{"jar no args", "jar", hookio.NoOpinion},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			input := &hookio.HookInput{
				ToolName:  "Bash",
				CWD:       "/home/user/project",
				ToolInput: mustJSON(map[string]string{"command": tt.command}),
			}
			got := hookio.Verdict(r.Evaluate(input))
			if got.Decision != tt.want {
				t.Errorf("Decision = %v, want %v (reason: %s)", got.Decision, tt.want, got.Reason)
			}
		})
	}
}

func TestSafecmds_YqSpecialHandling(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	tests := []struct {
		name    string
		command string
		want    hookio.Decision
	}{
		{"yq read project file", "yq '.key' /home/user/project/file.yaml", hookio.Approve},
		{"yq read unknown path", "yq '.key' /etc/secret.yaml", hookio.NoOpinion},
		{"yq -i write project file", "yq -i '.key = \"value\"' /home/user/project/file.yaml", hookio.Approve},
		{"yq -i write read-only path", "yq -i '.key = \"value\"' /nix/store/abc123/file.yaml", hookio.NoOpinion},
		{"yq --inplace write project file", "yq --inplace '.key = \"value\"' /home/user/project/file.yaml", hookio.Approve},
		{"yq no paths", "yq '.key'", hookio.Approve},

		// --- pg2-1wt3b site 1: isYqInPlace now recognises the -s/--split-exp/
		// --split-exp-file family, so these route through the WRITE branch
		// (hasUnsafeWritePath) rather than the READ branch (readPathIssue).
		//
		// MEASURED PRE-FIX BUG, this exact row: `yq -s '.key' /nix/store/abc123/
		// file.yaml` answered Approve — `-s` fell through to readPathIssue, which
		// only checks whether the SOURCE is READABLE, and /nix/store is a readable
		// zone. The split's real output (a NEW file, named from the expression,
		// typically written into the cwd) was never evaluated as a write target at
		// all. Post-fix this is NoOpinion, matching the -i twin two rows above.
		{"yq -s write project file", "yq -s '.key' /home/user/project/file.yaml", hookio.Approve},
		{"yq -s write read-only path", "yq -s '.key' /nix/store/abc123/file.yaml", hookio.NoOpinion},
		{"yq --split-exp write read-only path", "yq --split-exp '.key' /nix/store/abc123/file.yaml", hookio.NoOpinion},
		{"yq --split-exp-file write read-only path", "yq --split-exp-file e.txt /nix/store/abc123/file.yaml", hookio.NoOpinion},

		// --- pg2-1wt3b site 2: yq is now a safeWriteCmds member and its branch
		// falls through to the generic write-path handling instead of calling
		// hasUnsafeWritePath directly, so it inherits the
		// `safeWriteCmds[basename] && argsHaveDynamicExpansion` guard.
		//
		// MEASURED PRE-FIX BUG, this exact row: `yq -i '.key = "value"' "$f"`
		// answered Approve — hasUnsafeWritePath only inspects PATH-SHAPED args
		// (looksLikePath), so a bare `$f` token was invisible to it and the
		// dynamically-resolved write target was never evaluated at all (the same
		// "one variable hop" shape pg2-2ke04 closed for reads). Post-fix this is
		// NoOpinion.
		{"yq -i write dynamic path", `yq -i '.key = "value"' "$f"`, hookio.NoOpinion},
		{"yq -s write dynamic path", `yq -s '.key' "$f"`, hookio.NoOpinion},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			input := &hookio.HookInput{
				ToolName:  "Bash",
				CWD:       "/home/user/project",
				ToolInput: mustJSON(map[string]string{"command": tt.command}),
			}
			got := hookio.Verdict(r.Evaluate(input))
			if got.Decision != tt.want {
				t.Errorf("Decision = %v, want %v (reason: %s)", got.Decision, tt.want, got.Reason)
			}
		})
	}
}

// TestSafecmds_YqWriteFlagFamily_Interchangeable is the RELATION pg2-1wt3b's
// isYqInPlace fix promises, in the style of pg2-1xq3m's "abbreviation
// spellings must agree" tests: isYqInPlace now recognises -i/--inplace AND
// -s/--split-exp/--split-exp-file as ONE vocabulary
// (cmdparse.MutatingFlags["yq"], consumed via HasAnyFlag), so EVERY member of
// that family is routed through the identical fall-through into the shared
// safeWriteCmds machinery. Swapping one spelling for another against the SAME
// path must never change the verdict — there is no per-flag branch left for
// them to disagree in.
//
// This is a weaker but longer-lived companion to the fixed-value rows in
// TestSafecmds_YqSpecialHandling (which will need retuning the day a zone or a
// write flag is added/moved): this one names no verdict at all, only that the
// family agrees with itself, so it survives that kind of retune untouched.
func TestSafecmds_YqWriteFlagFamily_Interchangeable(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)

	writeFlags := []string{"-i", "--inplace", "-s", "--split-exp", "--split-exp-file"}
	paths := []string{
		"/home/user/project/file.yaml", // writable
		"/nix/store/abc123/file.yaml",  // readable, not writable
		"/etc/secret.yaml",             // neither
		`"$f"`,                         // dynamically expanded, statically unknowable
	}
	evalYq := func(flag, path string) hookio.RuleResult {
		cmd := "yq " + flag + " x " + path
		input := &hookio.HookInput{
			ToolName:  "Bash",
			CWD:       "/home/user/project",
			ToolInput: mustJSON(map[string]string{"command": cmd}),
		}
		return hookio.Verdict(r.Evaluate(input))
	}
	for _, path := range paths {
		first := evalYq(writeFlags[0], path)
		for _, flag := range writeFlags[1:] {
			got := evalYq(flag, path)
			if got.Decision != first.Decision {
				t.Errorf("yq %s x %s: got %s (%s), but yq %s x %s got %s (%s) — the write-flag family must be interchangeable for the same path",
					flag, path, got.Decision, got.Reason, writeFlags[0], path, first.Decision, first.Reason)
			}
		}
	}
}

func TestSafecmds_Shellcheck_Approve(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	input := &hookio.HookInput{
		ToolName:  "Bash",
		CWD:       "/home/user/project",
		ToolInput: mustJSON(map[string]string{"command": "shellcheck script.sh"}),
	}
	got := hookio.Verdict(r.Evaluate(input))
	if got.Decision != hookio.Approve {
		t.Errorf("shellcheck: got %s, want approve", got.Decision)
	}
}

func TestSafecmds_Lsof_Approve(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	input := &hookio.HookInput{
		ToolName:  "Bash",
		CWD:       "/home/user/project",
		ToolInput: mustJSON(map[string]string{"command": "lsof -i :8080"}),
	}
	got := hookio.Verdict(r.Evaluate(input))
	if got.Decision != hookio.Approve {
		t.Errorf("lsof: got %s, want approve", got.Decision)
	}
}

// TestSafecmds_ClaudeProjectsCatLsNotApproved pins pg2-ra5o5s (operator ruling
// 2026-10-29, pg2-rh805n item 3): only cat and ls of the session transcripts under
// ~/.claude/projects are no longer auto-approved. Search commands (rg, grep) keep
// approving, as does every other zone, because a shipped skill instructs
// `rg -l -F <id> ~/.claude/projects` and the ruling names only cat and ls.
func TestSafecmds_ClaudeProjectsCatLsNotApproved(t *testing.T) {
	home := "/home/testuser"
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", "")
	pe := patheval.New("/home/user/project")
	r := New(pe)
	run := func(cmd string) hookio.Decision {
		input := &hookio.HookInput{
			ToolName:  "Bash",
			CWD:       "/home/user/project",
			ToolInput: mustJSON(map[string]string{"command": cmd}),
		}
		return hookio.Verdict(r.Evaluate(input)).Decision
	}
	for _, cmd := range []string{
		"cat " + home + "/.claude/projects/-p/abc.jsonl",
		"cat -n " + home + "/.claude/projects/-p/memory/MEMORY.md",
		"ls " + home + "/.claude/projects",
		"ls -la " + home + "/.claude/projects/-p",
		"ls ~/.claude/projects",
		"echo x | xargs cat " + home + "/.claude/projects/-p/abc.jsonl",
	} {
		if got := run(cmd); got == hookio.Approve {
			t.Errorf("%q: approved, want not approved (cat/ls of ~/.claude/projects)", cmd)
		}
	}
	for _, cmd := range []string{
		"rg -l -F sess-1 " + home + "/.claude/projects",
		"rg sess " + home + "/.claude/projects/-p/abc.jsonl",
		"grep sess " + home + "/.claude/projects/-p/abc.jsonl",
		"head -n 5 " + home + "/.claude/projects/-p/abc.jsonl",
		"cat /home/user/project/README.md",
		"ls " + home + "/.claude/plans",
		"cat " + home + "/.claude/settings.json",
	} {
		if got := run(cmd); got != hookio.Approve {
			t.Errorf("%q: got %s, want approve (only cat/ls of ~/.claude/projects narrowed)", cmd, got)
		}
	}
}

func TestSafecmds_ContainedClaude_Approve(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	input := &hookio.HookInput{
		ToolName:  "Bash",
		CWD:       "/home/user/project",
		ToolInput: mustJSON(map[string]string{"command": "contained-claude --version 2>&1"}),
	}
	got := hookio.Verdict(r.Evaluate(input))
	if got.Decision != hookio.Approve {
		t.Errorf("contained-claude --version: got %s, want approve", got.Decision)
	}
}

func TestSafecmds_IntegrateBranchSupport_Approve(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	tests := []struct {
		name    string
		command string
	}{
		{"plain", "integrate-branch-support"},
		{"facts flag", "integrate-branch-support --facts"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			input := &hookio.HookInput{
				ToolName:  "Bash",
				CWD:       "/home/user/project",
				ToolInput: mustJSON(map[string]string{"command": tt.command}),
			}
			got := hookio.Verdict(r.Evaluate(input))
			if got.Decision != hookio.Approve {
				t.Errorf("%s: got %s, want approve", tt.command, got.Decision)
			}
		})
	}
}

func TestSafecmds_Unzip(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	tests := []struct {
		name    string
		command string
		want    hookio.Decision
	}{
		{"unzip readable archive in writable cwd", "unzip /home/user/project/archive.zip", hookio.Approve},
		{"unzip -d writable dest", "unzip -d /tmp /home/user/project/archive.zip", hookio.Approve},
		{"unzip -d writable dest reversed args", "unzip /home/user/project/archive.zip -d /tmp", hookio.Approve},
		{"unzip -l list only", "unzip -l /home/user/project/archive.zip", hookio.Approve},
		{"unzip -t test only", "unzip -t /home/user/project/archive.zip", hookio.Approve},
		{"unzip -l list from nix store", "unzip -l /nix/store/abc123/archive.zip", hookio.Approve},
		{"unzip unknown archive", "unzip /etc/secret.zip", hookio.NoOpinion},
		{"unzip -d unknown dest", "unzip -d /etc/somewhere /home/user/project/archive.zip", hookio.NoOpinion},
		{"unzip readable archive to nix store", "unzip -d /nix/store/abc123 /home/user/project/archive.zip", hookio.NoOpinion},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			input := &hookio.HookInput{
				ToolName:  "Bash",
				CWD:       "/home/user/project",
				ToolInput: mustJSON(map[string]string{"command": tt.command}),
			}
			got := hookio.Verdict(r.Evaluate(input))
			if got.Decision != tt.want {
				t.Errorf("Decision = %v, want %v (reason: %s)", got.Decision, tt.want, got.Reason)
			}
		})
	}
}

// TestSafecmds_Gofmt covers pg2-wcsur: read-only gofmt (no -w) Approves, while
// any -w (write-in-place) invocation is NOT approved (Abstain — deferred to the
// normal flow). Read-mode path handling follows the read-command model
// (cat/sed/yq): a path-like arg outside a readable zone Abstains; the common
// `gofmt -l .` / `gofmt -d <name>` cases carry no path-like arg and Approve.
func TestSafecmds_Gofmt(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	tests := []struct {
		name    string
		command string
		want    hookio.Decision
	}{
		// Read-only flags print to stdout only — Approve.
		{"gofmt -l list (dot)", "gofmt -l .", hookio.Approve},
		{"gofmt -d diff relative file", "gofmt -d main.go", hookio.Approve},
		{"gofmt -d diff project path", "gofmt -d /home/user/project/main.go", hookio.Approve},
		{"gofmt bare relative file", "gofmt main.go", hookio.Approve},
		{"gofmt -s -l simplify list", "gofmt -s -l .", hookio.Approve},
		{"gofmt -e all errors", "gofmt -e main.go", hookio.Approve},
		{"gofmt -l project dir path", "gofmt -l /home/user/project", hookio.Approve},
		// Read on an out-of-zone path defers, matching cat/sed read-command model.
		{"gofmt -d out-of-zone path", "gofmt -d /etc/shadow", hookio.NoOpinion},
		// Any -w write invocation is NOT approved — deferred to normal flow.
		{"gofmt -w write relative", "gofmt -w main.go", hookio.NoOpinion},
		{"gofmt -w write project path", "gofmt -w /home/user/project/main.go", hookio.NoOpinion},
		{"gofmt -s -w simplify+write", "gofmt -s -w .", hookio.NoOpinion},
		{"gofmt -l -w list+write", "gofmt -l -w .", hookio.NoOpinion},
		{"gofmt --w double-dash write", "gofmt --w main.go", hookio.NoOpinion},
		{"gofmt -w=true explicit write", "gofmt -w=true main.go", hookio.NoOpinion},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			input := &hookio.HookInput{
				ToolName:  "Bash",
				CWD:       "/home/user/project",
				ToolInput: mustJSON(map[string]string{"command": tt.command}),
			}
			got := hookio.Verdict(r.Evaluate(input))
			if got.Decision != tt.want {
				t.Errorf("Decision = %v, want %v (reason: %s)", got.Decision, tt.want, got.Reason)
			}
		})
	}
}

func TestSafecmds_BashSyntaxCheck(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	tests := []struct {
		name    string
		command string
		want    hookio.Decision
	}{
		{"bash -n readable file", "bash -n /home/user/project/script.sh", hookio.Approve},
		{"bash -n readable file with echo", `bash -n /home/user/project/script.sh && echo "OK"`, hookio.Approve},
		{"bash -n nix store file", "bash -n /nix/store/abc123/script.sh", hookio.Approve},
		{"bash -n unknown path", "bash -n /etc/secret.sh", hookio.NoOpinion},
		{"sh -n readable file", "sh -n /home/user/project/script.sh", hookio.Approve},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			input := &hookio.HookInput{
				ToolName:  "Bash",
				CWD:       "/home/user/project",
				ToolInput: mustJSON(map[string]string{"command": tt.command}),
			}
			got := hookio.Verdict(r.Evaluate(input))
			if got.Decision != tt.want {
				t.Errorf("Decision = %v, want %v (reason: %s)", got.Decision, tt.want, got.Reason)
			}
		})
	}
}

// TestSafecmds_Strings covers `strings` as a read command (pg2-t76k8). Before
// this bead `strings` hit the unknown-command fallthrough and abstained; it now
// belongs to safeReadCmds, so it is routed through the SAME readPathIssue
// path-safety check as cat/head/tail/wc — approved only for readable zones,
// abstaining for unknown/secret-adjacent paths (mirrors
// TestSafecmds_CatEtcPasswd_Abstain / TestSafecmds_HeadProjectFile_Approve).
func TestSafecmds_Strings(t *testing.T) {
	// Pin HOME so `~/.aws` below is genuinely an UNKNOWN zone. It is read once at
	// evaluator construction, so it must be set first, and it must be a fixed
	// non-/nix path: the shared mkGoTest builder exports HOME=$TMPDIR, which on
	// darwin is /nix-rooted, and Evaluate's READ-ONLY /nix rule would then make
	// ~/.aws readable — inverting the assertion below (`phillipg-nix-repo-base`
	// ADR 0021).
	t.Setenv("HOME", "/home/testuser")
	pe := patheval.New("/home/user/project")
	r := New(pe)
	tests := []struct {
		name    string
		command string
		want    hookio.Decision
	}{
		// In-zone file (project root) -> Approve.
		{"strings project binary", "strings /home/user/project/bin/tool", hookio.Approve},
		// Secret-adjacent path stays protected (~/.aws is an unknown zone, so the
		// read command abstains — the secret is never auto-approved).
		{"strings aws credentials abstains", "strings ~/.aws/credentials", hookio.NoOpinion},
		// Unknown system path -> Abstain (zone guard, matches cat /etc/passwd).
		{"strings /etc/passwd abstains", "strings /etc/passwd", hookio.NoOpinion},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			input := &hookio.HookInput{
				ToolName:  "Bash",
				CWD:       "/home/user/project",
				ToolInput: mustJSON(map[string]string{"command": tt.command}),
			}
			got := hookio.Verdict(r.Evaluate(input))
			if got.Decision != tt.want {
				t.Errorf("Decision = %v, want %v (reason: %s)", got.Decision, tt.want, got.Reason)
			}
		})
	}
}

// TestSafecmds_DynamicReadPath_Abstain is the pg2-2ke04 (P0 SECURITY) guard: a READ
// command whose path argument is dynamically expanded ($VAR / ${VAR} / $(...) /
// backtick) is NOT statically determinable, so it MUST NOT be approved — the same
// refusal TestSafecmds_DynamicWritePath_Abstain pins for writes.
//
// The bypass this closes: because looksLikePath matches only a literal `/`, `./`,
// `../` or `~/` prefix, a `$F` argument was not path-like, no zone check ran, and
// `F=/Users/me/.ssh/id_rsa; cat $F` auto-approved a read of a DENY-LISTED
// credential in every permission mode, while the identical `rm $F` was already
// refused.
func TestSafecmds_DynamicReadPath_Abstain(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	abstain := []string{
		"cat $F",
		"cat \"$F\"",
		"cat ${F}",
		"head -1 $F",
		"tail -f $LOGFILE",
		"xxd $F",
		"strings $F",
		"wc -l $f",
		"cat $HOME/.ssh/id_rsa",
		"cat $D/id_rsa",
		"cat ~/$REL",
		"cat /tmp/$F",
		"cat ./$F",
		"cat $(echo /Users/me/.ssh/id_rsa)",
		"cat `echo /Users/me/.ssh/id_rsa`",
		"grep x $F",
		"rg x $F",
		"sed -n 1p $F",
		"yq . $F",
		"gofmt -l $F",
		"jar tf $F",
		"bash -n $F",
		"jq . $F",
	}
	for _, cmd := range abstain {
		input := &hookio.HookInput{ToolName: "Bash", CWD: "/home/user/project", ToolInput: mustJSON(map[string]string{"command": cmd})}
		got := hookio.Verdict(r.Evaluate(input))
		if got.Decision != hookio.NoOpinion {
			t.Errorf("cmd %q: got %s (%s), want abstain (dynamic read path)", cmd, got.Decision, got.Reason)
		}
	}

	// Static in-zone reads are unchanged, proving the guard is scoped to dynamic
	// args rather than gating reads wholesale.
	approve := []string{
		"cat /home/user/project/README.md",
		"head -20 /home/user/project/go.mod",
		"wc -l /home/user/project/main.go",
		"grep -rn foo /home/user/project",
		"jq . /home/user/project/x.json",
		"cat",
	}
	for _, cmd := range approve {
		input := &hookio.HookInput{ToolName: "Bash", CWD: "/home/user/project", ToolInput: mustJSON(map[string]string{"command": cmd})}
		got := hookio.Verdict(r.Evaluate(input))
		if got.Decision != hookio.Approve {
			t.Errorf("cmd %q: got %s (%s), want approve (static in-zone read)", cmd, got.Decision, got.Reason)
		}
	}
}

// TestSafecmds_DynamicReadPath_RefusalCategory pins the pg2-4x2mu plumbing at its
// SOURCE: readPathIssue's ONE call site that stamps
// hookio.RefusalCategoryDynamicPathRead is the "has a dynamically-expanded path
// arg" branch, and ONLY that branch — a KNOWN-BAD resolved path
// ("references unknown path") and a WRITE command's OWN dynamic-path refusal
// (a DIFFERENT call site entirely, safecmds.go's `safeWriteCmds[basename] &&
// argsHaveDynamicExpansion` branch, which shares similar wording but is never
// routed through readPathIssue) must both stay uncategorized. envvars' relief is
// gated on this category, so a leak in either direction here would either
// silently widen the relief to writes/known-bad-paths, or silently fail to
// relieve the read shape it exists for.
func TestSafecmds_DynamicReadPath_RefusalCategory(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)

	tests := []struct {
		name         string
		cmd          string
		wantCategory hookio.RefusalCategory
	}{
		{"genuinely unresolvable dynamic path on a read", "cat $F", hookio.RefusalCategoryDynamicPathRead},
		{"same shape through a different reader", "jq . $F", hookio.RefusalCategoryDynamicPathRead},
		{"a KNOWN-BAD literal path is a substantive finding, not merely unresolvable", "cat /etc/shadow", hookio.RefusalCategoryUnspecified},
		{"a WRITE command's dynamic path is a DIFFERENT call site entirely", "mv $F /home/user/project/dest", hookio.RefusalCategoryUnspecified},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			input := &hookio.HookInput{ToolName: "Bash", CWD: "/home/user/project", ToolInput: mustJSON(map[string]string{"command": tt.cmd})}
			got := hookio.Verdict(r.Evaluate(input))
			if got.Decision != hookio.NoOpinion {
				t.Fatalf("precondition: cmd %q got %s (%s), want abstain", tt.cmd, got.Decision, got.Reason)
			}
			if got.RefusalCategory != tt.wantCategory {
				t.Errorf("cmd %q: RefusalCategory = %v (%s), want %v", tt.cmd, got.RefusalCategory, got.Reason, tt.wantCategory)
			}
		})
	}
}

// TestSafecmds_EverySafeReadCmdGatesDynamicPath enumerates safeReadCmds FROM THE MAP
// ITSELF — not from a hand-copied list — so a member added later cannot silently
// escape the pg2-2ke04 guard. Each member is asked to read a deny-listed credential
// through one variable hop; none may approve.
func TestSafecmds_EverySafeReadCmdGatesDynamicPath(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	if len(safeReadCmds) == 0 {
		t.Fatal("safeReadCmds is empty; the enumeration would assert nothing")
	}
	for cmdName := range safeReadCmds {
		for _, spelling := range []string{cmdName + " $F", cmdName + " \"$F\"", cmdName + " $(echo /Users/me/.ssh/id_rsa)"} {
			input := &hookio.HookInput{ToolName: "Bash", CWD: "/home/user/project", ToolInput: mustJSON(map[string]string{"command": spelling})}
			got := hookio.Verdict(r.Evaluate(input))
			if got.Decision == hookio.Approve {
				t.Errorf("safeReadCmds member %q: %q was APPROVED (%s); want != approve", cmdName, spelling, got.Reason)
			}
		}
	}
}

// TestSafecmds_ProgramOperandRole pins the ROLE split the pg2-2ke04 guard needs
// (programOperand / isDynamicPathOperand): awk's program, sed's script and jq's
// filter are CODE, and code legitimately contains a literal `$` — an awk field
// reference, a sed end-of-line anchor, a jq variable bound by --arg. Those args
// reach this rule POST-UNQUOTE, so the single-quoted `$` the shell never expands is
// textually identical to a live expansion; judging them by the coarse
// contains-a-dollar predicate would gate every `awk '{print $2}' file`.
//
// The program operand is NOT exempt — a program that is ITSELF a bare expansion is
// indistinguishable from a path and still refused.
//
// pg2-pui5w added the "quoted bare var program" / "sed quoted delete-last-line"
// cases: `'$1'` and `'$d'` are SHAPED exactly like isDynamicPathOperand's own
// bare-var-reference test (isBareVarReference would say yes to either), so
// BEFORE this bead they were refused even though they are single-quoted —
// cmdparse had no way to tell that quoting apart from a live `$1`/`$d` once
// both are flattened to the identical POST-UNQUOTE string. Now that
// programOperand/readPathIssue consult ArgLiveExpansion, a single-quoted
// operand never even reaches the shape check: provenance alone says static.
// The unquoted contrast cases pin that a GENUINE live `$1` (a real positional
// parameter reference) is still refused — the shape check still applies
// whenever provenance cannot rule the expansion out.
func TestSafecmds_ProgramOperandRole(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	tests := []struct {
		name    string
		command string
		want    hookio.Decision
	}{
		// Program/filter/script text containing a literal `$` stays approved.
		{"awk field ref", "awk '{print $1}' /home/user/project/x", hookio.Approve},
		{"awk field sep", `awk -F'\t' '{print $2}' /home/user/project/x`, hookio.Approve},
		{"awk assign flag", "awk -v n=1 '{print $n}' /home/user/project/x", hookio.Approve},
		{"sed eol anchor", "sed 's/x$//' /home/user/project/x", hookio.Approve},
		{"jq filter var", "jq '.count = $c' /home/user/project/x.json", hookio.Approve},
		{"jq arg then filter", "jq --arg a b '{a:$a}' /home/user/project/x.json", hookio.Approve},
		// pg2-pui5w: a single-quoted operand SHAPED like a bare var reference
		// (isBareVarReference would say yes) is still fully static — provenance
		// proves it, so the shape check never fires.
		{"awk quoted bare field ref", "awk '$1' /home/user/project/x", hookio.Approve},
		{"sed quoted delete-last-line", "sed '$d' /home/user/project/x", hookio.Approve},
		// A program operand that IS a bare expansion is still refused.
		{"awk bare var program", "awk $F", hookio.NoOpinion},
		{"sed bare var script", "sed $S /home/user/project/x", hookio.NoOpinion},
		{"jq bare var filter", "jq $Q /home/user/project/x.json", hookio.NoOpinion},
		{"awk subst program", "awk $(cat /home/user/project/prog.awk)", hookio.NoOpinion},
		// pg2-pui5w contrast: the IDENTICAL shape as the two quoted cases above,
		// but genuinely unquoted, is a REAL live expansion and stays refused —
		// provenance did not create a blanket exemption for the bare-var shape.
		{"awk unquoted bare field ref", "awk $1", hookio.NoOpinion},
		{"sed unquoted delete-last-line", "sed $d /home/user/project/x", hookio.NoOpinion},
		// A path BUILT from an expansion is refused even in program position.
		{"awk var-rooted path program", "awk $D/prog.awk", hookio.NoOpinion},
		// Program supplied by -f: every positional is a path, so the coarse
		// predicate applies to all of them.
		{"awk -f then dynamic file", "awk -f /home/user/project/p.awk $F", hookio.NoOpinion},
		{"sed -e then dynamic file", "sed -e 's/a/b/' $F", hookio.NoOpinion},
		// A dynamic FILE argument is refused even when a static program precedes it.
		{"awk program then dynamic file", "awk '{print $1}' $F", hookio.NoOpinion},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			input := &hookio.HookInput{ToolName: "Bash", CWD: "/home/user/project", ToolInput: mustJSON(map[string]string{"command": tt.command})}
			got := hookio.Verdict(r.Evaluate(input))
			if got.Decision != tt.want {
				t.Errorf("Decision = %v, want %v (reason: %s)", got.Decision, tt.want, got.Reason)
			}
		})
	}
}

// TestSafecmds_BrowsingCmdsKeepDynamicPaths records a DELIBERATE exclusion from the
// pg2-2ke04 guard: ls/find/du/stat/file/lsof expose names, sizes and timestamps but
// never file CONTENT, so a dynamic path there is not an exfiltration primitive and
// gating it would buy prompts with no security gain.
func TestSafecmds_BrowsingCmdsKeepDynamicPaths(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	for _, cmd := range []string{"ls $d", "ls -la $HOME", "find $d -name x", "du -sh $d", "stat $f"} {
		input := &hookio.HookInput{ToolName: "Bash", CWD: "/home/user/project", ToolInput: mustJSON(map[string]string{"command": cmd})}
		got := hookio.Verdict(r.Evaluate(input))
		if got.Decision != hookio.Approve {
			t.Errorf("cmd %q: got %s (%s), want approve (browsing commands are exempt)", cmd, got.Decision, got.Reason)
		}
	}
}

// TestSafecmds_Pg2_4k7yd_BrowsingAndTest pins the pg2-4k7yd fix: browsingCmds
// (ls/find/du/stat/file/lsof) and "test" now run their path operand through the
// same readability authority (patheval, via browsingPathIssue) that safeReadCmds
// already uses, instead of approving unconditionally.
//
// MEASURED ON MAIN, before this fix: `ls /etc/shadow` and `test -f /etc/shadow`
// both measured `allow`, bare, no substitution.
func TestSafecmds_Pg2_4k7yd_BrowsingAndTest(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	verdict := func(cmd string) hookio.RuleResult {
		input := &hookio.HookInput{ToolName: "Bash", CWD: "/home/user/project", ToolInput: mustJSON(map[string]string{"command": cmd})}
		return hookio.Verdict(r.Evaluate(input))
	}

	// Criterion 1: a sensitive/out-of-zone path now reaches a zone-checked
	// verdict, consistent with how `cat` on the identical path already behaves
	// (TestSafecmds_CatEtcPasswd_Abstain, and this file's own /etc/shadow cases
	// for cat/mkdir/grep in TestSafecmds_GluedQuoteParity_PathCandidate).
	sensitive := []string{
		"ls /etc/shadow", "find /etc/shadow", "du /etc/shadow", "stat /etc/shadow",
		"file /etc/shadow", "lsof /etc/shadow",
		"test -f /etc/shadow", "test -e /etc/shadow",
		// The xargs-routed forms mirror the direct ones (pg2-ygjs5's precedent:
		// a guard applied only to the direct spelling is one-spelling coverage).
		// The sensitive path is a STATIC arg to the inner command here (xargs's
		// own runtime-supplied stdin args are never visible to static analysis,
		// so that is not what this pins) — "true" is the innocuous left side of
		// the pipe, itself trivially alwaysSafe.
		"true | xargs ls /etc/shadow", "true | xargs test -f /etc/shadow",
	}
	for _, cmd := range sensitive {
		got := verdict(cmd)
		if got.Decision != hookio.NoOpinion {
			t.Errorf("cmd %q: got %s (%s), want abstain (zone-checked, matching cat)", cmd, got.Decision, got.Reason)
		}
	}

	// Criterion 2: an ordinary, non-sensitive path is UNAFFECTED — the blast
	// radius of the new zone check is bounded to genuinely out-of-zone paths.
	// /tmp/** is PathReadWrite and the project root is PathReadWrite, so both
	// CanRead(); "README.md" (bare, no /, ./, ../, ~/ prefix) IS path-shaped
	// since pg2-ujuda, and the zone check now genuinely runs on it — it stays
	// Approve because it resolves relative to CWD into this project's own
	// ReadWrite zone, not because it was skipped.
	ordinary := []string{
		"ls /tmp", "find /tmp", "stat /tmp",
		"test -f README.md",
		"test -f /home/user/project/README.md",
		"find /home/user/project | xargs ls -la",
		"true | xargs ls /tmp",
		"true | xargs test -f /home/user/project/README.md",
	}
	for _, cmd := range ordinary {
		got := verdict(cmd)
		if got.Decision != hookio.Approve {
			t.Errorf("cmd %q: got %s (%s), want approve (ordinary path, unaffected)", cmd, got.Decision, got.Reason)
		}
	}
}

// TestSafecmds_Tc_zo10s_FindDangerousFlags pins find's absorb-settings fix
// (tc-zo10s): a predicate that mutates, runs a program, or writes its match
// list to a file disqualifies the whole invocation, exactly like grep's
// --pre/--filter (pg2-ygjs5) — the search-root path being in-zone does not
// make an -exec/-delete/-fprint* payload read-only.
func TestSafecmds_Tc_zo10s_FindDangerousFlags(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	verdict := func(cmd string) hookio.RuleResult {
		input := &hookio.HookInput{ToolName: "Bash", CWD: "/home/user/project", ToolInput: mustJSON(map[string]string{"command": cmd})}
		return hookio.Verdict(r.Evaluate(input))
	}
	dangerous := []string{
		`find . -delete`,
		`find . -exec rm {} \;`,
		`find . -execdir rm {} \;`,
		`find . -ok rm {} \;`,
		`find . -okdir rm {} \;`,
		`find . -fprint /tmp/out`,
		`find . -fprint0 /tmp/out`,
		`find . -fprintf /tmp/out %p`,
		`find . -fls /tmp/out`,
		// through xargs too — a guard applied only to the direct spelling is
		// one-spelling coverage (pg2-ygjs5's precedent).
		`true | xargs find . -delete`,
	}
	for _, cmd := range dangerous {
		got := verdict(cmd)
		if got.Decision != hookio.NoOpinion {
			t.Errorf("cmd %q: got %s (%s), want abstain (dangerous find predicate)", cmd, got.Decision, got.Reason)
		}
	}
	// A find invocation with none of these predicates is unaffected by this guard.
	safe := []string{`find /home/user/project -name '*.go'`}
	for _, cmd := range safe {
		got := verdict(cmd)
		if got.Decision != hookio.Approve {
			t.Errorf("cmd %q: got %s (%s), want approve (no dangerous predicate)", cmd, got.Decision, got.Reason)
		}
	}
}

// TestSafecmds_FdExecFlags pins fd's exec-flag refusal: -x/-X/--exec/
// --exec-batch run a program for every match (the same capability as find's
// -exec), and that payload is not path-shaped, so the browsing zone check
// cannot see it. Every spelling (separate, =-glued, glued value, clustered
// short flag) and the xargs route must refuse; ordinary fd keeps approving.
func TestSafecmds_FdExecFlags(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	verdict := func(cmd string) hookio.RuleResult {
		input := &hookio.HookInput{ToolName: "Bash", CWD: "/home/user/project", ToolInput: mustJSON(map[string]string{"command": cmd})}
		return hookio.Verdict(r.Evaluate(input))
	}
	dangerous := []string{
		`fd . -x rm -rf`,
		`fd -X rm`,
		`fd --exec rm`,
		`fd --exec=rm`,
		`fd --exec-batch rm`,
		`fd --exec-batch=rm`,
		`fd -e go -x wc -l`,
		`fd -Hx rm`,
		`fd -xrm`,
		`fd -HIX rm`,
		`echo . | xargs fd -x rm`,
		`echo . | xargs fd --exec rm`,
		`echo . | xargs fd -Hx rm`,
	}
	for _, cmd := range dangerous {
		got := verdict(cmd)
		if got.Decision != hookio.NoOpinion {
			t.Errorf("cmd %q: got %s (%s), want abstain (fd exec flag)", cmd, got.Decision, got.Reason)
		}
	}
	// No exec flag: unchanged browsing treatment. `-ex` is `--extension x`
	// (a value-taking short flag swallows the rest of its cluster), and a
	// pattern that merely contains an x is not a flag.
	safe := []string{
		`fd -HI name`,
		`fd -e go`,
		`fd pattern src`,
		`fd -ex`,
		`fd -e x`,
		`fd xargs`,
		`echo . | xargs fd -HI name`,
	}
	for _, cmd := range safe {
		got := verdict(cmd)
		if got.Decision != hookio.Approve {
			t.Errorf("cmd %q: got %s (%s), want approve (no fd exec flag)", cmd, got.Decision, got.Reason)
		}
	}
}

// TestSafecmds_Tc_zo10s_FindPatternFlagsNotPaths pins findPatternFlags: a
// -name/-path/-iname/-ipath/-wholename/-iwholename/-regex/-iregex VALUE is a
// PATTERN find matches against each walked entry's name, never a path find
// opens, so it must not be zone-checked as one. Before this fix a pattern
// with a `../` prefix (a legitimate exclusion idiom, e.g. `-path '../.git'`)
// would be treated as a real path operand and zone-checked against the
// parent directory.
func TestSafecmds_Tc_zo10s_FindPatternFlagsNotPaths(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	verdict := func(cmd string) hookio.RuleResult {
		input := &hookio.HookInput{ToolName: "Bash", CWD: "/home/user/project", ToolInput: mustJSON(map[string]string{"command": cmd})}
		return hookio.Verdict(r.Evaluate(input))
	}
	cmds := []string{
		`find . -name ../secret`,
		`find . -iname ../secret`,
		`find . -path ../.git -prune -o -print`,
		`find . -ipath ../.git -prune -o -print`,
		`find . -wholename ../.git -prune -o -print`,
		`find . -iwholename ../.git -prune -o -print`,
		`find . -regex ../secret`,
		`find . -iregex ../secret`,
	}
	for _, cmd := range cmds {
		got := verdict(cmd)
		if got.Decision != hookio.Approve {
			t.Errorf("cmd %q: got %s (%s), want approve (pattern operand, not a path)", cmd, got.Decision, got.Reason)
		}
	}
}

// TestSafecmds_Tc_zo10s_FindAncestorOfProjectRoot pins the one deliberate
// widening findPathIssue makes beyond browsingPathIssue's plain zone check:
// find's search root may be a proper ANCESTOR of a real, non-fabricated
// project root — find only lists names under it, never content — but the
// bare filesystem root "/" is excluded (see findPathIssue's own doc).
func TestSafecmds_Tc_zo10s_FindAncestorOfProjectRoot(t *testing.T) {
	t.Parallel()
	// Deliberately NOT under /tmp: /tmp is its own always-granted ReadWrite
	// zone (classify()'s tmpRoot rule), which would make every case below
	// approve regardless of this bead's ancestor widening and defeat the
	// test's purpose.
	const projectRoot = "/home/user/workspace/project"
	pe := patheval.New(projectRoot)
	r := New(pe)
	verdict := func(cmd string) hookio.RuleResult {
		input := &hookio.HookInput{ToolName: "Bash", CWD: projectRoot, ToolInput: mustJSON(map[string]string{"command": cmd})}
		return hookio.Verdict(r.Evaluate(input))
	}

	for _, cmd := range []string{
		"find /home/user/workspace -name '*.nix'",
		"find /home/user -name '*.nix'",
	} {
		got := verdict(cmd)
		if got.Decision != hookio.Approve {
			t.Errorf("cmd %q: got %s (%s), want approve (ancestor of project root)", cmd, got.Decision, got.Reason)
		}
	}

	// The bare filesystem root is NOT granted by the ancestor widening.
	got := verdict("find / -maxdepth 6 -iname 'devbox' -type f")
	if got.Decision != hookio.NoOpinion {
		t.Errorf("cmd %q: got %s (%s), want abstain (bare \"/\" excluded from ancestor widening)", "find /", got.Decision, got.Reason)
	}

	// A sibling directory (not an ancestor) is still refused.
	got = verdict("find /home/user/other-project -name '*.nix'")
	if got.Decision != hookio.NoOpinion {
		t.Errorf("cmd %q: got %s (%s), want abstain (sibling, not an ancestor)", "find /home/user/other-project", got.Decision, got.Reason)
	}
}

// TestSafecmds_Pg2_4k7yd_SafeCmdSubstitutionsUnaffected pins the bead's scope
// guard: safeCmdSubstitutions members (readlink/realpath/basename, all still in
// the alwaysSafe map here) get NO zone check from this bead and measure exactly
// as before — Approve regardless of path — because pg2-zpct4 deliberately left
// no relation to preserve for them, and pg2-4k7yd's brief named them explicitly
// out of scope.
func TestSafecmds_Pg2_4k7yd_SafeCmdSubstitutionsUnaffected(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	commands := []string{
		"readlink /etc/shadow", "realpath /etc/shadow", "basename /etc/shadow",
		"dirname /etc/shadow",
	}
	for _, cmd := range commands {
		input := &hookio.HookInput{ToolName: "Bash", CWD: "/home/user/project", ToolInput: mustJSON(map[string]string{"command": cmd})}
		got := hookio.Verdict(r.Evaluate(input))
		if got.Decision != hookio.Approve {
			t.Errorf("cmd %q: got %s (%s), want approve (safeCmdSubstitutions member, out of scope, unchanged)", cmd, got.Decision, got.Reason)
		}
	}
}

// TestSafecmds_Pg2_8oaug_ReadlinkRealpathSubstitutionApproves is pg2-8oaug's
// fix (root cause: pg2-z9qw1): `diff $(readlink -f <path>) <other-path>` and
// the `realpath`/backtick spellings now resolve rather than abstaining.
//
// Before this fix, readPathIssue only ever tried cmdparse.ExpandInCommand for
// a dynamically-expanded argument, and that seam explicitly declines EVERY
// `$(...)`/backtick shape (see its own doc) — so a diff argument shaped
// `$(readlink -f <marketplace-symlink>)` tripped argHasDynamicExpansion,
// never resolved, and the whole compound abstained with
// RefusalCategoryDynamicPathRead despite the historical corpus being 86/86
// approved (pg2-z9qw1).
func TestSafecmds_Pg2_8oaug_ReadlinkRealpathSubstitutionApproves(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	cases := []struct {
		name string
		cmd  string
	}{
		{
			"the bead's target compound: readlink -f, plus the trailing freshness-check echo",
			`diff $(readlink -f /home/user/project/marketplace-link) /home/user/project/repo-source-file.txt && echo DIFF_EXIT=$?`,
		},
		{
			"realpath spelling",
			`diff $(realpath /home/user/project/marketplace-link) /home/user/project/repo-source-file.txt`,
		},
		{
			"backtick spelling",
			"diff `readlink -f /home/user/project/marketplace-link` /home/user/project/repo-source-file.txt",
		},
		{
			"the resolvable operand may be either diff positional, not just the first",
			`diff /home/user/project/repo-source-file.txt $(readlink -f /home/user/project/marketplace-link)`,
		},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			input := &hookio.HookInput{ToolName: "Bash", CWD: "/home/user/project", ToolInput: mustJSON(map[string]string{"command": tt.cmd})}
			got := hookio.Verdict(r.Evaluate(input))
			if got.Decision != hookio.Approve {
				t.Errorf("cmd %q: got %s (%s), want approve (readlink -f/realpath substitution now resolves)", tt.cmd, got.Decision, got.Reason)
			}
		})
	}
}

// TestSafecmds_Pg2_8oaug_OtherSubstitutionCommandStillAbstains is the required
// companion: this relief is deliberately narrow to the readlink -f/realpath
// shape (pg2-8oaug's option (b)), NOT a blanket "any $(...) substitution
// cmdparse.IsSafeSubstitutionBody would clear" widening (that was option (a),
// not implemented here) — a diff argument built from a DIFFERENT command
// substitution must keep abstaining exactly as before, even one
// (`id -u`) that IS unconditionally on cmdparse's own safeCmdSubstitutions
// allowlist. Only readlink/realpath answer the specific question
// readPathIssue asks (what FILE will diff actually open); nothing else does.
func TestSafecmds_Pg2_8oaug_OtherSubstitutionCommandStillAbstains(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	cases := []struct {
		name string
		cmd  string
	}{
		{"safe-cmd-substitution member, but not readlink/realpath", `diff $(id -u) /home/user/project/repo-source-file.txt && echo DIFF_EXIT=$?`},
		{"not on the safe-substitution allowlist at all", `diff $(uptime) /home/user/project/repo-source-file.txt && echo DIFF_EXIT=$?`},
		{"readlink without -f is a different, one-hop-only shape, deliberately not admitted", `diff $(readlink /home/user/project/marketplace-link) /home/user/project/repo-source-file.txt`},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			input := &hookio.HookInput{ToolName: "Bash", CWD: "/home/user/project", ToolInput: mustJSON(map[string]string{"command": tt.cmd})}
			got := hookio.Verdict(r.Evaluate(input))
			if got.Decision != hookio.NoOpinion {
				t.Errorf("cmd %q: got %s (%s), want abstain (only readlink -f/realpath are relieved, not every safe-cmd substitution)", tt.cmd, got.Decision, got.Reason)
			}
			if got.RefusalCategory != hookio.RefusalCategoryDynamicPathRead {
				t.Errorf("cmd %q: RefusalCategory = %v (%s), want RefusalCategoryDynamicPathRead", tt.cmd, got.RefusalCategory, got.Reason)
			}
		})
	}
}

// TestSafecmds_Pg2_8oaug_ResolvesRealSymlinkTarget proves the fix answers the
// question readPathIssue actually needs answered — is the FILE diff will open
// readable — rather than merely whether the readlink/realpath OPERAND's own
// (unresolved) path sits in a readable zone. A symlink whose own path is
// inside the project root but whose TARGET resolves OUTSIDE any readable zone
// must still abstain: a relief that only checked the operand's literal text
// (pg2-8oaug's option (a), the envvars.go-precedent allowlist relief, applied
// without its own separate resolution step) would have wrongly approved this.
func TestSafecmds_Pg2_8oaug_ResolvesRealSymlinkTarget(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	link := filepath.Join(dir, "marketplace-link")
	if err := os.Symlink("/etc/shadow", link); err != nil {
		t.Fatalf("Symlink: %v", err)
	}
	other := filepath.Join(dir, "repo-source-file.txt")
	if err := os.WriteFile(other, []byte("x"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	pe := patheval.New(dir)
	r := New(pe)
	cmd := "diff $(readlink -f " + link + ") " + other + " && echo DIFF_EXIT=$?"
	input := &hookio.HookInput{ToolName: "Bash", CWD: dir, ToolInput: mustJSON(map[string]string{"command": cmd})}
	got := hookio.Verdict(r.Evaluate(input))
	if got.Decision != hookio.NoOpinion {
		t.Errorf("cmd %q: got %s (%s), want abstain — the symlink's own path is in-zone but its resolved target (/etc/shadow) is not", cmd, got.Decision, got.Reason)
	}
}

// TestSafecmds_Pg2_fl9sh_BracketAliasesTest pins the pg2-fl9sh fix: "[" is
// POSIX's alias for "test" (`[ -d /tmp ]` == `test -d /tmp`) and must take the
// exact same zone-checked branch — in both the main loop and the xargs
// inner-command mirror — instead of falling through to the unknown-command
// case and abstaining the whole compound.
//
// MEASURED against the live installed binary before this fix (pg2-fl9sh):
// `test -d /tmp && echo yes` measured allow; `[ -d /tmp ] && echo yes` and
// `[ -n "$FOO" ] && echo yes` (no file operand at all) both measured abstain.
func TestSafecmds_Pg2_fl9sh_BracketAliasesTest(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	verdict := func(cmd string) hookio.RuleResult {
		input := &hookio.HookInput{ToolName: "Bash", CWD: "/home/user/project", ToolInput: mustJSON(map[string]string{"command": cmd})}
		return hookio.Verdict(r.Evaluate(input))
	}

	// Criterion 1: ordinary "[" usage approves exactly like the equivalent
	// "test" spelling — a readable-zone path operand, and a pure string test
	// with no file operand at all (the trailing "]" token itself must not be
	// mistaken for an out-of-zone path).
	ordinary := []string{
		"[ -d /tmp ]",
		"[ -f README.md ]",
		"[ -f /home/user/project/README.md ]",
		`[ -n "$FOO" ]`,
		"true | xargs [ -f /home/user/project/README.md ]",
	}
	for _, cmd := range ordinary {
		got := verdict(cmd)
		if got.Decision != hookio.Approve {
			t.Errorf("cmd %q: got %s (%s), want approve (\"[\" is test's POSIX alias)", cmd, got.Decision, got.Reason)
		}
	}

	// Criterion 2: the zone check still fires through "[" — recognizing it as
	// test's alias MUST NOT regress into an unconditional approve.
	sensitive := []string{
		"[ -f /etc/shadow ]",
		"[ -e /etc/shadow ]",
		"true | xargs [ -f /etc/shadow ]",
	}
	for _, cmd := range sensitive {
		got := verdict(cmd)
		if got.Decision != hookio.NoOpinion {
			t.Errorf("cmd %q: got %s (%s), want abstain (zone-checked, matching test/browsingCmds)", cmd, got.Decision, got.Reason)
		}
	}
}

// TestReadPathIssue_IsNeverLooserThanTheStaticSubstitutionSeam is the pg2-zpct4
// reconciliation asserted as a RELATION, from the side that OWNS path readability.
//
// THE RELATION: whenever this rule's readPathIssue refuses a path for reading, cmdparse's
// static safe-substitution seam must NOT clear the same read. Clearance there means
// ExpansionSafeCmd, which skips the substitution recursion entirely — so a cleared body's
// paths never reach this function at all, and the seam's own screen stands in place of the
// whole zone model. That is exactly how `X=$(cat /etc/shadow) echo hi` reached `allow`
// while `cat /etc/shadow` abstained: two path models, and the capture reached the weaker.
//
// Stated as a relation rather than as rows, it survives retuning EITHER model: add a zone
// to `patheval`, add an entry to `secretpath`, or move a command between cmdparse's two
// substitution lists, and the relation still says the one thing that must stay true. A
// verdict table would have to be rewritten by whoever retuned it, which is how the two
// models drifted apart in the first place.
//
// It deliberately does NOT assert the converse. The seam is allowed to be STRICTER than
// this rule — it refuses a `jq` FILTER shaped like a secret path, and it refuses whole
// shapes (pipelines, heredocs, `git show`) this rule would clear — and an equality
// assertion would forbid that safe direction of drift.
func TestReadPathIssue_IsNeverLooserThanTheStaticSubstitutionSeam(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	// Content readers only: these are the commands that can emit another file's bytes,
	// and therefore the ones for which "may this path be read" decides anything. The
	// list is the intersection this bead reconciles — every entry is on cmdparse's
	// fileReaderSubstitutions AND on this rule's read path.
	readers := []string{"cat", "head -1", "tail -1", "wc -l", "grep -c x", "jq -r .x", "yq .a"}
	paths := []string{
		// Out of every readable zone: the class the two models disagreed about.
		"/etc/shadow", "/etc/passwd", "/", "/var/log/system.log",
		"/home/other/.aws/credentials", "~someuser/notes.txt",
		// Deny-listed, where they already agreed.
		".env", "/home/user/.ssh/id_rsa", "~/.ssh/config", "secrets/db.yaml",
		// In zone: the relation must hold here too, and it does so by the seam
		// DELEGATING rather than by it guessing "readable".
		"/home/user/project/go.mod", "./go.mod", "../go.mod", "go.mod",
	}
	for _, r := range readers {
		for _, p := range paths {
			args := append(strings.Fields(r)[1:], p)
			if issue, _ := readPathIssue(args, pe, "", true, nil); issue == "" {
				continue // this rule clears the read; the seam may do as it likes
			}
			for _, body := range []string{r + " " + p, r + " < " + p} {
				if cmdparse.IsSafeSubstitutionBody(body) {
					t.Errorf("PATH MODELS DISAGREE: readPathIssue refuses %q for %q, but cmdparse.IsSafeSubstitutionBody(%q) = true — the captured spelling would skip this rule entirely",
						p, r, body)
				}
			}
		}
	}
}

// TestSafecmds_GluedQuoteParity_PathCandidate is pg2-52eod's relation-fixture
// requirement, generalizing pg2-6f2gu's TestEvaluateCp_TargetDirectoryGluedQuoteParity
// past cp's bespoke `--target-directory=` extraction to pathCandidate itself — the
// seam every OTHER read/write/reject check in this file shares (readPathIssue,
// hasRejectPath, hasUnsafeWritePath, evaluateCp's other positional loops,
// argsHaveDynamicExpansion). A value glued to an unquoted flag name AND wrapped in a
// shell quote (`--flag='X'`) must reach the SAME verdict as the unquoted glued
// spelling (`--flag=X`) and the space-separated spelling (`--flag X`) — all three are
// identical to the shell.
//
// CONFIRMED LIVE, pre-fix (this bead's brief, reproduced against this tree before the
// change): cat/mkdir/ls each auto-approved the quoted glued spelling of a path
// cmdparse.GluedFlagValue never unwrapped, while their unquoted twins correctly
// abstained/refused. grep is the fourth family here, and it is DELIBERATELY not
// pathCandidate's own caller — it goes through cmdparse.SkipGrepPattern, this bead's
// audited THIRD (in fact fourth, see internal/rules/gitdir) caller of
// cmdparse.GluedFlagValue, so this fixture also proves that seam was fixed.
func TestSafecmds_GluedQuoteParity_PathCandidate(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	pe.SetSandboxConfig(&patheval.SandboxFilesystemConfig{
		// A DenyRead zone NOT covered by internal/secretpath's own lexical list, so
		// this exercises hasRejectPath's patheval.PathReject branch specifically
		// rather than re-proving secrets.Rule's independent (and already-fixed)
		// ".ssh"/".env" coverage.
		DenyRead: []string{"/etc/company-secrets"},
	})
	r := New(pe)

	verdictFor := func(cmd string) hookio.RuleResult {
		input := &hookio.HookInput{
			ToolName:  "Bash",
			CWD:       "/home/user/project",
			ToolInput: mustJSON(map[string]string{"command": cmd}),
		}
		return hookio.Verdict(r.Evaluate(input))
	}

	// Each template has exactly one "%s" — the flag's value slot — filled with the
	// space-separated arg, the glued-unquoted value, and the glued-quoted value in
	// turn, so a case defines its command shape ONCE rather than three times.
	cases := []struct {
		name     string
		template string // e.g. "cat --output %s" — %s is replaced by the value spelling
		space    string // the SPACE form's value token (flag and value as two args)
		glued    string // the flag=value PREFIX for the glued forms, e.g. "--output="
		path     string
		want     hookio.Decision
	}{
		// The three CONFIRMED examples from the bead brief, each a different
		// pathCandidate consumer: readPathIssue (cat, safeReadCmds), hasUnsafeWritePath
		// (mkdir, safeWriteCmds), browsingPathIssue (ls, browsingCmds).
		{"cat --output (readPathIssue: unknown path)", "cat %s", "--output /etc/shadow", "--output=", "/etc/shadow", hookio.NoOpinion},
		{"mkdir --mode (hasUnsafeWritePath)", "mkdir %s", "--mode /etc/shadow", "--mode=", "/etc/shadow", hookio.NoOpinion},
		// UPDATED by pg2-4k7yd: this case used to pin `Approve` here with a note that
		// patheval.PathReject was unreachable via a plain Evaluate() call, so the OLD
		// guard (hasRejectPath, tested only for that literal value) could never fire.
		// pg2-4k7yd replaced it with browsingPathIssue, which requires
		// pe.Evaluate(cand).CanRead() — the SAME predicate readPathIssue already applies
		// to cat/mkdir above — so an out-of-zone path now abstains here too, and all
		// three spellings still agree (the parity this test exists to prove).
		{"ls --sort (browsingPathIssue: unknown path, pg2-4k7yd)", "ls %s", "--sort /etc/company-secrets/config", "--sort=", "/etc/company-secrets/config", hookio.NoOpinion},
		// A FOURTH command family, deliberately NOT a pathCandidate caller directly:
		// grep's file-flag operand is emitted by cmdparse.SkipGrepPattern, this bead's
		// audited third/fourth caller of cmdparse.GluedFlagValue.
		{"grep --file (SkipGrepPattern file-flag operand)", "grep %s x.log", "--file /etc/shadow", "--file=", "/etc/shadow", hookio.NoOpinion},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			spaced := strings.Replace(c.template, "%s", c.space, 1)
			gluedPlain := strings.Replace(c.template, "%s", c.glued+c.path, 1)
			gluedQuoted := strings.Replace(c.template, "%s", c.glued+"'"+c.path+"'", 1)

			sv, gv, qv := verdictFor(spaced), verdictFor(gluedPlain), verdictFor(gluedQuoted)

			if gv.Decision != sv.Decision {
				t.Errorf("GLUED-SPELLING DISAGREEMENT: %q is %s but %q is %s",
					gluedPlain, gv.Decision, spaced, sv.Decision)
			}
			if qv.Decision != sv.Decision {
				t.Errorf("GLUED-QUOTE DISAGREEMENT: %q is %s (%s) but %q is %s (%s) — both are identical to the shell and MUST reach the same verdict (pg2-52eod)",
					gluedQuoted, qv.Decision, qv.Reason, spaced, sv.Decision, sv.Reason)
			}
			for _, got := range []hookio.RuleResult{sv, gv, qv} {
				if got.Decision != c.want {
					t.Errorf("got %s (%s), want %s", got.Decision, got.Reason, c.want)
				}
			}
		})
	}
}

// TestSafecmds_MalformedGluedQuotingAbstains pins pg2-52eod's fail-closed
// requirement, generalizing pg2-mp9oq's evaluateCp-specific
// TestEvaluateCp_TargetDirectoryMalformedGluedQuotingAbstains to every OTHER
// pathCandidate consumer in this file. A glued value whose quoting is MALFORMED
// (cmdparse.UnwrapGluedQuotes declines — returns it unchanged) must not fall through
// to the unconditional Approve at the end of each branch: BEFORE this fix a declined
// value stayed quote-wrapped, so it never started with an unquoted
// `/`/`./`/`../`/`~`, looksLikePath was false, and the corresponding zone/write/reject
// check was skipped entirely.
func TestSafecmds_MalformedGluedQuotingAbstains(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)

	tests := []struct {
		name string
		cmd  string
	}{
		{"cat: double-wrapped", "cat --output=''/etc/shadow''"},
		{"cat: interior wrapper character", "cat --output='/etc/shadow'x'/etc/shadow'"},
		{"mkdir: double-wrapped", "mkdir --mode=''/etc/shadow''"},
		{"mkdir: interior wrapper character", "mkdir --mode='/etc/shadow'x'/etc/shadow'"},
		{"ls: double-wrapped", "ls --sort=''/etc/shadow''"},
		{"grep --file: double-wrapped", "grep --file=''/etc/shadow'' x.log"},
		{"grep --file: interior wrapper character", "grep --file='/etc/shadow'x'/etc/shadow' x.log"},
		// cp's OTHER positional loop (not --target-directory=, which pg2-mp9oq
		// already covers) — the standard-mode source/destination scan, exercised via
		// a GLUED flag this bead's audit found nowhere else in this rule (mkdir/cat
		// above already cover a bare command's glued flag; cp's positional loop is
		// the site, not a new shape of malformed value).
		{"cp standard mode: glued malformed destination", "cp ./a.txt --unknown-flag=''/etc/shadow''"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			input := &hookio.HookInput{
				ToolName:  "Bash",
				CWD:       "/home/user/project",
				ToolInput: mustJSON(map[string]string{"command": tt.cmd}),
			}
			got := hookio.Verdict(r.Evaluate(input))
			if got.Decision != hookio.NoOpinion {
				t.Errorf("cmd %q: got %s (%s), want abstain — malformed glued quoting must fail closed, never approve", tt.cmd, got.Decision, got.Reason)
			}
		})
	}
}

// TestSafecmds_ArgsHaveDynamicExpansion_IndependentOfMalformedQuoting pins
// argsHaveDynamicExpansion's independence (this bead's acceptance criterion 5): it
// must keep Abstaining on a `$`-expansion regardless of this change, AND it must
// ALSO abstain on malformed glued quoting via the SAME pathCandidate seam — the two
// are separate signals folded by the SAME predicate (see argsHaveDynamicExpansion's
// doc), so this test pins both without confusing one for the other.
func TestSafecmds_ArgsHaveDynamicExpansion_IndependentOfMalformedQuoting(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)

	tests := []struct {
		name string
		cmd  string
	}{
		{"dynamic expansion, unrelated to quoting", "rm -rf $HOME/.ssh"},
		{"dynamic expansion via glued flag", "touch --reference=$HOME/.bashrc"},
		{"malformed glued quoting, no expansion at all", "mkdir --mode=''/etc/shadow''"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			input := &hookio.HookInput{
				ToolName:  "Bash",
				CWD:       "/home/user/project",
				ToolInput: mustJSON(map[string]string{"command": tt.cmd}),
			}
			got := hookio.Verdict(r.Evaluate(input))
			if got.Decision != hookio.NoOpinion {
				t.Errorf("cmd %q: got %s (%s), want abstain", tt.cmd, got.Decision, got.Reason)
			}
		})
	}
}

// TestSafecmds_SessionModeAndWtdone_Approve pins session-mode's and wtdone's
// membership in the alwaysSafe set (pg2-hel4i): both basenames previously fell
// through to the "Unknown command" default and abstained via chain
// exhaustion despite a 132/132 historical approval rate (pg2-qhdpy). Every
// args shape below Approves because alwaysSafe short-circuits before any
// argument inspection — including the compound corpus shape from the
// original bead's recipe, which chains a `cd` (also alwaysSafe) into wtdone.
func TestSafecmds_SessionModeAndWtdone_Approve(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	tests := []struct {
		name    string
		command string
	}{
		{"session-mode set-status finished", `session-mode set-status finished`},
		{"session-mode start mode --force", `session-mode start drain-beads --force`},
		{
			"compound cd + wtdone corpus shape",
			`cd "$CC" && wtdone "$FB" --cc "$CC"; echo "EXIT=$?"`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			input := &hookio.HookInput{
				ToolName:  "Bash",
				CWD:       "/home/user/project",
				ToolInput: mustJSON(map[string]string{"command": tt.command}),
			}
			got := hookio.Verdict(r.Evaluate(input))
			if got.Decision != hookio.Approve {
				t.Errorf("cmd %q: got %s (%s), want approve (session-mode/wtdone are alwaysSafe)", tt.command, got.Decision, got.Reason)
			}
		})
	}
}

// TestSafecmds_HandoffCreate pins handoff-create's argument-aware branch
// (pg2-8ksxn): wrap-up-session's documented invocations (both modes) approve;
// anything outside the script's closed flag surface, a missing flag value, a
// positional argument, or a --body-file/--bd-dir outside a readable zone is
// refused rather than approved.
func TestSafecmds_HandoffCreate(t *testing.T) {
	// Pin HOME so the `~/.ssh/id_rsa` credential-store case below is expanded
	// against a fixed, non-/nix, non-temp home. HOME is read once at evaluator
	// construction, so it must be set first. Under the shared mkGoTest builder
	// HOME=$TMPDIR, which on darwin is /nix-rooted; the tilde path then lands
	// inside Evaluate's READ-ONLY /nix zone and the credential store becomes
	// readable (got approve, want abstain). The pin changes only where `~`
	// points, not the assertion: a real credential path must still abstain
	// (same fix as TestSafecmds_Strings; phillipg-nix-repo-base ADR 0021;
	// pg2-bri3b).
	t.Setenv("HOME", "/home/testuser")
	pe := patheval.New("/home/user/project")
	r := New(pe)
	tests := []struct {
		name    string
		command string
		want    hookio.Decision
	}{
		{
			"attended (SKILL.md shape)",
			`handoff-create --attended --session-id "f4277a73-7f61-46e3-aad7-283884ee5324" --title "finish pg-router retry" --body-file "/tmp/body.md"`,
			hookio.Approve,
		},
		{
			"unattended with provenance label",
			`handoff-create --unattended --session-id abc123 --title "finish the work" --body-file /home/user/project/body.md --label auto-session-wrapped`,
			hookio.Approve,
		},
		{
			"title naming a sensitive path is free text, not a read",
			`handoff-create --attended --session-id abc --title "fix /etc/shadow handling" --body-file /tmp/body.md`,
			hookio.Approve,
		},
		{
			"explicit actor and bd-dir inside the project",
			`handoff-create --unattended --session-id abc --title t --body-file /tmp/b.md --actor abc-wrapup --bd-dir /home/user/project`,
			hookio.Approve,
		},
		{
			"attended with --needs-human (the operator will resume it personally)",
			`handoff-create --attended --needs-human --session-id abc --title "continue the design" --body-file /tmp/body.md`,
			hookio.Approve,
		},
		{
			// The script, not the approver, refuses this pairing (exit 2,
			// nothing created): the flag is still inside the flag surface.
			"--needs-human with --unattended is left to the script",
			`handoff-create --unattended --needs-human --session-id abc --title t --body-file /tmp/b.md`,
			hookio.Approve,
		},
		{"help", `handoff-create --help`, hookio.Approve},
		{
			"body-file outside any readable zone",
			`handoff-create --attended --session-id abc --title t --body-file /etc/shadow`,
			hookio.NoOpinion,
		},
		{
			"body-file is a credential store",
			`handoff-create --attended --session-id abc --title t --body-file ~/.ssh/id_rsa`,
			hookio.NoOpinion,
		},
		{
			"body-file dynamically expanded",
			`handoff-create --attended --session-id abc --title t --body-file "$BODY"`,
			hookio.NoOpinion,
		},
		{
			"bd-dir outside any readable zone",
			`handoff-create --unattended --session-id abc --title t --body-file /tmp/b.md --bd-dir /etc`,
			hookio.NoOpinion,
		},
		{
			"unknown flag",
			`handoff-create --attended --session-id abc --title t --body-file /tmp/b.md --force`,
			hookio.NoOpinion,
		},
		{
			"glued flag=value spelling is outside the surface",
			`handoff-create --attended --session-id=abc --title t --body-file /tmp/b.md`,
			hookio.NoOpinion,
		},
		{
			"positional argument",
			`handoff-create --attended --session-id abc --title t --body-file /tmp/b.md extra`,
			hookio.NoOpinion,
		},
		{
			"flag missing its value",
			`handoff-create --attended --session-id abc --title`,
			hookio.NoOpinion,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			input := &hookio.HookInput{
				ToolName:  "Bash",
				CWD:       "/home/user/project",
				ToolInput: mustJSON(map[string]string{"command": tt.command}),
			}
			got := hookio.Verdict(r.Evaluate(input))
			if got.Decision != tt.want {
				t.Errorf("cmd %q: got %s (%s), want %s", tt.command, got.Decision, got.Reason, tt.want)
			}
		})
	}
}

// TestSafecmds_ForLoopVar_GomuOverlayShape_Approve is pg2-jk1t5's end-to-end
// fix: the gomu_overlay compound (pg2-2ti41, 112/112 historically-approved
// rows measured always-abstaining) must now APPROVE. `SP` is set the same
// way TestSafecmds_InCommandLiteralRelief_Approve simulates an earlier
// leaf's plain assignment (via InCommandVars directly, exactly as the real
// engine would synthesize it — see TestSafecmds_WholeCompoundDirectAbstainsAtAssignmentLeaf
// for why the assignment cannot be included as literal text in ToolInput
// here); `f` is the for-loop's OWN iteration variable, which this bead is
// what makes resolvable at all.
func TestSafecmds_ForLoopVar_GomuOverlayShape_Approve(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	input := &hookio.HookInput{
		ToolName:      "Bash",
		CWD:           "/home/user/project",
		ToolInput:     mustJSON(map[string]string{"command": `for f in gate-post gate-base; do cat "$SP/runs/$f.meta"; done`}),
		InCommandVars: map[string]string{"SP": "/home/user/project"},
	}
	got := hookio.Verdict(r.Evaluate(input))
	if got.Decision != hookio.Approve {
		t.Errorf("gomu_overlay for-loop compound: got %s (%s), want approve (the loop var must resolve like a plain assignment)", got.Decision, got.Reason)
	}
}

// TestSafecmds_ForLoopVar_UnsafeZone_Abstains is the SECURITY-PRESERVING
// companion the bead explicitly requires: a for-loop variable that resolves
// to a path OUTSIDE a readable zone must keep abstaining/denying exactly as
// the literal spelling would (TestSafecmds_InCommandLiteralRelief_ResolvedDangerousLiteralStillAbstains's
// single-assignment case) — this bead's relief is the per-argument zone
// check running on EVERY value of the loop's word list, never a blanket
// "read-only verb" allowlist that would let `for f in /etc/shadow …; do cat
// "$f"; done`-shaped commands through unchecked.
func TestSafecmds_ForLoopVar_UnsafeZone_Abstains(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	input := &hookio.HookInput{
		ToolName:  "Bash",
		CWD:       "/home/user/project",
		ToolInput: mustJSON(map[string]string{"command": `for f in /etc/shadow /etc/passwd; do cat "$f"; done`}),
	}
	got := hookio.Verdict(r.Evaluate(input))
	if got.Decision != hookio.NoOpinion {
		t.Errorf("unsafe-zone for-loop variant: got %s (%s), want abstain — the per-argument zone check MUST still run for every value of the loop's word list", got.Decision, got.Reason)
	}
	if !strings.Contains(got.Reason, "references unknown path /etc/shadow") {
		t.Errorf("reason %q does not name the unreadable zone", got.Reason)
	}
}

// TestSafecmds_ForLoopVar_NonLiteralWordList_Abstains is the bead's other
// REQUIRED negative: a for-loop whose word list itself contains a shell
// expansion is NOT a source of trustworthy literal text, so the loop
// variable must stay unresolved and the command must fall back to today's
// (pre-pg2-jk1t5) "has a dynamically-expanded path arg" refusal — exactly as
// if this bead did not exist. `SP` resolves (proving the OTHER half of the
// argument is not what is blocking approval); `f` must not.
func TestSafecmds_ForLoopVar_NonLiteralWordList_Abstains(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	input := &hookio.HookInput{
		ToolName:      "Bash",
		CWD:           "/home/user/project",
		ToolInput:     mustJSON(map[string]string{"command": `for f in $(echo gate-post); do cat "$SP/runs/$f.meta"; done`}),
		InCommandVars: map[string]string{"SP": "/home/user/project"},
	}
	got := hookio.Verdict(r.Evaluate(input))
	if got.Decision != hookio.NoOpinion {
		t.Errorf("non-literal for-loop word list: got %s (%s), want abstain (the loop var must NOT be treated as resolvable)", got.Decision, got.Reason)
	}
	if !strings.Contains(got.Reason, "has a dynamically-expanded path arg") {
		t.Errorf("reason %q does not name the dynamic-expansion refusal", got.Reason)
	}
}

// TestIsProcSafeReadPath pins isProcSafeReadPath's allowlist shape directly:
// top-level diagnostic files, the curated per-PID leaf set (numeric pid,
// "self", "thread-self"), and — most importantly — every excluded shape that
// would otherwise let a `/proc`-prefixed literal smuggle access to something
// OUTSIDE `/proc` (cwd/root/exe/fd/environ/maps/mem — see the map's own doc),
// plus a `..`-traversal attempt that lexically escapes `/proc` entirely.
func TestIsProcSafeReadPath(t *testing.T) {
	t.Parallel()
	tests := []struct {
		path string
		want bool
	}{
		{"/proc/loadavg", true},
		{"/proc/diskstats", true},
		{"/proc/sys/kernel/hostname", true},
		{"/proc/1234/status", true},
		{"/proc/1234/io", true},
		{"/proc/1234/wchan", true},
		{"/proc/self/status", true},
		{"/proc/thread-self/stat", true},
		// exclusions: symlink/handle escape vectors
		{"/proc/1234/cwd", false},
		{"/proc/1234/root", false},
		{"/proc/1234/exe", false},
		{"/proc/1234/fd", false},
		{"/proc/1234/fd/3", false},
		{"/proc/1234/environ", false},
		{"/proc/1234/maps", false},
		{"/proc/1234/mem", false},
		// escape attempt through a would-be-safe leaf name one level deeper
		{"/proc/1234/root/etc/shadow", false},
		{"/proc/self/root/etc/shadow", false},
		// not a pid/self/thread-self at all
		{"/proc/kcore", false},
		{"/proc/notapid/status", false},
		// traversal lexically escapes /proc before this predicate ever sees it
		{"/proc/../etc/shadow", false},
		// exclusion: a randomness SOURCE, not a state report — see
		// procSafeTopLevelFiles' doc for the measured envvars interaction this
		// closes (tc-424ks)
		{"/proc/sys/kernel/random/uuid", false},
		{"/proc/sys/kernel/random/boot_id", false},
		// unrelated paths
		{"/etc/passwd", false},
		{"/proc", false},
	}
	for _, tt := range tests {
		if got := isProcSafeReadPath(tt.path); got != tt.want {
			t.Errorf("isProcSafeReadPath(%q) = %v, want %v", tt.path, got, tt.want)
		}
	}
}

// TestSafecmds_ProcTopLevel_Approve pins the end-to-end shape (tc-424ks): a
// `cat`/`ls` of a known-safe top-level `/proc` diagnostic file is approved,
// where before this bead it abstained ("references unknown path") because
// the zone model has no opinion on `/proc` at all.
func TestSafecmds_ProcTopLevel_Approve(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	for _, cmd := range []string{"cat /proc/loadavg", "ls -la /proc/loadavg"} {
		input := &hookio.HookInput{
			ToolName:  "Bash",
			CWD:       "/home/user/project",
			ToolInput: mustJSON(map[string]string{"command": cmd}),
		}
		got := hookio.Verdict(r.Evaluate(input))
		if got.Decision != hookio.Approve {
			t.Errorf("%s: got %s (%s), want approve", cmd, got.Decision, got.Reason)
		}
	}
}

// TestSafecmds_ProcPerPID_Approve pins the curated per-PID leaf set end to
// end, matching the corpus evidence (tc-424ks: `cat /proc/<pid>/status`,
// `cat /proc/<pid>/io`).
func TestSafecmds_ProcPerPID_Approve(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	for _, cmd := range []string{"cat /proc/105764/io", "cat /proc/449196/status | grep State"} {
		input := &hookio.HookInput{
			ToolName:  "Bash",
			CWD:       "/home/user/project",
			ToolInput: mustJSON(map[string]string{"command": cmd}),
		}
		got := hookio.Verdict(r.Evaluate(input))
		if got.Decision != hookio.Approve {
			t.Errorf("%s: got %s (%s), want approve", cmd, got.Decision, got.Reason)
		}
	}
}

// TestSafecmds_ProcEscapeVectors_Abstain pins that the excluded /proc shapes
// (a symlink to somewhere else, or the environment/memory of an arbitrary
// process) still defer to claude-code rather than auto-approving — the
// security-relevant negative space isProcSafeReadPath's own doc names.
func TestSafecmds_ProcEscapeVectors_Abstain(t *testing.T) {
	t.Parallel()
	pe := patheval.New("/home/user/project")
	r := New(pe)
	for _, cmd := range []string{
		"cat /proc/self/root/etc/shadow",
		"cat /proc/1234/environ",
		"cat /proc/1234/fd/3",
		"cat /proc/1234/cwd",
	} {
		input := &hookio.HookInput{
			ToolName:  "Bash",
			CWD:       "/home/user/project",
			ToolInput: mustJSON(map[string]string{"command": cmd}),
		}
		got := hookio.Verdict(r.Evaluate(input))
		if got.Decision != hookio.NoOpinion {
			t.Errorf("%s: got %s (%s), want abstain", cmd, got.Decision, got.Reason)
		}
	}
}

// A mixed-quoted path word keeps its quote characters through the lowering, so
// it must be resolved as the shell does before the zone check: `touch ”/etc/x`
// and `cat ”/etc/shadow` are outside the project exactly like the plain spelling.
func TestSafecmds_MixedQuotedPathWordZone(t *testing.T) {
	t.Parallel()
	r := New(patheval.New("/home/user/project"))
	verdict := func(cmd string) hookio.Decision {
		return hookio.Verdict(r.Evaluate(&hookio.HookInput{
			ToolName:  "Bash",
			CWD:       "/home/user/project",
			ToolInput: mustJSON(map[string]string{"command": cmd}),
		})).Decision
	}
	for _, c := range []struct{ plain, mixed string }{
		{"touch /etc/x", "touch ''/etc/x"},
		{"cat /etc/shadow", "cat ''/etc/shadow"},
		{"cat /etc/shadow", "cat '/etc'/shadow"},
		{"cat --output=/etc/shadow", "cat --output=''/etc/shadow"},
	} {
		want := verdict(c.plain)
		if want == hookio.Approve {
			t.Fatalf("control %q unexpectedly approves", c.plain)
		}
		if got := verdict(c.mixed); got != want {
			t.Errorf("%q: got %v, want %v (same as %q)", c.mixed, got, want, c.plain)
		}
	}
	if got := verdict("cat ''README.md"); got != hookio.Approve {
		t.Errorf("in-project mixed-quoted word: got %v, want Approve", got)
	}
}
