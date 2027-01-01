# claude-extended-tool-approver

Claude Code extended tool approval with rule-based permission evaluation and decision logging.

## What it does

Evaluates tool invocations against an ordered chain of rule modules (envvars, git, pathsafety, etc.), returning APPROVE, ASK, DENY, or NO-OPINION (serialized as `abstain`, and emitted as `{}` so Claude Code decides). Logs every PreToolUse verdict (`allow`, `ask`, `deny` and `abstain`) plus its outcome to a SQLite database.

See [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md) for the design patterns behind the engine, the full lifecycle of one decision, and the two ways to extend policy (a new rule module vs. a `rules.json` data change). This README is the operational reference; that document is the architectural one.

### How ceta is registered

Ceta is not necessarily the sole/direct registrant of these hook events. Since
[ADR 0071](../../docs/adr/0071-claude-code-hook-router.md), Claude Code can reach ceta one of two
ways: directly, via ceta's own committed `claude-marketplace/pg-claude-extended-tool-approver/`
plugin (its `hooks/hooks.json`) — the fallback path — or through the `claude-hook-router`, when
`programs.claude-hook-router.enable` is set, which dispatches to ceta as one of its five delegates
instead. The two registrations are mutually exclusive (enabling the router disables ceta's own
direct registration to avoid double-dispatch), and either way ceta evaluates and logs the call
identically — the router only changes who invokes ceta, never what ceta decides. See
[`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md) for the sequence diagram covering both paths.

## Tracker cut-over switch

`phillipgreenii.programs.claude-extended-tool-approver.trackerCutover` (bool, default `false`) hands
CETA's recording over to the claude-tool-tracker, per machine. Nothing in this repository sets it to
`true`: a machine that does not set it keeps all of CETA's recording, and flipping it on is a separate,
operator-accepted step taken only where the tracker is observed recording and its comparison with CETA
is clean (or every difference is explained and accepted). Reverting is setting it back to `false`.

|                    | Switch off (default)                                                                         | Switch on                                                                             |
| ------------------ | -------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------- |
| Database writes    | `tool_decisions`, outcomes, `decision_trace_entries` and the `rule_errors` flush, as always  | none; the `ceta.*` events (including `ceta.rule_errors`) replace the flush            |
| Hooks registered   | PreToolUse, PermissionRequest, PostToolUse, PermissionDenied, PostToolUseFailure, SessionEnd | PreToolUse and PostToolUse only (PostToolUse stays for background-shell registration) |
| `--source` default | `ceta`                                                                                       | `tracker`; the old database stays readable with `--source ceta`                       |

Mechanism: the option exports `CETA_TRACKER_CUTOVER=1` around the binary (only the exact value `1`
counts; see `internal/cutover`), turns off the `pg-claude-extended-tool-approver-recording` plugin
(which carries the PermissionRequest, PermissionDenied, PostToolUseFailure and SessionEnd hooks, so
the switch can leave them unregistered per machine) and, under the hook router, contributes only the
PreToolUse and PostToolUse delegates. The binary also no-ops those four events at run time, so a stale
registration records nothing. Tests: the golden files under
`cmd/claude-extended-tool-approver/testdata/cutover/` (captured from the build before the switch
existed; the capture command is in `cutover_test.go`), `TestCutover_*`, the integration test
`TestCutoverLive_*`, and the Nix eval check `test-claude-extended-tool-approver-cutover-switch`.

## Hook Events

| Event             | Purpose                                                       |
| ----------------- | ------------------------------------------------------------- |
| PreToolUse        | Rule engine evaluation + log every verdict                    |
| PermissionRequest | Log all permission dialogs (including built-in ASKs)          |
| PostToolUse       | Resolve the pending row as approved                           |
| PermissionDenied  | Resolve as denied — the call was actually declined            |
| SessionEnd        | Resolve remaining pending rows as **unresolved** (not denied) |

In an unattended session (permission mode `dontAsk`, or `CCPOOL_AUTONOMOUS=1` in the hook's
environment) PreToolUse never emits `ask`: any verdict that would ask a human is emitted as `deny`
with a reason that says what to do instead, because nobody can answer the dialog. Attended sessions
are unchanged. See "Unattended sessions never ask" in [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md).

An unattended session also reads a few more places than an attended one (bead `pg2-b1lir` W3,
ADR 0110): the roots in `CETA_UNATTENDED_EXTRA_READONLY_ROOTS` (read-only; home-manager option
`unattendedExtraReadOnlyRoots`) and its own `$TMPDIR` (read-write, only when it sits strictly inside
`/private/var/folders`, `/private/tmp` or `/tmp`). An attended session never gets either. See
"Unattended sessions get a few more read roots" in [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md).

Named-prefix read roots (bead `pg2-d00wo0`, ADR 0112): `CETA_EXTRA_READONLY_PREFIX_ROOTS` (home-manager
option `extraReadOnlyPrefixRoots`) holds `<parent>/<prefix>*` entries, where `<parent>` is an absolute
directory or the literal `$TMPDIR` (resolved when the hook runs). Each grants read-only access to the
direct children of the parent named `<prefix>` plus a safe suffix (`pd-*` matches `pd-1` but not `pd`,
`pdx-foo`, the parent, a `..` or symlink escape), so a generated-suffix scratch directory can be read
without granting the whole parent.

Every `CETA_*` setting above reaches the binary only through the home-manager wrapper, the module's
read-only `finalPackage` option. A PATH built for a claude session (the pg-router ccpool handler's
`claudeBaseline`, which pool sessions run on) MUST list `finalPackage`, never the bare package: the
plugins' hooks run a bare `claude-extended-tool-approver`, and the unwrapped binary has no extra,
named-prefix, unattended-only or denied roots at all (bead `pg2-1peo5k`; guarded by
`checks.<system>.test-claude-baseline-ceta-wrapper`).

## Does a hook Reject override a matching allow rule? (V1)

Question (design verification item V1 of the Attention Item actions design): when this hook returns a
Reject (a PreToolUse `permissionDecision` of `deny`, or exit 2), does a matching Claude Code allow
rule, either a settings `permissions.allow` entry or a session's `--allowed-tools`, still let the call
run?

**Answer: no. The Reject wins. Settled by documentation citation, not by a live test** (a live test
would need paid model calls, and the documentation states the precedence directly). Documentation read
on 2026-12-19 from `https://code.claude.com/docs/en/permissions` and
`https://code.claude.com/docs/en/hooks`; those pages reference Claude Code v2.1.345 as a current
version, so the answer holds for v2.1.345 and later. The installed `claude` binary's version could not
be read in the session that wrote this (the shell tool refused `claude --version`), so a reader on an
older build SHOULD re-check against `claude --version` before relying on it. Quoted evidence:

- Permissions, "Precedence among rules, hooks, and mods": "PreToolUse hook decisions don't bypass
  permission rules. Claude Code evaluates deny and ask rules regardless of what a PreToolUse hook
  returns". An allow rule only skips the prompt, it is not consulted after a block.
- Permissions, same section: "A call that a `PreToolUse` hook blocked stays blocked, whichever settings
  file the hook comes from."
- Permissions, "Manage permissions": "If a tool is denied at any level, no other level can allow it.
  For example, a managed settings deny can't be overridden by `--allowedTools`".
- Hooks, PreToolUse exit code 2: "a `PreToolUse` call stays blocked even if you return `"allow"`", and
  when several PreToolUse hooks disagree "precedence is `deny` > `defer` > `ask` > `allow`".

**Limits of the answer.** The documentation states "hook blocked stays blocked" and "denied at any level
... no other level can allow it"; it has no single sentence naming "hook deny versus settings allow rule
versus `--allowed-tools`", so the answer is a reading of those sentences. Two cases are NOT covered by
the Reject: a hook that times out or crashes does not block ("a timed-out `command` ... hook doesn't
block the tool call ... The call continues through the normal permission flow"), and an `--allowed-tools`
or settings allow rule then lets the call run. In an auto-mode session a hook's `allow` is ignored, but
a `deny` still applies.

**Consequence for `pg-attention-actions`.** No allow list (a settings `permissions.allow` entry, a
session `--allowed-tools`, or an assistant's `allowedReads`/allowed-tools rendering) MAY name
`pg-attention-actions`. The Reject rule is the only gate that lets `run <id>` through in one exact form
and refuses `--human`, so an allow rule would add nothing when the hook works and would open the
`human_only` guard when the hook fails open. The Reject-wins answer is what lets the CETA rule be
relied on; it does not relax this prohibition.

## pg-attention-actions rule

Rule `pg-attention-actions` (`internal/rules/pgattentionactions`) is registered FIRST in `RuleChain`,
before `config-rules`, because the chain is first-match per leaf and `config-rules` approves a
consumer's `approvedCommands` entry argument-blind. It is reject-unless-exact for Bash calls:

- Approve only the bare `pg-attention-actions` as one plain leaf with exactly `run <id>`,
  `run <id> --client <name>`, `show <id>`, `show --json <id>...`, `list` or `list --json` (`<id>` and
  `<name>` match `^[a-z0-9][a-z0-9-]*$`, `<name>` is not `menubar`).
- Reject every other call of it, by any path or behind any prefix: any extra argument, `--human` in any
  spelling, `--client menubar`, `--notify`, a redirection, an environment assignment, a live expansion,
  a compound. The reason says to run the approved form alone and, for `--human`, to ask the operator to
  click the offer. The Rejects hold in every permission mode.
- Backstop: Reject an opaque evaluator (`eval`, `source`, `.`, `xargs`, `bash`/`sh`/`zsh`/`dash` with a
  `-c`-style flag or a heredoc or here-string) whose text contains the word `pg-attention-actions`.
- Documented limits, asserted by engine-level tests so a change is noticed: an unparseable command
  (an unterminated heredoc) ends at the NoOpinion floor.

It relies on the V1 answer above: a hook Reject wins over a matching Claude Code allow rule, so the
Reject holds even where an allow rule exists; no allow list MAY name `pg-attention-actions`.

## recipe-human-only rule

Rule `recipe-human-only` (`internal/rules/recipehumanonly`) is registered SECOND in `RuleChain`, after
`pg-attention-actions` and before `config-rules`, so an argument-blind `approvedCommands` entry cannot
approve what it rejects. It reads `buildtools.recipeRunners` (see "Consumer configuration"), never
approves, and does nothing without an entry there. ADR 0144 records the decision. For a configured recipe
runner such as `just`, in every permission mode:

- Reject `human-flag`: the runner's human-only flag is in an argument of the call, before or after the
  recipe name, after quoting and the command's own variables are resolved.
- Reject `human-flag-expansion`: the flag is anywhere in the command while an argument of the call is a
  live expansion, or the flag is an argument of a command whose name cannot be resolved.
- Reject `human-flag-evaluator`: the same inside text or argv that another program runs (a shell's `-c`
  text, heredoc, here-string or piped input, `eval`, `source`, `xargs`, `ssh`, `direnv exec`, `tmux`,
  `nix develop -c`, `find -exec`, `sudo` and similar launchers). The text is parsed like a command, so a
  commit message, a search pattern, a written file or a path such as `common/just` is not a call.
- Reject `display-secret`: a configured display form whose output reaches the transcript. Abstain
  `display-pipe` when it goes into a pipe; no opinion when the call itself is redirected to a file.

Every reason is `recipe-runner/<slug>: <text>`, and the text depends on the configuration only.
Documented limits: a flag that is not in the command text (assembled at run time, read from a file or from
an earlier Bash call), a script file or another interpreter (`python -c`) that calls the runner, and a
command the parser cannot read.

## Recipe runner default (buildtools)

With a valid `buildtools.recipeRunners` entry for a tool such as `just`, the `buildtools` rule approves
a call of it by default (`recipe-runner/approved: ...`) when all of these hold, and otherwise
refuses it (the NoOpinion floor, which no later rule lifts) with the slug of the failed condition.
Without an entry nothing changes. The recipe-human-only rule runs earlier and rejects the human-only
flag and the calls that print a secret; a redirect or a pipe is not a condition here.

| Slug                  | Condition that failed                                                                                                                                                                               |
| --------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `flag`                | a flag before the recipe fails the strict check of `valueFlags` and `allowedFlags` (leave `--no-deps` out of `allowedFlags`), or a variable in front of the recipe resolves to a flag or to nothing |
| `target-unknown`      | the justfile cannot be found, `-f` names a missing file, or the directory is unknown (an unresolvable `cd`, `env -C`, a `cd` the rule cannot follow)                                                |
| `outside-roots`       | the justfile that runs (`-f` wins over `-d`; symlinks resolved on both sides) is not under `roots` (`~/` is the home directory)                                                                     |
| `marker-missing`      | the repository that holds the justfile has `requires.ifExists` but not `requires.exists`; a justfile in no repository skips this                                                                    |
| `env-variable`        | a variable set on the call or exported earlier is not in `allowedEnv`; a plain assignment to a name the session exports, or under `set -a`, counts as exported                                      |
| `recipe-name`         | the recipe word holds `/`, `::` or `=`                                                                                                                                                              |
| `excluded-recipe`     | a word after the flags is in `excludedVerbs` or starts with `_` (so `just build dev-run` refuses)                                                                                                   |
| `shell-character`     | an argument, after the command's variables and `for` lists are resolved (every candidate), holds one of semicolon, pipe, ampersand, dollar, a backtick, angle brackets, parentheses or a newline    |
| `unresolved-argument` | an argument cannot be read from the command text (unknown variable, substitution, glob, leading `~`)                                                                                                |

Bare `just` and `--list`, `--show`, `--summary`, `--usage` need only the directory check. The justfile
lookup is specific to `just`. Documented limits: arguments with shell characters, globs and unknown
variables still raise a dialog; a `cd` in a subshell or pipeline, `cd -` and `cd ~` make the directory
unknown.

## Decision Database

Stored at `~/.local/share/claude-extended-tool-approver/asks.db` (or `$XDG_DATA_HOME/claude-extended-tool-approver/asks.db`).

### What is logged

Every PreToolUse call that reaches the hook gets one `tool_decisions` row, whatever the verdict
(`RecordPreToolDecision` applies no filter on the decision). The verdict is stored in
`hook_decision` as `allow` (Approve), `ask`, `deny` (Reject) or `abstain` (NoOpinion). The row's
starting `outcome` depends on the verdict:

- `deny` is written already resolved, as `rejected`: the hook refused the call itself and nobody
  was asked.
- `allow`, `ask` and `abstain` are written as `pending`. Later hook events then resolve the row:
  PostToolUse as `approved`, PermissionDenied as `denied`, and the SessionEnd sweep as
  `unresolved` for any row still `pending`.

Rows with a NULL `hook_decision` come from the PermissionRequest hook, which records a built-in
permission dialog that had no PreToolUse row to attach to. Per-rule `trace` entries are written to
`decision_trace_entries` for any verdict that carries a trace. The only time nothing is logged is
when the store cannot be opened (the hook then logs the error to stderr and still decides).

### Outcome values

`outcome` is the ground truth `evaluate` grades hook correctness against, so each
value names exactly ONE provenance. Three of the five are refusal-shaped and MUST
NOT be conflated — a bulk `SessionEnd` sweep is not a user saying no.

| `outcome`    | Meaning                                                                                                        | Written by               | Gradeable? |
| ------------ | -------------------------------------------------------------------------------------------------------------- | ------------------------ | ---------- |
| `pending`    | Logged at PreToolUse, not resolved yet. Live sessions only.                                                    | `RecordPreToolDecision`  | no         |
| `approved`   | PostToolUse fired — the tool actually ran.                                                                     | `ResolveApproved`        | yes        |
| `denied`     | A decline **judgement** was rendered, by the user or the auto-mode classifier. Always carries `outcome_notes`. | `RecordPermissionDenied` | yes        |
| `rejected`   | CETA itself returned Reject. Nobody was asked; `hook_decision='deny'` and `resolved_at == created_at`.         | `RecordPreToolDecision`  | yes        |
| `unresolved` | Never resolved at all — interrupted, abandoned, session died, agent moved on. Swept in bulk at SessionEnd.     | `ResolveUnresolvedAll`   | **no**     |

`unresolved` rows carry no decision, so `evaluate`, `compare` and `report
--misses-only` never count them as correct or as a miss (`evaluate` reports them
under its own `unresolved` category). Before this split all three refusal shapes
were stored as `denied`, which made every SessionEnd sweep look like "the user
denied it but the hook allows it" — a phantom false-allow. Schema migration 7
backfills historical rows by inverting the three writers' fingerprints.

**Retired roots.** `evaluate` replays stored rows against TODAY's configured roots, so a row logged
before a workspace move (a path under `/Volumes/workplace` or `/Users/phillipg/phillipg_mbp`, both
gone since 2026-10-15) replays to abstain while its stored verdict was an allow: a false miss no rule
can fix. A row that would be a miss AND whose `path`/`file_path`/`notebook_path` (or a Glob
`pattern`) lies under a retired root is categorized `retired-root` instead: it is not counted as a
miss and `--misses-only` drops it (its `replay_*` fields stay as evidence). Rows under a retired
root that replay correct keep their category. The built-in list is `defaultRetiredRoots` in
`cmd/claude-extended-tool-approver/cmd_evaluate_retired_roots.go`; `--retired-root <abs path>`
(repeatable) adds one for a run, and `--include-retired` switches the reclassification off. A root
belongs on the list only when it is gone for good: a merely unconfigured root is a real allowlist
gap and stays a miss. This is a reporting filter only and adds no rule (internal/rules is frozen).

### Rule failures (`rule_errors`)

A rule that could not GATHER THE EVIDENCE it needs — a resolver subprocess that timed
out, a `tool_input` it could not parse — reports that separately from its verdict
(`docs/adr/0043-ceta-rule-verdict-vocabulary.md`). The chain continues, so the
decision is unaffected, but the failure is counted per rule and written to
`rule_errors` at PreToolUse.

A row means "this rule failed on this call", so the ABSENCE of rows for a rule is the
evidence it is healthy — no zero-count rows are written. The table exists because the
hook is one short-lived process per tool call: an in-process counter can never show
that a resolver is failing _systematically_.

```bash
# Which rules are failing, and how often (last 7 days)
sqlite3 "$DB" \
  "SELECT rule_name, SUM(error_count) n, MAX(created_at) last_seen,
          MIN(error_sample) sample
     FROM rule_errors
    WHERE created_at >= datetime('now','-7 days')
    GROUP BY rule_name ORDER BY n DESC"
```

`Decision`'s serialized value for "ceta has no opinion" remains `abstain` — the Go
identifier was renamed to `NoOpinion` by that ADR, but the stored string is unchanged,
so every query above keeps working against historical rows.

### Example Queries

```bash
DB=~/.local/share/claude-extended-tool-approver/asks.db

# Most common ASKs you keep approving (candidates for auto-approve rules)
sqlite3 "$DB" \
  "SELECT tool_name, tool_summary, COUNT(*) n FROM tool_decisions
   WHERE outcome='approved' AND hook_decision='ask'
   GROUP BY tool_name, tool_summary ORDER BY n DESC LIMIT 20"

# Built-in ASKs you keep approving (candidates for NEW hook rules)
sqlite3 "$DB" \
  "SELECT tool_name, tool_summary, COUNT(*) n FROM tool_decisions
   WHERE outcome='approved' AND hook_decision IS NULL
   GROUP BY tool_name, tool_summary ORDER BY n DESC LIMIT 20"

# What is the hook auto-denying? (sanity check deny rules)
sqlite3 "$DB" \
  "SELECT tool_summary, hook_reason, COUNT(*) n FROM tool_decisions
   WHERE hook_decision='deny'
   GROUP BY tool_summary, hook_reason ORDER BY n DESC LIMIT 20"

# All declined ASKs (things you said no to). outcome='denied' now means exactly
# that, so no hook_decision filter is needed — a hook Reject is 'rejected' and a
# never-answered call is 'unresolved'.
sqlite3 "$DB" \
  "SELECT created_at, cwd, tool_name, tool_summary FROM tool_decisions
   WHERE outcome='denied'
   ORDER BY created_at DESC LIMIT 20"

# Calls that were never resolved (NOT denials) — abandoned/interrupted work.
sqlite3 "$DB" \
  "SELECT created_at, cwd, tool_name, tool_summary FROM tool_decisions
   WHERE outcome='unresolved'
   ORDER BY created_at DESC LIMIT 20"

# Which agent types trigger the most ASKs?
sqlite3 "$DB" \
  "SELECT COALESCE(agent_type, 'main') as agent, tool_name, outcome, COUNT(*) n
   FROM tool_decisions
   GROUP BY agent, tool_name, outcome ORDER BY n DESC LIMIT 20"

# Residual prompts while the Claude Code sandbox was active.
# sandbox_enabled: 1 = sandbox on, 0 = sandbox off, NULL = pre-feature (unknown).
# Rows with sandbox_enabled=1 are prompts that happened despite the OS
# sandbox containing filesystem/network damage — the highest-value
# candidates for new rule coverage.
sqlite3 "$DB" \
  "SELECT tool_name, tool_summary, COUNT(*) n FROM tool_decisions
   WHERE sandbox_enabled = 1 AND hook_decision = 'ask' AND outcome = 'approved'
   GROUP BY tool_name, tool_summary ORDER BY n DESC LIMIT 20"

# Overall prompt volume by sandbox state (is sandbox helping?)
sqlite3 "$DB" \
  "SELECT COALESCE(sandbox_enabled, 'unknown') AS sandbox,
          COUNT(*) AS total,
          SUM(CASE WHEN outcome='approved' AND hook_decision IS NULL THEN 1 ELSE 0 END) AS builtin_asks_approved
   FROM tool_decisions
   GROUP BY sandbox_enabled"

# Recent decisions for a specific worktree
sqlite3 "$DB" \
  "SELECT created_at, tool_name, tool_summary, hook_decision, outcome
   FROM tool_decisions WHERE cwd LIKE '%my-project%'
   ORDER BY created_at DESC LIMIT 30"

# Full detail for a session
sqlite3 "$DB" -header -column \
  "SELECT created_at, tool_name, tool_summary, hook_decision, outcome
   FROM tool_decisions WHERE session_id='SESSION_ID_HERE'
   ORDER BY created_at"
```

## Rule Modules

Rules are evaluated in order; the first rule that HANDLES the input wins (Bash compounds
fold most-restrictive-wins). A rule that does not govern the input reports
`hookio.ErrNotApplicable` and the chain continues; a rule that handles it and has no
gate to apply returns NO-OPINION, which is terminal. See
`docs/adr/0043-ceta-rule-verdict-vocabulary.md`.

`internal/setup.RuleChain` is the single source of truth for this list and its order.

### Indirect spellings of a gated git config key

A hook-bypass key such as `core.hooksPath` typed in `git -c` is Rejected. When the same key
reaches git by indirection, the verdict is Abstain, never Approve: a shell variable
(`G='-c core.hooksPath=/dev/null'; git $G status`, `git ${G} ...`), a command substitution, or the
argv of a wrapper the engine has no schema for (for example `pg-rescue git -c ...`). The effect
engine treats a runtime expansion in a flag or subcommand slot as unknown (ADR 0075 P3), and the
legacy `git` rule abstains on the same shapes. Static resolution of shell variables is deliberately
out of scope. Abstain hands the verdict to Claude Code, so such a command prompts in `default` mode
and can be auto-approved in an auto-approving mode; that is the documented consequence of every
Abstain, not a classifier allow. Pinned by `TestHooksPathIndirectionNeverApproves`.
Register a new rule **there and nowhere else**: the engine integration suite
(`internal/engine/engine_integration_test.go`) derives its chain from that same
function, so a new rule is automatically exercised by every integration case in its
production band. A rule registered only in a hand-maintained test list is invisible
to the integration suite, which is how `git-directory` shipped non-overridable hard
Rejects with unit coverage only. The list below is documentation and can lag; the code
is authoritative.

Two rules that protect human-only calls come before this list, because `config-rules` approves
argument-blind: `pg-attention-actions` and then `recipe-human-only`, each described in its own section
above.

1.  **config-rules** -- consumer `rules.json` basename allow/block; an `approvedCommands` Approve is argument-blind and absolute for its leaf, so the whole early validator band below is skipped for that leaf (ADR 0040 -- see **approvedCommands** under "Consumer configuration" for the blast radius)
2.  **git-directory** -- guards a repository's `.git/` directory by DIRECTION (Bash + file/search tools): a **write** Rejects (the hard block); a **copy-out**, a read whose destination is a write (`cp .git/config /tmp/x`, `cat .git/config > /tmp/x`, `ln -s .git/config /tmp/link`), Asks, because `.git/config` can carry a token in a remote URL; a **plain read** Abstains, so `secrets` and the zone checks below still run and settle it (an ordinary in-project `cat`/`ls`/`stat`/`readlink` of git metadata reaches `allow` via `safe-commands`). Note `secretpath` does not classify any `.git/` path as a secret, so today a plain `.git/config` read reaches `allow` in every spelling whose resolved path sits in a readable zone -- tracked as `pg2-dswtg`
3.  **dangerous-commands** -- blanket Reject of inherently dangerous commands (`sudo`, `su`, `doas`, `dd`, `mkfs*`, `fdisk`, `parted`, `mount`, `umount`, `reboot`, `shutdown`, `halt`, `poweroff`, `wget`, `nc`/`ncat`/`netcat`, `telnet`, `sftp`)
4.  **secrets** -- prompts (ASK) before any tool touches a well-known credential/secret path (`.credentials`, `auth.json`, `secrets/**`, `.ssh/**`, `.env`, `*token*.json`) so such reads are never silently approved. Each path is tested both as NAMED and symlink-RESOLVED, so a link into a credential directory (`~/mykeys/id_rsa -> ~/.ssh/id_rsa`) is caught too, wherever it resolves to; for Bash the resolving pass covers path-shaped arguments only (a bare word is never absolutized into a file in the cwd)
5.  **envvars** -- dangerous environment variables
6.  **assume** -- Reject AWS `assume` (assume-role)
7.  **webfetch** -- WebFetch to allowed hosts
8.  **claudetools** -- AskQuestion, Glob, Grep, BashOutput (read-only approve), etc.
    8a. **pg-gwm-worktree** -- registered immediately BEFORE `claudetools` (which auto-approves `EnterWorktree` and `Agent`) and the git rule. In a repository listed in the pg-gwm configuration (`$XDG_CONFIG_HOME/pg-gwm/config.toml`, a `[repos."<main checkout>"]` table; read directly, no subprocess) it **Rejects** `EnterWorktree`, an `Agent` call with `isolation: "worktree"`, `git worktree add` (plain, `git -C <dir>`, after `cd <dir> &&`, or inside a compound command) and `bin/worktree create`, with a message naming `pg-gwm lease --name <name> -b <branch> --print=path`. `git worktree list|remove|prune` and every repository pg-gwm does not list are untouched. A missing config file means nothing is managed; an unreadable one **fails open** and warns on stderr. An exception needs a non-empty reason (an empty one is still a deny): for `git worktree add` and `bin/worktree create` it is a command-text prefix, `PG_GWM_EXCEPTION='<reason>' git worktree add ...` (a hook sees the session environment, not the judged command's); for `EnterWorktree` and `Agent`, which carry no environment, it is the `PG_GWM_EXCEPTION` variable of the Claude session. A `git worktree add <path>` whose path matches the repository's pg-gwm standing `exceptions` list is allowed without a marker. Each honored exception appends one JSON line (`ts`, `session_id`, `tool`, `repo`, `reason`, `cwd`) to `$XDG_STATE_HOME/claude-extended-tool-approver/pg-gwm-worktree/exceptions.jsonl` and bumps a per-tool count in `counters.json` in the same directory (alongside a `denies` count). Review them with:

        jq -r '[.ts,.tool,.repo,.reason]|@tsv' "${XDG_STATE_HOME:-$HOME/.local/state}/claude-extended-tool-approver/pg-gwm-worktree/exceptions.jsonl"
        jq . "${XDG_STATE_HOME:-$HOME/.local/state}/claude-extended-tool-approver/pg-gwm-worktree/counters.json"

    8b. **nix-out-link** -- registered immediately after `pg-gwm-worktree`, so it precedes `pathsafety`, `nix`, `safecmds`, `buildtools` and `pg-nix-log-wrapped` (`configrules` stays first, so a consumer `approvedCommands` entry naming a nix tool would still win). Enforces rule L-6: it judges every leaf the `nix` rule would approve as a build (`nix build`, `nix bundle`, `nix-build`, `home-manager build`, `darwin-rebuild build`, `nixos-rebuild build`/`build-vm`, `--profile`, `--add-root`), works out where the GC-root out-link would land and **Rejects** a link that is determinably not inside a swept tmp-root unit (a directory `depth` levels below a tmp root, the first level not `shared`, no `.sweeping.*` component), with a reason that names the fix first (`--no-link`, `--no-out-link`, or `nix build --no-link <flake>#darwinConfigurations.<host>.system`) and then the allowed directory. A link it cannot determine (unknown variable, `$(...)`, unresolved `cd`) is a NoOpinion floor that no later rule can turn into an approval. The roots come from `CETA_SWEPT_ROOTS` (rendered by the home-manager wrapper from the tmp-root modules); with no active root the rule is not applicable, and because the trigger is that variable rather than the session's `CLAUDE_CODE_TMPDIR`, pool sessions are covered. An exception is `PG_NIX_OUTLINK_EXCEPTION='<reason>'` in front of the command (in front of the wrapper for `bgrun`/`nice`/`timeout`); an empty reason is a deny. Each honoured exception appends one JSON line (`ts`, `session_id`, `tool`, `link`, `reason`, `cwd`) to `$XDG_STATE_HOME/claude-extended-tool-approver/nix-out-link/exceptions.jsonl` and bumps `counters.json` beside it. Review them with:

        jq -r '[.ts,.tool,.link,.reason]|@tsv' "${XDG_STATE_HOME:-$HOME/.local/state}/claude-extended-tool-approver/nix-out-link/exceptions.jsonl"
        jq . "${XDG_STATE_HOME:-$HOME/.local/state}/claude-extended-tool-approver/nix-out-link/counters.json"

    Decision record: ADR 0133 in this repository's `docs/adr/`.

9.  **killshell** -- KillShell: approve terminating an agent-owned tracked background shell, else Ask
10. **pathsafety** -- file operations with path-based policies; a WRITE to an agent-config or agent-instruction file that sits directly in a `.claude/` directory (`settings.json`, `settings.local.json`, `mcp.json`, `.mcp.json`, or any `*.md`) Abstains instead of approving, so the verdict stays with Claude Code (ADR 0041). Deeper paths -- `.claude/skills/**`, `.claude/plugins/**`, `.claude/projects/**`, `.claude/plans/**` -- and all READS are unaffected
11. **mcp** -- MCP tool allowlist + read-only-verb approval (search/get/list/read/fetch/check); mutating verbs (create/edit/update/delete/…) abstain
12. **primary-commit** -- Reject a `git commit` on the canonical clone's primary branch in an auto-approving (`bypassPermissions`) session; Abstain otherwise. The verdict rests entirely on WHICH DIRECTORY the commit runs in, assembled from three sources: the session cwd, a `cd` / `pushd` earlier in the same compound command (modelled by the ENGINE, which hands each leaf an already-advanced cwd), and `git -C <path>` on the invocation itself. A directory that does not resolve to a LITERAL path is UNRESOLVED and gets a fail-safe verdict of its own instead of silently falling back to the session cwd: **Ask** interactively, **Reject** in an auto-approving session, and never Approve. The markers are the expansions whose value is a property of run time rather than of the command text -- `$VAR`, `${VAR}`, `$(…)`, backticks, `*` / `?` globs, and a leading `~` -- so `git -C $WT commit` and `cd $WT && git commit` are answered "target unknown" rather than resolved against the session cwd. This matters because the resolver walks UP from the directory it is given, so a mis-resolved worktree path lands on the enclosing CANONICAL clone: an agent working in a nested worktree on a feature branch was hard-denied, and told it was on a primary branch it had never been on (`pg2-h2npt`). A literal RELATIVE `-C` is resolved, not unresolved (it joins onto the cwd deterministically), and the unresolved test is scoped to a `commit` -- `git -C $WT status` is untouched. Both reasons now name the evidence: the primary-branch denial states the directory evaluated and how it was chosen before citing R-6, and the unresolved verdict names the offending token, where it came from, and explicitly denies the primary-branch reading.
13. **git** -- git subcommands. `git patch-id` is read-only (pg2-b1lir W5), and `git worktree list` is the one `worktree` verb whose `-C` directory only needs to be readable (every other `worktree` verb needs a writable one). `git tag` → Reject. On `git push`, Reject every spelling of a force-push (`-f`, `--force`, a clustered `-f…`, a `+`-prefixed refspec), of a remote-ref delete (`--delete`, `-d`, a `:ref` refspec), and `--mirror`; also Reject `--force-with-lease` when the refspec is CROSS-BRANCH. Same-branch `--force-with-lease` stays Approve (the post-rebase idiom). Reject a push whose DESTINATION is a NETWORK URL given in place of a remote name (`https://`, `http://`, `git://`, `ssh://`, any other `<scheme>://`, scp-like `user@host:path`, and the same URL via `--repo`), since that sends repository contents to an arbitrary host with no `git remote` change to show for it; a LOCAL destination (`/path`, `./path`, `../path`, `~/path`, `sub/dir`, `file://`) is deliberately NOT gated. `git reset --hard` Abstains in every spelling, so the verdict stays with Claude Code (operator ruling 2026-07-31, `pg2-4yy4r` item 4) -- but a reset run under a redirected `GIT_DIR` / `GIT_WORK_TREE` context still Asks, for every spelling including `--soft`, since the redirect test precedes the `--hard` test. `git clean` Abstains for EVERY spelling, with NO flag inspection (operator ruling 2026-07-30): bare, `-n` / `--dry-run`, `-f`, a clustered `-fdx`, `--force` and its abbreviations all get the SAME verdict, because a flag test is the bug surface here -- `-fdx` is one token, so an exact-token `-f` test would sort the most destructive spelling into a "no force" branch, and every long-flag spelling a matcher misses fails toward Approve. Abstain hands the verdict to Claude Code, so `git clean -fdx` prompts in `default` mode and is auto-approved in an auto-approving mode; that consequence was raised and accepted, and the provably-safe `-n` / `--dry-run` were deliberately NOT carved out to Approve. On `git branch` the verdict is by SAFETY rather than by flag (operator ruling 2026-07-31): Abstain on any spelling from which git's OWN guard has been removed -- the fused `-D` / `-M` / `-C`, and any explicit `-f` / `--force` (including a force CREATION, which silently MOVES an existing ref) -- in any cluster, abbreviation or flag position; Approve every spelling where that guard still stands, which is the read/list forms, plain creation, and `-d` / `-m` / `-c` alone, since git itself refuses the destructive case for each. A `--no-force` / `--no-delete` / `--no-move` / `--no-copy` NEGATION is not its positive form, and a token after `--` is a branch name. `git rebase --interactive` needs an automated `GIT_SEQUENCE_EDITOR`. "Every spelling" INCLUDES git's unique-prefix ABBREVIATIONS: git's parse-options accepts any unambiguous prefix of a long option, so `--har` IS `--hard` and `--interactiv` IS `--interactive`, and each gated long flag is matched by prefix rather than by exact token. `git config` options keep MEASURED abbreviation minimums instead, because a match there shifts the operand count its read/write discrimination rests on. Three independent config-injection routes are also screened, since git can be handed configuration outside a `git config` write: (1) a pre-subcommand `-c <key>=<value>` / `--config-env=...` argv injection (`hasGitConfigInjection`) is a NoOpinion FLOOR -- it demotes an Approve, or replaces a leaf this rule would otherwise not classify, but a decisive Ask/Reject from the subcommand's own verdict still wins; a small allowlist of harmless pairs is exempted, and `--config-env` is always caught unconditionally since its value comes from the environment rather than argv; (2) a `GIT_CONFIG`/`GIT_CONFIG_*` environment assignment visible to the leaf (`GIT_CONFIG_COUNT`/`_KEY_n`/`_VALUE_n`, `GIT_CONFIG_GLOBAL`/`_SYSTEM`/`_PARAMETERS`, etc. -- `hasGitConfigEnvInjection`) demotes an Approve the same way, matched key-blind on the variable name alone -- except the `COUNT`/`KEY_n`/`VALUE_n` triple, which clears when it resolves STATICALLY and every pair it spells out is already in route (1)'s own allowlist (`envConfigTripleCleared`, reusing `clearedConfigFlagPairs`); an unresolvable value, a `COUNT` that disagrees with the keys present, or a mixed set where only some pairs clear all fail closed, and every OTHER `GIT_CONFIG_*` form stays fully key-blind; and (3) a `git config` WRITE to a key in the `gatedConfigKeys` table gets a verdict from that key's MECHANISM class rather than a blanket rule: `configSink` (git later EXECUTES the value or a program it names, e.g. `core.hooksPath`, `core.pager`, `credential.helper`) and `configInterlock` (the value DISABLES a refusal git makes by default, e.g. `clean.requireForce`, `receive.denyCurrentBranch`) both Ask; `configRedirect` (the value REPOINTS a remote at another host, e.g. `remote.<name>.url`, `url.<base>.insteadOf`) Rejects outright, matching `git remote set-url`'s own refusal for the same reason. `git config` reads are unaffected by all three
14. **gh** -- GitHub CLI; `gh pr merge` (immediate) → Reject, `gh pr merge --auto` → Abstain. The PR landing flow is DRAFT FIRST and enforced mechanically rather than by a human seeing a prompt (operator ruling 2026-07-30, `pg2-4yy4r` item 2): `gh pr create --draft` → Approve (the blessed step -- it creates nothing mergeable), `gh pr create` without draft → **Reject** naming the two-step `gh pr create --draft` then `gh pr ready` remedy, `gh pr create --web` → Approve (the browser opens and a human picks draft-or-not, so the CLI creates nothing), `gh pr ready` → **Abstain** and `gh pr ready --undo` → Approve. NO SUBCOMMAND IN THIS RULE MODULE ASKS ANY MORE (operator ruling pg2-psiqh, 2026-08-24): every site that used to Ask -- `gh pr ready`, `gh issue create`, and the `gh api` mutation floor below -- now Abstains instead, an explicit, informed choice to accept auto-approval in an autonomous/headless session or a repo whose settings already allow the underlying Bash call, in exchange for no interactive prompt. Marking ready is still the SINGLE act that makes a PR mergeable (with non-draft creation rejected), and it was ungated entirely (`{}`) before pg2-25oru first gated it at Ask -- so create → `ready` → `gh pr merge --auto` can again run end to end with no person in it in exactly the sessions pg2-psiqh names, which is a known, accepted consequence and not a regression discovered later. Draftness is read in every spelling gh accepts and independently of flag position -- `--draft`, the short `-d`, a clustered `-dw`, `--draft=false`/`=0` (a NON-draft create), pflag's last-one-wins for a repeated flag, and the `new` alias of `create` -- with short clusters truncated at `gh pr create`'s value-taking letters so a `d` inside a VALUE (`-tdocs` sets title "docs") cannot manufacture a false Approve. FLAG ARITY is modeled, so a SEPARATED value -- one passed as its own argv token -- is consumed and never rescanned as a flag: `gh pr create --title -d --body y` and `gh pr create -t -d` title the PR `-d` and create a NON-draft, immediately mergeable PR, so both Reject, while `gh pr create --title x -d` and `gh pr create -t -d --draft` are genuine drafts and Approve. The same walk answers the sibling branches, where the hole was the same shape: `gh pr ready -R --undo` makes the PR READY (the `--undo` is the repo) and so Abstains rather than taking the `--undo` Approve, and `gh pr merge -b --auto` merges NOW (the `--auto` is the merge body) and so Rejects rather than taking the `--auto` Abstain. Each subcommand carries its OWN measured arity table, because the letters collide with opposite meanings (`-m`/`-r` are boolean `--merge`/`--rebase` on `merge` but value-taking `--milestone`/`--reviewer` on `create`); each table enumerates the NO-VALUE flags and treats every other flag as value-taking, so a gh that adds a flag fails toward the stricter verdict instead of rescanning its value. `gh issue create` is unaffected -- its Abstain reads no flag at all. `gh api` is classified by its EFFECTIVE HTTP METHOD, not by the subcommand: a read (GET/HEAD/OPTIONS) → Approve, a mutating method in any spelling (`-X`/`--method`, glued `-XPUT`, `--method=PUT`, and the POST gh defaults to when `-f`/`-F`/`--field`/`--raw-field`/`--input` is present) → Abstain, and a PUT to `/repos/{owner}/{repo}/pulls/{n}/merge` → Reject, mirroring the `gh pr merge` verdict it would otherwise bypass -- the merge Reject, and the draft-aware Approve/Reject split on a raw-API PR create, are Reject/Approve sites and pg2-psiqh leaves both untouched; only the generic mutation floor and the GraphQL-mutation/unreadable-document cases moved off Ask. EVERY verdict above is reached through the same command-path resolution, which skips the flags cobra itself skips when it looks for a command, so a GLOBAL FLAG WRITTEN BEFORE OR INSIDE THE PATH gets the same verdict as the plain spelling: `gh --repo o/r pr create`, `--repo=o/r`, `-R o/r`, glued `-Ro/r`, `gh pr -R o/r merge` (the flag inside the path) and `gh -X PUT api repos/o/r/pulls/5/merge` are all real, accepted gh spellings, and reading the path positionally resolved the resource to the flag instead -- so each of them matched no branch and Abstained via the rule's UNEXAMINED fall-through, bypassing every gh gate at once rather than one of them -- indistinguishable from today's deliberate mutation-floor Abstain by Decision alone now that both are the same value, but distinguished internally by Provenance (an unexamined fall-through is tagged `ProvenanceExhaustion`; a rule's own verdict is not), which is what the gh test suite's global-flag fixtures assert directly rather than trusting Decision equality
15. **gh-stack** -- hardcoded (not consumer-configured) per-subcommand allowlist for the `gh stack <verb> ...` GitHub CLI extension (bead `pg2-s4lzw`, follow-up to `pg2-z3u4f`'s conformance enumeration finding the plugin's ENTIRE prescribed command surface -- `view`/`up`/`down`/`top`/`bottom`/`trunk`/`checkout`/`init`/`add`/`push`/`submit`/`link`/`sync`/`rebase`/`merge`/`unstack` -- abstained through the whole rule chain, since `gh` itself only recognizes its own built-in resources, not this third-party extension). `view`/`up`/`down`/`top`/`bottom`/`trunk`/`init`/`unstack --local`/`add <branch>` bare (no `-A`/`-u`/`-m`) → Approve (read-only, navigation-only, or local-only, no PR/GitHub-API side effect); `checkout <branch-name>` → Approve (resolves against LOCALLY TRACKED stacks only, per the vendored SKILL.md), but `checkout <stack-number|pr-number|pr-url>` → Ask (a real network fetch); `unstack` / `unstack <number>` without `--local` → Ask (a real GitHub API write, though PRs/branches are never deleted); `push`/`submit --auto[--open]`/`link`/`sync` → Ask (each a real remote mutation, or -- for `link`/`submit` -- an open question the package doc records for a future revisit); `rebase` (every flag/form) → **Approve**, mirroring plain `git rebase`'s verdict in `internal/rules/git` rather than its own Ask bucket, since gh-stack's rebase has no interactive/`-i` mode at all; `merge` (every flag/form) → **Reject**, mirroring `gh pr merge`'s immediate-merge Reject exactly, with no deferred/queued spelling to carve out. `gh stack add -A`/`-u`/`-m <msg> <branch>` (bundling an uninspected commit) is deliberately left UNCLAIMED rather than claimed at any verdict -- CETA cannot see what is being committed, mirroring why a plain `git commit` is not blanket-approved -- and so is `gh stack modify` (the SKILL.md's own exit-code table states this skill never produces it)
16. **monorepo** -- config-driven monorepo command/script boundary (`monorepo` block: `approvedCommands` + `dangerousEnvByWrapper`); Abstains until configured
17. **nix** / **docker** -- nix and docker policies (mount-aware inner eval). docker `rm`, `rmi`, `stop` and `volume rm` (and the `container`/`image` spellings) are approved only against objects the session itself created, proven from the session transcript; the prune verbs are never approved (agent rule C-3)
18. **curl** -- config-driven curl approval (`curl` block: `allowedDomainSuffixes` read-only + per-domain `domainMethods`); base generic hosts (localhost/loopback, GitHub read hosts) approved read-only even with no config; `-G`/`--get` query-string requests to a loopback host are approved (see "Consumer configuration" below); only ever Approves or Abstains
19. **ssh** -- config-driven ssh/scp classification (`ssh` block: user allowlist / read-only commands / secret-path / password-auth); Abstains until configured
20. **vault** -- config-driven Vault read/write verb split (`vault` block: `readVerbs` → approve, `writeVerbs` → ask); Abstains until configured
21. **pn-workspace** -- hardcoded (not consumer-configured) allowlist for the routine, non-destructive `pn workspace` subcommand family, per operator ruling (Phillip, 2026-09-17, `pg2-4zyqf`/`pg2-vlpe1`): `pn workspace build|status|push|doctor|update` and `pn workspace workforest add|list` → Approve. `pn workspace workforest remove` and any direct write to `pn-workspace.toml` are explicitly excluded and keep their prior (non-relaxed) scrutiny -- the latter is not even a `pn` invocation, so this rule never reaches it at all. Any other/unlisted subcommand Abstains
22. **kill-probe** -- hardcoded allowlist for the `kill -0`/`kill -s 0`/`--signal 0`/`--signal=0` null-signal liveness probe (ADR 0074, `pg2-z3u4f` item 1): Approve, because signal 0 sends nothing -- it is an existence/permission check only, so the pid operand(s) are irrelevant to safety regardless of spelling. Any OTHER `kill` invocation (the default SIGTERM, a real numeric/named signal, `-l`/`-L` listing, or an unrecognized flag) is left unmatched -- `kill` is deliberately absent from `dangerous-commands`' denylist (see that rule's own scope note) and unclaimed by every other rule, so today it Abstains, unchanged by this rule
23. **bgkill** -- approves `bgkill NAME` (never a raw `kill <pid>`) only when bgrun's own job record proves the job was launched by THIS hook session (`session:` line of `NAME.meta` equals the hook's `session_id`), has no `NAME.exit`, and its recorded pid is still a live bgrun launcher with the recorded start time (ADR 0104, `pg2-1kygx`). One static name, no flags, no env prefix; everything else is left unmatched, unchanged. The job store is injected: offline replay passes none and the rule never approves
24. **pg-ccaudit** -- hardcoded (not consumer-configured) allowlist for the first-party pg-ccaudit CLI's command family (bead `pg2-xu4aq`, follow-up to `pg2-amzvw`'s plugin-conformance-check allowlisting it), classified per `packages/pg-ccaudit/cmd/pg-ccaudit/main.go`'s own usage text: `status`/`query`/`queries`/`schema`/`candidates`/`classify`/`report`/`evaluate`/`gold`/`cost`/`version`/`help` (its "read-only" band, and metadata commands) and a bare invocation → Approve; `ingest` (a real, potentially long-running write to the persistent index, which the tool-error-waste-review skill requires operator authorization before running) → Ask. Any other/unlisted subcommand Abstains
25. **safecmds** -- safe commands with path checks (runs AFTER curl/ssh/vault so a configured command-aware leaf is decided by its dedicated rule). A path argument that is DYNAMICALLY EXPANDED (`$VAR`, `${VAR}`, `$(…)`, backtick) is not statically determinable, so the command is NOT approved -- for READS (`cat`/`head`/`tail`/`less`/`more`/`wc`/`diff`/`sort`/`uniq`/`awk`/`jq`/`tq`/`xxd`/`strings`, plus `sed`/`yq`/`gofmt`/`grep`/`rg` reads, `jar tf|xf`, `bash -n`) exactly as for writes (`rm`/`cp`/`mv`/`mkdir`/`touch`/`chmod`/`tee`). Reads were previously exempt, and one variable hop therefore erased the credential deny-list entirely: `cat ~/.ssh/id_rsa` denied while `F=~/.ssh/id_rsa; cat $F` auto-approved. A credential read is an exfiltration primitive, so the read path warrants the refusal at least as much as the write path. Three exceptions, each deliberate: the **browsing** commands (`ls`/`find`/`du`/`stat`/`file`/`lsof`) expose names, sizes and timestamps but never file CONTENT, so a dynamic path there is not gated; the PROGRAM operand of `awk`/`sed`/`jq` is code whose literal `$` (an awk field reference, a sed end-of-line anchor, a jq `--arg` variable) is not a shell expansion, so it is judged only against the bare-expansion shapes (`awk $F` is still refused, `awk '{print $1}' f` is not); and the refusal is a NON-APPROVAL (the call returns to Claude Code's prompt), not a deny -- restoring a deny would require resolving the variable by intra-command dataflow. Host scalars and scratch writes (bead `pg2-b1lir` W4/W6, ruling `pg2-r9kv7`): `uuidgen` is unconditionally safe; `sysctl [-n] <name>...` (a bare MIB name, never a `name=value` write or `-w`/`-f`/`-a`) and `pmset -g [topic]` (a known report name) read; `mktemp` and `tar -x` write only inside a writable temp root (`hostprobes.go`: `tar` needs a readable archive, a destination under a temp root, and refuses `-P`, `--absolute-names`, program-running options and absolute or `..` member operands). `shift` (`pg2-xu4aq`) is unconditionally safe (`alwaysSafe`): it only mutates the invoking shell's own positional-parameter list, and its sole optional operand is a shift count, never a file/path -- same class as `break`/`continue`/`return`/`exit`
26. **kubectl** -- Kubernetes operations (`kubectl` block extensions)
27. **buildtools** -- gradle, pre-commit, bats, etc. (`buildtools` block extensions); a configured recipe runner is approved by default, see "Recipe runner default (buildtools)". The base (non-consumer-configured) tool set also includes a first-party plugin-prescribed entry added by `pg2-xu4aq`: `pg-go-mutate` (the mutation-testing driver `claude-marketplace/pg-go-mutate`'s go-test-gaps skill prescribes -- no more permissive than the already-approved bare `go`, since it only ever runs the target package's own existing test suite). Bead `pg2-pla9d.17` adds `pg-hooks` and its `pre-commit-fix` alias (the per-clone hook bundle CLI from `phillipg-nix-repo-base`: `status`/`list`/`explain` are read-only, `run` drives the bundle's own `prek` which is already approved, `fix` runs the repo's declared fixers over staged files and restages only what they changed -- no wider than the already-approved `prek` plus a formatter and `git add`)
28. **sqlite3** -- sqlite3 read/write/DDL classification

### Consumer configuration (`rules.json`)

Consumer-specific policy DATA lives in a single file at
`$XDG_CONFIG_HOME/claude-extended-tool-approver/rules.json` and is loaded once,
then dependency-injected into the generic rules (ADR 0033). The base binary
carries no consumer literals; every structured block is data-only, and an absent
or empty block leaves its rule at the safe base default (the command-aware
`ssh`/`vault`/`curl`/`monorepo` rules Abstain, deferring to Claude). Schema:

```jsonc
{
  // flat basename allow (config-rules rule). ABSOLUTE for its leaf: skips the
  // early security band, git-directory's hard deny included. See below + ADR 0040.
  "approvedCommands": ["..."],
  "blockedCommands": ["..."], // flat basename block (Reject)
  "kubectl": {/* aliases, plugin verbs, dev-workspace scope */},
  "buildtools": {
    "approvedTools": [],
    "approvedScripts": [],
    // project-root-relative directory prefixes under which EVERY script is
    // approved regardless of basename or trailing args — for a skill/tool
    // whose helper scripts have unbounded basenames but a fixed directory. A
    // leading/trailing "/" is trimmed and exactly one is re-added before
    // matching, so a prefix can never cross a directory-name boundary
    // (".../scripts" must not match a sibling ".../scripts-evil"). An absolute
    // path under the project root and the equivalent relative path match
    // identically (same normalization the monorepo rule uses). Empty by
    // default: this grants broad, path-shaped trust, so it is opt-in per
    // directory.
    "approvedScriptDirs": [".claude/skills/silver-bullet/scripts"],
    "verbScopedApprovals": [], // [{ "tool": "just", "verb": "lint-rules" }]
    // per-tool flags that CONSUME their value, so the verb-scope matcher does not
    // mistake the value for the verb (`just -f <justfile> <verb>`). `:<n>` declares
    // a multi-token flag (`--set:2`); the glued `-f=<v>` form supplies the first
    // value inline. An UNDECLARED value flag stays fail-safe: its value lands in
    // the verb slot and the command Abstains — so leave execution-altering flags
    // (`--shell`, `-c/--command`, `--dotenv-path`) out on purpose.
    "valueFlags": { "just": ["-f", "--justfile", "-d", "--working-directory"] },
    // per-tool flags KNOWN not to alter execution. The PRESENCE of a tool key —
    // even with an empty list — makes that tool STRICT: a dash token is skipped
    // only if it is a declared value flag or a declared allowed flag spelled BARE,
    // and anything else resolves NO verb, so the command Abstains. That is what
    // closes the glued form (`just --shell=/bin/x check`), a bare dangerous flag
    // (`--no-dotenv`), `--`, a clustered short group (`-nq`) and an attached short
    // value (`-E/tmp/x`) — none of which a deny list can cover. A tool with no key
    // here is unchanged. Fails CLOSED: an unlisted flag costs a prompt, never an
    // approval.
    "allowedFlags": { "just": ["--quiet", "--verbose", "--dry-run"] },
    // recipe runners: their human-only and secret-printing calls are rejected (the
    // recipe-human-only rule) and their other calls are approved by default (the
    // buildtools rule, "Recipe runner default"). An entry without tool, roots or
    // humanFlag is dropped. With an entry, the tool's verbScopedApprovals rows are
    // not consulted; its valueFlags and allowedFlags are the strict flag check.
    "recipeRunners": [
      {
        "tool": "just",
        "roots": ["~/workspace"],
        // the repository that holds the recipe file must have `exists` if it has `ifExists`
        "requires": [
          {
            "ifExists": "common/just",
            "exists": "scripts/check-human-only.sh",
          },
        ],
        "humanFlag": "--i-am-a-human",
        "excludedVerbs": ["dev-shell"],
        // recipes that pass their arguments to a program, and the argument forms that
        // print a secret. `when`: "always", "any-arg" (one more argument follows) or a
        // flag after the command (-x and --x are the same flag).
        "displayArgs": [
          {
            "verbs": ["terraform"],
            "forms": [
              { "command": ["output"], "when": "any-arg" },
              { "command": ["show"], "when": "-json" },
              { "command": ["state", "pull"], "when": "always" },
            ],
            "message": "this prints secret values; plain `just terraform output` masks them",
          },
        ],
        "allowedEnv": ["CLUSTER", "TMPDIR"],
      },
    ],
  },

  "ssh": {
    "allowedUsers": ["deploy"],
    "readonlyCommands": ["ls", "cat", "systemctl"],
    "readonlySubcommands": { "systemctl": ["status", "is-active"] },
    "secretPathPatterns": ["/etc/shadow", "id_rsa", ".env"],
    "passwordFlagPatterns": ["passwordauthentication=yes"],
  },
  "vault": {
    "readVerbs": ["read", "status", "kv get"],
    "writeVerbs": ["write", "delete", "kv put"],
  },
  "curl": {
    // domain WITHOUT leading dot => apex + subdomains; WITH leading dot => subdomains only.
    "allowedDomainSuffixes": ["nixos.org", ".internal.example"],
    // grant extra (possibly non-read-only) HTTP methods to specific domains.
    "domainMethods": [
      { "domainSuffix": ".internal.example", "methods": ["GET", "POST"] },
    ],
  },
  "monorepo": {
    "approvedCommands": ["tc", "uv"],
    "dangerousEnvByWrapper": { "tc": ["TC_DANGER"] },
  },
}
```

- **approvedCommands** / **blockedCommands**: the two TOP-LEVEL flat basename
  lists, decided by the `config-rules` rule at slot 1 of the chain. A
  `blockedCommands` basename → Reject; an `approvedCommands` basename → Approve.
  (Not to be confused with the `monorepo` block's own nested `approvedCommands`,
  described below.)

  **An `approvedCommands` entry is ABSOLUTE for its leaf: it approves the command,
  arguments included, and the early security band is not consulted for that leaf**
  (ADR 0040). Adding a tool to `approvedCommands` is therefore a security decision
  with a wider blast radius than the option name suggests — it exempts that command
  from secret-path detection and from
  `git-directory`'s hard deny, the latter of which is otherwise **not**
  user-overridable anywhere else in the chain. Nothing about the name hints that it
  disables a non-overridable deny, which is why it is called out here.

  **The bar for entry is "I trust this command with any argument it is handed."** A
  command that takes arbitrary paths, reads files it is pointed at, or forwards its
  operands to another program does not meet that bar and belongs outside the list.

  **Removal is the escalation path.** If an allowlisted command turns out to be a
  problem, pull it from `approvedCommands`; it then falls through to the normal
  chain and its arguments are screened again. No code change is needed to apply
  that mitigation.

  The exemption is per-LEAF, not total, so three backstops survive and must not
  regress: the engine's redirection check (`grawrap > /etc/hosts` → Reject), a
  sibling leaf judged on its own (`grawrap && sudo rm -rf /` → Reject), and
  `config-rules`' own withhold when the leaf carries inline env assignments
  (`FOO=bar grawrap build` → Abstain). See
  [ADR 0040](../../docs/adr/0040-ceta-approved-commands-are-absolute.md) for the
  decision and its full Consequences.

- **ssh**: password-auth patterns / `sshpass` → Reject; a login user outside
  `allowedUsers` → Reject; an interactive session, an unrecognized remote
  command, a redirect/`tee`, or a `secretPathPatterns` match → Ask; a remote
  command whose every segment is a `readonlyCommands` basename (honoring
  `readonlySubcommands`) on a non-secret path → Approve.
- **vault**: `readVerbs` → Approve, `writeVerbs` → Ask (single token or `"a b"`
  compound, compound matched first); anything else → Abstain.
- **curl**: a read-only method (GET/HEAD) to a base host or an
  `allowedDomainSuffixes` domain → Approve; a `domainMethods` domain whose list
  includes the request method → Approve; everything else → Abstain. `-G`/`--get`
  (bead `pg2-b1lir` W1, operator ruling `pg2-r9kv7`, 2026-10-27) turns
  `-d`/`--data*`/`--data-urlencode` into query parameters of a GET, so
  `curl -sG --data-urlencode 'query=up' http://127.0.0.1:9090/api/v1/query` →
  Approve; this get mode approves ONLY a loopback or `.localhost` host, never `-X`
  non-GET, `-T`, `-F`, `--json`, `-K`, a data operand that names a local file
  (`@file`), `-L`, a proxy, `--unix-socket`, `--resolve`/`--connect-to` or a
  write-capable option, and an unknown option fails closed (`parseInvocation` in
  `internal/rules/curl/getmode.go`). It only adds approvals: whatever it does not
  approve is judged by the unchanged scan. Rule-wide, `-K`/`--config` and `-o`/`-O`
  outside the path evaluator's write roots are refused (`/dev/null` and `-` pass).
- **monorepo**: a `monorepo.approvedCommands` basename — this block's own nested
  key, distinct from the top-level list above — after normalizing the executable
  relative to the project root → Approve, unless it carries an inline
  assignment of one of its `dangerousEnvByWrapper` vars (→ Abstain).

Background-shell tracking: on **PostToolUse** of a `run_in_background` Bash call, the resulting shell id is recorded (SQLite `background_shells` table, `internal/asklog`) so the **killshell** rule can verify ownership.

## Testing

```bash
go test ./...                     # unit tests — what a package BUILD runs
go test -tags integration ./...   # the above PLUS the binary-exec integration suite
```

### Two suites, and why the split exists

The tests in `cmd/claude-extended-tool-approver` that **exec the compiled binary** —
every `runHook` / `runCLI` caller, and everything that drives a real ask log through it —
live in `*_integration_test.go` files behind the `integration` build tag, so a default
`go test ./...` never sees them. This mirrors the repo's existing tag idiom
(`pa-monitor`'s `hostile`, `pb`'s `contract` / `smoke`), sanctioned by ADR 0021.

The split is not cosmetic. `mkGoApp` scopes gomod2nix's check hook to `subPackages`, so
the **only** tests a package or `nixosConfiguration` build runs are this one package's —
not the ~1,020 `internal/*` unit tests. Before the tag, that meant ~46 binary-exec tests
were on the deploy path. On 2026-08-16 they took **559.33s with zero failures** and the
51st was still running when Go's 10m alarm fired, taking the whole monorepod build down
with it. The wall clock was `(fsync count) x (an unbounded host property)`, so no
`-timeout` can be chosen that a slower disk cannot blow through — the fix is to take them
off the build path, not to budget for them.

Where each kind belongs:

| Adding a test that…                          | Goes in                            | Runs during a build? |
| -------------------------------------------- | ---------------------------------- | -------------------- |
| calls production functions in-process        | `cmd_evaluate_test.go` (untagged)  | yes                  |
| execs the binary, or calls `asklog.NewStore` | a `*_integration_test.go` (tagged) | **no**               |

CI still runs the tagged suite, as the `claude-extended-tool-approver-integration-tests`
flake check (`mkGoTest` with `testFlags = ["-tags" "integration"]`). That check is reached
by `nix flake check` and never by a package build, so a degraded disk can slow CI but can
no longer block an activation.

Because no default check or commit-time hook runs the tagged suite, the
`ceta-agreement-test` pre-commit hook (in `flake.nix`; also run by `pg-hooks run pre-land`)
runs just `TestAgreement` (`go test -tags integration -run '^TestAgreement$'
./internal/effectpolicy/`) whenever a diff touches `internal/effectpolicy/` or
`internal/cmddesc/` (including `testdata/agreement.txt`), so those changes cannot land
with the agreement harness red (pg2-u57g1). The `ceta-depguard` pre-commit hook (also run
by `pg-hooks run pre-land`) runs golangci-lint with only the depguard import-boundary rules
of the root `.golangci.yml` whenever a diff touches the spike packages or `internal/hooktypes/`.

### Why it is I/O-bound

The suite is **I/O-bound, not CPU-bound**, because most of it exercises the SQLite ask
log. Every test builds a throwaway database under `t.TempDir()`, and creating one costs
roughly 11 `fsync` calls — 17 before `migrate` was made atomic — (the `journal_mode=WAL`
conversion, the schema-migration commit, and the close checkpoint).

`fsync` latency is a property of the **host filesystem** and varies by orders of
magnitude — measured on the Linux dev host for this repo, ~50ms per `fsync` on the ext4
root that backs `/tmp` versus ~0.8us on tmpfs, a ~60,000x spread. On the slow end that
is enough to dominate wall-clock time entirely.

Two consequences worth knowing before you tune a timeout:

- `internal/asklog` sets `PRAGMA synchronous=OFF` for its own tests via `TestMain`
  (see `synchronousPragma` in `internal/asklog/store.go`). Durability is meaningless for
  a database deleted at test exit, and without this the 73-test package took **2m10s of
  wall clock for 0.9s of CPU** on a slow-`fsync` host; with it, **1.2s**. Production is
  unaffected and still runs at SQLite's default `synchronous=FULL`.
- `cmd/claude-extended-tool-approver`'s **integration** tests exec the **real binary** as
  a subprocess, so they deliberately run production code with full durability and cannot
  use the pragma seam. Its `TestMain` sets the pragma for the in-process helpers only;
  the exec'd binary keeps shipped durability, because no env var or flag may change how
  the real binary behaves (`16e1fd4d`, `pg2-iay90`).
- `TestMain` also points `TMPDIR` at `/dev/shm` when one is present and writable, so the
  scratch tree — both the in-process stores and the child's `XDG_DATA_HOME`, since
  `t.TempDir()` and `os.MkdirTemp("")` both resolve through it — lands in RAM. That makes
  the residual flushes cheap **without changing a single shipped semantic**. It is a
  preference, never a requirement: absent on macOS, and nix build sandboxes mount their
  own (`sandbox-dev-shm-size`, 50% of RAM by default). When it is missing the suite is
  merely slower, never broken.

If this suite ever looks like it is hanging, check wall-clock against CPU time first. A
`go test` timeout panic whose stack sits inside `modernc.org/sqlite`'s pager open is the
signature of slow `fsync`, **not** a deadlock — the timeout simply lands on whichever
test happened to be running. The give-away is the shape of the run: pure-CPU tests still
report `0.00s` while anything touching disk reports tens of seconds.

## Dependencies

Go deps are not vendored. The Nix build uses the **gomod2nix** engine: `default.nix` passes
`gomod2nixToml = ./gomod2nix.toml`, and that file is committed beside `go.mod`. There is **no
`vendorHash`** for this package — do not reintroduce one. After changing Go dependencies (adding or
removing an import, `go get`, `go get -u`), regenerate it:

```bash
go mod tidy && nix run github:nix-community/gomod2nix -- generate   # then COMMIT gomod2nix.toml
```

`./update-deps.sh` is the wrapper for the same thing (it delegates to
`../update-gomod2nix-deps.sh`), and the workspace-level `../../update-locks.sh` refreshes
everything at once. Authority: `phillipg-nix-repo-base` ADR 0008 and this repo's `CLAUDE.md`
under "Versioning of Custom Packages". A missing regeneration fails the Nix build, which
`nix flake check` catches.

## Command structure: the `cmdparse` parser seam

`internal/cmdparse` is migrating from several independent text passes to ONE real shell parser
(`mvdan.cc/sh/v3`) behind a single lowering seam, per
[ADR 0039](../../docs/adr/0039-ceta-shell-parser-front-end.md).

- `internal/cmdparse/shellparse.go` is the **seam** — the only file in this module allowed to import
  `mvdan.cc/sh/v3`, enforced by `TestSeamIsTheOnlyParserImporter`.
- It currently runs in **SHADOW**: the outgoing front end (`StripCommentsPreservingHeredocs` then
  `Parse`) is still authoritative for every verdict, and disagreements are logged to stderr. Set
  `CETA_SHADOW_PARSER=0` to skip the second parse.
- `internal/cmdparse/LOWERING.md` records the per-construct coverage, the corpus population later
  migration steps must cite, and the latency-gate result.

## Known-variable path resolution (effect engine)

The effect engine replaces a variable reference in a command's arguments and redirect targets with its
value only when the variable is KNOWN, under the operator's rulings of 2026-11-26: only known
variables are substituted; command substitution is never evaluated; a path that stays undetermined
abstains (a write or delete through it is never approved and never rejected for being undetermined).

- A variable is known when it is bound by a plain literal assignment earlier on the command's spine
  (`cmdparse.StraightLineVars`, the same rule the `bash -c` program resolver uses), or when it is in the
  vetted environment snapshot. The snapshot comes from `claudecodeadapter.RequestConfig.EnvSnapshot`
  (nil means the process environment, read once at that boundary; the engine itself never reads it).
- The default allowlist is `HOME`, `TMPDIR`, `CLAUDE_CODE_TMPDIR` and `XDG_*_HOME`
  (`knownenv.DefaultNames`; `PWD` is excluded because a `cd` changes it). `RequestConfig.KnownEnvNames`
  REPLACES the default when non-nil (an empty list turns substitution off); append to
  `knownenv.DefaultNames` to extend it.
- A snapshot value must be non-empty, absolute and free of whitespace, glob, expansion characters and
  `..` components (`knownenv.SafeValue`), so an unset or empty variable can never collapse `$DIR/x`
  into `/x`. A word that resolves to an option-shaped value stays undetermined.
- Golden corpus rows get a hermetic snapshot from the row's `rules_config.env_snapshot` (absent means
  empty) and may override the names with `rules_config.known_env_names`.
- An operand that `xargs` or `find -exec` fills in at runtime (`<stdin-item>`, the `{}` token) is never
  known: its placeholder text is not a file name, so a read, write or option slot it lands in abstains.
  A refusal the literal part of the word earns (`xargs -I{} cat "$HOME/.ssh/{}"`) still rejects.

## Monitor

`Monitor` runs `command` in the same shell as Bash, so the effect engine judges that text exactly like a
Bash call (`internal/claudecodeadapter/monitor.go`). A `ws` source is a request to its host, judged by
the vetted-host list. An input with neither source, both, or a field the adapter does not know never
approves.

The rule-chain engine judges `command` the same way, as the same text in Bash (`Engine.evaluateMonitor`,
`hookio.HookInput.MonitorAsBash`). It has no host list for a `ws` source, so any input that is not exactly
one readable command ends at the NoOpinion floor, and a Reject or Ask the command earns still wins.

## Agent-control files (effect engine)

`internal/pathspec/claudeconfig.go` rejects writes to `.claude/settings.json`,
`.claude/settings.local.json`, `.claude/hooks/**`, `.mcp.json` and `.ceta/**`, and abstains on
`CLAUDE.md`, `CLAUDE.local.md` and `.claude/{agents,commands,skills,rules}/**`. The protection is by path:

- under a git working tree root and under `$HOME`, always;
- under a directory that does not exist, as if it were a root, because the command may create it
  (`git worktree add X && ... > X/.claude/settings.json`) or a removed worktree may be named;
- under an existing plain directory outside any git tree and temp root, as if it were a root;
- under an existing directory nested in a git tree or a temp root (a test fixture), the reject set
  abstains and the abstain set is judged as an ordinary file.
