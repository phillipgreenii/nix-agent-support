package effectpolicy

import (
	"strings"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
)

// pluginForm is one shell command form a first-party plugin skill, command or
// agent INSTRUCTS an agent to run, literalized the way an agent would type it
// (placeholders such as <id> or $WT replaced by realistic literals; <ROOT> is
// the checkout the command runs in). want is the verdict the NEW effect engine
// must reach; note records WHY a form is deliberately not approved.
type pluginForm struct {
	plugin  string
	command string
	want    evalcontract.Decision
	note    string
}

// pluginForms is the executable INVENTORY of pg2-cjfpy.2 (parent epic
// pg2-cjfpy; operator ruling, Phillip, 2026-10-04, verbatim: "any command
// which is supposed to work as part of a skill should be autoapproved"): every
// command form the agent-support marketplace plugins instruct (wayfinder-beads,
// bead-grooming, beads-lifecycle, beads-dolt-doctor, plan-decompose,
// session-wrapup, integrate-branch, pg-go-mutate, pg-ccaudit, pg-wi-flow,
// claude-extended-tool-approver, bash-scripting, behavior-docs-conformance;
// bash-lsp and service-daemon-checklist instruct no
// commands, and pb is excluded by the epic). Approve rows are the
// ruling made true; every Abstain/Reject row carries the reason it is a
// deliberate exception — a ruling collision (guardrail: listed, not
// overridden), a safety exception (R5: approve only when sure), or a form that
// is not a real command — so a future change that quietly flips one is caught
// here.
//
// SHELL STATEMENT FORMS (pg2-dbrsg, found by pg2-cjfpy.2): the forms that need
// shell machinery rather than a command schema — `X="$(cmd)"` assignments, `[ ]`
// tests, `for`/`while`/`case`, and the builtins read/shift/exit/pwd — are the
// rows after the "shell statement forms" marker below. Each approves exactly
// when every command it contains approves (an assignment's `$(...)` is graded by
// the same effect analysis as a command typed on its own). What stays
// non-approvable carries its reason in the row:
//
//   - A QUOTED VARIABLE USED AS A PATH (`git -C "$WT" ...`, `cd "$WT"`) is a
//     runtime value, and this engine does not resolve in-command variables
//     (the old engine did, through cmdparse.InCommandVars; threading that seam
//     into the effect engine is a separate piece of work, not done here), so
//     even `WT=/abs && git -C "$WT" status` abstains. Approval applies to the
//     LITERAL-path form agents can type (`git -C /abs/path status`). Skill
//     templates that say `"$WT"` should instruct a literal absolute path. The one
//     exception (pg2-niyyq) is the double-quoted program of a `bash -c`, which the
//     OUTER shell expands before bash starts: `WT=/abs` on its own statement
//     followed by `bgrun x -- bash -c "cd $WT && ..."` is judged as the expanded
//     text (cmdparse.StraightLineVars; TestPluginSupportToolDecisions).
//   - A LIVE EXPANSION AS A POSITIONAL (`bd show "$ID"`, `git log $X`;
//     pg2-5ctay) is a runtime value that may start with `-` and be parsed as an
//     option the schema never modeled (X=--output=/tmp/pwn), so it abstains
//     even where the same command with a literal argument approves. The
//     exceptions are positionals after `--`, words that open with a literal
//     character (`main..$X`, or the skills' quoted note marker `"[worktree-review
//     $(date +%F)] ..."` whose first byte is a quoted literal `[`; pg2-i4lbg),
//     commands whose options are all inert (echo,
//     true, false), and `test`/`[` operands beside a literal operator. This
//     is the same remedy as the quoted-variable path forms above: type the
//     literal value.
//   - `[[ ]]`, `(( ))`, `let`, an array-element assignment and `$((...))`
//     evaluate their operands as ARITHMETIC, which runs a command substitution
//     found in variable text; `[ -v ]`/`[ -R ]` take a name that may carry an
//     array subscript (same hazard). None is approved.
//   - A persistent assignment of a shell-behaviour variable (IFS, CDPATH, ...)
//     or of GIT_DIR/GIT_INDEX_FILE changes every later command's meaning.
//   - `tr` has no schema, so a `$(tr ...)` substitution abstains until it gets
//     one (adding a schema also needs its --help hash recorded for the
//     spec-drift check). `date` got its schema in pg2-slsc0, so `$(date +%F)` approves.
//   - Builtins not listed (break, continue, return, set, trap, local, wait, ...)
//     have no schema and abstain; the four the skills use are modeled.
var pluginForms = []pluginForm{
	{"wayfinder-beads", "bd show pg2-abc12", evalcontract.Approve, ""},
	{"wayfinder-beads", "bd list --json", evalcontract.Approve, ""},
	{"wayfinder-beads", "bd search \"terms\"", evalcontract.Approve, ""},
	{"wayfinder-beads", "bd ready", evalcontract.Approve, ""},
	{"wayfinder-beads", "bd ready --parent pg2-map1 --unassigned", evalcontract.Approve, ""},
	{"wayfinder-beads", "bd ready --claim --actor sess-1", evalcontract.Approve, ""},
	{"wayfinder-beads", "bd update pg2-abc12 --claim --actor sess-1", evalcontract.Approve, ""},
	{"wayfinder-beads", "bd update pg2-abc12 --status open --assignee \"\" --actor sess-1", evalcontract.Approve, ""},
	{"wayfinder-beads", "bd update pg2-abc12 --status blocked --assignee \"\" --actor sess-1", evalcontract.Approve, ""},
	{"wayfinder-beads", "bd update pg2-abc12 --add-label a,b", evalcontract.Approve, ""},
	{"wayfinder-beads", "bd update pg2-map1 --body-file /tmp/body.md", evalcontract.Approve, ""},
	{"wayfinder-beads", "bd comment pg2-abc12 \"the answer\"", evalcontract.Approve, ""},
	{"wayfinder-beads", "bd close pg2-abc12 --reason \"one-line gist\" --actor sess-1", evalcontract.Approve, ""},
	{"wayfinder-beads", "bd create \"title\" -t task -p 2 -d \"body\"", evalcontract.Approve, ""},
	{"wayfinder-beads", "bd create \"title\" --parent pg2-map1", evalcontract.Approve, ""},
	{"wayfinder-beads", "bd create \"dest\" -t epic -l wayfinder:map --body-file /tmp/body.md --actor sess-1", evalcontract.Approve, ""},
	{"wayfinder-beads", "bd create \"question\" --parent pg2-map1 --no-inherit-labels -l wayfinder:question -d \"## Question\" --actor sess-1", evalcontract.Approve, ""},
	{"wayfinder-beads", "bd dep add pg2-a --blocked-by pg2-b", evalcontract.Approve, ""},
	{"wayfinder-beads", "bd dep list pg2-a", evalcontract.Approve, ""},
	{"bead-grooming", "bd list --status open --exclude-label human,has-acceptance-criteria --limit 0", evalcontract.Approve, ""},
	{"bead-grooming", "bd show pg2-abc12", evalcontract.Approve, ""},
	{"bead-grooming", "bd search \"key terms\"", evalcontract.Approve, ""},
	{"bead-grooming", "bd dep list pg2-abc12", evalcontract.Approve, ""},
	{"bead-grooming", "bd update pg2-abc12 --acceptance \"- [ ] statement one\"", evalcontract.Approve, ""},
	{"bead-grooming", "bd update pg2-abc12 --add-label has-acceptance-criteria", evalcontract.Approve, ""},
	{"bead-grooming", "bd update pg2-abc12 --append-notes \"Open questions\"", evalcontract.Approve, ""},
	{"bead-grooming", "bd update pg2-abc12 --add-label human", evalcontract.Approve, ""},
	{"bead-grooming", "bd update pg2-abc12 --add-label escalated", evalcontract.Approve, ""},
	{"bead-grooming", "bd update pg2-abc12 --title \"t\" --type task -p 2 --description \"d\"", evalcontract.Approve, ""},
	{"bead-grooming", "bd lint", evalcontract.Approve, ""},
	{"bead-grooming", "bd human list", evalcontract.Approve, ""},
	{"bead-grooming", "bd q \"quick capture\"", evalcontract.Approve, ""},
	{"beads-lifecycle", "bd list", evalcontract.Approve, ""},
	{"beads-lifecycle", "bd show pg2-abc12 --json", evalcontract.Approve, ""},
	{"beads-lifecycle", "bd update pg2-abc12 --claim --actor sess-1", evalcontract.Approve, ""},
	{"beads-lifecycle", "bd ready --claim --actor sess-1", evalcontract.Approve, ""},
	{"beads-lifecycle", "bd update pg2-abc12 --status open --assignee \"\"", evalcontract.Approve, ""},
	{"beads-lifecycle", "bd update pg2-abc12 --add-label human,worktree-review --priority 0 --append-notes \"[worktree-review 2026-10-04] note. Promoted P2->P0.\" --actor sess-1", evalcontract.Approve, ""},
	{"beads-lifecycle", "bd update pg2-abc12 --remove-label human,worktree-review --priority 2 --status open --assignee \"\" --append-notes \"[worktree-review-resolved 2026-10-04] verdict. Restored P0->P2.\" --actor sess-1", evalcontract.Approve, ""},
	{"beads-lifecycle", "bd update pg2-abc12 --remove-label worktree-review --priority 2 --append-notes \"resolved\" --actor sess-1", evalcontract.Approve, ""},
	{"beads-lifecycle", "bd close pg2-abc12 --reason \"verdict\" --actor sess-1", evalcontract.Approve, ""},
	{"beads-lifecycle", "bd dep add pg2-a --blocked-by pg2-b", evalcontract.Approve, ""},
	{"beads-lifecycle", "bd dep list pg2-a", evalcontract.Approve, ""},
	{"beads-lifecycle", "bd dep cycles", evalcontract.Approve, ""},
	{"beads-lifecycle", "bd dep add --help", evalcontract.Approve, ""},
	{"beads-lifecycle", "bd update pg2-abc12 --remove-label human --status open --assignee \"\" --actor sess-1", evalcontract.Approve, ""},
	{"beads-lifecycle", "bd ready --label human", evalcontract.Approve, ""},
	{"beads-lifecycle", "bd ready --exclude-label human --label bb", evalcontract.Approve, ""},
	{"beads-lifecycle", "bd list --parent pg2-abc12 --status all -n 0", evalcontract.Approve, ""},
	{"beads-lifecycle", "bd children pg2-abc12", evalcontract.Approve, ""},
	{"beads-lifecycle", "bd comments pg2-abc12", evalcontract.Approve, ""},
	{"beads-lifecycle", "bd list --desc-contains 'artifact' --status all -n 0 --json", evalcontract.Approve, ""},
	{"beads-lifecycle", "bd show pg2-abc12 --json --include-comments", evalcontract.Approve, ""},
	{"beads-lifecycle", "bd show pg2-abc12 --json | jq -r '(if type==\"object\" and has(\"data\") then .data else . end)[0].notes // \"\"' | rg -o 'Promoted P[0-9]->P[0-9]' | tail -1", evalcontract.Approve, ""},
	{"beads-lifecycle", "bd list --desc-contains \"artifact\" --status all -n 0 --json | jq -r '(if type==\"object\" and has(\"data\") then .data else . end)[] | \"== \\(.id) ==\"' | rg -in 'operator ruled|superseded'", evalcontract.Approve, ""},
	{"beads-lifecycle", "bd create \"title\" --deps \"discovered-from:pg2-abc12\"", evalcontract.Approve, ""},
	{"beads-lifecycle", "bd version", evalcontract.Approve, ""},
	{"beads-lifecycle", "git merge-base --is-ancestor abc1234 main", evalcontract.Approve, ""},
	{"beads-lifecycle", "git fetch --quiet origin", evalcontract.Approve, ""},
	{"beads-lifecycle", "git branch -r --contains abc1234", evalcontract.Approve, ""},
	{"beads-lifecycle", "git cherry -v main feature-x", evalcontract.Approve, ""},
	{"beads-lifecycle", "git ls-tree -r --name-only main -- docs/plan.md", evalcontract.Approve, ""},
	{"beads-lifecycle", "git grep -c -- 'symbol' main -- packages/foo", evalcontract.Approve, ""},
	{"beads-lifecycle", "git range-diff main..old main..new", evalcontract.Approve, ""},
	{"beads-lifecycle", "fd -HI artifact <ROOT>", evalcontract.Approve, ""},
	{"beads-lifecycle", "rg -uu -in 'operator ruled|superseded' -g '*artifact*' <ROOT>", evalcontract.Approve, ""},
	{"beads-lifecycle", "handoff-create --unattended --session-id sess-1 --title \"subject\" --body-file /tmp/body.md --label auto-session-wrapped", evalcontract.Approve, ""},
	{"beads-lifecycle", "handoff-create --attended --session-id sess-1 --title \"subject\" --body-file /tmp/body.md", evalcontract.Approve, ""},
	{"beads-lifecycle", "handoff-create --attended --needs-human --session-id sess-1 --title \"subject\" --body-file /tmp/body.md", evalcontract.Approve, ""},
	{"beads-lifecycle", "bd comment pg2-abc12 \"ABSORBED: item => pg2-def34\"", evalcontract.Approve, ""},
	{"beads-lifecycle", "bd close pg2-abc12 --reason \"handoff absorbed\" --actor sess-1", evalcontract.Approve, ""},
	{"beads-lifecycle", "bd show pg2-abc12 --json | jq -r '(if type==\"object\" and has(\"data\") then .data else . end) | .[0] | \"\\(.issue_type)\\t\\(.metadata.handed_off_from_session // \"\")\"'", evalcontract.Approve, ""},
	{"beads-dolt-doctor", "bd dolt show", evalcontract.Approve, ""},
	{"beads-dolt-doctor", "bd dolt status", evalcontract.Approve, ""},
	{"beads-dolt-doctor", "bd dolt test", evalcontract.Approve, ""},
	{"beads-dolt-doctor", "bd stats", evalcontract.Approve, ""},
	{"beads-dolt-doctor", "du -sh ./.beads/dolt", evalcontract.Approve, ""},
	{"beads-dolt-doctor", "ps -axo pid,ppid,lstart,command | grep '[d]olt sql-server'", evalcontract.Approve, ""},
	{"beads-dolt-doctor", "ps -p 123 -o command=", evalcontract.Approve, ""},
	{"beads-dolt-doctor", "lsof -nP -iTCP:25252 | grep LISTEN", evalcontract.Approve, ""},
	{"beads-dolt-doctor", "launchctl list org.nixos.beads-dolt-server", evalcontract.Approve, ""},
	{"beads-dolt-doctor", "launchctl bootout gui/501/org.nixos.beads-dolt-server", evalcontract.Abstain, "service-lifecycle change: not approved (R5; runbook step after confirming data safety)"},
	{"beads-dolt-doctor", "pkill -f 'dolt sql-server'", evalcontract.Abstain, "destructive process kill: not approved (R5; peer sessions share build commands)"},
	// Operator ruling 2026-12-28 (Phillip, verbatim "3 b"): approve launchctl bootstrap <domain> <plist>.
	{"beads-dolt-doctor", "launchctl bootstrap gui/501 ~/Library/LaunchAgents/org.nixos.beads-dolt-server.plist", evalcontract.Approve, ""},
	{"beads-dolt-doctor", "launchctl bootstrap gui/501", evalcontract.Abstain, "bootstrap needs a plist operand"},
	{"beads-dolt-doctor", "launchctl bootstrap --foo gui/501 /x.plist", evalcontract.Abstain, "bootstrap documents no flags: unmodeled"},
	{"beads-dolt-doctor", "launchctl kickstart gui/501/org.nixos.beads-dolt-server", evalcontract.Abstain, "other lifecycle verbs stay unmodeled"},
	{"beads-dolt-doctor", "launchctl load /x.plist", evalcontract.Abstain, "other lifecycle verbs stay unmodeled"},
	{"beads-dolt-doctor", "mysql -h 127.0.0.1 -P 25252 -u root --skip-password", evalcontract.Abstain, "interactive client against the shared Dolt server: arbitrary SQL, not approved"},
	{"plan-decompose", "bd list --label docket --status all -n 0 --json", evalcontract.Approve, ""},
	{"plan-decompose", "bd label remove pg2-abc12 docket", evalcontract.Approve, ""},
	{"plan-decompose", "bd dep list pg2-trig1", evalcontract.Approve, ""},
	{"plan-decompose", "bd list --parent pg2-up1 --status closed -n 0 --json", evalcontract.Approve, ""},
	{"plan-decompose", "bd update pg2-phase1 --design-file /tmp/design.md", evalcontract.Approve, ""},
	{"plan-decompose", "bd create \"title\" -t task --labels human -d \"body\"", evalcontract.Approve, ""},
	{"plan-decompose", "bd dep add pg2-trig1 --blocked-by pg2-esc1", evalcontract.Approve, ""},
	{"plan-decompose", "bd show pg2-packet1 --json | jq -c '.data[0].metadata'", evalcontract.Approve, ""},
	{"plan-decompose", "bd defer pg2-packet1", evalcontract.Approve, ""},
	{"plan-decompose", "bd undefer pg2-packet1", evalcontract.Approve, ""},
	{"plan-decompose", "bd create \"title\" -t epic --parent pg2-prog1 --no-inherit-labels --label docket,phase --design-file /tmp/slice.md --metadata '{\"pd_phase\":\"x\"}'", evalcontract.Approve, ""},
	{"plan-decompose", "bd create \"title\" -t task --parent pg2-prog1 --no-inherit-labels --label phase-trigger -p 2 -d \"Run phase-decompose\"", evalcontract.Approve, ""},
	{"plan-decompose", "bd dep add pg2-phase1 --blocked-by pg2-trig1", evalcontract.Approve, ""},
	{"plan-decompose", "bd update pg2-trig1 --append-notes \"placeholder note\"", evalcontract.Approve, ""},
	{"plan-decompose", "bd update pg2-trig1 --priority 2", evalcontract.Approve, ""},
	{"plan-decompose", "bd comment pg2-trig1 \"text\"", evalcontract.Approve, ""},
	{"plan-decompose", "bd update pg2-pk1 --set-metadata k=v", evalcontract.Approve, ""},
	{"plan-decompose", "bd update pg2-pk1 --unset-metadata pd_stale", evalcontract.Approve, ""},
	{"plan-decompose", "bd update pg2-pk1 --body-file /tmp/body.md", evalcontract.Approve, ""},
	{"plan-decompose", "bd update pg2-pk1 --set-metadata pd_curated_rev=R --set-metadata pd_stale=R", evalcontract.Approve, ""},
	{"plan-decompose", "bd update --help", evalcontract.Approve, ""},
	{"plan-decompose", "bd comment pg2-t1 --file /tmp<ROOT>rt.md", evalcontract.Approve, ""},
	{"plan-decompose", "bd comments pg2-abc12 --json", evalcontract.Approve, ""},
	{"plan-decompose", "bd list --parent pg2-doc1 --status all -n 50 --offset 50 --json", evalcontract.Approve, ""},
	{"plan-decompose", "bd close pg2-epic1 --reason \"outcome\"", evalcontract.Approve, ""},
	{"plan-decompose", "bd update pg2-doc1 --set-metadata pd_phase=released:partial", evalcontract.Approve, ""},
	{"plan-decompose", "claude-marketplace/plan-decompose/scripts/create-packet.sh --parent pg2-epic1 --title \"title\" --body-file /tmp/body.md --acceptance \"criteria\" --metadata '{}' --actor sess-1", evalcontract.Approve, ""},
	{"plan-decompose", "claude-marketplace/plan-decompose/scripts/assemble-packet.sh --design /tmp/design.md --in /tmp/draft.md --out /tmp/body.md", evalcontract.Approve, ""},
	{"plan-decompose", "claude-marketplace/plan-decompose/scripts/update-packet.sh --id pg2-pk1 --body-file /tmp/body.md --acceptance-file /tmp/acc.md --actor sess-1", evalcontract.Approve, ""},
	// The absolute marketplace-path form of the three packet scripts is NOT a row here: its verdict
	// depends on a real nix-store-backed marketplace install under HOME, so it is pinned hermetically
	// by TestMarketplacePluginScriptAbsolutePath (marketplace_plugin_script_test.go; pg2-yr90y).
	{"plan-decompose", "claude-marketplace/plan-decompose/scripts/chunk-for-bd-field.sh /tmp/in.md /tmp/out-prefix", evalcontract.Approve, ""},
	{"plan-decompose", "claude-marketplace/plan-decompose/scripts/audit-docket-label-leak.sh", evalcontract.Approve, ""},
	{"plan-decompose", "git apply --unidiff-zero /tmp/diff.patch", evalcontract.Abstain, "paths written are inside the patch: not statically modelable"},
	{"plan-decompose", "git diff --no-index /tmp/a /tmp/b", evalcontract.Approve, ""},
	{"plan-decompose", "git ls-files packages/foo", evalcontract.Approve, ""},
	{"plan-decompose", "nix build .#checks.aarch64-darwin.foo", evalcontract.Approve, ""},
	{"plan-decompose", "nix flake check", evalcontract.Approve, ""},
	{"session-wrapup", "session-mode show", evalcontract.Approve, ""},
	{"session-wrapup", "session-mode start wrap-up-session", evalcontract.Approve, ""},
	{"session-wrapup", "session-mode set-status stopping", evalcontract.Approve, ""},
	{"session-wrapup", "session-mode set-status finished", evalcontract.Approve, ""},
	{"session-wrapup", "session-mode set-status finished --handoff-bead pg2-abc12", evalcontract.Approve, ""},
	{"session-wrapup", "bd close pg2-a pg2-b --reason=\"done\" --actor sess-1", evalcontract.Approve, ""},
	{"session-wrapup", "bd create --title=\"t\" --description=\"why\" --type=task -p 2", evalcontract.Approve, ""},
	{"session-wrapup", "bd ready --claim", evalcontract.Approve, ""},
	{"session-wrapup", "bd list --status in_progress", evalcontract.Approve, ""},
	{"session-wrapup", "bd list --status in_progress --assignee me", evalcontract.Approve, ""},
	{"session-wrapup", "bd list --type=merge-request", evalcontract.Approve, ""},
	{"session-wrapup", "bd update pg2-abc12 --add-label auto-session-wrapped", evalcontract.Approve, ""},
	{"session-wrapup", "prek run --files a.go b.go", evalcontract.Approve, ""},
	{"session-wrapup", "pg-hooks run pre-commit a.go b.go", evalcontract.Approve, ""},
	{"session-wrapup", "pg-hooks status --porcelain", evalcontract.Approve, ""},
	{"session-wrapup", "pg-hooks fix", evalcontract.Approve, ""},
	{"session-wrapup", "pg-test-runner .", evalcontract.Approve, ""},
	{"session-wrapup", "pg-test-runner . 2>&1", evalcontract.Approve, ""},
	{"session-wrapup", "pg-test-runner --labels unit --files a.go b.go", evalcontract.Approve, ""},
	{"session-wrapup", "pg-test-runner --all", evalcontract.Approve, ""},
	{"session-wrapup", "pg-test-runner --config /tmp/evil.json .", evalcontract.Abstain, "--config swaps in an arbitrary configuration the runner executes: unmodeled flag"},
	{"session-wrapup", "pg-test-runner --update-snapshots .", evalcontract.Abstain, "unmodeled flag stays insufficient"},
	{"session-wrapup", "nix build .#checks.aarch64-darwin.foo", evalcontract.Approve, ""},
	{"session-wrapup", "go test ./...", evalcontract.Approve, ""},
	{"session-wrapup", "git worktree add <ROOT>/.worktrees/clean", evalcontract.Approve, ""},
	{"session-wrapup", "git -C <ROOT> rev-parse --abbrev-ref HEAD", evalcontract.Approve, ""},
	{"session-wrapup", "git -C <ROOT> status --porcelain", evalcontract.Approve, ""},
	{"session-wrapup", "git checkout main", evalcontract.Abstain, "R3: agent must not re-checkout the canonical clone on its own initiative"},
	{"session-wrapup", "git stash -u", evalcontract.Abstain, "R3: agent must not stash the canonical clone on its own initiative"},
	{"session-wrapup", "git stash pop", evalcontract.Abstain, "R3: agent must not stash the canonical clone on its own initiative"},
	{"session-wrapup", "git log @{u}..", evalcontract.Approve, ""},
	{"session-wrapup", "git log main..", evalcontract.Approve, ""},
	{"session-wrapup", "git status", evalcontract.Approve, ""},
	{"session-wrapup", "git rev-list --count @{u}..HEAD", evalcontract.Approve, ""},
	{"session-wrapup", "git rev-list --count origin/main..main", evalcontract.Approve, ""},
	{"session-wrapup", "git merge --ff-only origin/feature", evalcontract.Approve, ""},
	{"session-wrapup", "git branch -d feature", evalcontract.Approve, ""},
	{"session-wrapup", "pn workspace push", evalcontract.Approve, ""},
	{"session-wrapup", "pn workspace update", evalcontract.Approve, ""},
	{"session-wrapup", "pn workspace apply", evalcontract.Approve, ""},
	{"session-wrapup", "pn workspace doctor", evalcontract.Approve, ""},
	{"session-wrapup", "pn workspace doctor --fix", evalcontract.Abstain, "session-wrapup forbids doctor --fix (ff-merges the canonical clone); repo-base schema omits it"},
	{"session-wrapup", "pn workspace workforest list", evalcontract.Approve, ""},
	{"session-wrapup", "pn workspace workforest remove feature", evalcontract.Abstain, "pg2-4zyqf: workforest remove is NOT relieved by the 2026-09-17 operator ruling (repo-base schema omits it)"},
	{"session-wrapup", "pn workspace workforest prune", evalcontract.Approve, ""},
	{"session-wrapup", "wtdone feature --cc <ROOT>", evalcontract.Approve, ""},
	{"integrate-branch", "integrate-branch-support", evalcontract.Approve, ""},
	{"integrate-branch", "integrate-branch-support --facts", evalcontract.Approve, ""},
	{"integrate-branch", "integrate-branch-support --prek-branch-diff", evalcontract.Approve, ""},
	{"integrate-branch", "integrate-branch-support --bundle-refresh abc1234", evalcontract.Approve, ""},
	{"integrate-branch", "git config --get pgii-integrate-branch.primaryBranch", evalcontract.Approve, ""},
	{"integrate-branch", "git config pgii-integrate-branch.primaryBranch", evalcontract.Approve, ""},
	{"integrate-branch", "git config pgii-integrate-branch.strategy ff-merge-to-main", evalcontract.Abstain, "git config writes are judged per key (P16, a later phase)"},
	{"integrate-branch", "git rev-parse --abbrev-ref HEAD", evalcontract.Approve, ""},
	{"integrate-branch", "git rev-parse --git-common-dir", evalcontract.Approve, ""},
	{"integrate-branch", "git rev-parse --path-format=absolute --git-common-dir", evalcontract.Approve, ""},
	{"integrate-branch", "git -C <ROOT> rev-parse --abbrev-ref HEAD", evalcontract.Approve, ""},
	{"integrate-branch", "git -C <ROOT> status --porcelain", evalcontract.Approve, ""},
	{"integrate-branch", "git -C <ROOT>/.worktrees/wt rev-parse --git-path rebase-merge", evalcontract.Approve, ""},
	{"integrate-branch", "git -C <ROOT>/.worktrees/wt rev-parse --abbrev-ref --symbolic-full-name @{u}", evalcontract.Approve, ""},
	{"integrate-branch", "git -C <ROOT>/.worktrees/wt remote", evalcontract.Approve, ""},
	{"integrate-branch", "git -C <ROOT>/.worktrees/wt push -u origin feature", evalcontract.Approve, ""},
	{"integrate-branch", "git -C <ROOT>/.worktrees/wt fetch origin feature", evalcontract.Approve, ""},
	{"integrate-branch", "git -c rerere.enabled=false -C <ROOT>/.worktrees/wt rebase main", evalcontract.Approve, ""},
	{"integrate-branch", "git -c rerere.enabled=false -C <ROOT>/.worktrees/wt rebase origin/feature", evalcontract.Approve, ""},
	{"integrate-branch", "git -C <ROOT>/.worktrees/wt push --force-with-lease -u origin feature", evalcontract.Approve, ""},
	{"integrate-branch", "git -C <ROOT>/.worktrees/wt diff --name-only --diff-filter=U", evalcontract.Approve, ""},
	{"integrate-branch", "git -C <ROOT>/.worktrees/wt checkout --theirs -- flake.lock", evalcontract.Approve, ""},
	{"integrate-branch", "git -C <ROOT>/.worktrees/wt add flake.lock", evalcontract.Approve, ""},
	{"integrate-branch", "git -C <ROOT>/.worktrees/wt rebase --continue", evalcontract.Approve, ""},
	{"integrate-branch", "git -C <ROOT>/.worktrees/wt rebase --abort", evalcontract.Approve, ""},
	{"integrate-branch", "git -C <ROOT>/.worktrees/wt commit -m 'chore: relock flake.lock after rebase'", evalcontract.Approve, ""},
	{"integrate-branch", "git -C <ROOT>/.worktrees/wt status --porcelain -- flake.lock", evalcontract.Approve, ""},
	{"integrate-branch", "git -C <ROOT> merge --ff-only feature", evalcontract.Approve, ""},
	{"integrate-branch", "git -C <ROOT> rev-parse main", evalcontract.Approve, ""},
	{"integrate-branch", "git -C <ROOT>/.worktrees/wt diff --name-only main...", evalcontract.Approve, ""},
	{"integrate-branch", "git diff --name-only main...", evalcontract.Approve, ""},
	{"integrate-branch", "git status --porcelain", evalcontract.Approve, ""},
	{"integrate-branch", "git stash list", evalcontract.Approve, ""},
	// pg2-xu7sz: no --force approves without any state probe (git itself refuses a
	// dirty/locked worktree); the force forms keep the tc-vn5z state ladder.
	{"integrate-branch", "git worktree remove <ROOT>/.worktrees/wt", evalcontract.Approve, ""},
	{"integrate-branch", "git worktree remove --force <ROOT>/.worktrees/wt", evalcontract.Abstain, "operator ruling pg2-xu7sz: --force forms stay on the tc-vn5z clean-worktree state ladder (undeterminable state abstains)"},
	{"integrate-branch", "git worktree remove -f <ROOT>/.worktrees/wt", evalcontract.Abstain, "operator ruling pg2-xu7sz: --force forms stay on the tc-vn5z clean-worktree state ladder (undeterminable state abstains)"},
	{"pb", "gh pr ready --undo 12", evalcontract.Approve, ""},
	{"pb", "gh pr ready 12 --undo", evalcontract.Approve, ""},
	{"pb", "gh pr ready 12", evalcontract.Abstain, "operator ruling pg2-psiqh (2026-08-24, unchanged by pg2-xu7sz): only the draft-restoring --undo approves"},
	{"pb", "gh pr ready", evalcontract.Abstain, "operator ruling pg2-psiqh (2026-08-24, unchanged by pg2-xu7sz): only the draft-restoring --undo approves"},
	{"pb", "gh pr ready --undo=false 12", evalcontract.Abstain, "a false value cancels --undo, leaving plain gh pr ready"},
	{"pb", "git -C <ROOT> branch -D drain/pg2-abc12", evalcontract.Approve, ""},
	{"pb", "git -C <ROOT> branch -D main", evalcontract.Approve, "operator ruling pg2-xu7sz: ANY branch"},
	{"pb", "git -C <ROOT> branch -Df drain/pg2-abc12", evalcontract.Abstain, "only the plain -D spelling is modeled; the -Df cluster is unmodeled"},
	{"integrate-branch", "git worktree prune", evalcontract.Approve, ""},
	{"integrate-branch", "git branch -d feature", evalcontract.Approve, ""},
	{"integrate-branch", "git rebase --continue", evalcontract.Approve, ""},
	{"integrate-branch", "git rebase --abort", evalcontract.Approve, ""},
	{"integrate-branch", "nix flake update", evalcontract.Approve, ""},
	{"integrate-branch", "nix flake lock", evalcontract.Approve, ""},
	{"integrate-branch", "nix flake update nixpkgs", evalcontract.Approve, ""},
	{"integrate-branch", "pg-hooks run pre-land feature", evalcontract.Approve, ""},
	{"integrate-branch", "pg-hooks status --porcelain", evalcontract.Approve, ""},
	{"integrate-branch", "prek run --all-files", evalcontract.Approve, ""},
	{"integrate-branch", "nix build .#checks.aarch64-darwin.foo", evalcontract.Approve, ""},
	{"integrate-branch", "bgcheck pg-hooks-refresh-repo", evalcontract.Approve, ""},
	{"integrate-branch", "wtdone feature --cc <ROOT>", evalcontract.Approve, ""},
	{"integrate-branch", "gh pr view feature --json url,state,number", evalcontract.Approve, ""},
	{"integrate-branch", "gh pr create --draft --head feature --base main --fill", evalcontract.Approve, ""},
	{"integrate-branch", "git push -u origin feature", evalcontract.Approve, ""},
	{"integrate-branch", "git push", evalcontract.Approve, ""},
	{"pg-go-mutate", "pg-go-mutate ./internal/collect --workers 1", evalcontract.Approve, ""},
	{"pg-go-mutate", "pg-go-mutate ./internal/collect --workers 1 --json >pgm.json", evalcontract.Approve, ""},
	{"pg-go-mutate", "jq --arg file collect.go --argjson line 95 --arg type branch_condition '.statistics' pgm.json", evalcontract.Approve, ""},
	{"pg-go-mutate", "go build ./...", evalcontract.Approve, ""},
	{"pg-go-mutate", "go test ./...", evalcontract.Approve, ""},
	{"pg-ccaudit", "pg-ccaudit status", evalcontract.Approve, ""},
	{"pg-ccaudit", "pg-ccaudit queries", evalcontract.Approve, ""},
	{"pg-ccaudit", "pg-ccaudit queries --verbose", evalcontract.Approve, ""},
	{"pg-ccaudit", "pg-ccaudit query error-rate-by-tool --since 2026-07-22 --until 2026-07-30", evalcontract.Approve, ""},
	{"pg-ccaudit", "pg-ccaudit query session-concentration 'sig' --since 2026-07-22 --until 2026-07-30", evalcontract.Approve, ""},
	{"pg-ccaudit", "pg-ccaudit query first-seen 'sig' --since 2026-07-22 --until 2026-07-30", evalcontract.Approve, ""},
	{"pg-ccaudit", "pg-ccaudit candidates --since 2026-07-22 --until 2026-07-30", evalcontract.Approve, ""},
	{"pg-ccaudit", "pg-ccaudit classify --classifier cli --since 2026-07-22 --until 2026-07-30 --max 100", evalcontract.Approve, ""},
	{"pg-ccaudit", "pg-ccaudit classify status --since 2026-07-22 --until 2026-07-30", evalcontract.Approve, ""},
	{"pg-ccaudit", "pg-ccaudit report --classifier cli --since 2026-07-22 --until 2026-07-30 --max 100", evalcontract.Approve, ""},
	{"pg-ccaudit", "pg-ccaudit evaluate --classifier cli --since 2026-07-22 --until 2026-07-30", evalcontract.Approve, ""},
	{"pg-ccaudit", "pg-ccaudit cost", evalcontract.Approve, ""},
	{"pg-ccaudit", "pg-ccaudit gold status", evalcontract.Approve, ""},
	{"pg-ccaudit", "pg-ccaudit gold seed", evalcontract.Approve, ""},
	{"pg-ccaudit", "pg-ccaudit ingest", evalcontract.Abstain, "operator must authorize ingest (skill + old-engine Ask): not approved"},
	{"pg-ccaudit", "bd -C <ROOT> show pg2-abc12 --json", evalcontract.Approve, ""},
	{"pg-ccaudit", "bd -C <ROOT> update pg2-abc12 --append-notes 'checkpoint'", evalcontract.Approve, ""},
	{"pg-ccaudit", "bd -C <ROOT> list --label improvement-retro --sort created -n 1 --json", evalcontract.Approve, ""},
	{"pg-ccaudit", "bd -C <ROOT> create \"Improvement retro\" --labels improvement-retro", evalcontract.Approve, ""},
	{"pg-ccaudit", "bd -C <ROOT> update pg2-abc12 --claim --actor sess-1", evalcontract.Approve, ""},
	{"pg-ccaudit", "bd -C <ROOT> update pg2-abc12 --body-file -", evalcontract.Approve, ""},
	{"pg-ccaudit", "bd -C <ROOT> close pg2-abc12 --reason 'retro complete'", evalcontract.Approve, ""},
	{"pg-wi-flow", "pg-wi-flow next", evalcontract.Approve, ""},
	{"pg-wi-flow", "pg-wi-flow next --stage s", evalcontract.Approve, ""},
	{"pg-wi-flow", "pg-wi-flow next --id pg2-abc12", evalcontract.Approve, ""},
	{"pg-wi-flow", "pg-wi-flow explain pg2-abc12", evalcontract.Approve, ""},
	{"pg-wi-flow", "pg-wi-flow release pg2-abc12", evalcontract.Approve, ""},
	{"pg-wi-flow", "pg-wi-flow claim pg2-abc12", evalcontract.Approve, ""},
	{"pg-wi-flow", "pg-wi-flow round pg2-abc12", evalcontract.Approve, ""},
	{"pg-wi-flow", "pg-wi-flow resolve pg2-abc12 --answer A", evalcontract.Approve, ""},
	{"pg-wi-flow", "pg-wi-flow resolve pg2-abc12 --decision D --rationale R", evalcontract.Approve, ""},
	{"pg-wi-flow", "pg-wi-flow resolve pg2-abc12 --abandon --reason-code r", evalcontract.Approve, ""},
	{"pg-wi-flow", "pg-wi-flow resolve pg2-abc12 --defer 2026-10-10", evalcontract.Approve, ""},
	{"pg-wi-flow", "pg-wi-flow escalate pg2-abc12", evalcontract.Approve, ""},
	{"pg-wi-flow", "pg-wi-flow list --stale --reserved-hours 2", evalcontract.Approve, ""},
	{"pg-wi-flow", "pg-wi-flow list --attended", evalcontract.Approve, ""},
	{"claude-extended-tool-approver", "claude-extended-tool-approver evaluate --settings=<ROOT>/.claude/settings.local.json --format=json > /tmp/ceta-settings-eval.json", evalcontract.Approve, ""},
	{"claude-extended-tool-approver", "claude-extended-tool-approver evaluate --misses-only --format=json > /tmp/ceta-misses.json", evalcontract.Approve, ""},
	{"claude-extended-tool-approver", "claude-extended-tool-approver evaluate --format=json > /tmp/ceta-all.json", evalcontract.Approve, ""},
	{"claude-extended-tool-approver", "claude-extended-tool-approver evaluate --corpus /tmp/c.json --format=json", evalcontract.Approve, ""},
	{"claude-extended-tool-approver", "claude-extended-tool-approver show 1 2 3 --format=json", evalcontract.Approve, ""},
	{"claude-extended-tool-approver", "claude-extended-tool-approver lint --embedded", evalcontract.Approve, ""},
	{"claude-extended-tool-approver", "claude-extended-tool-approver lint /tmp/spec.json", evalcontract.Approve, ""},
	{"claude-extended-tool-approver", "claude-extended-tool-approver spec-drift-check --embedded", evalcontract.Approve, ""},
	{"claude-extended-tool-approver", "jq 'length' /tmp/ceta-misses.json", evalcontract.Approve, ""},
	{"claude-extended-tool-approver", "jq '.permissions.allow' <ROOT>/.claude/settings.local.json", evalcontract.Approve, ""},
	{"claude-extended-tool-approver", "ls -la <ROOT>/.claude/settings.local.json 2>/dev/null", evalcontract.Approve, ""},
	{"claude-extended-tool-approver", "bd create --title=\"Absorb setting\" --description=\"d\" --type=task --priority=2", evalcontract.Approve, ""},
	{"claude-extended-tool-approver", "bd label add pg2-abc12 claude-extended-tool-approver", evalcontract.Approve, ""},
	{"claude-extended-tool-approver", "go run ./cmd/claude-extended-tool-approver lint --embedded", evalcontract.Abstain, "operator ruling tc-vn5z 2026-09-07: go run abstains"},
	{"claude-extended-tool-approver", "go run ./cmd/claude-extended-tool-approver spec-drift-check --embedded", evalcontract.Abstain, "operator ruling tc-vn5z 2026-09-07: go run abstains"},
	{"claude-extended-tool-approver", "go run ./cmd/genspecs", evalcontract.Abstain, "operator ruling tc-vn5z 2026-09-07: go run abstains"},
	{"claude-extended-tool-approver", "git checkout -- internal/embeddedspecs/data/jq.json", evalcontract.Approve, ""},
	{"claude-extended-tool-approver", "jq --help", evalcontract.Abstain, "generic '<tool> --help': executes an arbitrary program; not approved"},
	{"claude-extended-tool-approver", "jq --version", evalcontract.Abstain, "generic '<tool> --help': executes an arbitrary program; not approved"},
	{"claude-extended-tool-approver", "man jq", evalcontract.Approve, ""},
	{"bash-scripting", "bats tests/", evalcontract.Approve, ""},
	{"bash-scripting", "nix flake check", evalcontract.Approve, ""},
	{"bash-scripting", "nix build .#checks.aarch64-darwin.foo", evalcontract.Approve, ""},
	{"bash-scripting", "nix run .#install-pre-commit-hooks", evalcontract.Abstain, "requires an operator buildToolVerbs declaration (installable-reference class)"},
	{"bash-scripting", "git clean -fd", evalcontract.Abstain, "operator ruling pg2-4yy4r item 3: git clean abstains in every spelling"},
	{"bash-scripting", "nix build .#foo", evalcontract.Approve, ""},
	{"behavior-docs-conformance", "claude-marketplace/behavior-docs-conformance/skills/behavior-docs-impl-conformance/scripts/impl-traces.sh set impl", evalcontract.Approve, ""},
	{"behavior-docs-conformance", "claude-marketplace/behavior-docs-conformance/skills/behavior-docs-inter-conformance/scripts/resolve-imports.sh owner implementer", evalcontract.Approve, ""},
	{"behavior-docs-conformance", "claude-marketplace/behavior-docs-conformance/skills/behavior-docs-inter-conformance/scripts/name-collisions.sh setA setB", evalcontract.Approve, ""},
	{"behavior-docs-conformance", "claude-marketplace/behavior-docs-conformance/skills/behavior-docs-intra-conformance/scripts/self-checks.sh target", evalcontract.Approve, ""},
	{"behavior-docs-conformance", "claude-marketplace/behavior-docs-conformance/skills/behavior-docs-intra-conformance/scripts/trace-extract.sh target", evalcontract.Approve, ""},
	{"behavior-docs-conformance", "claude-marketplace/behavior-docs-conformance/skills/behavior-docs-intra-conformance/scripts/relocation-check.sh target", evalcontract.Approve, ""},
	{"integrate-branch", "bgrun flake-check -- nix flake check", evalcontract.Approve, ""},
	{"integrate-branch", "bgrun hooks-refresh -- pg-hooks run pre-land feature", evalcontract.Approve, ""},
	{"integrate-branch", "bgcheck flake-check", evalcontract.Approve, ""},
	{"integrate-branch", "bgcheck", evalcontract.Approve, ""},
	{"pb", "bgwait flake-check", evalcontract.Approve, ""},
	{"pb", "bgwait --timeout 480 flake-check", evalcontract.Approve, ""},
	{"pb", "bgwait -t 120 -n 40 flake-check", evalcontract.Approve, ""},
	{"pb", "bgwait --dir <ROOT>/.bg flake-check", evalcontract.Approve, ""},
	{"pb", "bgwait --bogus flake-check", evalcontract.Abstain, "an unmodeled flag stays insufficient (UnknownFlagInsufficient)"},
	// pg2-28vjm: pb actor, instructed by /drain-beads, /unblock-human-beads, /unstick-beads and pb:drain-one.
	{"pb", "pb actor --role drain", evalcontract.Approve, ""},
	{"pb", "pb actor --role unblock", evalcontract.Approve, ""},
	{"pb", "pb actor --role unstick --scratchpad /tmp/claude-1/-proj/11111111-2222-4333-8444-555555555555/scratchpad", evalcontract.Approve, ""},
	{"pb", "pb actor --role drain --force", evalcontract.Abstain, "an unmodeled flag stays insufficient (UnknownFlagInsufficient)"},
	// pg2-qeod7: pb drain reclaim, instructed by pb:drain-stuck / pb:drain-one (pg2-v3hsj).
	{"pb", "pb drain reclaim --bead pg2-abc12 --repo /ws/repo --actor sess-1-drain", evalcontract.Approve, ""},
	{"pb", "pb drain reclaim --bead pg2-abc12 --repo /ws/repo --actor sess-1-drain --branch drain/pg2-abc12 --json", evalcontract.Approve, ""},
	{"pb", "pb drain reclaim --bead pg2-abc12 --repo /ws/repo --actor sess-1-drain --force", evalcontract.Abstain, "an unmodeled flag stays insufficient (UnknownFlagInsufficient)"},
	{"pb", "pb drain release --bead example-1 --repo /ws/repo --landed ff-merge", evalcontract.Approve, ""},
	{"pb", "pb drain release --bead example-1 --repo /ws/repo --landed pull-request --json", evalcontract.Approve, ""},
	{"pb", "pb drain release --bead example-1 --repo /ws/repo --landed ff-merge --force", evalcontract.Abstain, "an unmodeled flag stays insufficient (UnknownFlagInsufficient)"},
	{"pb", "pb drain claim-next --actor sess-1-drain", evalcontract.Approve, ""},
	{"pb", "pb drain claim-next --actor sess-1-drain --skip a --ready-arg=--label=x --retries 2 --json", evalcontract.Approve, ""},
	{"pb", "pb drain claim-next --actor sess-1-drain --bogus", evalcontract.Abstain, "an unmodeled flag stays insufficient (UnknownFlagInsufficient)"},
	{"pb", "pb drain claim-next --actor sess-1-drain --label \"two words\"", evalcontract.Abstain, "free-text value is not a plain token"},
	{"pb", "pb drain claim-next --actor sess-1-drain --ready-arg=--assignee=x", evalcontract.Abstain, "glued --ready-arg outside the four typed narrowing flags"},
	{"pb", "pb drain claim-next --actor sess-1-drain --ready-arg=--label=$(id)", evalcontract.Abstain, "command substitution in a glued --ready-arg"},
	{"pb", "pb drain container-hit --bead example-1 --actor \"an actor\" --scratchpad /tmp/s", evalcontract.Abstain, "free-text actor"},
	{"pb", "pb drain renew --bead example-1 --repo \"/tmp/my repo\"", evalcontract.Abstain, "--repo with a space"},
	{"pb", "pb drain container-hit --bead example-1 --actor sess-1-drain --scratchpad /tmp/claude-1/-proj/11111111-2222-4333-8444-555555555555/drain --dir /ws/repo --json", evalcontract.Approve, ""},
	{"pb", "pb drain container-hit --bead example-1 --actor sess-1-drain --bogus", evalcontract.Abstain, "an unmodeled flag stays insufficient (UnknownFlagInsufficient)"},
	{"pb", "pb drain verify-landed --repo /ws/repo --sha abc1234", evalcontract.Approve, ""},
	{"pb", "pb drain verify-landed --pr 7 --slug example/repo --repo /ws/repo --branch drain/example-1 --json", evalcontract.Approve, ""},
	{"pb", "pb drain verify-landed --repo /ws/repo --sha abc1234 --bogus", evalcontract.Abstain, "an unmodeled flag stays insufficient (UnknownFlagInsufficient)"},
	{"pb", "pb drain brief --role implementer --bead example-1 --repo /ws/repo --worktree /ws/repo/.worktrees/example-1 --branch drain/example-1 --doc /ws/a.md --precommit stale --leased --set --note-file /tmp/n.txt --triager-answer --release-policy park --push-authority draft-pr --json", evalcontract.Approve, ""},
	{"pb", "pb drain brief --role lander --bead example-1 --bogus", evalcontract.Abstain, "an unmodeled flag stays insufficient (UnknownFlagInsufficient)"},
	{"pb", "pb drain stamp-check --bead example-1 --dir /ws/repo --json", evalcontract.Approve, ""},
	{"pb", "pb drain stamp-check --bead example-1 --bogus", evalcontract.Abstain, "an unmodeled flag stays insufficient (UnknownFlagInsufficient)"},
	{"pb", "pb drain stamp-refuse --bead example-1 --repo /ws/repo --actor sess-1-drain --branch drain/example-1 --docket-comment auto --dir /ws/repo --json", evalcontract.Approve, ""},
	{"pb", "pb drain stamp-refuse --bead example-1 --repo /ws/repo --actor sess-1-drain --bogus", evalcontract.Abstain, "an unmodeled flag stays insufficient (UnknownFlagInsufficient)"},
	{"pb", "pb drain land-status --bead example-1 --repo /ws/repo --branch drain/example-1 --json", evalcontract.Approve, ""},
	{"pb", "pb drain land-status --bead example-1 --repo /ws/repo --bogus", evalcontract.Abstain, "an unmodeled flag stays insufficient (UnknownFlagInsufficient)"},
	{"pb", "pb drain claim-next --actor sess-1-drain --descendant-of example-e --label a --priority 2 --parent p --type task --scratchpad /tmp/s", evalcontract.Approve, ""},
	{"pb", "pb drain reclaim --bead example-1 --repo /ws/repo --actor sess-drain --dir /ws/repo --reason halt --comment-only --json", evalcontract.Approve, ""},
	{"pb", "pb drain reclaim --bead example-1 --repo /ws/repo --actor sess-drain --bogus", evalcontract.Abstain, "an unmodeled flag stays insufficient (UnknownFlagInsufficient)"},
	{"pb", "pb drain start --scratchpad /tmp/claude-1/-proj/11111111-2222-4333-8444-555555555555/drain --detail P1,db --prime --dir /ws/repo --json", evalcontract.Approve, ""},
	{"pb", "pb drain start --scratchpad /tmp/claude-1/-proj/11111111-2222-4333-8444-555555555555/drain --bogus", evalcontract.Abstain, "an unmodeled flag stays insufficient (UnknownFlagInsufficient)"},
	{"pb", "pb drain show --bead example-1 --actor sess-1-drain --probe --design --dir /ws/repo --json", evalcontract.Approve, ""},
	{"pb", "pb drain show --bead example-1 --actor sess-1-drain --bogus", evalcontract.Abstain, "an unmodeled flag stays insufficient (UnknownFlagInsufficient)"},
	{"pb", "pb drain renew --bead example-1 --repo /ws/repo --isolation pg-gwm --json", evalcontract.Approve, ""},
	{"pb", "pb drain renew --bead example-1 --repo /ws/repo --bogus", evalcontract.Abstain, "an unmodeled flag stays insufficient (UnknownFlagInsufficient)"},
	{"pg-ccaudit", "git diff --no-ext-diff", evalcontract.Approve, ""},
	{"bash-scripting", "nix run .#install-pre-commit-hooks", evalcontract.Abstain, "requires an operator buildToolVerbs declaration (installable-reference class)"},
	{"claude-extended-tool-approver", "jq --help", evalcontract.Abstain, "generic '<tool> --help': executes an arbitrary program; not approved"},
	{"claude-extended-tool-approver", "man jq", evalcontract.Approve, ""},
	{"wayfinder-beads", "bd list --json | jq length", evalcontract.Approve, ""},

	// ---- shell statement forms (pg2-dbrsg) --------------------------------
	// Assignments from command substitution (X="$(cmd)"): approve iff the inner
	// command approves.
	{"integrate-branch", `REMOTE="$(git -C <ROOT> remote)"`, evalcontract.Approve, ""},
	{"integrate-branch", `SHA="$(git -C <ROOT> rev-parse HEAD)"`, evalcontract.Approve, ""},
	{"integrate-branch", `FB="$(git rev-parse --abbrev-ref HEAD)"`, evalcontract.Approve, ""},
	{"integrate-branch", `OLD_PRIMARY=$(git -C <ROOT> rev-parse main)`, evalcontract.Approve, ""},
	{"integrate-branch", `path="$(git -C <ROOT> rev-parse --git-path rebase-merge)"`, evalcontract.Approve, ""},
	{"integrate-branch", `n="$(git -C <ROOT> remote | grep -c .)"`, evalcontract.Approve, ""},
	{"integrate-branch", `REMOTE="$(git -C <ROOT> rev-parse --abbrev-ref --symbolic-full-name "@{u}" 2>/dev/null | cut -d/ -f1)"`, evalcontract.Approve, ""},
	{"integrate-branch", `WT="$(pwd)"`, evalcontract.Approve, ""},
	{"beads-lifecycle", `READY="$(bd ready --json -n 0)"`, evalcontract.Approve, ""},
	{"beads-lifecycle", `BRANCH=$(bd show pg2-abc12 --json | jq -r '.metadata.branch')`, evalcontract.Approve, ""},
	{"bash-scripting", `worktrees=$(jq -r '.worktrees[]' /tmp/cfg.json)`, evalcontract.Approve, ""},
	{"bash-scripting", `TEST_DIR="$(mktemp -d)"`, evalcontract.Approve, ""},
	{"bash-scripting", `MOCK_BIN=$(mktemp -d)`, evalcontract.Approve, ""},
	{"integrate-branch", `X=literal`, evalcontract.Approve, ""},
	// An assignment never launders an inner command that does not approve.
	{"integrate-branch", `X=$(rm -rf <ROOT>/.worktrees/wt)`, evalcontract.Abstain, "inner command is graded like a top-level one: rm of a writable path needs consent"},
	{"integrate-branch", `X=$(rm -rf <ROOT>/.worktrees/wt) echo hi`, evalcontract.Abstain, "a prefix assignment's substitution is graded too (it used to ride on echo's verdict)"},
	{"integrate-branch", `D="$(date +%F)"`, evalcontract.Approve, ""},
	// pg2-02knr: tr now has a schema (stdin-only character filter), so this approves.
	{"integrate-branch", `T=$(echo x | tr a b)`, evalcontract.Approve, ""},
	{"integrate-branch", `REPO=$(pg-connector scm branch detect | jq -r '.result.repo')`, evalcontract.Abstain, "pg-connector scm is an unmodeled subcommand (ZR plugin schema, separate bead)"},
	{"integrate-branch", `CC="$(cd "$(git rev-parse --git-common-dir)/.." && pwd)"`, evalcontract.Abstain, "cd to a runtime path: the directory is not statically known"},
	{"integrate-branch", `N=$((1+2))`, evalcontract.Abstain, "arithmetic expansion evaluates variable text, which can run a command substitution"},
	// pg2-aj84b: pn-workspace-rules assignment forms (validate-workforest
	// classifier, pnwf-runner stage chains). An assignment approves exactly when
	// its substitution does; the inner command is graded like a top-level one.
	{"pn-workspace-rules", `landing=$(pnwf land-plan feature-x)`, evalcontract.Approve, ""},
	{"pn-workspace-rules", `landing="$(pnwf land-plan feature-x)"`, evalcontract.Approve, ""},
	{"pn-workspace-rules", `landing=$(pnwf land-plan "$BRANCH")`, evalcontract.Abstain, "pg2-5ctay: a quoted variable as a positional is a runtime value that may start with `-`; type the literal branch name"},
	{"pn-workspace-rules", `canonical_root=$(pnwf resolve | jq -r '.canonical_root')`, evalcontract.Approve, ""},
	{"pn-workspace-rules", `set_count=$(env -u PN_WORKSPACE_ROOT pn workspace info --json | jq '.sets | length')`, evalcontract.Approve, ""},
	{"pn-workspace-rules", `landing=$(pnwf frobnicate)`, evalcontract.Abstain, "an unmodeled pnwf verb abstains, and the assignment never launders it"},
	{"pn-workspace-rules", `canonical_root=$(pnwf resolve | frobnicate)`, evalcontract.Abstain, "one abstaining pipeline stage inside the substitution keeps the whole assignment abstaining"},

	// `[ ]` / test operators.
	{"integrate-branch", `[ -z "$REMOTE" ]`, evalcontract.Approve, ""},
	{"integrate-branch", `[ -n "$conflicted_inputs" ]`, evalcontract.Approve, ""},
	{"integrate-branch", `[ -d <ROOT>/.git ]`, evalcontract.Approve, ""},
	{"integrate-branch", `[ -f "$path" ]`, evalcontract.Approve, ""},
	{"integrate-branch", `[ "$n" -gt 1 ]`, evalcontract.Approve, ""},
	{"integrate-branch", `[ "$a" != "$b" ]`, evalcontract.Approve, ""},
	{"integrate-branch", `test -z "$X"`, evalcontract.Approve, ""},
	{"integrate-branch", `[ -n "$(git -C <ROOT> status --porcelain -- flake.lock)" ] && echo dirty`, evalcontract.Approve, ""},
	{"integrate-branch", `[ -v NAME ]`, evalcontract.Abstain, "-v takes a variable name that may carry an array subscript (arithmetic evaluation)"},
	{"integrate-branch", `[[ -z "$X" ]]`, evalcontract.Abstain, "[[ ]] evaluates integer operands as arithmetic"},
	{"integrate-branch", `(( i++ ))`, evalcontract.Abstain, "arithmetic command"},

	// Loops, case, and the builtins read / shift / exit / pwd.
	{"integrate-branch", `for name in rebase-merge rebase-apply; do path="$(git -C <ROOT> rev-parse --git-path "$name")"; case "$path" in /*) ;; *) path="<ROOT>/$path" ;; esac; if [ -d "$path" ]; then echo "in progress: $path"; fi; done`, evalcontract.Approve, ""},
	{"integrate-branch", `for a in x y; do bd show pg2-abc12; done`, evalcontract.Approve, ""},
	{"bash-scripting", `while IFS='=' read -r key value; do case "$key" in a) echo A;; esac; done < /tmp/kv.env`, evalcontract.Approve, ""},
	{"bash-scripting", `while read -r line; do echo "$line"; done`, evalcontract.Approve, ""},
	{"bash-scripting", `read -r answer`, evalcontract.Approve, ""},
	{"bash-scripting", `shift`, evalcontract.Approve, ""},
	{"bash-scripting", `shift 2`, evalcontract.Approve, ""},
	{"integrate-branch", `exit 1`, evalcontract.Approve, ""},
	{"integrate-branch", `if [ -z "$REMOTE" ]; then echo none; exit 1; fi`, evalcontract.Approve, ""},
	{"integrate-branch", `pwd`, evalcontract.Approve, ""},
	{"integrate-branch", `pwd -P`, evalcontract.Approve, ""},
	{"integrate-branch", `for f in $(rm -rf <ROOT>/.worktrees/wt); do echo "$f"; done`, evalcontract.Abstain, "a loop word-list substitution is graded like any command"},
	{"bash-scripting", `read PATH`, evalcontract.Abstain, "read assigns the variable it names; PATH is a guarded name"},
	{"bash-scripting", `read -u 3 line`, evalcontract.Abstain, "-u reads from a descriptor this model cannot see"},
	{"bash-scripting", `while read -r l; do echo "$l"; done < ~/.ssh/id_rsa`, evalcontract.Reject, "the compound's input redirection reads a secret path"},

	// pg2-slsc0: the read-only probes pb's staleness check and timestamps use.
	{"pb", `readlink -f <ROOT>/a.md`, evalcontract.Approve, ""},
	{"pb", `diff <ROOT>/a.md <ROOT>/b.md`, evalcontract.Approve, ""},
	{"pb", `date -u +%Y-%m-%dT%H:%M:%SZ`, evalcontract.Approve, ""},
	{"pb", `date +%F`, evalcontract.Approve, ""},
	{"pb", `command -v pb`, evalcontract.Approve, ""},
	{"pb", `date -s 2026-10-05`, evalcontract.Abstain, "-s sets the system clock and is deliberately unmodeled"},
	{"pb", `command -v a b`, evalcontract.Abstain, "only the single-name lookup is modeled"},

	// pg2-i4lbg: the bead-note spellings the skills instruct. The note word opens
	// with a QUOTED literal `[`, so the `$(date +%F)` inside it cannot become an
	// option and the form approves.
	{"pb", `bd update pg2-abc12 --append-notes "[worktree-review $(date +%F)] note" --actor sess-1`, evalcontract.Approve, ""},
	{"pb", `bd update pg2-abc12 --remove-label worktree-review --priority 2 --append-notes "[worktree-review-resolved $(date +%F)] verdict. Restored P0->P2." --actor sess-1`, evalcontract.Approve, ""},
	{"pb", `bd update pg2-abc12 --append-notes "[container note $(date +%F)] Do NOT claim this container bead -- D-9 container-parent." --actor sess-1`, evalcontract.Approve, ""},
	{"pb", `bd update pg2-abc12 --add-label escalated --status open --assignee "" --actor sess-1`, evalcontract.Approve, ""},
	{"pb", `bd update pg2-abc12 --add-label escalated,stale-precondition --status open --assignee "" --actor sess-1`, evalcontract.Approve, ""},
	{"pb", "bd show pg2-abc12 --json | jq -r '(if type==\"object\" and has(\"data\") then .data else . end)[0] | \"\\(.status) assignee=\\(.assignee // \"\") labels=\\((.labels // []) | join(\",\"))\"'", evalcontract.Approve, ""},
	{"pb", `bd create "worktree-review: reconcile leftover isolation for pg2-abc12" --labels human,worktree-review --deps "discovered-from:pg2-abc12" --notes "[worktree-review $(date +%F)] Leftover isolation. No promotion (priority left at P2)." --actor sess-1`, evalcontract.Approve, ""},
	{"pb", `bd update pg2-abc12 --append-notes "$(date +%F) [worktree-review] note" --actor sess-1`, evalcontract.Abstain, "the note value opens with a runtime expansion, which could expand to an option"},
	{"pb", `bd update pg2-abc12 [worktree-review$X] --actor sess-1`, evalcontract.Abstain, "an unquoted [ can open a glob bracket expression that a runtime value completes"},

	// Quoted-variable path forms stay non-approvable; the literal-path form
	// approves (see the SHELL STATEMENT FORMS note above).
	{"integrate-branch", `git -C "$WT" status`, evalcontract.Abstain, "quoted variable as a path: a runtime value, approvable only as a literal path"},
	{"integrate-branch", `WT=<ROOT> && git -C "$WT" status`, evalcontract.Approve, "a plain literal assignment earlier on the spine binds WT, so the path operand is determined (known-variable resolution; operator rulings 2026-11-26)"},
	{"integrate-branch", `WT="$(pwd)"; git -C "$WT" status`, evalcontract.Abstain, "the variable holds a runtime value, not a literal"},
	{"integrate-branch", `git -C <ROOT> status`, evalcontract.Approve, ""},

	// A LIVE EXPANSION AS A POSITIONAL (pg2-5ctay): a bare $X / ${X} / "$X" /
	// $(cmd) that begins a positional word may carry an option the schema
	// never saw, so it abstains unless the command's options are all inert
	// (echo), the word sits beside a literal test operator, or it follows
	// `--`. Skill templates that pass an identifier through a variable should
	// instruct the literal value instead (`bd show pg2-abc12`).
	{"beads-lifecycle", `bd show "$ID"`, evalcontract.Abstain, "a live positional could expand to an option (option injection); type the literal id"},
	{"integrate-branch", `git log $X`, evalcontract.Abstain, "X may hold --output=/tmp/pwn (git log writes the file); a live positional is not inert"},
	{"integrate-branch", `X=--output=/tmp/pwn; git log $X`, evalcontract.Abstain, "the in-command assignment resolves, but a resolved option-shaped value must not ride as a literal"},
	{"integrate-branch", `export X=--output=/tmp/pwn && git log $X`, evalcontract.Abstain, "an earlier call's export reaches a later call's $X; the live positional is the gate"},
	{"integrate-branch", `git log -- $X`, evalcontract.Approve, ""},
	{"integrate-branch", `git log main..$X`, evalcontract.Approve, ""},
	{"integrate-branch", `echo "$X"`, evalcontract.Approve, ""},
	{"integrate-branch", `[ "$X" "$Y" ]`, evalcontract.Abstain, "two adjacent expansions could form the unmodeled test -v NAME[$(cmd)] operator"},

	// Persistent assignments of variables that change later commands' meaning.
	{"bash-scripting", `IFS=/; echo hi`, evalcontract.Abstain, "persistent IFS changes how every later expansion splits"},
	{"bash-scripting", `CDPATH=/etc; cd foo`, evalcontract.Abstain, "persistent CDPATH retargets a later cd"},
	{"bash-scripting", `GIT_DIR=/tmp/x; git status`, evalcontract.Reject, "persistent GIT_DIR redirects every later git command"},

	// ---- forms the repo-base plugins instruct that pg2-cjfpy.2/.3 left (pg2-33slg)
	// nix eval / nix fmt of the LOCAL flake (capability-model; pn-workspace-rules).
	{"capability-model", "nix eval .#darwinConfigurations.host.config.system.stateVersion", evalcontract.Approve, ""},
	{"capability-model", "nix eval --raw .#darwinConfigurations.host.config.system.build.toplevel.drvPath", evalcontract.Approve, ""},
	{"capability-model", "nix eval --json .#packages.aarch64-darwin.foo.meta", evalcontract.Approve, ""},
	{"capability-model", "nix eval --expr '1 + 1'", evalcontract.Abstain, "--expr evaluates arbitrary Nix text"},
	{"capability-model", "nix eval --impure .#foo", evalcontract.Abstain, "--impure allows impure evaluation (env, absolute paths)"},
	{"capability-model", "nix eval --write-to /tmp/out .#foo", evalcontract.Abstain, "--write-to writes a directory tree; unmodeled"},
	{"capability-model", "nix eval nixpkgs#lib.version", evalcontract.Abstain, "a registry flakeref can fetch remote code; closed to the local flake"},
	{"capability-model", "nix eval darwinConfigurations.host.config.system.stateVersion", evalcontract.Abstain, "not a local-flake spelling (. / .#attr); type .#darwinConfigurations..."},
	{"pn-workspace-rules", "nix fmt", evalcontract.Approve, ""},
	{"pn-workspace-rules", "nix fmt flake.nix", evalcontract.Approve, ""},
	{"pn-workspace-rules", "nix fmt -- flake.nix home/foo.nix", evalcontract.Approve, ""},
	{"pn-workspace-rules", "nix fmt /etc/hosts", evalcontract.Abstain, "an absolute forwarded file is outside the closed relative-project-path set"},
	{"pn-workspace-rules", "nix fmt -- ~/.zshrc", evalcontract.Abstain, "a home-relative forwarded file is outside the closed relative-project-path set"},
	{"pn-workspace-rules", "nix fmt ../sibling/flake.nix", evalcontract.Abstain, "a .. segment leaves the project; outside the closed relative-project-path set"},
	{"pn-workspace-rules", "nix fmt \"$FILE\"", evalcontract.Abstain, "a live expansion is not a closed-set literal"},
	{"pn-workspace-rules", "nix fmt --impure", evalcontract.Abstain, "nix options are unmodeled for fmt"},
	{"pn-workspace-rules", "nix fmt -- --tree-root=/", evalcontract.Abstain, "a flag forwarded to the formatter can retarget it; forwarded flags are not modeled"},
	// darwin-rebuild: BUILD only, local flake, --flake required.
	{"pn-workspace-rules", "darwin-rebuild build --flake .#host", evalcontract.Approve, ""},
	{"pn-workspace-rules", "darwin-rebuild build --flake . --show-trace", evalcontract.Approve, ""},
	{"pn-workspace-rules", "darwin-rebuild build --flake .#host --override-input alias git+file:///tmp/wt", evalcontract.Abstain, "--override-input redirects an input to code outside the project (the pn-workspace workaround form); unmodeled"},
	{"pn-workspace-rules", "darwin-rebuild build --flake /Users/someone/other#host", evalcontract.Abstain, "a flake outside the project is code from outside the trust boundary; closed to . / .#attr"},
	{"pn-workspace-rules", "darwin-rebuild build", evalcontract.Abstain, "no --flake: would evaluate whatever /etc/nix-darwin or NIX_PATH names"},
	{"pn-workspace-rules", "darwin-rebuild build --flake .#host --impure", evalcontract.Abstain, "--impure is unmodeled"},
	{"pn-workspace-rules", "darwin-rebuild build switch --flake .#host", evalcontract.Abstain, "the script keeps the LAST action word, so this activates; an extra word after build is unmodeled"},
	{"pn-workspace-rules", "darwin-rebuild build --flake .#host switch", evalcontract.Abstain, "the script keeps the LAST action word, so this activates; an extra word after build is unmodeled"},
	{"pn-workspace-rules", "darwin-rebuild --flake .#host build", evalcontract.Abstain, "options before the action word are not modeled"},
	{"pn-workspace-rules", "darwin-rebuild switch --flake .#host", evalcontract.Reject, "switch activates the running system: a user-only step, never approved"},
	{"pn-workspace-rules", "darwin-rebuild activate", evalcontract.Reject, "activation is a user-only step, never approved"},
	{"pn-workspace-rules", "darwin-rebuild check --flake .#host", evalcontract.Abstain, "check needs root and is operator-only"},
	// pa-monitor: the read-only queries audit-worktrees uses.
	{"pn-workspace-rules", "pa-monitor status", evalcontract.Approve, ""},
	{"pn-workspace-rules", "pa-monitor status --json", evalcontract.Approve, ""},
	{"pn-workspace-rules", "pa-monitor info path:<ROOT>/.worktrees/wt", evalcontract.Approve, ""},
	{"pn-workspace-rules", "pa-monitor info session:abc123 --json", evalcontract.Approve, ""},
	{"pn-workspace-rules", "pa-monitor info", evalcontract.Abstain, "info needs a selector"},
	{"pn-workspace-rules", "pa-monitor", evalcontract.Abstain, "bare pa-monitor launches the TUI"},
	{"pn-workspace-rules", "pa-monitor nudge session:abc123 --text=hi", evalcontract.Abstain, "nudge injects text into a session; state-changing, not instructed"},
	{"pn-workspace-rules", "pa-monitor daemon", evalcontract.Abstain, "starts a daemon"},
	{"pn-workspace-rules", "pa-monitor caffeinate on", evalcontract.Abstain, "changes system sleep state"},
	// Read-only recorder queries a dontAsk pool session's verify beads run.
	{"pb", "pg-claude-code-recorder status", evalcontract.Approve, ""},
	{"pb", "pg-claude-code-recorder status --json", evalcontract.Approve, ""},
	{"pb", "pg-claude-code-recorder status --short", evalcontract.Approve, ""},
	{"pb", "pg-claude-code-recorder conversations --suspected-crash --since 7d --json", evalcontract.Approve, ""},
	{"pb", "pg-claude-code-recorder where ecc0385a-1508-4b31-a368-937a2ed0bbfc --json", evalcontract.Approve, ""},
	{"pb", "pg-claude-code-recorder where", evalcontract.Abstain, "where needs a session"},
	{"pb", "pg-claude-code-recorder where abc --socket /tmp/x.sock", evalcontract.Abstain, "--socket is unmodeled"},
	{"pb", "pg-claude-code-recorder conversations --crashed --socket /tmp/x.sock", evalcontract.Abstain, "--socket is unmodeled"},
	{"pb", "pg-claude-code-recorder status --watch", evalcontract.Abstain, "--watch polls until caught up; unmodeled"},
	{"pb", "pg-claude-code-recorder serve", evalcontract.Abstain, "starts the recorder daemon"},
	{"pb", "pg-claude-code-recorder remove", evalcontract.Abstain, "removes recorded data"},
	{"pb", "pa-monitor sessions", evalcontract.Approve, ""},
	{"pb", "pa-monitor sessions --json", evalcontract.Approve, ""},
	{"pb", "pa-monitor sessions --json --since 7d", evalcontract.Approve, ""},
	{"pb", "pa-monitor search --json --substring needle", evalcontract.Approve, ""},
	{"pb", "pa-monitor search --json needle --session abc123 --since 7d", evalcontract.Approve, ""},
	{"pb", "pa-monitor search", evalcontract.Abstain, "search needs a query"},
	{"pb", "pa-monitor search --bogus x", evalcontract.Abstain, "an unmodeled flag stays insufficient"},
	{"pb", "pg-claude-control stop sess-1", evalcontract.Abstain, "stop controls a running process; not approved"},
	// git config remote.pushDefault: read forms only.
	{"pn-workspace-rules", "git -C <ROOT> config remote.pushDefault", evalcontract.Approve, ""},
	{"pn-workspace-rules", "git -C <ROOT> config --get remote.pushDefault", evalcontract.Approve, ""},
	{"pn-workspace-rules", "git -C <ROOT> config --local remote.pushDefault", evalcontract.Approve, "a scope flag on a read form is a read of that scope's file"},
	{"pn-workspace-rules", "git -C <ROOT> config --global remote.pushDefault", evalcontract.Approve, "a --global read is a read of ~/.gitconfig, which the path policy permits here"},
	{"pn-workspace-rules", "git -C <ROOT> config remote.pushDefault origin", evalcontract.Abstain, "the two-positional form WRITES the key (changes where every later push goes)"},
	{"pn-workspace-rules", "git -C <ROOT> config --global remote.pushDefault origin", evalcontract.Abstain, "the two-positional form WRITES the key, now in the user-global config"},
	{"pn-workspace-rules", "git -C <ROOT> config --global --unset remote.pushDefault", evalcontract.Abstain, "--unset is a write; unmodeled"},
	// Bare help / version forms (generic subcommand interpreter).
	{"pn-workspace-rules", "pn workspace --help", evalcontract.Approve, ""},
	{"pn-workspace-rules", "pn workspace -h", evalcontract.Approve, ""},
	{"pn-workspace-rules", "pn --help", evalcontract.Approve, ""},
	{"pn-workspace-rules", "pn --version", evalcontract.Approve, ""},
	{"pn-workspace-rules", "pnwf --version", evalcontract.Approve, ""},
	{"pn-workspace-rules", "pnwf --help", evalcontract.Approve, ""},
	{"pn-workspace-rules", "pn workspace workforest --help", evalcontract.Approve, ""},
	{"pn-workspace-rules", "pn", evalcontract.Abstain, "bare pn with no subcommand and no informational flag"},
	{"pn-workspace-rules", "pn workspace", evalcontract.Abstain, "bare pn workspace with no subcommand and no informational flag"},
	{"pn-workspace-rules", "pn workspace --verbose", evalcontract.Abstain, "-v/--verbose is not informational: nothing makes the tool exit"},
	{"pn-workspace-rules", "pn workspace --otlp-endpoint http://x --help", evalcontract.Abstain, "--otlp-endpoint is a telemetry sink and is unmodeled; the informational flag does not excuse it"},
	{"pn-workspace-rules", "pn --version init", evalcontract.Abstain, "init is a guardrail verb; a version flag before it does not change that"},
	// The destructive git forms the workforest skills describe. Listed, NOT
	// approved: operator rulings pg2-4yy4r item 4 (git reset --hard: Abstain in
	// every spelling; landed as pg2-ur9zc) and item 5 (git branch: Abstain any
	// unsafe spelling -D/-M/-C/-f; landed as pg2-fkmg4), reconfirmed by the
	// operator 2026-08-12, plus ADR 0075 R5 (approve only when sure safe) and R6
	// (a branch --delete abstains). `git stash push [-u] [-m <literal>]` is the
	// one stash form approved (pg2-y9xc6, per the pg2-cjfpy ruling: the form is
	// skill-instructed by pn-workspace-sync); every other stash form stays
	// Abstain -- see TestGitStashPushGrading.
	{"pn-workspace-rules", "git -C <ROOT> stash push -u -m unique-tag", evalcontract.Approve, ""},
	{"pn-workspace-rules", "git -C <ROOT> reset --hard origin/main", evalcontract.Abstain, "operator ruling pg2-4yy4r item 4 / pg2-ur9zc: git reset --hard Abstains in every spelling"},
	// pg2-xu7sz (operator ruling, Phillip, 2026-10-05, in an /unblock-human-beads
	// session) SUPERSEDES pg2-4yy4r item 5 / pg2-fkmg4 for -D: approve for ANY branch.
	{"pn-workspace-rules", "git -C <ROOT> branch -D pn-update/20261005", evalcontract.Approve, ""},
	{"pn-workspace-rules", "git -C <ROOT> branch -f main origin/main", evalcontract.Abstain, "operator ruling pg2-4yy4r item 5 / pg2-fkmg4: -f force-moves a branch ref"},
	// tail -F of the pn event stream: the literal path is a zone the path
	// policy does not know (an operator opts it in with CETA_EXTRA_READONLY_ROOTS);
	// the instructed ${XDG_STATE_HOME:-...} spelling is a runtime expansion.
	{"pn-workspace-rules", "tail -F ${XDG_STATE_HOME:-$HOME/.local/state}/pn/events.jsonl", evalcontract.Abstain, "path is a runtime expansion; type the literal path"},
	{"pn-workspace-rules", "tail -F /home/nobody/.local/state/pn/events.jsonl", evalcontract.Abstain, "a state dir outside every known zone; opt in with CETA_EXTRA_READONLY_ROOTS"},
	// pg2-02knr (operator ruling, Phillip, 2026-10-25: uuidgen and tr MUST be
	// allowed on read/write-allowed paths): the session/actor id idiom. uuidgen
	// takes no operands and tr takes character-set operands and reads only
	// stdin, so both are pure filters; the $(...) form approves because
	// recursion can now verify every inner command.
	{"pb", `echo "$(uuidgen | tr A-Z a-z)-drain"`, evalcontract.Approve, ""},
	{"pb", `echo "ID=$(uuidgen | tr 'A-Z' 'a-z')-drain"`, evalcontract.Approve, ""},
	{"pb", "uuidgen | tr A-Z a-z", evalcontract.Approve, ""},
	{"pb", "uuidgen | tr -d - | tr '[:upper:]' '[:lower:]'", evalcontract.Approve, ""},
	{"pb", "uuidgen --bogus", evalcontract.Abstain, "an unmodeled flag stays insufficient (UnknownFlagInsufficient)"},
	{"pb", "uuidgen | tr -u a-z A-Z", evalcontract.Abstain, "-u is BSD-only and unmodeled; an unmodeled flag stays insufficient"},
	// tr never opens a file operand; a redirected stdin is judged as the
	// redirect's own read, so a non-allowed source still abstains.
	{"pb", "tr a-z A-Z < /home/nobody/secret.txt", evalcontract.Abstain, "the stdin redirect reads a path outside every known zone"},
	// An unsafe inner command in the same substitution must still deny.
	{"pb", `echo "$(uuidgen | tr A-Z a-z; rm -rf /home/nobody/x)-drain"`, evalcontract.Abstain, "rm of a path outside every known zone is not approved, so the whole substitution is not"},
	// pg2-niyyq (operator ruling, Phillip, 2026-10-25: all custom plugin support
	// tools MUST be auto-approved): hand-to-human, wtnew and the read-only pg-router
	// subcommands. The full per-tool decision table, the wrapper-laundering rows and
	// the in-command variable rows are TestPluginSupportToolDecisions.
	{"pb", `hand-to-human pg2-abc12 --actor sess-1`, evalcontract.Approve, ""},
	{"pb", `hand-to-human pg2-abc12 --also-add stale-escalation --note "Automation timed out." --if-assignee "" --if-status open`, evalcontract.Approve, ""},
	{"pb", `pg-router level list`, evalcontract.Approve, ""},
	// pg-connector issue show|comment|update|close and router dispatches|summary
	// (packages/pg-connector/internal/cli/issue.go, router.go): --backend and
	// --output sit before or after the verb, and the tracker-instance env prefix is
	// a plain variable. Negative controls: unregistered flags, the claim-release and
	// --force flags, other verbs and a flag that is not in the source stay abstain.
	{"pb", `pg-connector issue show pg2-abc12`, evalcontract.Approve, ""},
	{"pb", `pg-connector issue show pg2-abc12 --backend pg-connector-issue-beads-x --fresh --watch`, evalcontract.Approve, ""},
	{"pb", `pg-connector --output human issue show --fresh pg2-abc12`, evalcontract.Approve, ""},
	{"pb", `pg-connector issue --backend=pg-connector-issue-beads-x close pg2-abc12 --reason done`, evalcontract.Approve, ""},
	{"pb", `pg-connector issue close --backend pg-connector-issue-beads-x pg2-abc12`, evalcontract.Approve, ""},
	{"pb", `pg-connector issue comment pg2-abc12 --body hi --backend x`, evalcontract.Approve, ""},
	{"pb", `pg-connector issue update pg2-abc12 --add-label human --remove-label escalated --status open --clear-defer`, evalcontract.Approve, ""},
	{"pb", `PG_CONNECTOR_ISSUE_BEADS_DIR=/opt/ceta-corpus-no-zone pg-connector issue comment pg2-abc12 --body hi`, evalcontract.Abstain, "a *_DIR name selects a location and is not on the known-inert allowlist (P3)"},
	{"pb", `pg-connector router summary --since 2h --role x --outcome failed`, evalcontract.Approve, ""},
	{"pb", `pg-connector router dispatches --backend b --until 1h`, evalcontract.Approve, ""},
	{"pb", `pg-connector issue close pg2-abc12 --force`, evalcontract.Abstain, "--force closes past open blockers and is not modeled (UnknownFlagInsufficient)"},
	{"pb", `pg-connector issue update pg2-abc12 --clear-assignee`, evalcontract.Abstain, "the claim-release flags are not modeled"},
	{"pb", `pg-connector issue update pg2-abc12 --release-claim-from other`, evalcontract.Abstain, "the claim-release flags are not modeled"},
	{"pb", `pg-connector issue show pg2-abc12 --body-file /etc/shadow`, evalcontract.Abstain, "not a flag of issue show; an unregistered flag stays insufficient"},
	{"pb", `pg-connector issue create --title x`, evalcontract.Abstain, "create is not a modeled issue verb"},
	{"pb", `pg-connector issue transition pg2-abc12 --state done`, evalcontract.Abstain, "transition is not a modeled issue verb"},
	{"pb", `pg-connector issue show`, evalcontract.Abstain, "the issue id is required"},
	{"pb", `pg-connector router summary --json`, evalcontract.Abstain, "--json is not a flag of router summary"},
	{"pb", `pg-connector router frobnicate`, evalcontract.Abstain, "unknown router verb"},
	{"pb", `pg-router pause`, evalcontract.Abstain, "sets the operator PAUSED level on resource router: a mutating subcommand, not blanket-approved"},
	{"integrate-branch", `wtnew pg2-abc12`, evalcontract.Approve, ""},
	{"integrate-branch", "WT=<ROOT>\nbgrun preland-x -- bash -c \"cd $WT && integrate-branch-support --prek-branch-diff\"", evalcontract.Approve, ""},
	// pre-land-eval: the eval-only pre-land check the drain landers run. It
	// evaluates (so executes) the flake's Nix code like `pn workspace flake-check`,
	// which the Exec fact states; both operands are literals.
	{"integrate-branch", "pre-land-eval <ROOT> drain/branch", evalcontract.Approve, ""},
	{"integrate-branch", "pre-land-eval --no-ifd <ROOT> drain/branch", evalcontract.Approve, ""},
	{"integrate-branch", "bgrun pre-land-eval-x -- pre-land-eval <ROOT> drain/branch", evalcontract.Approve, ""},
	{"integrate-branch", "bgrun pre-land-eval-x -- pre-land-eval --no-ifd <ROOT> drain/branch", evalcontract.Approve, ""},
	{"integrate-branch", `bgrun pre-land-eval-x -- pre-land-eval "$PWD" drain/branch`, evalcontract.Abstain, "a quoted live expansion as a positional is a runtime value that may start with a dash, so it abstains (pinned: tracker call 254 shape)"},
	{"integrate-branch", `bgrun pre-land-eval-x -- pre-land-eval "$WT" drain/branch`, evalcontract.Abstain, "a quoted variable operand is a runtime value this engine does not resolve"},
	{"integrate-branch", "pre-land-eval <ROOT>", evalcontract.Abstain, "the ref operand is required"},
	{"integrate-branch", "pre-land-eval --impure <ROOT> drain/branch", evalcontract.Abstain, "an unmodeled flag stays insufficient"},
	// pg-reconcile-repo: the form the reconcile-repo skill instructs; --check-cmd
	// and --no-check stay unapproved.
	{"integrate-branch", "pg-reconcile-repo <ROOT>", evalcontract.Approve, ""},
	{"integrate-branch", "pg-reconcile-repo --help", evalcontract.Approve, ""},
	{"integrate-branch", "bgrun reconcile-base -- pg-reconcile-repo <ROOT>", evalcontract.Approve, ""},
	{"integrate-branch", "cd <ROOT> && bgrun reconcile-base -- pg-reconcile-repo <ROOT>", evalcontract.Approve, ""},
	{"integrate-branch", "pg-reconcile-repo --no-check <ROOT>", evalcontract.Abstain, "--no-check skips the pre-land gate"},
	{"integrate-branch", "pg-reconcile-repo --check-cmd true <ROOT>", evalcontract.Abstain, "--check-cmd runs an arbitrary command"},
	{"integrate-branch", "cd <ROOT> && bgrun r -- pg-reconcile-repo --no-check <ROOT>", evalcontract.Abstain, "--no-check under bgrun stays unapproved"},
	// pg-git-lander: the local lander every land goes through. Read-only verbs
	// approve; rebase/land state the repo-configured hook Exec plus the branch and
	// source-worktree deletions; --no-verify is left unmodeled like git's.
	{"integrate-branch", "pg-git-lander status --json", evalcontract.Approve, ""},
	{"integrate-branch", "pg-git-lander log drain/x --tail 50", evalcontract.Approve, ""},
	{"integrate-branch", "pg-git-lander config check --json", evalcontract.Approve, ""},
	{"integrate-branch", "pg-git-lander land drain/x --repo <ROOT> --source-worktree <ROOT>/.worktrees/clean --wait 20m --json", evalcontract.Approve, ""},
	{"integrate-branch", "bgrun pgl-land-x -- pg-git-lander land drain/x --repo <ROOT> --source-worktree <ROOT>/.worktrees/clean --wait 20m --json", evalcontract.Approve, ""},
	{"integrate-branch", "pg-git-lander land drain/x --source-worktree <ROOT>/.worktrees/clean --keep-source-worktree --json", evalcontract.Approve, ""},
	{"integrate-branch", "pg-git-lander rebase drain/x --onto main --repo <ROOT>", evalcontract.Approve, ""},
	{"integrate-branch", "pg-git-lander land drain/x --source-worktree <ROOT>/.worktrees/dirty --json", evalcontract.Reject, "land removes the source worktree, and path:delete of a dirty worktree is rejected by the worktree policy"},
	{"integrate-branch", "pg-git-lander land --continue --json", evalcontract.Approve, ""},
	{"integrate-branch", "pg-git-lander land drain/x --abort", evalcontract.Approve, ""},
	{"integrate-branch", "pg-git-lander land drain/x --abort --repo <ROOT>", evalcontract.Approve, ""},
	{"integrate-branch", "pg-git-lander land drain/x --quit --repo <ROOT>", evalcontract.Approve, ""},
	{"integrate-branch", "pg-git-lander land drain/x --continue --repo <ROOT>", evalcontract.Approve, ""},
	{"integrate-branch", "git rebase --abort --frobnicate", evalcontract.Abstain, "an unrelated command with --abort is not newly allowed"},
	{"integrate-branch", "pg-git-lander land drain/x --repo <ROOT> --no-verify", evalcontract.Abstain, "--no-verify is left unmodeled exactly like git's: never without explicit approval"},
	{"integrate-branch", "pg-git-lander land --continue --no-verify", evalcontract.Abstain, "--no-verify on a resume is unmodeled too"},
	{"integrate-branch", "bgrun pgl-land-x -- pg-git-lander land drain/x --repo <ROOT> --no-verify --json", evalcontract.Abstain, "--no-verify under bgrun still abstains"},
	{"integrate-branch", "/etc/profiles/per-user/phillipg/bin/pg-git-lander land drain/x --repo <ROOT>", evalcontract.Abstain, "an absolute-path argv0 is an untrusted executable identity (no trustedExecPath deployed)"},
	// ccpool: the pool-worker read-only listing/status verbs approve; trust states
	// its ~/.claude.json write; verbs that drive another agent session or change
	// pool state abstain.
	{"pg-router", "ccpool list", evalcontract.Approve, ""},
	{"pg-router", "ccpool list --json", evalcontract.Approve, ""},
	{"pg-router", "ccpool list --all --json --state needs_input", evalcontract.Approve, ""},
	{"pg-router", "ccpool capacity --json", evalcontract.Approve, ""},
	// zombies: the one read-only call that lists dead working sessions across
	// every registered pool, so a dontAsk pool session needs no loop or substitution.
	{"pg-router", "ccpool zombies", evalcontract.Approve, ""},
	{"pg-router", "ccpool zombies --help", evalcontract.Approve, ""},
	{"pg-router", "ccpool zombies --frobnicate", evalcontract.Abstain, "an unmodeled flag is not approved"},
	{"pg-router", "ccpool --pool <ROOT>/pool doctor", evalcontract.Approve, ""},
	{"pg-router", "ccpool --pool <ROOT>/pool list --all --json", evalcontract.Approve, ""},
	{"pg-router", "ccpool state worker-1 --json", evalcontract.Approve, ""},
	{"pg-router", "ccpool tail worker-1", evalcontract.Approve, ""},
	{"pg-router", "ccpool --help", evalcontract.Approve, ""},
	{"pg-router", "ccpool list --help", evalcontract.Approve, ""},
	{"pg-router", "ccpool meta get worker-1 bead", evalcontract.Approve, ""},
	{"pg-router", "ccpool trust <ROOT>", evalcontract.Reject, "trust writes ~/.claude.json, the agent's own settings file: the path policy rejects a modify under the home directory"},
	{"pg-router", "ccpool new worker --cwd <ROOT>", evalcontract.Abstain, "launching another agent session is modeled by no effect kind"},
	{"pg-router", "ccpool reply worker-1 hello", evalcontract.Abstain, "steering another agent's turn is modeled by no effect kind"},
	{"pg-router", "ccpool reply --help", evalcontract.Abstain, "reply is deliberately absent from the schema, --help included"},
	{"pg-router", "ccpool attach worker-1", evalcontract.Abstain, "attaching the terminal to another session's pane is modeled by no effect kind"},
	{"pg-router", "ccpool attend", evalcontract.Abstain, "attend attaches to another session: modeled by no effect kind"},
	{"pg-router", "ccpool close worker-1 --purge", evalcontract.Abstain, "closing and purging a session changes pool state: absent from the schema"},
	{"pg-router", "ccpool capacity --emit-metrics", evalcontract.Abstain, "emitting the OTLP gauge is unmodeled"},
	// pg-router doctor (read-only diagnostics) and run-query (an Exec of the
	// configured source's query command, judged by TrustedCheckoutExec).
	{"pg-router", "pg-router doctor", evalcontract.Approve, ""},
	{"pg-router", "pg-router doctor --clauses", evalcontract.Approve, ""},
	{"pg-router", "pg-router doctor --socket /tmp/other.sock", evalcontract.Abstain, "a caller-chosen core socket is unmodeled, like status's"},
	{"pg-router", "pg-router run-query query:work", evalcontract.Approve, ""},
	{"pg-router", "pg-router run-query --json query:work", evalcontract.Approve, ""},
	{"pg-router", "pg-router run-query", evalcontract.Abstain, "the query selector is required"},
	{"pg-router", "pg-router gate --help", evalcontract.Abstain, "gate is a removed verb"},
	// pb unstick: the /unstick-beads sweep's deterministic stages.
	{"pb", "pb unstick --help", evalcontract.Approve, ""},
	{"pb", "pb unstick prepare --root <ROOT> --json", evalcontract.Approve, ""},
	{"pb", "pb unstick prepare --full --label agent-support --root <ROOT>", evalcontract.Approve, ""},
	{"pb", "pb unstick batch --workdir /tmp/bead-unstick-2026-11-17 --name FOLLOWUPS --ids pg2-a,pg2-b", evalcontract.Approve, ""},
	{"pb", `pb unstick marker --outcome unchanged --reason "still blocked on the apply" --recheck-when on-change`, evalcontract.Approve, ""},
	{"pb", "pb unstick marker --check --export /tmp/bead-unstick-2026-11-17/export.jsonl", evalcontract.Approve, ""},
	{"pb", "pb unstick report --workdir /tmp/bead-unstick-2026-11-17 --root <ROOT>", evalcontract.Approve, ""},
	{"pb", "pb unstick prepare --force", evalcontract.Abstain, "an unmodeled flag stays insufficient"},
}

// TestPluginInstructedForms runs every inventoried form through the full
// effect engine in a git-workspace fixture (so trusted-checkout exec effects
// — go/nix/bats/prek/pg-hooks — judge their CWD as a recognised workspace,
// exactly as in a real session inside a repo).
func TestPluginInstructedForms(t *testing.T) {
	root, _ := fixture(t)
	reg := cmddesc.DefaultRegistry()
	for _, f := range pluginForms {
		cmd := strings.ReplaceAll(f.command, "<ROOT>", root)
		resp := Evaluate(evalcontract.Request{Command: cmd, CWD: root, ProjectRoot: root}, reg, DefaultPolicies(), DefaultGraphPolicies())
		if resp.Decision != f.want {
			t.Errorf("[%s] %s\n  decision = %s, want %s (%s)\n  reason: %s", f.plugin, f.command, resp.Decision, f.want, f.note, resp.Reason)
		}
		if f.want != evalcontract.Approve && f.note == "" {
			t.Errorf("[%s] %s: a non-Approve inventory row must record why it is a deliberate exception", f.plugin, f.command)
		}
	}
}
