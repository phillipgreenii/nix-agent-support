# Support-Request Beads Implementation Plan

> **For agentic workers:** this plan is decomposed into work packets that drain agents implement one
> at a time. Each task below is one packet. A packet's implementer reads its own task, the "Global
> Constraints", "Standard task cycle" and "The helper's interface" sections, and the design sections
> its task names. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A stop on a work bead becomes its own `support-request` bead that blocks the work bead, so
the work bead keeps its intent and carries no stop label.

**Architecture:** One new helper command, `support-request`, is the Facade over every `bd` write and
query the model needs; skills and prompts call it and state only judgment. Custom bead types are
registered declaratively by the beads home module through a small reconcile command. The pool
handler and `pb` learn the two facts code must know: a triager that asks for context or defers has
finished its dispatch, and a claimed bead may have responses waiting to be folded in.

**Tech Stack:** Go (cobra, the `cmdrun` runner and `cmdruntest` fake of the shared `x` module) for
the helper, `pb` and the pool handler; bash (`mkBashScript`, bats) for the reconcile command; Nix
(home-manager modules, flake checks, opt-in `integration-checks`); Markdown skills, commands and
agents in `claude-marketplace/`.

**Spec:** `docs/superpowers/specs/2026-12-08-support-request-beads-design.md` (approved by the
operator on 2026-12-10). The plan argues from it; where the two disagree, the design wins and the
plan is wrong. The deployment repository's part of the work has a companion plan in that repository,
`docs/superpowers/plans/2026-12-10-support-request-beads-deployment.md`, because this repository is
public and names no deployment detail.

The key words MUST, MUST NOT, SHOULD, SHOULD NOT and MAY are to be read as in RFC 2119.

## Global Constraints

Every task's requirements include this section.

- The bead type is `support-request`. The metadata keys are `kind` (`question`, `action`, `fault`),
  `resolution` (`answered`, `done`, `declined`, `withdrawn`), `responder` (`agent`, `triager`,
  `operator`) and `filed_by` on the request, and `folded_requests` (a JSON array of id strings;
  absent means empty) on the blocked bead.
- A request is joined to each bead it blocks by a plain `blocks` edge and MUST NOT be a parent-child
  child of it. The edges are the only link.
- A request and its first blocking edge are created in ONE `bd create` (`--deps blocks:<bead-id>`,
  which bd 1.3.4 documents as reversing the direction so that the named bead depends on the new
  one).
- Every list and ready query the helper or `pb` runs MUST pass `--limit 0`.
- Every reader of `bd --json` output MUST accept both envelopes (the bare array and the object with
  a `data` key).
- A test that needs a real `bd` is an integration test. It MUST NOT run in the commit-time unit
  gate or under the flake's `checks`; it runs in an opt-in `integration-checks` attribute
  (`nix build --no-link .#integration-checks.<name>`). Unit tests use a fake `bd`.
- No task plans or requires a mutation-testing run.
- What a task and the sections it names do not decide, and no other task or caller depends on, is
  the implementer's choice (an internal name, the wording of a message, the order in which usage
  errors are detected). A choice another task or a caller depends on is not: an implementer that
  finds the plan silent on one stops and reports it instead of choosing.
- This repository is public. No file here names the employer, a deployment role name, a tracker
  prefix, a deployment path or a bead id. Refer to "the workspace tracker", "the second tracker",
  "the escalation triager", "the split triager" and "the deployment repository".
- A citation of an ADR in another repository MUST name that repository. A citation names a section
  by its prose heading. No file under `packages/ccpool` or `packages/pg-connector` gains a section
  sign.
- Free text never rides a command flag (ADR 0135 of this repository): a title, a body part, a
  response, a reason and a note are read from a file or from stdin. A flag takes a plain token, a
  word from a closed vocabulary or a path.
- The first stdout line of every `support-request` subcommand and of every changed `pb` verb is
  `key=value` pairs starting `outcome=<word>`, printed before any non-zero exit.
- The helper and the reconcile command run the machine's `bd` and MUST NOT start a dolt server. The
  reconcile command also exports `BEADS_DOLT_AUTO_START=0` itself.
- A lifecycle rule is written once, in the `beads-lifecycle` skill. No other skill, command, agent
  or prompt restates the fold rule; they point at it.
- Shipped skills name no repository and hardcode no path.
- Go code MUST work under `-trimpath` (see this repository's `CLAUDE.md`), Go tests are organised by
  command or subject, and direct `go test` runs use `nice -n 10 go test -p 4` with the shared
  `GOCACHE`.
- A drain file that has a row in `scripts/drain-context-budget.table` MUST stay under its ceiling.
  Three such files have under 130 bytes of slack today (`beads-lifecycle`'s `SKILL.md`,
  `drain-one/SKILL.md` and `drain-beads.md`). A task that grows one first trims what the change
  makes obsolete, and raises the row only by what remains, in the same commit, with a reason of the
  form the table's header prescribes.

## Review Focus

Failure modes the design implies but does not test, most likely first. Each has a test in the task
that owns the code.

1. **Two writers of one fold record.** Bead grooming never claims, so it and a claiming agent can
   both record a fold on one bead, and `bd` metadata writes are last-writer-wins. Expected: a lost
   entry causes one repeated fold, never a skipped one, and no other metadata key is overwritten.
   Tests in Task 4 (`fold` writes only its own key, re-reads and retries once) and Task 7.
2. **A response with shell-significant or very large text.** A response holds backticks, `$(...)`,
   quotes, newlines or 100 KB of command output. Expected: it is stored byte-for-byte. Tests in
   Task 5 (unit, argv inspection) and Task 7 (real `bd` round trip).
3. **Both `bd --json` envelopes.** Pool sessions do not inherit the variable that selects the
   object envelope. Expected: every reader accepts both. Tests in Task 3 (helper decoder) and
   Task 9 (`pb`).
4. **A stop or a response interrupted between two writes.** A session dies after a request is filed
   and before the release, after `resolution` is written and before the close, or in the middle of
   `cancel-work`. Expected: a re-run converges and nothing is counted twice. Tests in Task 3
   (release is safe to repeat), Task 5 (`respond` on an open request that already carries
   `resolution`), Task 6 (`cancel-work` re-run) and Task 4 (`pending` counts only closed requests).
5. **Two responders on one request.** The triager and the operator both respond, or a verb reaches a
   request that has already closed. Expected: the second call is refused and the first response,
   which may already be folded, is not rewritten. Test in Task 5 (`reason=already-closed`).

## Decisions this plan makes

The design leaves the first seven to the builder. The rows after them are choices the plan makes
where the design is silent or where its text cannot be followed literally; the operator's approval
of this plan approves them.

Two more choices of that second kind are not in the table because they need a sentence each:

- **The tracker root is optional on the helper.** The design says the helper "MUST take the tracker
  root explicitly, as `hand-to-human` does". `hand-to-human` takes `--bd-dir` and defaults to the
  caller's own tracker resolution, and every skill calls `bd` that way today. The helper does the
  same: `--bd-dir` is accepted on every verb, a triager prompt MUST pass it, and a skill omits it.
- **A converted request keeps `attention`.** The design says `attention` is written only by a
  hand-off to the operator. A bead that already carries it was handed off, so the conversion keeps
  the label on the request it files (Task 25). `file` accepts `--label attention` only together with
  `--meta filed_by=conversion`, and refuses `human` and `escalated` as `--label` values, because
  the rung flag owns them.

| Decision                    | Choice                                                                                                                                                                                                                                                                                                                        |
| --------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Helper name and home        | `support-request`, a Go command in `packages/support-request` with its own module. It follows `hand-to-human` and `handoff-create` in delivery (home module, enable flag, tldr page, `--bd-dir`, read-backs) and `pb` in language, because it has 18 verbs and ordering logic                                                 |
| Reconcile command           | `bd-reconcile-types`, bash, in `packages/bd-reconcile-types`, built like the two existing helpers                                                                                                                                                                                                                             |
| The fold count on the probe | A `fold=<n>` pair appended to the first line of `pb drain show --probe` and of the claimed line of `pb drain claim-next`; `fold=unknown` when `bd` fails                                                                                                                                                                      |
| Triage completion           | For `close-or-triage`, a bead that is open with an open `blocks` blocker, or deferred to a future time, is a finished dispatch                                                                                                                                                                                                |
| Isolating a claimed request | None. The respond branch creates no worktree and no lease; a response that needs a repository reads it by path                                                                                                                                                                                                                |
| Rule identifiers            | `SR-1` to `SR-13`, in a new `references/support-requests.md` of the `beads-lifecycle` skill                                                                                                                                                                                                                                   |
| Conversion                  | `pb convert-stops prepare` and `report`, the command `/pb:convert-stops` and the agent `pb:convert-batch-worker`; batches of 10; the dry run covers the first batch only                                                                                                                                                      |
| Landing order for step 3    | Responder-side changes land first and filer-side changes last, with dependency edges between the packets, so any apply in between leaves a consistent system. This replaces the design's single landing of rules, skills and prompts, which drain agents cannot do                                                            |
| Operator applies            | Two: apply A after phases 1 and 2, apply B after phase 3 and Task 25. The filer-side packets of phase 3 are gated on apply A                                                                                                                                                                                                  |
| Rollout step 5 (removals)   | Nothing is removed by this plan. The design keeps every old path until the follow-up for code-written stops lands. The last task files one removal bead blocked by that follow-up                                                                                                                                             |
| The shared case table       | Two byte-identical copies, one per Go module, and a check that fails when they differ. One file cannot be read by both unit suites, because each suite's nix source is its own package directory                                                                                                                              |
| Who may run which verb      | The tool approver is the one policy point: it approves the helper's verbs for every session and abstains on `decline` in every session, so an attended session's `decline` goes to the operator's permission prompt and an unattended session's is refused. Roles get the helper on their `PATH` and no per-role grant for it |
| The triagers' fold step     | The two escalation triagers are granted the `Skill` tool for the `beads-lifecycle` skill, so their prompts can point at the fold rule as the design requires; today they cannot load any skill                                                                                                                                |
| The dry-run report          | It reaches the operator as a `question` support-request on the `human` rung, which is the model this project builds                                                                                                                                                                                                           |

## Rollout and gates

```mermaid
flowchart TD
  P1["Phase 1: declared custom types (Tasks 1, 2)"] --> P2["Phase 2: helper, fold count, handler, unstick code (Tasks 3 to 11)"]
  P2 --> G2["Task 12: build the integration checks once, stop on a failure"]
  G2 --> A["Operator apply A"]
  A --> VA["Task 13: verify apply A"]
  G2 --> R["Phase 3 responder side (Tasks 14 to 19, and the deployment prompts)"]
  R --> S["Deployment: isolated smoke test of each changed triager role"]
  S --> F["Phase 3 filer side (Tasks 20 to 23), then the conversion command (Task 25)"]
  VA --> F
  F --> B["Operator apply B"]
  B --> VB["Task 24: live exercise"]
  VB --> C["Task 26: run the conversion"]
  C --> Z["Task 27: close out"]
```

- The edge from Task 12 to the responder side is the design's rule that the integration checks
  confirm the `bd` behavior the rules of step 3 rely on.
- The edge from Task 13 to the filer side is the design's rule that step 2 MUST be applied before
  step 3: the handler change must be live before any agent files a request.

**Order inside the phases.** Tasks that edit the same files are worked in number order, so that two
drain sessions never collide: 1, 2, 3, 4, 5, 6, 7, 8, 9, 11 form one chain (each touches `flake.nix`
or the same Go module), and Task 10 is independent of all of them. Tasks 14 to 19 form one chain,
and Tasks 20 to 23 another, because every one of them edits the same guard suites. Task 25 follows
Task 22 and lands before apply B, because Task 26 runs its command from an applied system.

## Standard task cycle

Every code task follows this cycle; a task lists only what is specific to it.

1. Write the listed tests first and run them to see them fail for the stated reason.
2. Implement until they pass. Run the whole package's unit tests, not only the new ones.
3. `git add` the new files, format (`gofumpt -w`, `nix fmt -- <files>`, `prettier --write`), run
   `pg-hooks fix`, then `pg-hooks run pre-commit <changed files>` until it changes nothing.
4. Build the task's named flake checks in the background
   (`bgrun <name> -- nix build --no-link .#checks.<system>.<check> -L`, then
   `bgwait <name> --timeout 540`).
5. Update the documentation the task names, in the same change.
6. Commit. Commit messages and files carry no bead id.

## File structure

New files and directories. Existing files that change are listed per task.

| Path                                                                                       | Responsibility                                                      |
| ------------------------------------------------------------------------------------------ | ------------------------------------------------------------------- |
| `packages/bd-reconcile-types/`                                                             | The reconcile command, its bats suites, tldr page and nix packaging |
| `packages/support-request/`                                                                | The helper: Go module, tests, tldr page and nix packaging           |
| `packages/support-request/testdata/fold-cases.json`                                        | The shared table of "responses waiting to be folded" cases          |
| `packages/pb/internal/drain/testdata/fold-cases.json`                                      | A byte-identical copy of that table for `pb`'s unit tests           |
| `packages/pb/internal/drain/fold.go`                                                       | `pb`'s computation of the fold count                                |
| `packages/pb/internal/convert/`                                                            | The one-time conversion's candidate listing, batching and report    |
| `home/programs/support-request/default.nix`                                                | The helper's home module                                            |
| `tests/beads-custom-types-hm.nix`, `tests/support-request-hm.nix`                          | Module evaluation checks                                            |
| `tests/fold-cases-mirror.bats`                                                             | Fails when the two copies of the case table differ                  |
| `claude-marketplace/beads-lifecycle/skills/beads-lifecycle/references/support-requests.md` | The filing, responding and fold rules (`SR-1` to `SR-13`)           |
| `claude-marketplace/pb/skills/drain-one/references/respond.md`                             | The respond branch for a claimed support-request                    |
| `claude-marketplace/pb/skills/drain-stuck/references/file-requests.md`                     | The stop exit: file requests, release, the degraded exit            |
| `claude-marketplace/pb/commands/convert-stops.md`                                          | The one-time conversion command                                     |
| `claude-marketplace/pb/agents/convert-batch-worker.md`                                     | The conversion's per-batch judge                                    |
| `docs/adr/0137-a-stop-on-a-work-bead-becomes-a-support-request-bead.md`                    | The ADR for this model                                              |

## The helper's interface

This section is the contract between Tasks 3 to 8 and every task that calls the helper. A caller
sees only this section; an implementer MAY choose internal file names but MUST NOT change a verb, a
flag, an outcome word or an exit code.

**Global flags.**

- `--bd-dir DIR`: the tracker root, handed to `bd -C`. When it is absent the helper runs plain `bd`,
  which resolves the tracker exactly as the caller's other `bd` commands do; this is how skills call
  it. A triager prompt MUST pass it, because a triager session can run in a directory that belongs
  to another tracker (design constraint 5). When it is given, the helper never falls back to the
  caller's directory.
- `--actor ID`: required on every verb that writes.
- `--json`: after the first line and one blank line, print one JSON object. Its keys are the first
  line's keys; a listing adds `items`, an array of objects whose keys are the keys of the listing's
  line form.

**Exit codes.** 0 for every outcome that is not an error; 2 `outcome=usage`; 3 `outcome=failed` or
`outcome=partial` (a `bd` write failed); 4 `outcome=not-found` or `outcome=mismatch` (a read-back
disagrees); 5 `outcome=refused` (a rule of the design forbids the call; the line carries
`reason=<word>`); 6 `outcome=unregistered` (the type is not registered in the tracker; the line
carries `runbook=docs/runbooks/beads-custom-issue-types.md`). Every verb checks its arguments, then
registration, before any other `bd` call. For a caller of `list` or `pending`,
`outcome=unregistered` means that no request can exist in that tracker.

**Text inputs.** Each `--<name>-file` flag takes a path, or `-` for stdin (at most one `-` per
call).

**Required flags and usage errors.** A flag in a verb's row is required unless the row or this
section calls it optional, gives it a default, or marks it repeatable with `…`. A missing required
flag, an unknown flag, a value outside a closed vocabulary, a required text file that is missing or
empty, and a second `-` are `outcome=usage` (exit 2), with no `bd` call made. `--meta` MUST NOT
name `kind`, `resolution` or `responder`, and MUST NOT repeat a key; either is `outcome=usage`.

**Line conventions.** A `<csv>` value is ids joined by commas with no spaces, and an empty list is
the empty value (`kept=`). An `<n>` value is a decimal integer. Under `--json` an integer pair is a
number, a `<csv>` pair is an array of strings, and every other value is a string. `blockers=<n>` on
`release` counts the bead's blockers whose status is not `closed`. `filed_by` reads `-` on a request
filed without `--meta filed_by=<v>`; `ask-context` writes none.

| Verb          | Flags (besides the global ones)                                                                                                                                                                                                                                   | Success line                                                                       |
| ------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ---------------------------------------------------------------------------------- |
| `file`        | `--blocks ID`, `--kind question\|action\|fault`, `--rung none\|escalated\|human` (default `escalated`), `--title-file`, `--ask-file`, `--context-file`, the kind's part files (below), `--label L`…, `--meta key=value`…, `--stop-filed ID`…, `--stop-linked ID`… | `outcome=filed id=<new> blocks=<id> kind=<k> rung=<r> priority=<n>`                |
| `add-bead`    | `--request ID`, `--bead ID`, `--context-file` (optional), `--stop-filed ID`…, `--stop-linked ID`…                                                                                                                                                                 | `outcome=added request=<id> bead=<id> priority=<n>`                                |
| `release`     | `--bead ID`                                                                                                                                                                                                                                                       | `outcome=released bead=<id> blockers=<n>` or `outcome=kept reason=no-open-blocker` |
| `rollback`    | `--bead ID`, `--withdraw ID`…, `--unlink ID`…                                                                                                                                                                                                                     | `outcome=rolled-back withdrawn=<csv> unlinked=<csv> kept=<csv>`                    |
| `list`        | `--bead ID`, `--status open\|closed\|all` (default `all`), `--filed-by VALUE` (optional)                                                                                                                                                                          | `outcome=ok count=<n>`, then one line per request                                  |
| `pending`     | `--bead ID`                                                                                                                                                                                                                                                       | `outcome=ok count=<n>`, then one line per response waiting to be folded            |
| `blocks`      | `--request ID`                                                                                                                                                                                                                                                    | `outcome=ok count=<n>`, then one line per blocked bead                             |
| `open`        | `--rung none\|escalated\|human` (optional)                                                                                                                                                                                                                        | `outcome=ok count=<n>`, then one line per request                                  |
| `fold`        | `--bead ID`, `--request ID`                                                                                                                                                                                                                                       | `outcome=folded bead=<id> request=<id>` or `outcome=already`                       |
| `respond`     | `--request ID`, `--responder agent\|triager\|operator`, `--resolution answered\|done`, `--response-file`                                                                                                                                                          | `outcome=closed id=<id> resolution=<r> responder=<who>`                            |
| `decline`     | `--request ID`, `--responder operator`, `--reason-file`                                                                                                                                                                                                           | `outcome=closed id=<id> resolution=declined responder=operator`                    |
| `ask-context` | `--request ID`, `--rung none\|escalated\|human` (default `none`), `--title-file`, `--ask-file`, `--context-file`, `--label L`…                                                                                                                                    | `outcome=filed id=<new> blocks=<request> kind=question rung=<r> priority=<n>`      |
| `hand-up`     | `--request ID`, `--from agent\|triager`, `--findings-file` (required for `triager`), `--backend NAME` (optional, `triager` only), `--also-remove LABEL`…                                                                                                          | `outcome=handed-up id=<id> rung=escalated\|human`                                  |
| `send-back`   | `--request ID`, `--responder triager\|operator`, `--note-file`                                                                                                                                                                                                    | `outcome=sent-back id=<id>`                                                        |
| `not-now`     | `--request ID`, `--responder triager\|operator`, `--until <RFC 3339 time ending in Z>`                                                                                                                                                                            | `outcome=deferred id=<id> until=<t>`                                               |
| `withdraw`    | `--request ID`, `--responder agent\|triager\|operator`, `--reason-file` (optional)                                                                                                                                                                                | `outcome=withdrawn ids=<csv>`                                                      |
| `cancel-work` | `--bead ID`, `--responder agent\|triager\|operator`, `--reason-file`                                                                                                                                                                                              | `outcome=cancelled bead=<id> withdrawn=<csv> kept=<csv> forced=yes\|no`            |
| `amend`       | `--request ID`, then either `--append --by filer\|agent\|triager\|operator --heading added-context\|findings --text-file`, or `--replace` with the body flags of `file` (`--title-file` optional; the kind does not change)                                       | `outcome=amended id=<id> form=append\|replace`                                     |

**Labels a caller may pass.** On `file` and `ask-context`, `--label human` and `--label escalated`
are `outcome=usage` (the rung flag owns them), and `--label attention` is `outcome=usage` unless the
call also carries `--meta filed_by=conversion`, which only `file` accepts.

**Failure lines that carry rollback results.** A failed create in `file` or a failed edge in
`add-bead` prints
`outcome=failed stage=create|edge withdrawn=<csv> unlinked=<csv> kept=<csv> stranded=<csv>` (exit
3). A read-back that disagrees prints `outcome=mismatch stage=readback` with the same four pairs
(exit 4). A `rollback` that could not undo everything prints `outcome=partial` with the same four
pairs (exit 3), and a complete one adds `kept=<csv>` to its success line. `kept` lists the ids the
rollback left alone because a responder had already closed them: their responses stand and wait to
be folded. `stranded` lists the ids the rollback could not withdraw or unlink.

**Failure lines of the other verbs.** A verb that is not a cascade prints
`outcome=failed stage=<write>` (exit 3) when a `bd` write fails, where `<write>` is `metadata`,
`close`, `update` or `hand-to-human`, and `outcome=mismatch stage=readback` (exit 4) when a
read-back disagrees. In both cases it stops, and what it had already written stays: for `respond`
and `decline` that is the metadata without the close, which a re-run overwrites. The two cascades
print the pairs of their success line plus `stranded=<csv>`, the ids they could not close:
`outcome=partial ids=<csv> stranded=<csv>` for `withdraw`, and
`outcome=partial bead=<id> withdrawn=<csv> kept=<csv> stranded=<csv> forced=no` for `cancel-work`,
which prints the same line when the bead's own close fails (both exit 3). A cascade that closed
nothing prints the same pairs under `outcome=failed`. A re-run of either cascade converges: it
skips what is already closed.

**Listing line forms.**

- `list`, `pending` and `open`:
  `id=<id> status=<s> kind=<k> resolution=<r|-> responder=<who|-> rung=<none|escalated|human> filed_by=<v|-> title=<title>`.
  With `--json`, each item of `list` and `pending` also carries `body` (the description) and
  `response` (the close reason; empty while open).
- `blocks`: `id=<id> type=<t> status=<s> title=<title>`.
- `open` without `--rung` lists every open request in the tracker
  (`bd list --type support-request --status open --limit 0`). With `--rung` it lists what waits on
  that rung, which hides a request that is blocked or deferred: `bd ready --type support-request`
  with `--label human` for `human`, `--label escalated --exclude-label human` for `escalated`, and
  `--exclude-label escalated,human` for `none`.

**Kind part files for `file` and `amend --replace`.** `question`: `--options-file` and
`--recommendation-file`, both optional. `action`: `--steps-file`, `--where-file`, `--success-file`
and `--report-file`, all required. `fault`: `--evidence-file` and `--preserved-file`, both required.
A required part that is missing or empty is `outcome=usage`.

**Body layout** (the helper owns it; sections absent for a kind are omitted, never left empty):

```text
## Ask
## Options
## Recommendation
## Steps
## Where to run
## Success looks like
## Report back
## Evidence
## Work preserved at
## Context
## Reference
```

`## Reference` holds one line, `Blocks <bead-id>; this request stands alone.`, for each bead blocked
at filing time. An appended section is `## Added <UTC date> by <who>: <heading word>`, with the date
as `YYYY-MM-DD`. The send-back note uses the heading word `send-back`, which only the `send-back`
verb writes; a body holds a send-back section when one of its lines has that form with that heading
word.

**Refusal reasons** (`outcome=refused reason=<word>`):

| Reason                       | When                                                                                                                          |
| ---------------------------- | ----------------------------------------------------------------------------------------------------------------------------- |
| `decline-is-operator-only`   | `decline` with another responder                                                                                              |
| `already-sent-back`          | `send-back` on a body that already holds a send-back section                                                                  |
| `already-closed`             | `respond`, `decline`, `hand-up`, `send-back`, `not-now`, `amend`, `ask-context`, `add-bead` or `withdraw` on a closed request |
| `open-context-request`       | A close while a context request that blocks the request is open; the line carries `ids=<csv>`                                 |
| `blocks-open-bead`           | `withdraw` on a request that still blocks an open bead                                                                        |
| `not-claimant`               | `release` on a bead another actor holds                                                                                       |
| `not-a-request`              | A `--request` id whose type is not `support-request`                                                                          |
| `not-a-blocker`              | `fold` of a request that does not block the bead                                                                              |
| `not-closed`, `withdrawn`    | `fold` of a request that has nothing to fold                                                                                  |
| `relative-time`, `past-time` | `not-now` with a time that is not absolute UTC, or not in the future                                                          |

---

## Phase 1: declared custom types

### Task 1: the reconcile command `bd-reconcile-types`

**Files:**

- Create: `packages/bd-reconcile-types/default.nix`, and under
  `packages/bd-reconcile-types/bd-reconcile-types/`: `default.nix`, `bd-reconcile-types.sh`,
  `bd-reconcile-types.bash`, `bd-reconcile-types.md`, `completions/` (as the sibling bash tools
  ship), `tests/test-bd-reconcile-types-lib.bats`, `tests/test-bd-reconcile-types-cli.bats`,
  `tests/test-bd-reconcile-types-realbd.bats`; and
  `packages/bd-reconcile-types/test-support/bd_fixture.bash` (a copy of `hand-to-human`'s)
- Modify: `flake.nix` at four sites: the overlay entry, the `checks` merge and the `packages`
  re-export (copy `hand-to-human`'s three), and the `integration-checks` merge (copy
  `packages/pg-repo-runner`'s)

**Interfaces:**

- Produces: `bd-reconcile-types --bd-dir DIR --type NAME [--type NAME]... [--bd PATH]`. `--bd` names
  the `bd` executable (default: `bd` on `PATH`). First stdout line: `outcome=unchanged types=<csv>`,
  `outcome=written types=<csv> added=<csv>` or `outcome=warned reason=<word>`. `types` is the config
  value after the run, in its order, and `added` is the declared types the run added to it. Exit 0
  for all three; exit 2 with `outcome=usage` for a bad invocation only.
- Produces: `pkgs.bd-reconcile-types`, `checks.<system>.test-bd-reconcile-types`,
  `integration-checks.test-bd-reconcile-types-realbd`.

**Rules the command implements** (design section "Declaring custom types"):

- It reads the registered types from both places the runbook names:
  `bd -C DIR config get types.custom` (the output `types.custom (not set)` is the empty list) and
  `bd -C DIR types --json` (`.data.custom_types`, either JSON envelope).
- It writes only when a declared type is absent from the config value. What it writes is the union,
  in this order with duplicates dropped: the config value's types, the table's types, the declared
  types. It runs `bd -C DIR config set types.custom <csv>` once.
- After a write it reads both places again and checks that every type either place listed before
  the write is in the config value after it; a missing one is `outcome=warned reason=type-lost` with
  the lost names on stderr.
- Every failure is a warning: `reason` is one of `bd-missing`, `root-missing`, `read-failed`,
  `write-failed`, `type-lost`. It prints `warning: bd-reconcile-types: <detail>` on stderr and exits 0.
- It exports `BEADS_DOLT_AUTO_START=0` before its first `bd` call and never starts a server.

- [ ] **Step 1: unit tests against a shim `bd`** in `test-bd-reconcile-types-cli.bats`
      (`file_tags=type:unit`, the shim pattern of `test-hand-to-human-cli.bats`): `nothing to add`
      (the declared type is already in the config value: no `config set` call in the call log,
      `outcome=unchanged`); `adds one type` (the `config set` argument is exactly the ordered union);
      `config value unset` (reads `types.custom (not set)` as empty); `table and config differ` (a
      type only in the table is kept in the written value); `bare array and enveloped JSON`;
      `bd missing`, `root missing`, `read fails`, `write fails` (each `outcome=warned`, exit 0, one
      warning line); `a type is lost after the write` (`reason=type-lost`); `usage` (no `--type`:
      exit 2); `the environment carries BEADS_DOLT_AUTO_START=0` (the shim records its environment).
- [ ] **Step 2: library tests** in `test-bd-reconcile-types-lib.bats` for the union function
      (ordering, duplicates, empty inputs).
- [ ] **Step 3: integration tests against the real `bd`** in `test-bd-reconcile-types-realbd.bats`
      (`file_tags=type:integration`; `setup_file` skips the whole file unless
      `BD_RECONCILE_TYPES_REAL_BD=1`; the embedded throwaway database of `bd_fixture.bash`):
      `config set replaces the whole list` (set `a,b`, then set `c`, read back `c` only: this pins
      the runbook's claim on the current `bd`); `a declared type becomes creatable` (after the
      command, `bd create -t <type>` succeeds); `the config value and the table differ` (register a
      type so that the two places disagree, as the runbook describes, run the command, and assert
      that the earlier type is still creatable); `a second run writes nothing`.
- [ ] **Step 4: implement** the library and the command.
- [ ] **Step 5: package it.** `default.nix` returns
      `integration-checks.test-bd-reconcile-types-realbd = bd-reconcile-types.check.overrideAttrs (_: { BD_RECONCILE_TYPES_REAL_BD = "1"; })`
      beside `checks.test-bd-reconcile-types`.
- [ ] **Step 6: verify.** Build `checks.<system>.test-bd-reconcile-types` and, once, deliberately,
      `integration-checks.test-bd-reconcile-types-realbd`. Confirm from the first build's log that
      the real-`bd` file reported skipped.
- [ ] **Step 7: commit.**

**Done when:** both builds pass, the unit check runs no real `bd`, and the tldr page documents the
flags and the three outcomes.

### Task 2: the beads home module's list options and the activation step

**Files:**

- Modify: `home/programs/beads/default.nix`, `home/programs/handoff-create/default.nix`,
  `docs/runbooks/beads-custom-issue-types.md`, `README.md` (module list, if it lists options),
  `flake.nix` (the new check)
- Create: `tests/beads-custom-types-hm.nix`

**Interfaces:**

- Consumes: `pkgs.bd-reconcile-types` (Task 1).
- Produces, all under `phillipgreenii.programs.beads`: `package` (default
  `pkgs.llm-agentsPkgs.beads`, the package the module already installs; the module installs
  `cfg.package` from now on), `customTypes` (list of strings, default `[ ]`, merged by
  concatenation), `trackerRoots` (list of absolute path strings, default `[ ]`), `reconcilePackage`
  (default `pkgs.bd-reconcile-types`), and the activation entry
  `home.activation.beadsReconcileCustomTypes`.
- Produces: the handoff tooling's append, `phillipgreenii.programs.beads.customTypes = [ "handoff" ]`,
  inside that module's existing `mkIf cfg.enable`. (Both modules are imported only together, by
  `home/default.nix`, so the option is always declared where the append is.)

**Rules:**

- The activation entry exists only when `enable` is true and both lists are non-empty. It runs
  after `writeBoundary`, once per tracker root, as
  `$DRY_RUN_CMD <reconcilePackage>/bin/bd-reconcile-types --bd-dir <root> --bd <package>/bin/bd --type <t>… || true`.
  It names `bd` by the store path of `cfg.package`, not through the profile, because on a machine
  that installs user packages through the system profile the profile is not updated by home-manager
  activation. A deployment that wraps `bd` overlays that package, so this is the machine's `bd`.
- The type list is sorted and de-duplicated.
- A relative tracker root fails an assertion that names the offending value.
- The module also puts the reconcile command on `PATH` (`home.packages`) and registers its tldr
  page, for the by-hand run on a database created between applies.

- [ ] **Step 1: write `tests/beads-custom-types-hm.nix`** (the `lib.evalModules` pattern of
      `tests/pg-git-lander-hm.nix`, stubbing `home.activation` with `lib.hm.dag` as
      `tests/pg-assistants-hm-launchd.nix` does). Cases: no declared type gives no activation entry;
      no tracker root gives no activation entry; two modules each appending one type give a script
      that names both types, sorted, once per root; two roots give two invocations; the handoff
      module enabled contributes `handoff`; a relative root fails the assertion; the script names
      `<package>/bin/bd` for a stub package. Negative control: a case built with the append removed
      MUST lack `--type handoff`.
- [ ] **Step 2: register** it as `checks.<system>.test-beads-custom-types-hm`.
- [ ] **Step 3: implement** the options, the assertion and the activation entry; add the handoff
      append.
- [ ] **Step 4: rewrite the runbook**: the declarative path first (declare the type next to the code
      that uses it, list the tracker root in the deployment, apply), the manual procedure kept as
      the fallback, and a sentence that the fallback-to-`task` guidance does not apply to
      `support-request`.
- [ ] **Step 5: verify.** Build `test-beads-custom-types-hm` and `test-bundle-beads-switch`.
- [ ] **Step 6: commit.**

**Done when:** both checks pass and the runbook leads with the declarative path.

---

## Phase 2: the helper, the fold count, the handler and the unstick code

### Task 3: helper skeleton, `file` and `release`

**Files:**

- Create, under `packages/support-request/`: `default.nix`, `go.mod`, `go.sum`, `gomod2nix.toml`,
  `update-deps.sh` (executable; it delegates to `../update-gomod2nix-deps.sh`, as every Go package
  here does), `cmd/support-request/` (`main.go`, `file.go`, `release.go` and their tests),
  `internal/tracker/` (the `bd` client and JSON decoding), `internal/body/` (the layout),
  `internal/filing/` (`File`, `Release`, the rollback routine), `internal/line/` (the first-line
  builder); and `scripts/identifier-allowlists/support-request.txt`
- Modify: `flake.nix` (the overlay entry as for `pb`; the `support-request-go-tests` check as for
  `pb-go-tests`; the module's name in `simpleGoLintModules`, which generates
  `support-request-golangci`), `go.work` (regenerate it with `scripts/gen-go-work.sh`),
  `scripts/check-identifier-allowlist.sh` (a `MODULES` row, scope `testdata`, minimum file count 0
  until Task 4 adds the first `testdata` file)

**Interfaces:**

- Consumes: `cmdrun.Runner` and `cmdruntest` from the `x` module at the version `packages/pb/go.mod`
  pins.
- Produces: the binary `support-request` with the global flags, the registration gate and the verbs
  `file` and `release`, exactly as "The helper's interface" states.
- Produces for Tasks 4 to 6: `tracker.Client{Run cmdrun.Runner; Dir, Actor string}` with
  `Show(ctx, ids ...string) ([]Issue, error)`, `Blockers(ctx, id string) ([]Blocker, error)` (runs
  `bd dep list <id> --type blocks --json`), `Dependents(ctx, id string) ([]Blocker, error)` (adds
  `--direction=up`), `TypeRegistered(ctx, name string) (bool, error)`;
  `Issue{ID, Type, Status, Title, Description, Assignee string; Priority int; Labels []string; Metadata map[string]json.RawMessage; CloseReason string; DeferUntil *time.Time}`;
  `Blocker{ID, Type, Status string; Labels []string}`;
  `body.Render(in body.Input) (string, error)`, `body.Append(desc, who, heading, text string, now time.Time) string`,
  `body.HasSendBack(desc string) bool`; `line.KV(pairs ...[2]string) string`.

**Rules:**

- An empty `Dir` means plain `bd`; a non-empty one means `bd -C <dir>` on every call, with
  `BEADS_DIR` removed from the child's environment, so that an inherited tracker (a pool session's
  handler exports one) cannot win over the flag. Task 7 pins this against the real `bd`.
- `Blockers` decodes each record's `id`, `issue_type`, `status` and `labels`. No existing code reads
  an issue type from this listing, so the key name is an expectation that Task 7 pins against the
  real `bd`; when a record carries no type, the client reads it with one `bd show`.
- `file` reads the blocked bead (not found: `outcome=not-found`, exit 4), takes its priority, renders
  the body, and runs ONE
  `bd create --type support-request --title <t> --body-file <tmp> --priority <n> --deps blocks:<bead> --metadata <json> [--labels <csv>] --actor <a> --silent`.
  The labels are the rung's (`none`: no label; `escalated`; `human`: `human` alone, never
  `attention`) plus each `--label`. No label is copied from the blocked bead. The metadata is `kind`
  plus each `--meta` pair, stored unchanged. `--label human` and `--label escalated` are
  `outcome=usage` (the rung flag owns them), and `--label attention` is `outcome=usage` unless the
  call also carries `--meta filed_by=conversion`.
- It then reads back the new bead (type, labels, metadata, priority) and the blocked bead's blockers
  (the new id is among them).
- `file` never releases, and prints no instruction to.
- On a failed create or a read-back that disagrees, `file` rolls back what the stop already did:
  each `--stop-filed` id that is still open is closed as `withdrawn` (with `responder` `agent`), the
  new request too when it exists, and the edge from the blocked bead to each `--stop-linked` id is
  removed. A `--stop-filed` id that a responder has already closed is left as it is and reported
  under `kept`: its response is never overwritten. It then prints the failure line of "The helper's
  interface".
- `release` reads the bead's blockers; with at least one whose status is not `closed` it runs ONE
  `bd update <bead> --status open --assignee "" --if-assignee <actor> --actor <actor>` and reads
  back; with none it prints `outcome=kept reason=no-open-blocker` and writes nothing. A bead already
  open and unassigned is `outcome=released` again without a write. A bead another actor holds is
  `reason=not-claimant`.

- [ ] **Step 1: tests of the layout** (`internal/body/body_test.go`): one golden body per kind; a
      missing required part is an error naming the part; an absent optional section is omitted; the
      ask is the first section; `Append` and `HasSendBack` round-trip.
- [ ] **Step 2: tests of the client** (`internal/tracker/tracker_test.go`, `cmdruntest`): both
      envelopes decode to the same value; `TypeRegistered` reads `bd types --json`; every list call
      carries `--limit 0`; an empty `Dir` adds no `-C`, and a set one starts every call `bd -C <dir>`.
- [ ] **Step 3: tests of `file`** (`cmd/support-request/file_test.go`): exactly one `create` call
      whose argv holds `--deps blocks:<bead>` and no free text other than the title; the body
      reaches `bd` through a file; `--rung human` writes `human` and not `attention` (the design's
      conformance row); `--rung none` writes no `--labels`; no label of the blocked bead appears;
      priority is the blocked bead's; `--label human` and `--label escalated` are usage errors, and
      `--label attention` is one without `--meta filed_by=conversion`; an unregistered type prints `outcome=unregistered` with the
      runbook path, exit 6, and no `create` call; a bead the tracker does not hold prints
      `outcome=not-found`, exit 4, no write, and with `--bd-dir` set no call lacks `-C`; a failed
      create with two `--stop-filed` ids closes both as `withdrawn` and reports them; a
      `--stop-filed` id that is already closed is not closed again and is listed under `kept`; a
      rollback close that fails lists the id under `stranded`; a read-back mismatch prints
      `outcome=mismatch stage=readback`, exit 4; the first line is printed before the non-zero exit;
      `--json` output parses.
- [ ] **Step 4: tests of `release`** (`cmd/support-request/release_test.go`): an open blocker gives
      one `update` with status, assignee clear and the claim guard in a single call; no open blocker
      gives `outcome=kept` and no write; a repeat on a released bead writes nothing (Review Focus
      4); a blocker that is not a support-request still counts; `bd`'s guard-mismatch exit maps to
      `reason=not-claimant`.
- [ ] **Step 5: implement**, then package as `packages/pb/default.nix` does, but without `bd` on the
      wrapper's `PATH`: the helper runs the machine's `bd`.
- [ ] **Step 6: verify.** `support-request-go-tests` and `support-request-golangci` build; the
      `go-deps-wired` and `go-work-drift` commit hooks pass.
- [ ] **Step 7: commit.**

### Task 4: helper listings and the fold record

**Files:**

- Create, under `packages/support-request/`: `cmd/support-request/` (`list.go`, `pending.go`,
  `blocks.go`, `open.go`, `fold.go` and their tests), `internal/fold/fold.go` and its test,
  `testdata/fold-cases.json`
- Modify: `scripts/check-identifier-allowlist.sh` (raise the row's minimum file count to 1)

**Interfaces:**

- Consumes: `tracker.Client` (Task 3).
- Produces: the verbs `list`, `pending`, `blocks`, `open` and `fold`, with the line forms of "The
  helper's interface".
- Produces: `fold.Pending(blockers []fold.Closed, folded []string) []string`, where
  `fold.Closed{ID, Type, Status, Resolution string}`, returning the ids waiting to be folded, in
  input order.
- Produces for Task 9: the case table. Its format is a JSON array of
  `{"name": string, "blockers": [{"id","type","status","resolution"}], "folded": [string], "want": [string]}`.

**Rules:**

- A response waits to be folded when its request is a `blocks` blocker of the bead, has type
  `support-request`, is closed, has a `resolution` other than `withdrawn` (an absent `resolution`
  counts, read as `answered`) and is not in the bead's `folded_requests`.
- The table holds at least these twelve cases, and each suite that reads it fails when it holds
  fewer than twelve: no blockers; one answered; one `done`; one `declined` (counts); one
  `withdrawn` (does not count); closed with no `resolution` (counts); open request (does not
  count); a closed blocker of another type (does not count); already folded; a folded list naming
  an id that is not a blocker (ignored); two waiting and one folded; a deferred request (does not
  count).
- `list` returns every support-request among the bead's blockers, open and closed; `--filed-by`
  selects on that metadata value; a `withdrawn` request is listed with `resolution=withdrawn`, so
  the caller's repeat check can ignore it.
- `pending` and `list` work the same when `--bead` names a support-request (its context requests).
- `fold` refuses with the reasons in "The helper's interface". It reads the bead's
  `folded_requests`, adds the id, and writes ONLY that key
  (`bd update <bead> --set-metadata folded_requests=<JSON array text>`), never the whole metadata
  object. It reads the key back, and when the id is missing (another writer replaced the key)
  repeats the read, add and write once (Review Focus 1).
- Every reader of `folded_requests` accepts a JSON array and a string that holds a JSON array,
  because Task 7 pins which of the two `bd` stores.

- [ ] **Step 1: write the case table**, then `internal/fold/fold_test.go`, which iterates the table
      and asserts the count floor.
- [ ] **Step 2: tests of the verbs**: `pending` output for a mixed set, and for a request whose
      context request closed; `pending --json` items carry `response`; `list --filed-by conversion`
      selects; `list --json` items carry `body`; `blocks` runs the `--direction=up` listing; `open`
      without `--rung` runs the `bd list` query and each `--rung` value its `bd ready` query; `fold`
      writes only its key, reports `outcome=already` on a repeat, retries once when the read-back
      lacks the id, and reads both stored forms; each refusal reason.
- [ ] **Step 3: implement.**
- [ ] **Step 4: verify** with `support-request-go-tests`, and commit.

### Task 5: helper responder verbs

**Files:**

- Create, under `packages/support-request/`: `cmd/support-request/` (`respond.go`, `decline.go`,
  `ask_context.go`, `hand_up.go`, `send_back.go`, `not_now.go` and their tests), `internal/respond/`

**Interfaces:**

- Consumes: `tracker.Client`, `body`, `filing.File` (Task 3).
- Produces: the verbs `respond`, `decline`, `ask-context`, `hand-up`, `send-back` and `not-now`.

**Rules:**

- Every verb here refuses a closed request with `reason=already-closed` and writes nothing (Review
  Focus 5).
- `respond` and `decline` write `resolution` and `responder` with one `bd update --set-metadata`
  call, read them back, and only then run `bd close <id> --reason-file <file> --actor <a>`. A failed
  metadata write (`outcome=failed stage=metadata`, exit 3) or a read-back that disagrees
  (`outcome=mismatch stage=readback`, exit 4) leaves the request open, and the close is not
  attempted. An open context
  request that blocks the request is `outcome=refused reason=open-context-request ids=<csv>`, with
  nothing written.
- `decline` accepts only `--responder operator`.
- `ask-context` files a `question` that blocks the request (the same single create as `file`), on
  the rung given, `none` by default. It changes neither the request's labels nor its claim; a
  responder that holds a claim on the request releases it afterwards with
  `support-request release --bead <request>`.
- `hand-up --from agent` runs ONE `bd update <id> --add-label escalated --status open --assignee ""`.
  `hand-up --from triager` appends the findings to the body (heading word `findings`), then runs
  `hand-to-human <id>` with `--backend NAME` when given and with `--bd-dir DIR` otherwise, passing
  each `--also-remove`. It then reads the request's labels back through `bd` (`hand-to-human` does
  not read back under `--backend`) and prints `rung=human` only when `human` is present.
  `hand-to-human` absent from `PATH` is `outcome=failed stage=hand-to-human`. A re-run after an
  interruption does not append twice: when the body's last appended section is a `findings` section
  by `triager` holding the same text, the append is skipped.
- `send-back` refuses a body that already holds a send-back section; otherwise it appends the note
  and removes `escalated`, `human` and `attention` in one update. That update is ONE `bd update`
  call carrying the new body and the three label removals, so an interrupted run has written all of
  it or none of it, and a re-run after a failure finds no send-back section and proceeds (Review
  Focus 4).
- `not-now` accepts only a time in RFC 3339 form ending in `Z` that is in the future, runs
  `bd update <id> --defer <t>` and reads `defer_until` back.

- [ ] **Step 1: tests**, one file per verb: the order of writes (metadata, read-back, close); the
      close is not attempted after a failed metadata write; `respond` on an open request that
      already carries `resolution` from an interrupted run overwrites it and closes (Review Focus
      4); `respond` on a closed request is refused and writes nothing (Review Focus 5); a response
      file holding backticks, `$(…)`, quotes and newlines reaches `bd` only as a file path, never as
      an argument (Review Focus 2); `decline --responder triager` is refused; `ask-context` defaults
      to no label and leaves the claim; the two `hand-up` forms, and a hand-up whose read-back lacks
      `human` is `outcome=mismatch`; `send-back` twice is refused the second time;
      `not-now --until +40m` is `reason=relative-time` and a past time `reason=past-time`.
- [ ] **Step 2: implement.**
- [ ] **Step 3: verify** with `support-request-go-tests`, and commit.

### Task 6: helper `amend`, `add-bead`, `rollback`, `withdraw` and `cancel-work`

**Files:**

- Create, under `packages/support-request/`: `cmd/support-request/` (`amend.go`, `add_bead.go`,
  `rollback.go`, `withdraw.go`, `cancel_work.go` and their tests), `internal/cancel/`

**Interfaces:**

- Consumes: `tracker.Client`, `body`, the rollback routine of `internal/filing` (Task 3).
- Produces: the five verbs.

**Rules:**

- `amend --append` adds one dated section and changes nothing else. `amend --replace` renders a new
  body from structured input in the helper's layout, keeps the `## Reference` lines and every
  appended section, writes it, and sets the title when `--title-file` is given. It never changes
  `kind`.
- `add-bead` runs `bd dep add <bead> <request>`, reads the edge back, raises the request's priority
  to the bead's when the bead's number is lower, adds a `## Reference` line, and appends the context
  when given. On a failure it rolls back the stop as `file` does. A closed request is
  `reason=already-closed`. When the edge already exists the `bd dep add` is skipped and the rest
  runs, with the `## Reference` line added only when absent, so a re-run converges.
- `rollback` is the same best-effort routine as a verb: it closes each `--withdraw` id that is still
  open as `withdrawn`, reports an already closed one under `kept`, and removes the edge from
  `--bead` to each `--unlink` id.
- "Open bead" means any status other than `closed`.
- `withdraw` first withdraws, deepest first, the request's own open context requests that block no
  other open bead, then writes `resolution=withdrawn` and the given `responder` and closes the
  request. It refuses a request that still blocks an open bead. Each context request it retires
  gets the same `resolution` and `responder`. The text of `--reason-file` is the close reason of
  every bead the call closes; without it the close reason is the word `withdrawn`.
- `cancel-work` lists the bead's open support-request blockers; withdraws, by the `withdraw`
  routine, each that blocks no other open bead; then closes the bead with the reason, adding `bd`'s
  force flag only when a request that stays open still blocks it. The line names what was withdrawn
  and what was kept. A re-run after an interruption skips requests that are already closed and
  finishes the close. A bead that is already closed prints the success line with empty lists and
  `forced=no`, and writes nothing.
- The failure lines of `amend`, `withdraw` and `cancel-work` are the ones "The helper's interface"
  gives under "Failure lines of the other verbs".

- [ ] **Step 1: tests**: `amend --replace` keeps the reference lines and appended sections and
      leaves `kind`; `add-bead` raises the priority only when the bead's is higher; the withdraw
      order for a request with a context request (the context request closes first); a request
      shared with another open bead is kept and the close is forced; a request shared with a closed
      bead is withdrawn; a deferred sharing bead counts as open; `withdraw` of a request that blocks
      an open bead is refused; `withdraw` writes the `responder` it was given; a partial rollback
      prints `outcome=partial` with `stranded`, exit 3; a rollback of an id that already closed with
      `resolution=answered` leaves that resolution and lists the id under `kept`; `cancel-work` run again after its withdrawals
      completes the close (Review Focus 4).
- [ ] **Step 2: implement.**
- [ ] **Step 3: verify** with `support-request-go-tests`, and commit.

### Task 7: helper integration tests against the real `bd`

**Files:**

- Create: `packages/support-request/internal/realbd/realbd_integration_test.go` (build tag
  `integration`; every test is named `TestRealBD_…`) and its fixture file in the same package; and
  `packages/support-request/internal/tracker/bdfacts.go`, which records as named constants, each
  with a comment, the two facts later tasks copy: the JSON key that carries a blocker's type in
  `bd dep list --json`, and the form in which `bd` stores `folded_requests`. The
  fixture is a hermetic embedded database set up as
  `packages/pg-router/internal/handlers/dtest/realbd_contract.go` does (scrubbed `BEADS_*` and
  `BD_*` variables, `BEADS_DOLT_AUTO_START=0`, `BD_BACKUP_ENABLED=0`); that file is in another
  module's `internal` tree, so its setup is copied, not imported.
- Modify: `flake.nix`: `integration-checks.support-request-integration-tests`, modelled on
  `integration-checks.pb-contract-tests` with tag `integration` (`go test -tags integration -count=1 -p 1`)
  and the same gate on test names (at least one `--- PASS: TestRealBD_` line and no
  `--- SKIP: TestRealBD_` line); the built `support-request` (the tests run the binary), `bd`,
  `hand-to-human` and `bd-reconcile-types` in its test dependencies; and the module's name in `taggedGoLintModules`, with the decision the comment above
  that list asks for

**Interfaces:**

- Consumes: the built helper (Tasks 3 to 6) and `bd-reconcile-types` (Task 1) to register the type
  in the fixture.

- [ ] **Step 1: write the tests.** Each pins one `bd` behavior the design relies on:
      `a request and its edge in one create` (`file`, then `bd dep list <bead> --type blocks`
      returns the request, and the bead is absent from `bd ready`); `the dependency listings` (both
      queries of the design's "Queries"; this test asserts the JSON keys `id`, `issue_type`,
      `status` and `labels` on each record, and when `bd` names the type differently the client's
      decoder is corrected to the real key in this task);
      `which types a request can block` (task, bug, feature, chore, epic and another
      support-request, one subtest each); `the forced close` (a bead blocked by an open request
      refuses a plain close and closes with force, and the request is untouched);
      `a blocked parent hides its children` (the children leave `bd ready` while the request is open
      and return when it closes); `a type filter accepts an unregistered type` (in a second fixture
      without the type, `bd list --exclude-type support-request` succeeds);
      `the fold record round-trips` (`fold` stores `folded_requests`, another metadata key written
      before it survives, `pending` reads it; the test asserts which form `bd` stored);
      `a large and hostile response survives the round trip` (100 KB with backticks and `$(…)`,
      compared byte-for-byte, Review Focus 2); `close reason is the response` (`pending --json`
      returns it); `not-now hides and wakes` (`defer_until` reads back as written);
      `hand-up through the real hand-to-human` (`--from triager --bd-dir`: the request ends with
      `human` and `attention` and without `escalated`); `unregistered tracker is refused` (exit 6);
      `--bd-dir wins over an inherited BEADS_DIR` (with `BEADS_DIR` naming a second fixture
      tracker, `file --bd-dir <first>` creates the request in the first and nothing in the second;
      this one test sets the variable the fixture otherwise scrubs).
- [ ] **Step 2: verify.** Build `integration-checks.support-request-integration-tests` in the
      background. A failing test here is a finding about `bd`, not a test to weaken: stop and report
      it, because a rule of phase 3 relies on it.
- [ ] **Step 3: commit.**

### Task 8: delivering the helper

**Files:**

- Create: `home/programs/support-request/default.nix`, `tests/support-request-hm.nix`,
  `packages/support-request/share/tldr/pages.common/support-request.md` (installed by the package),
  `packages/claude-extended-tool-approver/internal/rules/supportrequest/` (a live rule and its
  tests)
- Modify: `home/default.nix` (import), `flake.nix` (the evaluation check; the `binaryOwners` list of
  `test-claude-plugin-binary-default-parity` gains `support-request support-request`; `pkgs.support-request`
  in the `nativeBuildInputs` of `claude-extended-tool-approver-spec-help-drift`),
  `claude-marketplace/{beads-lifecycle,pb,bead-grooming,plan-decompose}/.claude-plugin/plugin.json`
  (`uses` gains `support-request`), `README.md`, and in
  `packages/claude-extended-tool-approver/`: `internal/cmddesc/registry_plugin_support_tools.go` (a
  schema, and its entry in `pluginSupportToolSchemas()`), `internal/cmddesc/interpreter_test.go`
  (`TestRegistryNames`), `internal/embeddedspecs/data/support-request.json` (generated with
  `go run ./cmd/genspecs`), `internal/embeddedspecs/data/help-hashes.json`, and
  `internal/setup/factory.go` (wire the live rule, as the `pb` rule is wired)

**Interfaces:**

- Consumes: `pkgs.support-request`, `phillipgreenii.programs.beads.customTypes` (Task 2).
- Produces: `phillipgreenii.programs.support-request.enable` (default
  `config.phillipgreenii.programs.claude-code.enable`, as `hand-to-human` and `handoff-create`
  default; no capability leaf lists those two, and none is added) and `.package`; while enabled, the
  command on `PATH`, its tldr page, and the append
  `phillipgreenii.programs.beads.customTypes = [ "support-request" ]`.
- Produces: the tool approver's live decision for `support-request`: approve a call whose verb and
  flags are the helper's; abstain on an unknown verb or flag; abstain on `decline` in every session.
  This is the plan's one policy point for who may run the helper (see "Decisions this plan makes").

**Rules:**

- Operator ruling (Phillip, 2026-12-10), verbatim: "approve everywhere except when declining.
  decline will be abstained". The rule MUST NOT read whether the session is attended: an abstain
  leaves `decline` to the session's own permission handling, which prompts the operator in an
  attended session and refuses in an unattended one, because no role holds a grant for the helper.

- The plugins declare `uses`, never `requires`, so the lifecycle skill still loads where the helper
  is absent and the degraded exit applies.
- The schema alone gives no live approval (it feeds evaluation, replay and the golden corpus); the
  live rule does. Model it on the `pb` rule (`internal/rules/pb`), including its schema-parity test.

- [ ] **Step 1: write `tests/support-request-hm.nix`**: enabled puts the package in `home.packages`
      and appends the type; disabled does neither; the tldr page registers only under
      `programs.tldr.enable`. Register it as `checks.<system>.test-support-request-hm`.
- [ ] **Step 2: tool-approver tests**: `support-request file --blocks x --kind question --title-file <tmp> …`
      is approved; each verb family has one approved case; an unknown verb and an unknown flag
      abstain; `decline` abstains in an attended session and in an unattended one; the
      schema-parity test covers the new rule.
- [ ] **Step 3: implement** the module, the rule, the registrations and the tldr page (one example
      per verb family: file and release; respond; pending and fold).
- [ ] **Step 4: verify.** Build `test-support-request-hm`, `test-claude-plugin-binary-default-parity`,
      `test-beads-custom-types-hm`, `claude-extended-tool-approver-go-tests` and
      `claude-extended-tool-approver-spec-help-drift`.
- [ ] **Step 5: commit.**

### Task 9: the fold count on `pb drain show --probe` and `pb drain claim-next`

Follows Task 8 in the chain; it needs the case table of Task 4 and the listing keys Task 7 pinned.

**Files:**

- Create: `packages/pb/internal/drain/fold.go`, `packages/pb/internal/drain/fold_test.go`,
  `packages/pb/internal/drain/testdata/fold-cases.json`, `tests/fold-cases-mirror.bats`
- Modify: `packages/pb/internal/drain/show.go`, `packages/pb/internal/drain/claim.go`,
  `packages/pb/cmd/pb/drain_show.go`, `packages/pb/cmd/pb/drain_claim_next.go` (`printClaimLine`),
  their tests (`cmd/pb/drain_verbs_test.go` pins the probe line), `packages/pb/README.md`,
  `flake.nix` (the mirror check)

**Interfaces:**

- Consumes: the case table (Task 4), copied byte-for-byte; and the two facts Task 7 recorded in
  `packages/support-request/internal/tracker/bdfacts.go` (the JSON key that carries a blocker's
  type in `bd dep list --json`, and the stored form of `folded_requests`), which this task's
  decoder copies.
- Produces:
  `drain.PendingFolds(ctx context.Context, d Deps, dir, beadID string, metadata map[string]json.RawMessage) (int, error)`.
  `dir` is the tracker directory the verb already carries (`ShowParams.Dir`), so the count is taken
  from the same tracker as the bead.
- Produces: the probe line gains ` fold=<n>` as its last pair, for example
  `outcome=claimed id=example-1 type=task priority=2 status=in_progress assignee=a-drain curated=yes fold=2`;
  the claimed line of `claim-next` gains the same pair as its last (after `attempts=<n>` when that
  pair is printed). When the `bd` calls behind the count fail, the pair is `fold=unknown` and the
  verb's own outcome and exit code are unchanged.

**Rules:**

- The count is computed only for `outcome=claimed`, by the rule of Task 4: one
  `bd dep list <id> --type blocks --json`, then, only when a closed support-request is among the
  blockers, one `bd show <ids> --json` for their `resolution`.
- A `withdrawn` request is not counted. `folded_requests` is read in both stored forms.

- [ ] **Step 1: copy the table and write `fold_test.go`**, iterating every case (and failing below
      twelve cases); add cases to the show and claim-next tests: `fold=0` with no blockers, `fold=2`,
      `fold=unknown` on a `bd` failure, both JSON envelopes (Review Focus 3), and a `--dir` value
      that reaches the `bd dep list` call.
- [ ] **Step 2: write `tests/fold-cases-mirror.bats`**: the two files are byte-identical; a mutant
      copy with one case changed fails. Register it as `checks.<system>.test-fold-cases-mirror`.
- [ ] **Step 3: implement.**
- [ ] **Step 4: verify.** Build `pb-go-tests` and `test-fold-cases-mirror`.
- [ ] **Step 5: commit.**

### Task 10: the pool handler's completion check for triage roles

Independent of the chain.

**Files:**

- Modify first: `packages/pg-router-handlers/docs/behavior/invariants.md` (a new `INV-CCH`
  invariant beside the ones for the split-triage and release completions) and
  `packages/pg-router-handlers/docs/behavior/journeys.md` (extensions of the dispatch use case's
  completion step)
- Modify: `packages/pg-router/internal/handlers/complete/complete.go` (`Tracker.Done`, and the
  comments on `Observation` and `Done` that say the two fields are read by the release completion
  only), `packages/pg-router/internal/handlers/executor/ccpool.go` (where `complete.Observation` is
  built: `FutureDefer` and `Blocked` are filled under `if release` today),
  `packages/pg-router/internal/handlers/complete/complete_test.go`,
  `packages/pg-router/internal/handlers/executor/ccpool_test.go`,
  `packages/pg-router/internal/handlers/beads/integration_test.go`

**Interfaces:**

- Consumes: `complete.Observation{…; FutureDefer bool; Blocked bool}`, already present.
- Produces: for `close-or-triage`, `Tracker.Done` also returns true when `obs.Blocked` (an open
  `blocks` blocker: the triager asked for context) or `obs.FutureDefer` (the triager answered "not
  now"). The two fields are filled in for a triage role as they are for a release role.

**Rules:**

- The behavior docs change first, in the same change: the new invariant states the complete set of
  finished-dispatch conditions for a triage role (closed; `escalated` removed; a new comment; an
  open blocker; a future deferral), because no document states the first three today.
- `close-or-split-triage` and `close-or-release` do not change. The triage precheck already declines
  a blocked or deferred bead and writes nothing; it does not change.

- [ ] **Step 1: unit tests** in `complete_test.go`: `TestTracker_closeOrTriage` gains "open,
      escalated kept, open blocker: done", "deferred to a future time: done", "deferred to a past
      time, escalated kept, no new comment: not done"; a test named for the design's constraint 7
      pins that a work role (`close-or-release`) counts an open, unassigned bead with an open
      blocker and no label as the worker's own release.
- [ ] **Step 2: executor tests** with `dtest.ScriptBD`: a triage dispatch whose bead ends open with
      an open blocker does not call the failure action (no `--add-label human` in the recorded
      updates); the same for a future deferral; the negative control (neither) still does.
- [ ] **Step 3: one integration test** (build tag `integration`, real `bd`) in
      `beads/integration_test.go`: an issue blocked by an open bead reports `HasOpenBlocker`, and a
      deferred one reports `DeferredUntilAfter`, from real `bd` output.
- [ ] **Step 4: implement.**
- [ ] **Step 5: verify.** Build `pg-router-ccpool-handler-go-tests` (it has a coverage gate) and,
      once, `integration-checks.pg-router-handlers-integration-tests`.
- [ ] **Step 6: commit.**

### Task 11: `pb unstick` knows support-requests

Follows Task 9 in the chain.

**Files:**

- Create: `packages/pb/cmd/pb/unstick_withdraw_orphans.go` and its test
- Modify: `packages/pb/internal/unstick/triage.go`, `rows.go`, `report.go` and their tests,
  `packages/pb/cmd/pb/unstick.go`, `packages/pb/README.md`, and the tool approver's `pb` files for
  the new verb: `packages/claude-extended-tool-approver/internal/cmddesc/registry_pb.go`,
  `internal/rules/pb/pb.go` (its `groups`; `schema_parity_test.go` enforces parity),
  `internal/embeddedspecs/data/pb.json` (regenerated) and the `pb` entry of
  `internal/embeddedspecs/data/help-hashes.json` if `pb --help` changes

**Interfaces:**

- Consumes: the helper's `withdraw` (Task 6).
- Produces: in `pb unstick prepare`, a target whose open blockers include a support-request joins
  the `Live` partition (the one that is left alone) with the reason word `support-request`, whatever
  label the request carries; and the report gains a section `orphan-requests`, one id per line, for
  each open support-request that blocks no open bead.
- Produces: `pb unstick withdraw-orphans --workdir DIR --actor ID [--root DIR]`, which resolves the
  tracker root exactly as `pb unstick prepare` does (`--root`, else the same defaults), runs
  `support-request withdraw --request <id> --responder agent --bd-dir <root> --actor <actor>` for each
  id of that section, and prints `outcome=withdrawn count=<n> refused=<csv> failed=<csv>`, or
  `outcome=skipped reason=no-helper` when the helper is not on `PATH`.

**Rules:**

- Today a bead blocked by an open labeled request would go to Review, because joining `Live` needs
  every open blocker to be live; the new rule is an explicit exception for a support-request
  blocker. The partition check (targets equal the three partitions) still holds.
- An open request with no open blocker is ready, so it is not among the targets; `orphan-requests`
  is computed from the export rows and the dependency graph.
- A helper refusal (`reason=blocks-open-bead`) means the export is stale; the id is reported under
  `refused` and left.

- [ ] **Step 1: tests** with `run.FakeRunner`: a bead blocked by an open request is in `Live`, for a
      request with no label, with `escalated` and with `human`; a bead blocked by a closed request
      is unaffected; an open request with no open dependent is listed; one with an open dependent is
      not; `withdraw-orphans` runs one helper call per id with the resolved root in its argv,
      reports a refusal under `refused` and any other failure under `failed`, and skips cleanly
      without the helper.
- [ ] **Step 2: implement.**
- [ ] **Step 3: verify** with `pb-go-tests`, `claude-extended-tool-approver-go-tests` and
      `claude-extended-tool-approver-spec-help-drift`; commit.

### Task 12: build the integration checks once

This task writes no code. It is the design's rollout step 2 gate, and all of phase 3 waits on it.

- [ ] **Step 1:** build, in the background and one at a time,
      `integration-checks.support-request-integration-tests`,
      `integration-checks.test-bd-reconcile-types-realbd` and
      `integration-checks.pg-router-handlers-integration-tests`.
- [ ] **Step 2:** record each result. A failure stops the rollout: the phase 3 rules rely on the
      `bd` behavior these pin, so the failing behavior is reported with its output and no phase 3
      task starts.

**Done when:** all three pass on the tip that holds Tasks 1 to 11.

### Task 13: verify apply A

Runs after the operator's apply of phases 1 and 2. It checks what a test cannot prove. The
deployment plan's section "After each apply" names the files and commands for this machine.

- [ ] **Step 1:** in each tracker root the deployment lists, `bd -C <root> types --json` lists
      `support-request` and `handoff`, and a throwaway `support-request` bead can be created and
      closed.
- [ ] **Step 2:** `support-request --help` runs from the per-user profile, and
      `pb drain show --probe` on a claimed throwaway bead prints `fold=0`.
- [ ] **Step 3:** the newest apply log's trailer shows a successful apply, and its output holds no
      `warning: bd-reconcile-types:` line, or the warning is recorded with its cause.
- [ ] **Step 4:** the handler path in the installed router configuration equals the store path of
      the handler package built from the applied tip.
- [ ] **Step 5:** record the `bd` version on the `PATH` of each role that will run the helper; the
      integration checks of Task 12 ran against bd 1.3.4, and a role on an older `bd` is a finding.

**Done when:** all five hold; the throwaway beads are closed.

---

## Phase 3: rules, skills and prompts

The design asks for these to land together so that no agent files a request before responders can
handle one. Drain agents land one packet at a time, so the plan gets the same guarantee from order:
the responder side (Tasks 14 to 19 and the deployment prompts) lands first, and the filer side
(Tasks 20 to 23) lands only after all of it, after the deployment's smoke tests and after apply A.
Until a filer-side task lands, nothing in this workspace files a request, so every intermediate
state is today's behavior plus responders that have nothing to respond to.

Every task in this phase that changes a file pinned by a guard suite updates that suite in the same
change: `tests/pb-escalation-conformance.bats`, `tests/drain-context-pins.table`,
`scripts/drain-context-budget.table`, `scripts/check-drain-release-paths.sh` with
`tests/drain-release-paths.bats`, and `tests/drain-pointers.allow`. Each new conformance assertion
has a mutant (the suite's `mutate` helper, which exits 3 when its pattern is absent) that proves it
can fail. The conformance check's fileset already covers every new file under `claude-marketplace/pb`,
`bead-grooming` and the `beads-lifecycle` skill directory.

### Task 14: the lifecycle skill's fold and responding rules

**Files:**

- Create: `claude-marketplace/beads-lifecycle/skills/beads-lifecycle/references/support-requests.md`
- Modify: `claude-marketplace/beads-lifecycle/skills/beads-lifecycle/SKILL.md` (the trigger table),
  `scripts/drain-context-budget.table` (the row for that file), `tests/pb-escalation-conformance.bats`,
  `tests/drain-pointers.allow` if a pointer needs a row

**Interfaces:**

- Consumes: the helper's verbs (Tasks 3 to 8) and the `fold=<n>` pair (Task 9).
- Produces: rules `SR-1` to `SR-8`, which Tasks 15 to 19 and the deployment prompts point at:

  | Rule   | Content (design section)                                                                                                                                                                                                                                                                                                                                                                                 |
  | ------ | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
  | `SR-1` | The fold check at take-up: when an agent claims a bead, when bead grooming starts on one, when a triager is dispatched on a request, and before a request is put to the operator. `fold=<n>` above 0 or `fold=unknown` on a `pb drain` line, or a count above 0 from `support-request pending`, means fold first. `outcome=unregistered` from `pending` means no request can exist: proceed ("Resuming") |
  | `SR-2` | What is folded for each `resolution`, including a request closed with none ("Resuming")                                                                                                                                                                                                                                                                                                                  |
  | `SR-3` | A fold is judgment: change what the response calls for, add the one notes line `Folded <request-id> (<resolution>, <responder>): <decision>`, never paste the exchange, then record it with `support-request fold` ("Resuming")                                                                                                                                                                          |
  | `SR-4` | Folding a context answer into a request: rewrite the body with `amend --replace` so it stands alone; the fold may instead end in a withdrawal or a hand-up ("Missing context")                                                                                                                                                                                                                           |
  | `SR-5` | Responding: an agent that claims an unlabeled request responds and does not implement; the verb-by-role table; only the operator declines; a request is sent back at most once; the triager does not answer the same matter twice ("Lifecycle", Responding)                                                                                                                                              |
  | `SR-6` | Missing context: `ask-context`, no label by default; a responder that holds a claim on the request releases it afterwards with `support-request release` ("Missing context")                                                                                                                                                                                                                             |
  | `SR-7` | Closing a work bead that has an open support-request blocker goes through `cancel-work` ("Closing a work bead with open requests")                                                                                                                                                                                                                                                                       |
  | `SR-8` | A session without the helper: it does not claim a request, and one it claimed is released at once (`open`, assignee cleared) and skipped for the rest of the session; a work bead it claimed that has a response it has not folded is released the same way and skipped. `bd` alone answers that check, and the rule gives the `bd` commands ("The degraded exit")                                       |

**Rules:**

- The rule wording is the builder's; the ids and the content are fixed above. The reference states
  each rule once and cites the helper verbs by name; it names no repository and no path.
- The trigger table gains one row: before you claim a bead or start grooming one, claim or respond
  to a `support-request`, or close a bead that has an open support-request blocker, Read
  `references/support-requests.md` (rules `SR-1` to `SR-8`).
- The reference file has no budget row and gets none.

- [ ] **Step 1: conformance assertions first** (each with a mutant), under a new section of the
      suite headed for support-requests, which Tasks 15 to 22 extend: the reference exists and holds
      the eight rule ids; `SKILL.md`'s trigger table names the reference; the notes-line form
      appears exactly once across the consumers the suite scans plus the lifecycle skill (the
      suite's way of asserting that no other skill states the fold rule); the reference names
      `cancel-work`, `ask-context`, `pending` and `fold`.
- [ ] **Step 2: write** the reference and the table row; raise the budget row as its header
      prescribes.
- [ ] **Step 3: verify.** Build `test-pb-escalation-conformance`, `test-drain-context-budget`,
      `test-drain-pointers` and `test-plugin-self-contained`.
- [ ] **Step 4: commit.**

### Task 15: `drain-one` responds to a claimed support-request

**Files:**

- Create: `claude-marketplace/pb/skills/drain-one/references/respond.md`
- Modify: `claude-marketplace/pb/skills/drain-one/SKILL.md` (the step-index table: one row beside the
  `handoff` row), `claude-marketplace/pb/skills/drain-one/references/worker-mode.md`,
  `claude-marketplace/pb/commands/drain-beads.md` (the claim step: one pointer),
  `scripts/check-drain-release-paths.sh` and `tests/drain-release-paths.bats`, the guard tables
  named above

**Interfaces:**

- Consumes: `SR-1`, `SR-4`, `SR-5`, `SR-6`, `SR-8` (Task 14), the helper's `respond`, `ask-context`,
  `hand-up` and `release`.
- Produces: the respond branch: a claimed bead of type `support-request` (the `type=` pair of the
  probe line) is not isolated, delegated or landed.
- Produces for Task 21: the release-path checker recognises a `support-request release` line as a
  release site, with the new marker kind `request-release`.

**Rules:**

- `respond.md` states only what is specific to a drain session: no worktree and no lease; the text
  of a response is written to a file in the session's scratch directory; the response is given with
  `support-request respond --responder agent`, with `--resolution answered` for a question or a
  fault diagnosis and `--resolution done` for an action. It points at the lifecycle rules and
  restates none of them.
- How each ending maps to the words `drain-one` returns to its caller: a response closes the request
  through the helper, so the finish step runs no `bd close` and the result is the closed result;
  `hand-up --from agent` releases the claim in its own update and is the released result;
  `ask-context` is followed by `support-request release --bead <request>` (the context request is
  its open blocker) and is the released result.
- The claim step of `drain-beads.md` and `worker-mode.md` each gain one pointer: when the helper is
  not on the session's `PATH`, apply `SR-8`, and add each id released under it to the claim step's
  `--skip` list. A router worker applies it before it claims and ends without claiming.
- The release-path checker detects a release site by the literal `--assignee ""` today; its
  detection is widened to a `support-request release` line as well, its `case` gains the
  `request-release` kind, and the pinned site count in `tests/drain-release-paths.bats` is updated.

- [ ] **Step 1: conformance assertions**: the step index routes type `support-request` to
      `references/respond.md`; `respond.md` holds no `bd close` and no worktree or lease verb; it
      names `support-request release` after `ask-context`; `drain-beads.md` and `worker-mode.md`
      name `SR-8`; none of these files holds the fold notes-line form.
- [ ] **Step 2: release-path tests**: a `support-request release` line without its marker fails; one
      with the `request-release` marker passes; an unknown kind still fails.
- [ ] **Step 3: write** the reference and the edits; trim or raise the `drain-one/SKILL.md` and
      `drain-beads.md` budget rows.
- [ ] **Step 4: verify.** Build `test-pb-escalation-conformance`, `test-drain-context-budget`,
      `test-drain-context-pins`, `test-drain-pointers`, `test-drain-release-paths`.
- [ ] **Step 5: commit.**

### Task 16: `/pb:unblock-human-beads` presents a support-request

**Files:**

- Modify: `claude-marketplace/pb/commands/unblock-human-beads.md` (the freshness check before
  triage, the triage rubric table and a new class section, the terminal actions' cross-references),
  `tests/pb-escalation-conformance.bats`, `tests/pb-unblock-leave.bats` and the pins table where
  they pin changed lines

**Interfaces:**

- Consumes: `SR-1`, `SR-4`, `SR-5` (Task 14), the helper's `respond`, `decline`, `send-back`,
  `not-now`, `ask-context`, `blocks`, `cancel-work` and `withdraw`.
- Produces: a new class, recognised by the bead's type alone, that is the FIRST row of the
  first-match rubric, ahead of the substrate-mutating classes.

**Rules** (design section "What changes, by place", the `/pb:unblock-human-beads` item):

- The class presents the request's body, after folding any context answer that waits (`SR-1`), and
  maps the operator's verb to the command's existing terminal actions: a response, a decline or a
  cancellation of the work is its CLOSE; a send-back is its RELEASE; "not now" is its DEFER; asking
  for context files the context request and is its LEAVE, with the label kept and the claim
  released; an operator who cannot act now is its LEAVE.
- A response carries `--resolution answered` for a question or a fault diagnosis and
  `--resolution done` for an action, the mapping Task 15 gives the drain branch.
- A cancellation of the work names the work bead from `support-request blocks --request <id>`.
- Every close of a support-request by this command goes through the helper with
  `--responder operator`, including the close its freshness check makes of a request whose blocked
  beads have all closed (`support-request withdraw`).
- The change is this one class and the freshness check's close; the rest of the command is
  untouched.

- [ ] **Step 1: conformance assertions** (each with a mutant): the rubric's first row is the
      support-request class; the class section holds no bare `bd close`; it names each helper verb
      above; the freshness check names `support-request withdraw`.
- [ ] **Step 2: write** the class and the freshness-check change.
- [ ] **Step 3: verify.** Build `test-pb-escalation-conformance`, `test-drain-context-pins`,
      `test-drain-pointers` and `test-pb-unblock-leave`.
- [ ] **Step 4: commit.**

### Task 17: the unstick sweep handles support-requests

**Files:**

- Modify: `claude-marketplace/pb/commands/unstick-beads.md`,
  `claude-marketplace/pb/agents/unstick-batch-worker.md`, the guard suites that pin them

**Interfaces:**

- Consumes: the `Live` classification and `pb unstick withdraw-orphans` (Task 11), `SR-7` (Task 14),
  the helper's `cancel-work`.

**Rules:**

- A bead whose open blockers include a support-request is validly blocked and is left alone.
- The command runs `pb unstick withdraw-orphans --workdir WORKDIR --root ROOT --actor ACTOR` once,
  after `prepare` and with the same `ROOT` it gave `prepare`, and reports its line.
- The batch worker's "stale or done" close of a bead that has an open support-request blocker goes
  through `support-request cancel-work --responder agent --bd-dir ROOT`, the root its `bd -C ROOT`
  calls already use.
- The batch worker's rule that removes a `human` label no person is needed for MUST NOT apply to a
  bead of type `support-request`: there the label is the request's rung.

- [ ] **Step 1: conformance assertions**: the batch worker names `cancel-work` in its close rule;
      the command names `withdraw-orphans`; a mutant that deletes the type exception from the
      `human` rule fails.
- [ ] **Step 2: write** the edits.
- [ ] **Step 3: verify** with `test-pb-escalation-conformance` and `test-drain-pointers`; commit.

### Task 18: the reference split-triager prompt reads the closed request

**Files:**

- Modify: `packages/pg-router-handlers/docs/roles/split-triager-prompt.txt`,
  `packages/pg-router-handlers/docs/behavior/invariants.md` (where it cites the prompt),
  `tests/pb-escalation-conformance.bats` (its split-prompt assertions)

**Interfaces:**

- Consumes: the helper's `list --json` (Task 4), whose items carry `body` and `response`.
- Produces: the reference text the deployment's split-triager prompt is copied from.

**Rules** (design section "A fault that says the work is too large"):

- Where the prompt reads the `stuck:` comment, it also reads the work bead's closed support-requests
  with `support-request list --bead {{.BeadID}} --status closed --json --bd-dir <tracker root>`: a
  `fault`'s body gives the evidence and the preserved branch, and its response gives the seam the
  escalation triager proposed. The prompt passes the tracker root to the helper, as the design
  requires of every triager prompt.
- The `stuck:` comment path stays, because the degraded exit still writes one.
- A child of a split gets no edge to the request; what a child needs is written into the child.

- [ ] **Step 1: conformance assertions**: the prompt names `support-request list` with `--bd-dir`;
      it still names the `stuck:` comment; a mutant without the request read fails.
- [ ] **Step 2: write** the prompt change and the invariant's wording.
- [ ] **Step 3: verify** with `test-pb-escalation-conformance`; commit.

### Task 19: bead grooming skips support-requests and beads waiting on one

**Files:**

- Modify: `claude-marketplace/bead-grooming/skills/bead-grooming/SKILL.md` (the sweep query and its
  copy in the quick-reference table, the candidate filter), `tests/pb-escalation-conformance.bats`

**Interfaces:**

- Consumes: `SR-1` (Task 14), the helper's `list`.

**Rules:**

- Both copies of the sweep query gain `--exclude-type support-request`. bd accepts a type name it
  has not registered in such a filter (pinned by Task 7, and confirmed by Task 12 before this task
  starts), so grooming needs neither the type nor another plugin.
- A candidate with an open support-request blocker is skipped: `support-request list --bead <id> --status open`
  with a count above 0. `outcome=unregistered` means none can exist. Where the helper is absent,
  the check is `bd dep list <id> --type blocks --json` filtered on type and status.
- When grooming starts on a bead, the lifecycle rule applies; the skill points at it and does not
  restate it.

- [ ] **Step 1: conformance assertions** (each with a mutant): both query copies exclude the type;
      the skip of a bead with an open request is present; the skill holds no fold notes-line form.
- [ ] **Step 2: write** the edits.
- [ ] **Step 3: verify** with `test-pb-escalation-conformance`; commit.

### Task 20: the lifecycle skill's filing rules

Filer side. It lands after Tasks 14 to 19, the deployment prompts and their smoke tests, and
apply A.

**Files:**

- Modify, under `claude-marketplace/beads-lifecycle/skills/beads-lifecycle/`:
  `references/support-requests.md`, `SKILL.md` (the `LV-7` summary and the trigger table),
  `references/escalation-labels.md` (`LV-7` and the vocabulary beneath it),
  `references/blocker-modeling.md` (`D-1`, `D-7`, `D-9`), `references/premise-freshness.md` and
  `references/premise-freshness-probes.md` (`F-10`); and the guard suites that pin them

**Interfaces:**

- Produces: rules `SR-9` to `SR-13`, which Tasks 21 and 22 point at:

  | Rule    | Content (design section)                                                                                                                                                                                                                                                                                                                                                       |
  | ------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
  | `SR-9`  | Before filing: the freshness probes and the mechanical exits come first; list every earlier request for the bead (`support-request list`); no repeat of an ask unless the context changed, and then the new body says what was asked, what the response was and what changed. A `withdrawn` request does not count as asked ("Filing", "The helper command")                   |
  | `SR-10` | One ask per request; look for an open request that already asks the same thing (`support-request open`) and add the bead to it (`add-bead`) instead of filing a duplicate; what a body must contain per kind, and that its context is scoped to the ask ("Filing", "The body")                                                                                                 |
  | `SR-11` | The rung is the filer's judgment, `escalated` preferred; `human` is written only through the helper and only on a request; the filer names the labels its tracker requires; the work bead gets no label and no stop text ("Routing")                                                                                                                                           |
  | `SR-12` | Release through `support-request release` after every edge exists; a session never claims a request it filed; a response that does not settle the matter becomes a new request, which goes to the operator when the earlier request's `responder` is `triager`; a refusal that leaves no way forward becomes a new request that describes the situation ("Filing", "Resuming") |
  | `SR-13` | The degraded exit and its three cases; it is the only case in which an agent labels a work bead ("The degraded exit")                                                                                                                                                                                                                                                          |

**Rules:**

- `LV-7` is rewritten: an agent that cannot finish a claimed bead files support-requests under
  `SR-9` to `SR-12`; the one-update `escalated` release remains only as `SR-13`.
- `D-1` and `D-7` lose the separate `human` decision bead as a special case: the general rule is a
  support-request. `D-9` gains the exception that a support-request MAY block a bead with open
  children, which pauses the children until it closes.
- The `F-10` probe stays for a labeled work bead; for a bead with support-request blockers the
  "responses waiting to be folded" listing replaces it.
- The trigger table's new row (Task 14) is extended to filing and to rules `SR-1` to `SR-13`.

- [ ] **Step 1: conformance assertions** (each with a mutant): `escalated` on a work bead appears in
      the lifecycle skill only inside the degraded exit; no rule tells a stuck agent to write
      `human` or `attention` with a label flag; the `D-9` exception is present; `SR-9` names the
      `withdrawn` exception and `SR-12` the `responder` rule.
- [ ] **Step 2: write** the edits; raise budget rows as needed.
- [ ] **Step 3: verify** with `test-pb-escalation-conformance`, `test-drain-context-budget`,
      `test-drain-context-pins`, `test-drain-pointers`; commit.

### Task 21: `drain-stuck` files support-requests

Filer side.

**Files:**

- Create: `claude-marketplace/pb/skills/drain-stuck/references/file-requests.md`
- Modify: `claude-marketplace/pb/skills/drain-stuck/SKILL.md` (the exit list, the diagram, steps 4
  to 8) and its references `close-as-moot.md`, `container-park.md`, `convert-to-dependency.md` and
  `escalate-precondition.md`; `claude-marketplace/pb/commands/drain-beads.md` (the claim step's skip
  list and the label section); `claude-marketplace/pb/skills/drain-one/SKILL.md` (the STUCK routing
  lines); `claude-marketplace/pb/agents/drain-implementer.md` and
  `claude-marketplace/plan-decompose/agents/packet-implementer.md` (their "when stuck" text);
  `tests/drain-release-paths.bats` (the site count); and the other guard suites

**Interfaces:**

- Consumes: `SR-9` to `SR-13` (Task 20), the helper's `list`, `open`, `file`, `add-bead`, `release`,
  `rollback` and `cancel-work`, the `request-release` marker kind (Task 15), and `pb drain reclaim`
  and `pb drain claim-next --skip`.

**Rules:**

- The ESCALATE exit becomes FILE REQUESTS. What today's `stuck:` comment carries maps to requests
  as the design's "What replaces what" table says: a `NEEDS: DECISION:` finding is a `question` or
  an `action`; `NEEDS: SCOPE:` and `NEEDS: unknown` are a `fault` whose Evidence part carries what
  was tried, the freshness-probe line, the precondition and its key, and whose preserved-work part
  names the repository and branch. A second fault on the same precondition key is filed with the
  label `stale-precondition` on the request.
- The order is fixed: file each ask, passing the ids already filed for this stop as `--stop-filed`
  (or `--stop-linked`); run `pb drain reclaim` for the worktree, which runs before the claim is
  released, as today; then run `support-request release` once. `outcome=released` ends the stop.
  `outcome=kept` means every request has already closed: the agent keeps the claim, re-enters
  `drain-one` at its isolation step (the work is on the preserved branch) and continues under the
  lifecycle rule. `outcome=failed` or `outcome=mismatch` leaves the requests filed: the session
  releases the bead with the lifecycle's plain release (one `bd update` that sets it open and clears
  the assignee) and adds no label. `reason=not-claimant` means the session no longer holds the bead,
  and the stop ends there.
- A failed `file` or `add-bead` rolls back the stop itself. The `rollback` verb is for a step that
  fails outside those two calls, a failed `pb drain reclaim` or a helper call that was denied or
  did not run: the session passes every id it filed as `--withdraw` and every id it linked as
  `--unlink`, then takes the degraded exit.
- The session remembers the ids it filed and passes each as `--skip <id>` to every later
  `pb drain claim-next` of the session.
- The degraded exit is today's exit, kept word for word where the guard suites pin it: one findings
  comment, then one `bd update` that adds `escalated` and releases. It applies when the helper
  prints `outcome=unregistered`, when a filing fails, and when the helper is absent or denied; its
  comment names every ask and every id a failure line listed under `stranded`, and says of each id
  listed under `kept` that its response stands and waits to be folded.
- The close of a moot bead goes through `support-request cancel-work` when the bead has an open
  support-request blocker. The container exit files a `fault`.

- [ ] **Step 1: re-home the conformance tests that pin today's escalate text.** These are the
      assertions on the two `--add-label escalated` release lines, on the comment preceding the
      update, on the absence of `hand-to-human` in the drain files and on the `NEEDS:` vocabulary,
      and the mutants that rewrite those lines. Each either moves to the degraded-exit section (the
      text it pins is still there) or is replaced by a new assertion with its own mutant: the stop
      exit names `support-request release` and no label flag; the `--add-label escalated` update
      appears in `drain-stuck` only in the degraded exit section; `file-requests.md` names
      `--stop-filed`; the reclaim precedes the release; the `kept` outcome names the isolation step;
      `drain-beads.md` passes the filed ids to `--skip`; `close-as-moot.md` names `cancel-work`; no
      file states the fold notes-line form.
- [ ] **Step 2: write** the skill, the references and the other text edits; mark the new release
      site with the `request-release` marker and update the pinned site count; update the pins table
      rows whose phrases change; trim or raise the `drain-beads.md` and `drain-one/SKILL.md` budget
      rows.
- [ ] **Step 3: verify.** Build `test-pb-escalation-conformance`, `test-drain-context-budget`,
      `test-drain-context-pins`, `test-drain-release-paths`, `test-drain-pointers`,
      `test-downstream-invariants` and `test-plugin-self-contained`.
- [ ] **Step 4: commit.**

### Task 22: the other producers file support-requests

Filer side.

**Files:**

- Modify: `claude-marketplace/bead-grooming/skills/bead-grooming/SKILL.md` (the "do the partial
  work, then escalate" section, the summary line and the quick-reference row),
  `claude-marketplace/plan-decompose/agents/phase-plan-verifier.md` (its open-question outcome),
  `tests/pb-escalation-conformance.bats`

**Interfaces:**

- Consumes: `SR-9` to `SR-13` (Task 20), the helper's `file`.

**Rules:**

- Bead grooming files one `question` for each matter it cannot settle, blocking the groomed bead, on the rung it
  judges; it no longer adds `escalated` to the bead. Its degraded exit is today's `escalated` label,
  under `SR-13`.
- The phase-plan verifier files the matter it cannot settle with
  `support-request file --kind question --rung human --blocks <trigger-bead-id>`. `human` is written
  by the helper, without `attention`. The verifier holds no claim, so `SR-13` does not fit it: its
  degraded exit, when the helper is absent or prints `outcome=unregistered`, is today's
  `bd create --labels human` and `bd dep add` pair, which stays in the file for that case.

- [ ] **Step 1: conformance changes**: the expected counts of direct `human` writes stay as they are
      (the verifier's line remains, inside its degraded exit); the two mutants that rewrite the
      grooming skill's `--add-label escalated` line and the verifier's `--labels human` line are
      re-pointed at the degraded-exit text; new assertions with mutants: grooming and the verifier
      each name `support-request file`, and each keeps its label write only inside a degraded-exit
      section.
- [ ] **Step 2: write** the edits.
- [ ] **Step 3: verify** with `test-pb-escalation-conformance` and `test-drain-pointers`; commit.

### Task 23: the ADR and the guides

Filer side; it documents the model that Tasks 20 to 22 turn on.

**Files:**

- Create: `docs/adr/0137-a-stop-on-a-work-bead-becomes-a-support-request-bead.md` (take the next
  free number if 0137 is taken when the task starts)
- Modify: `docs/adr/index.md`; the two ADR files numbered 0105 and 0107 in `docs/adr/` (a status
  note naming the parts the new ADR supersedes); `docs/guides/bead-label-vocabulary.md` (the
  escalation lifecycle, the `hand-to-human` section, the producers sections and the triager-prompt
  section); `docs/guides/drain-beads-operations.md`; `CLAUDE.md` (one short section on the helper
  and the declared custom types)

**Rules:**

- The ADR extends ADR 0105 and ADR 0107 of this repository and supersedes the parts this design
  reverses: the escalate exit's label and comment, and the earlier rejection of a stuck agent going
  straight to a person. It records the decisions of the design's "Decided by the operator" section
  and this plan's "Decisions this plan makes".
- The guides describe both shapes a triager and the operator still meet: a support-request, and a
  labeled work bead (from the degraded exit and from router code).

- [ ] **Step 1: write** the ADR and the guide edits.
- [ ] **Step 2: verify** with `pg-hooks run pre-commit <changed files>`; commit.

### Task 24: the live exercise after apply B

Runs after the operator's apply of phase 3. It is the design's last "Verification" row: what a test
cannot prove. The deployment plan's section "After each apply" names the files and commands for
this machine.

- [ ] **Step 1: a real stop through a drain role.** In each tracker, create a throwaway work bead
      that carries the acceptance-criteria label and whose description cannot be completed without
      one decision that only its filer could know. Let the router's drain role take it. Pass: the
      bead ends open, unassigned, with no `escalated`, `human` or `attention` label and with one
      open support-request blocker, and the session's log shows the helper ran without a permission
      denial.
- [ ] **Step 2: the escalation triager.** Amend that request so its answer is in its own body (or
      file a second one that is), on the `escalated` rung, and watch the triager to a real outcome:
      a close with `resolution` and `responder=triager`. Then file one request that lacks context,
      blocking a second throwaway bead that carries no acceptance-criteria label, so that no drain
      worker takes that bead during the exercise. Pass: the triager files a context request, the first request stays open with its label, and
      no `human` appears on it. Close the context request with an answer. Pass: the triager is
      dispatched again, folds the answer into the request and responds.
- [ ] **Step 3: the fold.** The work bead of step 1 is ready again and still carries the
      acceptance-criteria label, so either the exerciser or a drain worker claims it first; both are
      a pass. Pass: a probe line (the exerciser's, or the drain session's in its log) shows `fold`
      at 1 or more, and afterwards the bead's `folded_requests` holds each answered request's id,
      its notes hold one `Folded <id>` line per request, and `support-request pending --bead <id>`
      reports a count of 0 (the exerciser cannot run a probe on a bead a drain worker holds). When a
      drain worker took the bead, wait for its session to end before step 5.
- [ ] **Step 4: the split triager**, on the workspace tracker: a throwaway work bead labeled
      `needs-split-review` whose closed `fault` request names a seam. Pass: its children reflect the
      seam.
- [ ] **Step 5:** remove every throwaway bead through `support-request cancel-work`, and any
      isolation the exercise created.

**Done when:** each changed role produced its intended effect once, and nothing synthetic is left
open.

---

## Phase 4: converting existing beads

### Task 25: the conversion command

Follows Task 22 (both edit the conformance suite) and lands before apply B, so that Task 26 can run
its command from an applied system.

**Files:**

- Create: `packages/pb/internal/convert/` (candidates, batches, report) and its tests,
  `packages/pb/cmd/pb/convert_stops.go` and its test,
  `claude-marketplace/pb/commands/convert-stops.md`,
  `claude-marketplace/pb/agents/convert-batch-worker.md`
- Modify: `packages/pb/cmd/pb/main.go`, `packages/pb/README.md`, and the tool approver's `pb` files:
  `packages/claude-extended-tool-approver/internal/cmddesc/registry_pb.go`,
  `internal/rules/pb/pb.go` (its `groups`; `schema_parity_test.go` enforces parity),
  `internal/embeddedspecs/data/pb.json` (regenerated) and the `pb` entry of
  `internal/embeddedspecs/data/help-hashes.json` (a new top-level subcommand changes `pb --help`)

**Interfaces:**

- Consumes: the helper's `list --filed-by conversion` and `file --meta filed_by=conversion`.
- Produces: `pb convert-stops prepare --workdir DIR [--dir TRACKER-ROOT] [--batch-size N]` (default
  10), which writes one file per batch listing each open bead that carries `human` or `escalated`
  and is not a support-request, with its type, labels and whether a blocker with
  `filed_by=conversion` already exists; and `pb convert-stops report --workdir DIR`, which assembles
  the per-bead results the workers wrote. First lines: `outcome=prepared batches=<n> beads=<n>` and
  `outcome=reported leave=<n> fold-in=<n> convert=<n> cannot-tell=<n>`. After its first line and a
  blank line, `report` prints the assembled report on stdout: one entry per bead, with the bead's
  id, its outcome and, for "convert", each request the worker filed or proposes.
- Produces: `/pb:convert-stops <tracker-root> [--dry-run] [--batch <n>]`, built like `/pb:unstick-beads`: `pb` lists
  the candidates deterministically and one `pb:convert-batch-worker` subagent per batch, on a
  cheaper model, judges each bead. `--batch <n>` works only the prepared batch numbered `<n>`,
  counting from 1; without it every batch is worked. The command makes its own work directory in the
  session's scratch directory, as `/pb:unstick-beads` does, passes it to `prepare`, to each worker
  and to `report`, and ends by running `report` and showing the session its whole output and the
  work directory's path. That output is the report a caller of the command gets; the command takes
  no work-directory flag. The command takes the tracker root as its one required argument
  and passes it on everywhere: to `prepare --dir`, to every helper call as `--bd-dir`, and to the
  worker's own `bd -C`. It never relies on the session's directory or environment to pick the
  tracker, because a pool session's tracker is pinned by its handler.

**Rules** (design section "Conversion of existing beads"):

- The worker decides one of four outcomes per bead: leave it; fold in (the answer is already on the
  bead: the worker makes the change the answer calls for and removes the labels; it files nothing
  and records no fold); convert; cannot tell.
- For "convert" it files one request per reconstructed question, action or fault, on the rung the
  bead was on, each with `filed_by=conversion`: `--rung escalated` for a bead that carried
  `escalated`, `--rung human` for one that carried `human` (also when it carried both), with
  `--label attention` added when the bead carried `attention`, so the operator's attention listing
  still shows it. A
  `stale-precondition` label moves to the request.
- Only after every request and edge exists does the worker remove the stop labels from the work
  bead, in one update: `escalated`, `human`, `attention`, `stale-escalation` and
  `stale-precondition`. It removes no other label.
- With `--dry-run` the worker writes nothing to the tracker and records only its proposed result.
- A worker never deletes or edits a comment.
- A re-run is safe: a bead without its label is not a candidate, and for a bead that still carries
  one the worker first reads the requests marked as coming from the conversion and files none of
  them again.

- [ ] **Step 1: unit tests** of `internal/convert` with `run.FakeRunner`: the candidate filter
      (labels, type, status); batching; the "already converted" marker read from blockers; `--dir`
      reaches every `bd` call, and with `--dir` given `BEADS_DIR` is removed from the child's
      environment (as the helper does, Task 3); the report totals.
- [ ] **Step 2: conformance assertions** for the two markdown files: the worker removes labels only
      after filing; the dry run names no writing verb outside a clearly marked non-dry-run section;
      the worker names `--meta filed_by=conversion`; every helper call and every `bd` call in the
      worker carries the tracker root (`--bd-dir`, `-C`).
- [ ] **Step 3: implement.**
- [ ] **Step 4: verify.** Build `pb-go-tests`, `test-pb-escalation-conformance`,
      `claude-extended-tool-approver-go-tests` and `claude-extended-tool-approver-spec-help-drift`.
- [ ] **Step 5: commit.**

### Task 26: run the conversion

Runs after Task 24, once per tracker.

- [ ] **Step 1:** run `/pb:convert-stops <tracker root> --dry-run --batch 1` for each tracker. Each
      run ends with the output of `pb convert-stops report` (Task 25); the dry-run report of this
      task is those outputs, one per tracker, under a line naming the tracker. Run a tracker's conversion from a session whose `BEADS_DIR` is unset or
      names that tracker: the worker's own `bd -C` calls inherit the variable, and no test pins
      which of the two `bd` prefers.
- [ ] **Step 2:** put the report to the operator as this model prescribes: file one `question` on
      the `human` rung that blocks this task's own bead, whose body holds the per-bead proposals and
      asks for approval or corrections, then release. It is ONE question for all trackers, filed in
      the tracker that holds this task's bead.
- [ ] **Step 3:** after the response is folded in, convert batch by batch, applying any correction.
      After each batch confirm that no converted bead is both unlabeled and unblocked, and that
      every filed request carries `filed_by=conversion`.
- [ ] **Step 4:** record the totals (left, folded in, converted, cannot tell) and list the "cannot
      tell" beads for the operator, in ONE comment on this task's own bead: for each tracker a line
      `tracker=<root> left=<n> folded-in=<n> converted=<n> cannot-tell=<n>`, followed by the ids of
      that tracker's "cannot tell" beads, one per line. Task 27 reads that comment.

**Done when:** every open bead that carried a stop label has one of the four recorded outcomes.

### Task 27: close out

- [ ] **Step 1:** check the epic's five acceptance criteria against evidence: a real stop filed
      through the helper and released without a label (Task 24, step 1); a response folded in before
      work (Task 24, step 3); the type registered in every listed tracker (Task 13); the
      conversion's totals after the operator's check (the comment Task 26 step 4 leaves on its own
      bead); the rules in the lifecycle skill and
      followed by the drain skills, the triager prompts and the handler (Tasks 10, 14 to 22).
- [ ] **Step 2:** file one bead for rollout step 5, blocked by the follow-up for code-written stops:
      remove the conversion command after its last run, and remove the paths that only router code
      reached. Nothing is removed now. The bead is filed with no parent: as a child of the epic that
      holds this work it would keep that epic open, and the follow-up that blocks it waits for that
      epic to close.
- [ ] **Step 3:** set the design's status line to implemented. The epic that holds this work closes
      after its last child does, which unblocks the follow-up: this task's own bead is one of those
      children, so the session that closes it closes the epic next when no other child is open, and
      otherwise leaves the epic to whoever closes the last child. It MUST NOT force the close.

---

## Deployment tasks

The companion plan in the deployment repository holds these, with exact files. They are listed here
because tasks above depend on them.

| Task | What                                                                                                                                                     | Order                                                      |
| ---- | -------------------------------------------------------------------------------------------------------------------------------------------------------- | ---------------------------------------------------------- |
| D1   | Fill in `phillipgreenii.programs.beads.trackerRoots`, and pin that the module's `bd` package is the wrapped one                                          | After Task 2; before apply A                               |
| D2   | Put the helper on the `PATH` of the drain and triager roles, and grant the two escalation triagers the lifecycle skill                                   | After Task 8; before apply A                               |
| D3   | The two escalation-triager prompts and the split-triager prompt; the second tracker's read-only git grants; the isolated smoke test of each changed role | After Tasks 12 and 14 to 18, and D2; before Tasks 20 to 23 |
| D4   | The drain worker prompt's description of the stuck exit, and its smoke test                                                                              | After Task 21; before apply B                              |

## Operator checkpoints

1. **Apply A**, after Task 12 passes and D1 and D2 have landed. Task 13 verifies it.
2. **Apply B**, after Tasks 20 to 23, Task 25 and D4 have landed. Task 24 exercises it.
3. **The conversion's dry-run report**, which arrives as a support-request (Task 26).

Each apply is modelled with the apply gate of `pb` (a gate keyed on the landed changes), never with
a deferral. That gate is keyed on a commit that has landed, so it cannot exist when the packets are
created:

- Decomposition wires plain dependency edges: Task 13 after Task 12, D1 and D2; Tasks 20 to 23
  after Task 13 and D3; Task 24 after Tasks 20 to 23, Task 25 and D4; Task 26 after Task 24.
- The packets of Task 13 and Task 24 each open with a precondition: the newest apply log shows a
  successful apply whose applied refs contain the primary tip of both repositories as they stand
  once every blocker of the packet has landed.
- When the precondition does not hold, the session that holds the bead attaches the gate instead of
  verifying: `pb gate create --blocks <this bead> --repo <key> --commit <that repository's primary tip>`
  once per repository, then confirms the bead is absent from `bd ready` and releases its claim. In
  a drain session this is the orchestrator's action, not the implementer subagent's, which reports
  the unmet precondition. The next apply resolves the gates and the bead returns to the queue.
- The session MUST NOT defer the bead and MUST NOT run the checks against a system the apply has not
  reached. A check that fails for that reason is not a finding about the change.

## Design coverage

| Design section                          | Tasks                               |
| --------------------------------------- | ----------------------------------- |
| The bead, The body                      | 3, 6, 14, 20                        |
| Lifecycle: Filing                       | 3, 6, 20, 21, 22                    |
| Lifecycle: Responding                   | 5, 6, 8, 14, 15, 16, D3             |
| Lifecycle: Resuming, the fold check     | 4, 9, 14                            |
| Closing a work bead with open requests  | 6, 11, 14, 16, 17, 21               |
| A fault that says the work is too large | 18, D3                              |
| Routing                                 | 3, 5, 20, D3                        |
| A bead with open children               | 7, 20                               |
| Missing context                         | 5, 14, 15, 16, D2, D3               |
| Queries                                 | 4, 7                                |
| The helper command, the degraded exit   | 3 to 8, 14, 15, 20, 21, 22          |
| Declaring custom types                  | 1, 2, 8, D1                         |
| What replaces what                      | 20, 21, 23                          |
| What changes, by place                  | 2, 8 to 11, 14 to 23, 25, D1 to D4  |
| Verification                            | Every task's tests; 12, 13, 24; D3  |
| Conversion of existing beads            | 25, 26                              |
| Rollout order                           | "Rollout and gates"; 12, 13, 24, 27 |
| Room for the operator interfaces        | 4, 5 (the listings and verbs exist) |

Not in this plan, by the design's non-goals: the operator's command-line tool and web page; aligning
the router's drain role with `/drain-beads`; a dependency write in the connector; and the stops that
router code writes. Also not in this plan, because the operator has not ruled on them: classifying
the other writers of the `human` label, and metrics for open requests by rung and age.
