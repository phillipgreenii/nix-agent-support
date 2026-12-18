# pb — phillip-beads: `pn:applied` gates + drain-loop helpers

`pb` writes and resolves **`pn:applied` gates**: beads (issues) that MUST NOT become
workable until the change they depend on has been _applied_ by a `pn workspace apply`.
It is the Phase-2 producer/consumer of the `pn:applied` contract (design spec:
`docs/superpowers/specs/2026-06-25-pn-applied-gates-design.md`; contract: ADR
`docs/adr/0018-pb-tool-and-pn-applied-contract.md`). It also carries `pb drain`, a small
family of helpers for the `/drain-beads` work loop — starting with `drain isolate`,
which sets up a bead's isolated worktree.

`/drain-beads` is the interactive selection loop only: it claims a bead, then delegates the
per-bead protocol (container probe, understand, isolate, delegate, validate, land, finish,
STUCK routing) to the shared `pb:drain-one` skill
(`claude-marketplace/pb/skills/drain-one/SKILL.md`). A pg-router drain worker applies the same
skill to the bead the router chose, without calling `/drain-beads`. See ADR
`docs/adr/0089-drain-roles-apply-the-shared-pb-drain-one-skill.md`.

A gate is keyed to a change's **`git patch-id`** (not its commit SHA) so it survives the
local rebases this workflow performs — the SHA changes on rebase, the diff (and thus the
patch-id) does not.

## Architecture

A standalone Go [cobra](https://github.com/spf13/cobra) binary that shells out to three
tools on `PATH`:

- **`bd`** (beads) — gate create/list/resolve, metadata, labels. Wrapped onto `PATH`.
- **`git`** — `patch-id`, `log -p`, `merge-base`. Wrapped onto `PATH`.
- **`pn`** — `pn workspace info --json` (the consumed applied-state API). **NOT wrapped**;
  `pn` is an _ambient_ runtime `PATH` dependency (the apply post-hook env and dev shells
  already provide it). agent-support is standalone and cannot reference repo-base's `pn`.

All external execution is behind a `run.Runner` interface, so the logic is unit-tested
with a `FakeRunner` (no real binaries). Real-binary behaviour is pinned by build-tagged
contract tests (`//go:build contract`).

## `pb gate create`

Attaches one or more `pn:applied` gate(s) blocking an existing bead until a change is
applied.

```
pb gate create --blocks <beadid> --repo <repo> [--commit <commit-ish>] [--commits <range>] [--reason <r>] [--json]
```

- `--commit` defaults to `HEAD`. `--commits <range>` creates **one gate per commit** in the
  range (all block the same bead; the bead surfaces only once **all** gates resolve, since
  beads AND their blockers).
- The gate's `await_id` is `<wsid>:<repo>:<patch-id>` and its
  `metadata.applied_baseline` is the repo's `applied_ref` at create time (may be empty).
- The gate is **co-located in the bead's own beads DB** (a cross-DB `blocks` edge does not
  hold a bead out of `bd ready`).
- `pb gate create` does **NOT** create or un-defer the bead. The fleet-race-safe lifecycle
  is the caller's (taught by the Phase-3 plugin):

```mermaid
sequenceDiagram
    participant Caller
    participant bd
    participant pb
    Caller->>bd: bd create "verify ..." --defer 2126-01-01
    Note over bd: bead hidden from `bd ready` -- verify by READINESS, since `status` stays `open`
    Caller->>pb: pb gate create --blocks <bead> --repo <r>
    pb->>bd: bd gate create (pn:applied) + set baseline
    Caller->>bd: bd update <bead> --defer ""  (un-defer)
    Note over bd: still blocked — the gate holds it
```

## `pb gate check`

Run **inside a `pn` workspace** (e.g. as the apply post-hook). Discovers every distinct
beads DB reachable from the workspace, lists open `pn:applied` gates, and resolves each
one for which BOTH of the following hold (ADR 0046).

```
pb gate check [--dry-run] [--strict] [--last-n N] [--stale-handler convert-to-human|close] [--stale-after 3d] [--json]
```

- **Discovery + dedupe:** walks up each repo (and the root) for `.beads`, bounded at the
  workspace root, and dedupes by Dolt identity (`host:port|database|project_id`).
- **Condition 1 — an apply happened:** the gated patch-id appears in the scan range.
  When a gate's `applied_baseline` is an ancestor of the repo's `applied_ref`, scans
  `baseline..applied_ref`; otherwise scans the last `--last-n` commits (default 100).
  A re-gate can be created when the gated commit is already inside the baseline, so when
  the range misses and `applied_ref` has moved past the baseline, the last `--last-n`
  commits of the baseline are scanned too (condition 2 still applies). While `applied_ref`
  still equals the baseline, no apply has run since the gate was created and it stays blocked.
  A gate with no usable baseline (empty, because the repo had no `applied_ref` when the gate
  was created, or not an ancestor of `applied_ref`) has only the last-N window, which is
  anchored to the tip and so loses a gated commit once later commits bury it. When that
  window misses, the scan is widened to everything committed since 30 days before the
  gate's `created_at` (`gateLookback`), and condition 2 still applies. A commit older than
  that still needs `--last-n` (bead `tc-6fw03`).
- **Condition 2 — that apply's lock contained the commit:** for a repo the apply resolved
  **through the terminal's `flake.lock`**, the gated commit must be an ancestor of
  `locked_rev` — the rev that lock pinned **at that apply**, published by
  `pn workspace info` (`phillipg-nix-repo-base` ADR 0025). Condition 1 alone only proves an
  apply ran over a checkout holding the change; a commit never pushed and relocked is not
  in such a build. So such a gate needs **push + relock + apply**, and until then it is
  reported in `blocked` with the remedy.

  It is **SKIPPED** for a repo the apply **OVERRODE** (`overridden` true, requires
  `applied_state_schema >= 3`): `pn workspace apply` passes
  `--override-input <alias> git+file://<clone>` for every terminal lock edge whose clone is
  present, so nix built that repo from the LOCAL CLONE at eval-time HEAD and never consulted
  the lock — condition 1 is the whole truth for it. Also skipped for the terminal repo
  (built from its local directory, so no `locked_rev`) and for a record written by a `pn`
  predating `locked_revs` (`applied_state_schema < 2`). A record from a `pn` that predates
  the override set (`applied_state_schema == 2`) is read as NOT overridden, so condition 2
  is **enforced** — fail-closed, and the `blocked` reason says so. See ADR 0046's amendment
  "condition 2 is CONDITIONAL on whether the apply OVERRODE the repo".

- **Dirty repos:** scanned leniently by default (committed history only); `--strict` skips
  them.
- **`--dry-run`** mutates nothing (reports `would_resolve` / would-be stale actions).
- **Stale handling:** gates older than `--stale-after` (default `3d`; units `ms`..`d`,
  rejects `<1ms`) that still cannot be resolved get the `--stale-handler` action:
  `convert-to-human` (adds the `human` label → surfaces in `bd human list`; a stale gate is a
  verification bead, which is planned operator work, so `human` ONLY and never `attention`) or `close`
  (resolves the gate, unblocking the bead).
- **`blocked` vs `skipped`:** `blocked` gates were DETERMINED to be correctly still
  closed (condition 2 said no) and do NOT affect the exit code — otherwise the apply
  post-hook would exit non-zero, and `pn` warn, on every normal pending gate. `skipped`
  gates are UNDETERMINABLE (unknown repo, scan failure, dirty under `--strict`, an apply
  that recorded no locked rev for an input it consumes).
- **Best-effort:** undeterminable gates are skipped and reported; the command exits
  with the shared `Degraded` code `5` if anything was skipped.

## `pb gate attach-verified-child`

Runs the whole deferred-first post-deploy gate sequence for a landed implementation
bead in one call, rather than leaving the caller to script the `bd create --defer` /
`pb gate create` / `bd update --defer ""` steps (and their ordering) by hand: creates
the verification child bead **deferred**, proves it is absent from `bd ready`, attaches
one `pn:applied` gate per `--gate <repo-key>=<sha>`, un-defers the child, re-proves
absence (now held by the gates, not the defer), and comments the child's id back onto
`--impl`. The ordering is load-bearing — the child is never simultaneously workable
and ungated, closing the fleet-claim race where a peer agent claims the child and
"verifies" code that was never applied.

```
pb gate attach-verified-child --impl <beadid> --title <t> --gate <repo>=<sha> [--gate <repo>=<sha> ...] --actor <a> [--reason <r>] [--body-file <f>] [--acceptance <text>] [--json]
```

- `--impl`, `--title`, `--gate` (repeatable — one per changed repo) and `--actor` are
  required. `--reason` defaults to `post-deploy verify for <impl>`.
- `--title` MUST be at most 500 characters (bd's cap, counted in runes). A longer title is
  rejected with exit `1` before any `pn`/`bd` call, so nothing is created; keep the title a
  short summary and put the long check list in `--body-file`. A `bd` failure always carries
  bd's own message (bd reports `--json` errors on stdout).
- The child is created **complete**, so a drain worker can claim it the moment its gates
  resolve with no hand edit. It is still born deferred and held out of `bd ready` by the
  gates exactly as before; only what `bd create` is given changed:
  - **Labels** — the implementation bead's labels, which carry its repo label and project label
    (the shared tracker has no other repo signal), minus its workflow-state labels, plus
    `has-acceptance-criteria`. pb keeps no registry of repo or project labels, so it copies by
    exclusion: `human`, `human-focus-required`, `needs-split-review`, `escalated`,
    `refactor-campaign`, `worker-ready`, `mine`, `worktree-review`, `auto-session-wrapped`,
    `docket`, `phase` and `phase-trigger` are never copied (a copied `human` or `escalated`
    would park the child out of the drain queue for good). The list is
    `gate.WorkflowStateLabels`, and `--help` prints it from there.
  - **Description** — the content of `--body-file` (the concrete post-apply checks); without
    it, derived from the implementation bead's id and title and the gated commits. An
    unreadable or empty `--body-file` is rejected with exit `1` before anything is created.
  - **Acceptance criteria** — `--acceptance`; without it, derived from `--title`.
  - The implementation bead is read before the child exists, so an unreadable one is an exit `1`
    with nothing created.
- Human output: `child=<id> gates=<n>`. `--json` emits the `AttachResult` envelope
  (`child`, `gates`, `comment_failed`) instead. Either form is printed only once the child
  exists, so exit `5` and `21` still report the child and the gates created so far; a failure
  before the child exists (exit `1`) prints **nothing** on stdout and the reason on stderr,
  never a `{"child":""}` object that looks like a success shape.

| Exit | Meaning                                                                                                                               |
| ---- | ------------------------------------------------------------------------------------------------------------------------------------- |
| `0`  | Fully gated: child created, gated, un-deferred, and proven absent from `bd ready`.                                                    |
| `1`  | Generic failure (e.g. `pn`/`bd` unreachable, a bad `--title` or `--body-file`) — nothing to clean up.                                 |
| `2`  | Usage: a missing required flag or a malformed `--gate`. Nothing was created.                                                          |
| `5`  | Gating incomplete (`Degraded`); the child was **left deferred** — safe, no peer can claim it. Route the impl bead to STUCK and retry. |
| `21` | The child could **not be proven un-workable** — do **NOT** close the impl bead until this is resolved by hand.                        |

```bash
pb gate attach-verified-child \
  --impl pg2-huyhg \
  --title "verify tldr wsplan renders after apply (pg2-huyhg): run tldr wsplan, compare against a known-good sibling page" \
  --gate phillipg-nix-repo-base=9167a60 \
  --body-file /tmp/pg2-huyhg-checks.md \
  --acceptance "- tldr wsplan renders the page, compared with a known-good sibling page" \
  --actor "$CLAUDE_SESSION_ID-drain"
```

## `pb drain isolate`

Idempotent isolation for one bead in the `/drain-beads` work loop: creates or reuses
`.worktrees/<bead>` on branch `drain/<bead>` (branching off the repo's primary branch when
neither the worktree nor the branch already exists). It then reports the clone's hook-bundle
state (`pg-hooks status --porcelain`) and writes **no file** into the worktree: git runs the
bundle's hooks from the shared common dir. It reads the `hooks=` key first (`n/a` means pg-hooks does not apply to the clone) and
falls back to the state name for an older `pg-hooks`. An absent `pg-hooks` or an unrecognized
state reports `missing`. Safe to re-run: an existing worktree or parked branch is reused rather than
recreated.

```
pb drain isolate --bead <id> --repo <abs-path> [--json] [--git-timeout <duration>]
```

- `--bead` and `--repo` are required. `--repo` MUST be an absolute path to the canonical
  clone — orchestrators are expected to pass an observed absolute root, not a relative path
  or (despite the name overlap) `pb gate create --repo`'s workspace repo _key_; an `IsAbs`
  check rejects a key passed by mistake.
- `--bead` is validated against `^[A-Za-z0-9._-]+$` (letters, digits, dot, dash, underscore)
  since the id lands in both a filesystem path and a branch ref; bare `.`/`..` are also
  rejected. Dots are otherwise legal — live ids such as `pg2-4dz88.2.3` exist.
- Human output is one line:
  `worktree=<abs> branch=drain/<id> reused=<none|worktree|branch> precommit=<bundle|stale|missing|broken|n/a>`
  (the PRECOMMIT vocabulary of `integrate-branch-support --facts`; nothing is written to the
  worktree).
  `--json` emits the same fields as a JSON object instead.
- Bounded git (`pg2-luvwe`): a wedged `fsmonitor` IPC (leaked `git fsmonitor--daemon` processes,
  `fseventsd` at high CPU) once hung `git worktree add` for 72 minutes with no output. So every
  git call isolate makes (1) runs with `core.fsmonitor` forced **off for that call only** — the
  per-call environment `GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=core.fsmonitor GIT_CONFIG_VALUE_0=false`
  (an inherited `GIT_CONFIG_COUNT` is extended, not clobbered); no git config is changed, fsmonitor
  stays on in the repos — and (2) is killed, **whole process group**, if it exceeds `--git-timeout`
  (default `5m0s`). On expiry isolate removes **only** the worktree (and the `drain/<bead>` branch,
  only when this same call created it with `-b`) that the timed-out call left half-created, leaves any
  pre-existing isolation (other beads' worktrees, a parked branch) alone, prints an error naming
  fsmonitor/fseventsd contention, and exits `1`. Exit codes and the output line are unchanged.
- Read-only canonical-clone diagnosis: when the canonical clone's `.git/config` carries a stray
  `core.worktree` (or `git rev-parse --show-toplevel` disagrees with `--repo`), isolate still
  succeeds (exit `0`) but prints `pb: warning: core.worktree set in canonical config ...` to
  stderr and adds a `warning` field to `--json`. Without it, git's lie (phantom untracked files in
  the canonical clone) only surfaces later as a phantom dirty tree halting the land at FF-0a
  (`pg2-4c4nv`). `pb` never clears the key (R-3); the operator unsets it.

| Exit | Meaning                                                                                                                                                               |
| ---- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `0`  | Isolated (worktree created, or an existing worktree/branch reused).                                                                                                   |
| `1`  | Generic failure (git unreachable, a git call timed out after `--git-timeout`, etc).                                                                                   |
| `2`  | Usage: a bad flag value (`--repo` not absolute, `--bead` not an id, `--git-timeout` not positive).                                                                    |
| `11` | Conflicting isolation state (`Conflict`) — the worktree path holds another branch, or `drain/<bead>` is checked out elsewhere. Never forced; route the bead to STUCK. |

```bash
pb drain isolate --bead pg2-1qcro.7 --repo "$PN_WORKSPACE_ROOT/nix-repo-base"
```

## `pb drain reclaim`

The clean-up step for a bead a drain session ends **without landing** (a `pb:drain-stuck` park,
defer, dependency wiring, or a release). It is a Guard-clause wrapper around `wtdone`: it removes
the bead's isolation worktree only when the worktree holds nothing, and says so on the bead
(operator ruling, 2026-10-22: an idle worktree is waste, the branch MAY remain, and the bead gets a
note that a clean-up pass ran).

```
pb drain reclaim --bead <id> --repo <abs-path> --actor <actor> [--branch <work-branch>] [--json] [--git-timeout <duration>]
```

```mermaid
flowchart TD
    A["worktree with the work branch checked out?"] -->|no| N["outcome=none: nothing to do, no note"]
    A -->|yes| B["git status --porcelain empty?"]
    B -->|no| D["outcome=kept-dirty: untouched, no note"]
    B -->|yes| C["rev-list --count primary..branch is 0?"]
    C -->|no| K["outcome=kept-commits: untouched, no note"]
    C -->|yes| W["wtdone branch --cc repo (never forced)"]
    W -->|refused or failed| F["exit 1: worktree left in place, no note"]
    W -->|removed| M["bd comment bead note --actor actor"]
    M --> R["outcome=removed"]
```

- `--bead`, `--repo` (absolute, the canonical clone) and `--actor` are required; `--branch`
  defaults to `drain/<bead>`. The worktree is found by asking `git worktree list` which one has the
  branch checked out, so a caller with its own layout works too. The canonical clone itself is
  refused.
- Both legs are read at the instant of the call and a failed read is an error, never a guess:
  drain runs unattended and cannot inherit an earlier proof. A WIP commit made by
  `pb:drain-stuck` step 1 therefore keeps the worktree (`kept-commits`).
- `wtdone` deletes the zero-commit branch with a plain `git branch -d` (lossless); a later
  `pb drain isolate --bead <id>` recreates it off the primary branch. `wtdone` refuses a worktree
  a live shell or editor is anchored in; that refusal is exit `1`, never forced, and the caller
  carries on with the park.
- Output: `outcome=<removed|none|kept-dirty|kept-commits> worktree=<abs> branch=<b> [reason=...]`;
  `--json` adds the `note` text for `removed`.

| Exit | Meaning                                                                                                   |
| ---- | --------------------------------------------------------------------------------------------------------- |
| `0`  | Handled: removed, or deliberately left alone (see `outcome`).                                             |
| `1`  | Failure (unreadable state, `wtdone` refused). The worktree is left in place and the bead gets NO note.    |
| `2`  | Usage: a bad flag value (`--repo`, `--bead`, `--actor`, `--git-timeout`). Nothing was touched.            |
| `20` | The worktree WAS removed but `bd comment` failed; the error carries the note text for the caller to post. |

```bash
pb drain reclaim --bead pg2-1qcro.7 --repo "$PN_WORKSPACE_ROOT/nix-repo-base" --actor "$CLAUDE_SESSION_ID-drain"
```

### `pb drain reclaim --reason` and `--comment-only`

```
pb drain reclaim ... [--reason <halt|pinned|max-reached|persistent-bd|off-primary>] [--comment-only] [--dir <path>]
```

- `--reason` takes a closed vocabulary (the sentence is composed in Go, so the value is a plain token
  a tool approver accepts). It writes ONE bead comment on every outcome: `released by <actor>:
<reason>; branch <b> holds <n> commits ahead of <primary>; tree <clean|dirty>; worktree
<path|none>`. On `removed` the reason is prepended to the clean-up note, never a second comment.
- `--comment-only` (requires `--reason`) never removes, releases or expires anything. It only
  writes that comment and reports `outcome=commented`, for halt and pinned-release sites that want
  the worktree kept.
- The output line gains `tree=<clean|dirty|none> commits=<n|unknown>`. Every `bd` call carries
  `-C <--dir>`, which defaults to `--repo`.
- A pg-gwm-managed worktree is never removed by pb: a clean zero-commit one is given back with
  `pg-gwm release`; a dirty one, or one with commits, keeps its place and its lease is ended with
  `pg-gwm expire` so the reaper preserves unsaved work.

## `pb drain start`

The drain startup in one call.

```
pb drain start --scratchpad <abs-dir> [--detail <token>] [--prime] [--dir <path>] [--json]
```

1. `--scratchpad` MUST be an absolute path that carries the session id as a whole component, shaped
   like `$CLAUDE_CODE_TMPDIR/claude-<uid>/<project>/<session-id>/drain`. A missing directory is
   created (`mkdir -p`, mode 0700) once the id is present, so no separate `mkdir` is needed; an
   existing path MUST be a real directory (not a symlink). Otherwise exit `2`.
2. The actor is derived as `pb actor --role drain` does: the session id from `$CLAUDE_SESSION_ID`
   (else `$CLAUDE_CODE_SESSION_ID`), else the UUID in the scratchpad path, plus `-drain`. It is
   re-derived every time, so it survives compaction.
3. Best effort: `session-mode start drain-beads --force [--detail <token>]`. `mode=skipped`
   (session-mode absent) and `mode=failed` never fail the verb. `--detail` is one plain token
   (letters, digits and `. , : = + -`, at most 24).
4. With `--prime`, `bd prime` runs and its output is printed after the first line.
5. The actor's `in_progress` beads are listed. An epic that has an in-progress descendant of this
   actor is a container and is never implemented: it is released (`--if-assignee` guarded) and
   reported as `released_epic=<id>`.

First line: `actor=<id> source=<env|scratchpad> mode=<set|skipped|failed> resume=<id|none>
[released_epic=<E>]`, then (after a blank line) one `resume-bead <id> <type> P<n> <title>` line per
remaining bead.

| Exit | Meaning                                           |
| ---- | ------------------------------------------------- |
| `0`  | Started (including `mode=failed`).                |
| `1`  | Other failure.                                    |
| `2`  | Usage: a bad scratchpad or `--detail`.            |
| `3`  | `bd` unavailable (the resume query failed twice). |

## `pb drain show`

Read-only. Prints the same understand projection `claim-next` prints, for a bead this session already
holds (a resume), so no separate `bd show` is needed.

```
pb drain show --bead <id> [--actor <actor>] [--probe] [--design] [--dir <path>] [--json]
```

`--actor` defaults to `$BEADS_ACTOR`. `--probe` runs the container probe (note check, then the
children check for a non-epic). `--design` also prints the design field.

First line: `outcome=<claimed|container-hit|not-mine> id=<id> type=<t> priority=<n> status=<s>
assignee=<a> [check=note|children|never-decomposed] [next=drill-down] curated=<yes|no>`.
`curated` reads `metadata.pd_curated_rev`. An epic is never plainly `claimed`: one with children
prints `next=drill-down` and a `child <id> <status> P<n>` line each; one without children prints
`check=never-decomposed` and no `next=` (implement it directly).

With `--probe`, a line with `outcome=claimed` ends in `fold=<n>`: the number of responses that wait to
be folded into the bead (see "The `fold=` pair" below), or `fold=unknown` when a `bd` call behind the
count failed. The verb's own outcome and exit code are unchanged by that failure. Other outcomes and a
run without `--probe` carry no `fold=` pair.

| Exit | Meaning                                                               |
| ---- | --------------------------------------------------------------------- |
| `0`  | `claimed` or `container-hit`.                                         |
| `2`  | Usage.                                                                |
| `3`  | `bd` unavailable.                                                     |
| `4`  | Bead not found.                                                       |
| `11` | `not-mine`: status is not `in_progress` or assignee is not `--actor`. |

## `pb claims reclaim-dormant`

Releases the `in_progress` claims of loop sessions that are gone. Only an assignee shaped
`<session-uuid>-drain` or `<session-uuid>-unblock` (what `pb actor` prints) is considered; a
person, a pg-router pool actor such as `pgii-pool__drain-pg2`, and `-unstick` or `-handoff`
actors are never touched.

```
pb claims reclaim-dormant --actor <actor> [--dir <abs-path>] [--threshold 6h] [--dry-run] [--json]
                          [--sessions-dir <path>] [--projects-dir <path>]
```

Per claim: a `~/.claude/sessions/*.json` record whose `sessionId` is the uuid and whose `pid` runs
with a start time equal to the record's `procStart` means LIVE and the claim is skipped (a reused
pid counts as dead). With no live process, a transcript `~/.claude/projects/*/<uuid>.jsonl`
modified within `--threshold` (default 6h) means FRESH and the claim is skipped. Otherwise one
`bd comment` ("session <uuid> has no live process; transcript idle since <t>; dormant, may resume")
and ONE `bd update --status open --assignee ""` guarded by `--if-assignee`; labels, priority,
worktree and branch are untouched. A missing transcript counts as idle.

Output: one `<outcome> bead=<id> session=<uuid> assignee=<actor>` line per considered claim
(`released`, `would-release`, `skipped-live`, `skipped-fresh`, `skipped-changed`) and a final
`summary` line. Exit `0` ok, `1` bd or IO failure, `2` usage.

## `pb drain renew`

Renews the bead's pg-gwm lease at a step boundary (`pg-gwm renew --name drain/<bead>`). Safe to
call unconditionally; on the legacy (non-pg-gwm) path it is a no-op.

```
pb drain renew --bead <id> --repo <abs-path> [--isolation <pg-gwm|legacy>] [--json]
```

`--isolation` is the `isolation=` value `pb drain isolate` printed. First line:
`outcome=<renewed|none|lease-lost|busy|unavailable> lease=<name> isolation=<pg-gwm|legacy> [ttl=<v>]
[next=<isolate|retry>]`.

| Condition                              | Result                                                                                                                                                                           | Exit      |
| -------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | --------- |
| renewed                                | `outcome=renewed`                                                                                                                                                                | `0`       |
| pg-gwm `not-found` or `lease-released` | `outcome=none isolation=legacy`                                                                                                                                                  | `0`       |
| lease lost                             | `outcome=lease-lost next=isolate`                                                                                                                                                | `25`      |
| busy                                   | `outcome=busy next=retry`                                                                                                                                                        | `9`       |
| broken                                 | the message                                                                                                                                                                      | `1`       |
| pg-gwm not on `PATH`                   | `outcome=none isolation=legacy` when `--isolation` is absent or `legacy`; `outcome=unavailable` with `--isolation pg-gwm`, because a lease exists and the renewal did not happen | `0` / `3` |

## `pb drain container-hit`

The whole container-guard response for a claimed container bead: a budgeted release, then a
demotion. Run it when `claim-next` or `show --probe` reported `outcome=container-hit`.

```
pb drain container-hit --bead <id> [--actor <actor>] --scratchpad <abs-dir> [--dir <path>] [--json]
```

Consecutive hits are counted per actor in `<scratchpad>/container-hits.<actor>.json` (the
scratchpad is validated as in `pb drain start`; `claim-next --scratchpad` clears the actor's file on
any other outcome).

| Hit       | Action                                                                                                                                  | Output                                                         |
| --------- | --------------------------------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------- |
| 1 to 3    | Release the claim in one `bd update` (`--if-assignee` guarded).                                                                         | `outcome=reclaim reason=budget`                                |
| 4         | Demote the container below its live (non-closed) children, never raising its priority, and release it in the same update; then comment. | `outcome=reclaim reason=demoted`                               |
| otherwise | Claim HELD; evidence lines follow.                                                                                                      | `outcome=stuck reason=post-demotion` or `no-demotion-possible` |

A failed comment adds `comment=failed` and blocks nothing. An `--if-assignee` mismatch re-reads the
bead: unassigned and open reads `outcome=reclaim reason=already-released` (a crashed earlier run);
anything else is `outcome=not-mine`. First line: `outcome=<reclaim|stuck|not-mine> id=<id>
hits=<k> reason=<r> priority=<P> child_priority=<n|none> claim=<released|held> [comment=failed]`.

| Exit | Meaning                                     |
| ---- | ------------------------------------------- |
| `0`  | `reclaim`.                                  |
| `2`  | Usage (including a bad scratchpad).         |
| `3`  | `bd` unavailable.                           |
| `4`  | Bead not found.                             |
| `11` | `not-mine`.                                 |
| `26` | `stuck`: route to STUCK, the claim is HELD. |

## `pb drain verify-landed`

Read-only check that a landing happened, in place of the hand-run `git merge-base` and
`gh pr view` commands.

```
pb drain verify-landed --repo <abs-path> --sha <sha> [--json]
pb drain verify-landed --pr <n> --slug <owner/repo> [--repo <abs-path>] [--branch <work-branch>] [--json]
```

SHA mode resolves the primary branch as `pb drain isolate` does (config key
`pgii-integrate-branch.primaryBranch`, then `origin/HEAD`, then `main`) and proves the commit is an
ancestor of it. It proves ANCESTRY only: a stale SHA that is already on the primary branch verifies,
and the verb does not prove the SHA carries this bead's change. PR mode verifies only an OPEN draft
PR; with `--repo` and `--branch` it also reports the local branch head as `branch_head=`.

First line: `verified=landed sha=<full> primary=<b>`, `verified=pr number=<n> state=OPEN draft=true
head=<sha>` or `verified=no reason=<not-ancestor|unknown-sha|pr-not-open|pr-not-draft>
[next=convert-to-draft]`.

| Exit | Meaning                                                   |
| ---- | --------------------------------------------------------- |
| `0`  | Verified.                                                 |
| `2`  | Usage.                                                    |
| `3`  | `git` or `gh` unavailable.                                |
| `27` | Not verified.                                             |
| `28` | The PR is open but not a draft (`next=convert-to-draft`). |

## `pb drain brief`

Prints the pointer brief of one drain dispatch: the text the orchestrator hands the implementer or
lander subagent.

```
pb drain brief --role <implementer|lander> --bead <id> --repo <abs> --worktree <abs> [--branch <b>]
  [--doc <abs>]... [--precommit <bundle|stale|missing|broken|n/a>] [--leased] [--set]
  [--note-file <abs>] [--triager-answer] [--release-policy <release|park>]
  [--push-authority <none|branch|draft-pr>] [--json]
```

The brief names the bead, repo root, worktree (or set root with `--set`), the hook state when the
commit gate is not in force, the docs and, for the implementer, how to build ONE check from a
single-repo worktree. Free text enters only through `--note-file` (a flag value cannot carry a
sentence through the approver). The last line is the fixed standing-constraints sentence on one
physical line, naming the installed agent definition with `$HOME` expanded here; its version token is
the Go constant `BriefVersion`, which `tests/pb-drain-brief-diet.bats` compares with the agent files
and the two reference documents.

A definition that lacks the current version line is skew: `skew=yes` goes to STDERR, the brief is
still printed (the sentence heals the skew) and the exit is `0`. `--json` prints `{brief, agent_file,
version, skew}`. The verb is read-only and deterministic.

| Exit | Meaning                                        |
| ---- | ---------------------------------------------- |
| `0`  | Brief printed (skew or not).                   |
| `2`  | Usage (including an unreadable `--note-file`). |
| `4`  | The agent definition is not installed.         |

## `pb drain stamp-check`

Read-only: is a `plan-decompose` packet's curation stamp current against its docket?

```
pb drain stamp-check --bead <id> [--dir <path>] [--json]
```

Reads `metadata.pd_curated_rev` (a number or a string of digits; a float, an object or a
non-numeric string is `malformed`; null or absent means not curated), then the parent's `pd_rev`,
and compares them as numbers (10 is newer than 9). `pd_stale` on the packet also refuses.

First line: `curated=no`, `curated=yes stamp=current pd_curated_rev=<n> pd_rev=<R> docket=<id>` or
`curated=yes stamp=refused reason=<mismatch|stale|malformed|no-docket> pd_curated_rev=<n|?>
pd_rev=<R|?> docket=<id|?> pd_stale=<set|unset>`.

| Exit | Meaning                  |
| ---- | ------------------------ |
| `0`  | Not curated, or current. |
| `2`  | Usage.                   |
| `3`  | `bd` unavailable.        |
| `4`  | Bead not found.          |
| `29` | Stamp refused.           |

## `pb drain stamp-refuse`

Parks a packet whose stamp check refused.

```
pb drain stamp-refuse --bead <id> --repo <abs-canonical-clone> [--actor <actor>] [--branch <b>]
  [--docket-comment <auto|skip>] [--dir <path>] [--json]
```

The ownership guard comes first: a bead assigned to anyone but `--actor` (or nobody) exits `11` and
nothing is written. Then, in order: the worktree is reclaimed as `pb drain reclaim` does (a failure
never blocks the park); ONE `bd update` sets `--status deferred` (never `open`; no label, no
dependency) with the assignee cleared, guarded by `--if-assignee`, and `pd_stale=<docket pd_rev>`
only when unset; the docket gets the comment `stamp check refused <id> (pd_curated_rev=<n>,
pd_rev=<R>): reconcile owed (...)`, deduplicated on its full text (a new `pd_rev` posts again). No
docket: `pd_stale` and the comment are skipped, the bead is still deferred and released, and the
exit is `30`. Re-running is safe.

First line: `outcome=deferred reclaim=<removed|none|kept-dirty|kept-commits|commented|failed>
pd_stale=<set|kept|skipped> docket_comment=<posted|already|skipped|failed|no-docket> released=<yes|no>`.

| Exit | Meaning                                                                               |
| ---- | ------------------------------------------------------------------------------------- |
| `0`  | Deferred, released and recorded.                                                      |
| `1`  | The defer failed (`released=no`).                                                     |
| `2`  | Usage.                                                                                |
| `3`  | `bd` unavailable.                                                                     |
| `4`  | Bead not found.                                                                       |
| `11` | Not mine.                                                                             |
| `30` | Deferred and released, but the docket comment or `pd_stale` is missing, or no docket. |

## `pb drain land-status`

Reports whether `pg-git-lander` holds a stopped land for the work branch.

```
pb drain land-status --bead <id> --repo <abs-canonical-clone> [--branch <b>] [--json]
```

Runs `pg-git-lander status <branch> --json --repo <repo>` (the branch is positional there; the
default is `drain/<bead>`). The `next[]` entries of a stopped land are printed as given, one `next:
<entry>` line each: the verb never composes continue or abort commands, the tool names its own. A
lock held by a running land is information (`busy=yes`), never a stopped land.

First line: `stopped=none busy=<yes|no>`, or `stopped=yes op=<id> operation=<land|rebase>
branch=<b> stage=<s> reason="..."` followed by the `next:` lines.

| Exit | Meaning                      |
| ---- | ---------------------------- |
| `0`  | No stopped land.             |
| `2`  | Usage.                       |
| `3`  | `pg-git-lander` unavailable. |
| `31` | A stopped land exists.       |

## `pb drain claim-next`

Selects, claims and probes the next ready bead, then prints the compact understand projection.

```
pb drain claim-next --actor <actor> [--descendant-of <epic>] [--label <l>]... [--priority <0-4>] [--parent <id>] [--type <t>] [--scratchpad <abs-dir>] [--ready-arg <flag>]... [--skip <id>]... [--retries <n>] [--dir <path>] [--json]
```

First line `outcome=<claimed|container-hit|empty|claimed-unprobed>`; on `claimed` the projection follows. On
`container-hit` the claim is still held and the caller owns the release (use `pb drain container-hit`).
New in this change:

- `--descendant-of <epic>` claims a descendant of an epic `--actor` holds, probes it, then releases
  the epic (`--if-assignee` guarded). Outcomes: `claimed` or `container-hit` with `id=<d> epic=<E>
epic_released=yes`; `outcome=none epic=<E> epic_released=yes` when no candidate remains (do not
  re-claim the epic this pass); `outcome=never-decomposed id=<E>` when the epic has no children
  (still held; implement it directly); `outcome=not-mine` (exit `11`) when the epic is not held by
  `--actor`; `outcome=error epic_released=no id=<E>` before an exit-1 failure. It cannot be combined
  with `--parent`.
- Typed narrowing filters: `--label` (repeatable, AND), `--priority` (0 to 4), `--parent` and
  `--type`. `--type epic` is a usage error, because epics are always excluded.
- `--scratchpad` names the session's own directory; the actor's container-hit state there is
  cleared on any outcome other than `container-hit`.

### The `fold=` pair

The `outcome=claimed` line of `claim-next` (after `attempts=<n>`) and of `show --probe` ends in
`fold=<n>`, or `fold=unknown` when a `bd` call behind the count failed (the outcome and exit code stay
as they were). A response waits to be folded when its request is a `blocks` blocker of the bead, has type
`support-request`, is closed, has a resolution other than `withdrawn` (an absent resolution counts, read
as `answered`) and is not in the bead's `folded_requests` (read as a JSON array or as a string that
holds one). The count costs one `bd dep list <id> --type blocks --json` (with `-C <dir>` when `--dir` is
given) and, only when a closed support-request is among the blockers, one `bd show <ids> --json`. Both
`bd --json` envelopes are accepted. The rule and its case table
(`internal/drain/testdata/fold-cases.json`) are a byte-identical copy of the support-request helper's;
`checks.<system>.test-fold-cases-mirror` fails when the two differ.

## `next=` hints on `isolate` and `release` refusals

A refused `pb drain isolate` or `pb drain release` prints one line to stdout BEFORE exiting
non-zero: `outcome=refused reason=<r> next=<n>` (one JSON object with the same fields under
`--json`). Exit codes are unchanged. Success output never carries it.

| Cause                                   | `reason`      | `next`         |
| --------------------------------------- | ------------- | -------------- |
| conflicting isolation state             | `conflict`    | `stuck`        |
| pg-gwm has no free slot                 | `max-reached` | `release-open` |
| lease lost, not recoverable             | `lease-lost`  | `reisolate`    |
| git call timed out                      | `git-timeout` | `retry`        |
| release of a worktree with unsaved work | `dirty`       | `save-work`    |
| anything else                           | `other`       | `none`         |

## `pb drain release`

Gives the bead's pg-gwm lease back after a landing, in place of `wtdone`.

```
pb drain release --bead <id> --repo <abs-path> --landed <ff-merge|pull-request> [--json]
```

Runs `pg-gwm release --name drain/<bead>` and KEEPS the branch. No lease for the bead is not an
error: `outcome=none isolation=legacy` (the caller uses its legacy cleanup). A worktree holding
unsaved work is refused (exit `1`, `reason=dirty next=save-work`): save it, or run
`pb drain reclaim`, which expires the lease. Success output: `outcome=<o> branch=<b>
isolation=<i>`.

## `pb actor`

Prints the actor id a session passes as `--actor` on every `bd` claim, unclaim, comment, gate and
close: the session identifier plus a role suffix. It replaces the per-command prose that each of
`/drain-beads`, `/unblock-human-beads`, `/unstick-beads` and `pb:drain-one` used to carry, and the
improvised `uuidgen` shell that prose produced. Run it once per session and keep the printed value.

```
pb actor --role <drain|unblock|unstick|handoff> [--scratchpad <path>]
```

The session identifier, first match wins:

1. `$CLAUDE_SESSION_ID`, else `$CLAUDE_CODE_SESSION_ID` (the name the Claude Code Bash tool exports).
   An id with anything outside letters, digits, `.`, `-`, `_` is an error.
2. The UUID among the components of `--scratchpad` (the last one when several; lowercased). The path
   is only parsed, never read, and MUST be the session's OWN private path (never a shared one). A path
   with no UUID falls through.
3. A fresh random UUID (version 4). It cannot be persisted, so the caller MUST remember the printed
   id for the whole session; a note on stderr says so.

Then `-<role>` is appended. The suffix is load-bearing: `drain`, `unblock`, `unstick` and `handoff` give four
different actors for one session, so `/drain-beads`' resume query (`bd list --status in_progress
--assignee ID`, no label filter) never recovers another command's claims, and a dispatched subagent
never derives its orchestrator's actor id (operator ruling `pg2-mcp1j`). An unknown or missing
`--role` exits non-zero and names the valid roles. Output: the id and a newline on stdout.

```bash
pb actor --role drain --scratchpad "<this session's scratchpad dir>"
```

## `pb unstick`

The deterministic stages of the `/pb:unstick-beads` sweep (inventory, triage, clustering,
finished-epic candidates, follow-up batches, marker authoring, the closing report). Per-bead judgement (undefer,
de-label, fix dependencies, close as stale) stays with the `pb:unstick-batch-worker`
subagents; the services pause/resume and the "needs you" prose stay with the orchestrator.
The same inputs plus the same `--now` always produce byte-identical files.

Note: `prepare` and `report` call `bd ready`, which mutates (it un-defers beads whose
`defer_until` elapsed). Triage ignores ready rows whose export status is not open or
in_progress, so such a bead lands in REVIEW rather than LIVE.

A bead held by the escalation-triager or a person (any label of the escalated and human sets of
`docs/guides/bead-label-vocabulary.md`: `escalated`, `attention`, `human-focus`,
`human-focus-required`, `human`) is never DRAINABLE and never joins LIVE, as a target or as an
ancestor, because a drain session will not claim it until the triager or the operator acts. The
claim-query label list is `unstick.ExcludedLabelsCSV`, drift-tested against `drain-beads.md`.

```bash
pb unstick prepare [--root R] [--workdir W] [--full] [--label L] [--id-prefix P] [--json]
pb unstick batch   --workdir W --name FOLLOWUPS --ids a,b,c
pb unstick marker  --outcome O --reason R --recheck-when X      # prints one marker line
pb unstick marker  --check [--export FILE]                      # lines on stdin
pb unstick report  --workdir W [--root R] [--json]
pb unstick withdraw-orphans --workdir W --actor ID [--root R]
```

`--root` defaults to `$PN_WORKSPACE_ROOT`, else the nearest `pn-workspace.toml`. A hidden
`--now <RFC3339>` pins the clock for tests and goldens.

### Support-requests

A `support-request` bead that is still open is a deliberate blocker: someone is meant to answer it.

- **Live classification.** A target whose open blockers include a support-request joins LIVE with
  the reason word `support-request` (`triage-live-reasons.txt`, `TriageResult.LiveReasons`),
  whatever label the request carries (none, `escalated`, `human`). The request needs no liveness of
  its own; every other open blocker must still be live. A bead blocked only by a closed request is
  unaffected. The LIVE + MARKER + REVIEW partition check still holds.
- **orphan-requests section.** Each open support-request that blocks no open bead is listed, one id
  per line, in `triage-orphan-requests.txt`, in `prepare.json` and in the `report` (human section
  `orphan-requests`, JSON key `orphan_requests`; both omitted when empty). It is computed from the
  export rows and the dependency graph, not from the ready list.
- **`pb unstick withdraw-orphans`** reads that section from `prepare.json` in `--workdir` (it does
  not compute the orphans again), resolves the tracker root as `prepare` does, and runs
  `support-request withdraw --request <id> --responder agent --bd-dir <root> --actor <ID>` once per
  id. The first stdout line is `outcome=withdrawn count=<n> refused=<csv> failed=<csv>`; a helper
  refusal (`reason=blocks-open-bead`, a stale export) is listed under `refused` and the request is
  left, any other failure under `failed`. When `support-request` is not on `PATH` nothing runs and
  the line is `outcome=skipped reason=no-helper`. Exit 0 unless a call failed (3).

### Sweep flow

```mermaid
sequenceDiagram
    participant O as Orchestrator (/pb:unstick-beads)
    participant P as pb unstick
    participant B as bd
    participant W as Batch workers (one per batch)
    O->>P: preflight: pb unstick --help
    O->>P: prepare
    P->>B: export -o export.jsonl, then ready -n 0 --json
    P->>P: gate check (in-process, dry-run), triage, cluster, pack
    P-->>O: counts, partition line, batches, claim candidates
    O->>W: dispatch one worker per batches/B<NN>
    loop each bead in the batch
        W->>P: marker --outcome ... --reason ... --recheck-when ...
        W->>B: update --append-notes (marker), plus any metadata fix or close
    end
    W-->>O: results/B<NN>.md
    O->>P: report
    P->>B: export -o export.post.jsonl, then ready -n 0 --json
    P-->>O: before/after arithmetic, attribution, markers, OPERATOR/FOLLOWUP lines
```

```mermaid
flowchart TD
    T[Targets: open or blocked beads not in bd ready, plus status deferred] --> A{Assigned?}
    A -- yes --> C[claim candidate: listed, never swept]
    A -- no --> L{LIVE fixpoint}
    L -- "chain reaches a drainable or fresh in_progress bead" --> LIVE[LIVE: skipped]
    L -- no --> M{Marker skip}
    M -- "valid recent marker, nothing changed, recheck not due" --> MS[MARKER: skipped]
    M -- otherwise --> R[REVIEW]
    R --> K[cluster by links, pack 10-15 per batch]
    K --> BT[batches/B01 ... facts/B01.json]
    RE[bd ready: open unassigned epic, at least one child, every child closed] --> EC{Marker skip}
    EC -- "valid marker" --> ECS[counted, not batched]
    EC -- otherwise --> EB[pack 3-5 per batch, unclustered]
    EB --> ET[batches/E01 ... facts/E01.json]
```

`in_progress` beads are never targets; they appear only as claim candidates (and seed LIVE
when updated within 24 hours of `--now`).

### Finished-epic candidates

An epic that is open with every child closed is ready, so it is never a target, and
`/pb:drain-beads` never claims epics, so it would stay open forever. `prepare` therefore lists
**finished-epic candidates** next to (never inside) the targets. "Every child closed" is a
candidate signal only: the epic's scope may be larger than what was ever decomposed, so the
worker decides whether to close it.

A candidate is a row of `bd ready` that is all of:

- `issue_type` epic and not a template (`is_template` exists only on ready rows);
- status open (export row) with an empty assignee and no `focus-item` label (a `human` label
  does NOT disqualify);
- at least one child by a `parent-child` edge (a `blocks` edge is not a child; an epic with
  zero children is an undecomposed container and is not a candidate);
- every child closed (a child absent from the export counts as not closed; a child with two
  parents counts for both).

It is computed from the export rows plus the ready list, with no extra `bd` calls. A parent
whose child epic is still open is not a candidate this sweep; it becomes one next sweep.
`--label` and `--id-prefix` narrow candidates as they narrow targets. A candidate whose newest
valid sweep marker is still good (recheck-when not due, no child or parent changed after it) is
**marker-skipped**: counted, not batched; `--full` ignores markers. Epics are never claimed, never
deferred and never `blocked-by` a child: an epic is only open or closed.

Dispatched candidates are packed, unclustered, into `E01`, `E02`, ... batches of 3-5 epics (each
needs live probes; fewer than 3 in total is one batch). E batches are written and
coverage-checked separately from the REVIEW batches (REVIEW coverage stays strict), appear in the
same `batches` list of the summary (each with `kind` `review` or `epic`), and share the
orchestrator's worker pool with the `B<NN>` batches. The facts of every bead (so each epic's
children) carry `close_reason` for the worker to read. The targets partition line
(`targets N = live a + marker b + review c`) is unchanged.

A worker records an epic outcome with `pb unstick marker`: `unchanged` or `needs-children` write a
marker; closing the epic writes none (the close reason is the record) and is listed as
`closed <epic-id>: <reason>` in `results/E<NN>.md` so the report can attribute it.

### Exit codes

| Code | Meaning                                                                          |
| ---- | -------------------------------------------------------------------------------- |
| `0`  | Success.                                                                         |
| `1`  | IO or internal error (including a broken triage partition or batch coverage).    |
| `2`  | Usage: a bad flag, flag value or flag combination (`Usage`).                     |
| `3`  | A `bd` call failed (`prepare` export or ready, `report` export) (`Unavailable`). |
| `22` | `marker --check`: at least one marker does not conform.                          |

### Work directory

`prepare` allocates a fresh `/tmp/bead-unstick-<YYYY-MM-DD>[-N]` with an exclusive `mkdir`
loop (never reused), or creates the absolute `--workdir` you name (it MUST NOT exist).

```text
export.jsonl          bd export taken before bd ready (bd ready un-defers elapsed deferred beads)
export.post.jsonl     written by report
ready.json            bd ready -n 0 --json, the {data, schema_version} envelope (a bare array is tolerated)
prepare.json          pre-sweep snapshot read back by report
triage-targets.txt    triage-live.txt   triage-marker.txt   triage-review.txt
triage-inprog.txt     triage-assigned_open.txt              triage-drain.txt
triage-epic-candidates.txt   every finished-epic candidate (marker-skipped ones included)
triage-live-reasons.txt      "<id> support-request" for each LIVE target that rests on a support-request blocker
triage-orphan-requests.txt   the orphan-requests section: open support-requests that block no open bead
batches/B<NN>         one bead id per line (REVIEW beads, clustered)
batches/E<NN>         one epic id per line (finished-epic candidates, 3-5 each, unclustered)
facts/B<NN>.json      per-bead facts for the worker (projection; no raw dependencies);
facts/E<NN>.json      children carry status, closed_at and close_reason
results/              workers write B<NN>.md / E<NN>.md here
probes/gate-check.json
work/                 scratch for the orchestrator and workers
progress.txt          line 1 is the sweep start (UTC)
followups.txt         OPERATOR: / FOLLOWUP: lines
```

`prepare.json` holds `start`, `now`, `counts` (open, blocked, deferred, in_progress, ready,
targets, live_skip, marker_skip, review, drainable, focus_excluded, research_hold, epic_candidates,
epic_marker_skip), the sorted `review` ids, `ready_ids`, `pre` (id to status for every non-closed
bead), `closed` (ids closed before the sweep), and `epic_candidates` / `epic_marker_skip` (all
finished-epic candidates, and the marker-skipped subset). The two epic keys are optional: a
`prepare.json` written before they existed still loads, as no candidates. `prepare.json` also
carries `orphan_requests` (optional, same rule), the ids `pb unstick withdraw-orphans` acts on.
`prepare` asserts that LIVE + MARKER + REVIEW partition the targets
(`targets N = live a + marker b + review c`), that every REVIEW id is in exactly one
B batch, and that every dispatched epic candidate is in exactly one E batch of at most 5; a
violation is an internal error (exit 1).

### Sweep marker grammar

A worker records every decision on the bead (notes or a comment) so the next sweep can skip
a bead whose reason is still valid. The grammar lives once, in `internal/unstick/marker.go`:

```text
[unstick YYYY-MM-DDTHH:MM:SSZ] <outcome>: <reason>; recheck-when: <recheck>
```

- `outcome` matches `[a-z][a-z-]*` (`unchanged` and `released` are reserved meanings).
- `reason` is plain text: no control characters (newline included), backtick, `$`, quotes
  or the substring `; recheck-when:`.
- `recheck` is `YYYY-MM-DD`, `<bead-id> closes` or `on-change`.
- The timestamp is UTC with a `Z` suffix. A date-only or non-`Z` timestamp is MALFORMED and
  counts as no marker; `prepare` reports those beads and `marker --check --export FILE` lists
  them. When several markers exist the newest by parsed time wins.

Prefer `pb unstick marker ...` over hand-built strings; its output always round-trips
through the parser.

### `results/*.md`

Workers return one line per bead in free text; only this grammar is machine-read by
`report` (a leading `- ` or `* ` bullet is allowed, anything else is ignored):

```text
closed <bead-id>: <reason>
```

`<bead-id>` is letters and digits joined by `-` or `.` (so `tc-mol-4prt` and `tc-o14i5.3.7`
work). Prose such as `closed tc-1 because it was stale` does not match.

### Attribution (a heuristic)

`bd` records no closer and no actor on a state change, so `report` cannot know who changed a
bead. A bead is attributed to the sweep iff it is in a dispatched batch AND either it carries
a non-`unchanged` marker with a timestamp at or after the sweep start, OR it is closed now,
was non-closed before, and appears as closed in `results/*.md`. Every other change in the
window is attributed to peers (concurrent drain sessions, humans). Limits:

- A peer that closes a batched bead the worker also marks or lists is counted as the sweep.
- A worker that closes a bead but omits the `closed <id>: ...` line is counted as a peer.
- Marker-only outcomes change no status, so they appear under "markers added by outcome" but
  not in the "changed in window" arithmetic.
- Beads that were never in a batch (LIVE, MARKER-skipped) are always peers.
- `report` accounts for the finished-epic candidates on one line,
  `epic candidates N = closed a + unchanged b + needs-children c + marker-skipped d` (plus
  `+ unresolved e` when a dispatched candidate was neither closed nor marked), from the ids in
  `prepare.json`; `--json` carries the same figures under `epics`. The newest marker added in the
  window decides `unchanged` versus `needs-children`; an epic closed by a peer still counts as
  closed, with its attribution shown.

### Preflight

`pb` is `phillipgreenii.programs.pb.enable` (default false) while the plugin is enabled by
default, so the command may be missing or too old. The orchestrator runs `pb unstick --help`
first and, on failure, stops with: `pb too old or not installed; run pn workspace apply`.

### Contract test

`go test -tags contract -run TestContract_UnstickSweep ./cmd/pb/` seeds a synthetic workspace
in a throwaway embedded Dolt database (real `bd`, real `pb` binary, never a server or the
real tracker), pins the real `bd export` and `bd ready --json` row shapes, and runs prepare,
marker, close and report end to end (including a finished epic: candidate, E batch, close
and the epic report line). `TestUnstickRealShapeSample` asserts the same shape
facts over a committed sample, so decoder drift is caught without `bd`.

## `pb convert-stops`

The deterministic stages of the one-time `/pb:convert-stops` command, which converts existing
work beads that carry the old-style `human` or `escalated` stop label into support-requests. Per-bead
judgement (leave, fold in, convert, cannot tell) stays with the `pb:convert-batch-worker`
subagents; the command makes its own work directory and runs both verbs.

```bash
pb convert-stops prepare --workdir W [--dir TRACKER-ROOT] [--batch-size N]
pb convert-stops report  --workdir W
```

- `prepare` runs `bd [-C <dir>] export -o <workdir>/export.jsonl` (with `--dir` given,
  `BEADS_DIR` is removed from bd's environment, so an inherited value cannot pick another
  tracker), then writes `<workdir>/batches/B<NN>.json`, one file per batch (default size 10), and
  `prepare.json`. A candidate is a bead whose status is not closed, whose type is not
  `support-request` and that carries `human` or `escalated`; each is listed with its type,
  labels and whether a blocker with `filed_by=conversion` already exists. `--workdir` MUST be an
  existing directory. First line: `outcome=prepared batches=<n> beads=<n>`.
- `report` reads `prepare.json` and `<workdir>/results/<bead-id>.json` (written by the workers: bead,
  outcome, reason and, for `convert`, the requests filed or proposed). First line:
  `outcome=reported leave=<n> fold-in=<n> convert=<n> cannot-tell=<n>`; then a blank line and one
  entry per bead. A result file that cannot be read, or names an unknown outcome, counts as
  `cannot-tell`; prepared beads with no result file are listed under `no result`.
- Exit codes: 0 ok; 1 IO or internal error; 2 usage error; 3 a bd call failed.

## Versioning

Per-source content digest (agent-support "Versioning"): `mkGoApp` stamps `main.Version`.
Refresh third-party deps with `go mod tidy && nix run github:nix-community/gomod2nix -- generate`.

## Tests

```bash
cd packages/pb
go test ./...                       # unit tests (FakeRunner; real-git tests need git on PATH)
go test -tags contract -p 1 ./...   # contract tests (real bd/git/pn; skip when absent)
go test -tags integration ./internal/gate/   # real-bd fleet-race and attach-verified-child cases (isolated temp bd; skip when bd/git absent)
```

The contract suite has its own opt-in gate, outside `checks` and in no hook or land gate:
`nix build --no-link .#integration-checks.pb-contract-tests` runs it with real `bd`, `git`,
`wtdone`, `pg-gwm` and `pg-git-lander` on `PATH` and `PB_REQUIRE_REAL_TOOLS=1`, which turns a
missing tool into a failure instead of a skip (the unit gate `pb-go-tests` sets it too).
