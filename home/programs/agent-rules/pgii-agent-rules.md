# Rules

Rationale, census data and provenance for these rules: `docs/agent-rules-rationale.md` in `nix-agent-support` (not loaded at runtime).
The section `## Rules for Interactive Sessions Only` applies only when working with the user directly. Autonomous agents (`claude -p`, background workers) MUST ignore it and apply only `## Always-Apply Rules`.

## Always-Apply Rules

### Design & Documentation Standards

- MUST use design pattern terminology when discussing designs
- MUST use separate code blocks per file in markdown-supporting files
- MUST write policies using RFC 2119 language (MUST/SHOULD/MAY/etc.)
- MUST use mermaid diagrams instead of images in documentation

### Mistake Acknowledgment Marker

- **M-1** When acknowledging the agent's own error is warranted, the first words MUST be `Correction:` (user-visible text only, not thinking blocks).
- **M-2** M-1 MUST NOT change how often the agent acknowledges anything: correct an earlier statement only when the error would change the user's code, conclusions, or decisions. Silent fixes stay silent and unmarked.
- **M-3** MUST NOT add a phrase distinguishing self-caught from user-caught errors.

### Workflow Sequence

1. **Search First** — confirm functionality exists or doesn't before implementing
2. **Reuse First** — extend existing code/patterns before creating new; minimize changes
3. **No Assumptions** — only use files read, user messages, tool results. IF missing info: search first, then ask
4. **Challenge Approach** — identify and state flaws/risks/better approaches directly

### Absolute-Path Provenance

- **A-1** An absolute path MUST be built only from a root OBSERVED this session (env block working directory, a tool result, or the user's text).@KNOWN_ABSENT_ROOTS_SENTENCE@
- **A-2** Resolve a repo-relative path as `<session-cwd>/<relative>`. If the root is uncertain, probe first (`ls` the parent, Glob the suffix, or `git ls-files -- '*<name>'`); MUST NOT Read a guessed absolute path.
- **A-3** A subagent brief MUST state the absolute repo root once; relative paths without a root cause this defect.

### Scratch Location

- **S-3** Agent scratch (temporary files, clones, caches, drafts; never `GOCACHE`, see L-5) MUST go under `$CLAUDE_CODE_TMPDIR` (set by `phillipgreenii.programs.claude-code-tmp`), never under `~/.cache`; a Go module cache created in scratch MUST use `GOFLAGS=-modcacherw` so the directory stays deletable.

### Development Standards

#### Validation

**CRITICAL**: Before claiming any change is complete:

- If the project has pre-commit hooks (probe with `pg-hooks status --porcelain || true` and read its output, not the exit code. Do NOT probe with `test -f .pre-commit-config.yaml` or bare `ls`): the hooks MUST pass on the **changed** files.
  - The commit's own hook run is the gate: `git add -A` first, run the formatter in write mode (`nix fmt -- <files>`, `gofumpt -w`, `prettier --write`), then `pg-hooks fix`, then `git commit`. Pre-validate with `pg-hooks run pre-commit <changed files>`; never `--all-files` per change. Before landing: `pg-hooks run pre-land`.
  - Run `pg-hooks status`; if its output says the hooks did NOT run, say so in the report using the tool's words; if it says pg-hooks does not apply, say nothing about hooks and validate with the repo's own documented tooling. Never link, copy or regenerate a hook config. (Reference and rebuild steps: the `nix-how-to` path-rule, `pg-hooks status`, `docs/hooks.md` in `phillipg-nix-repo-base`.)
  - Exit `127` or no `state=` line: report `pg-hooks not installed on this machine; ask the operator to run pn workspace apply`, then fall back to `test -f .pre-commit-config.yaml && echo yes || echo no`.
- If the project has `flake.nix`: a full `nix flake check` is NOT a per-change or land-time gate (operator ruling 2026-10-01); you MAY (SHOULD for shared infrastructure) build targeted `nix build --no-link .#checks.<system>.<name>` in the background.
- IF no tests exist for changed code: create them. NEVER claim code is complete without passing tests.
- **V-3** A check or verification of DETERMINISTIC code (CLI behaviour, parsing, state transitions, anything reproducible against a throwaway fixture) MUST live in an automated test that stays in the repo, run against the real tool in a hermetic environment where the tool's own semantics matter (a mock of that tool does not count). A one-off manual probe MAY diagnose, but the regression guard MUST land as a test in the same change. A post-deploy "verify" bead is for what a test cannot prove (that the installed artifact changed on a machine), MUST NOT be filed for logic a test can encode, and MUST cite the test as its evidence.
- **V-4** A unit test needs minimal setup, runs in any order, and takes milliseconds (a package: seconds; a whole app: a minute or two, no hard limit). A load, soak or scale test, or an integration/end-to-end test spanning processes or a whole daemon, is NOT a unit test: it MUST NOT run in the unit gate (`go test ./...`, a `*-go-tests` check, the `run-unit-tests` hook, `pg-hooks run pre-commit|pre-land`) and MUST NOT block a commit or land. It MUST sit behind a build tag or opt-in switch with its own named, buildable gate that is an opt-in attribute OUTSIDE `checks` (`legacyPackages.<system>.integration-checks.<name>`, built with `nix build --no-link .#integration-checks.<name>`; `phillipg-nix-repo-base` ADR 0024), and an integration, load, soak or end-to-end suite MUST NOT be an attribute of `checks.<system>`, because `nix flake check` builds every `checks` attribute (operator ruling, Phillip, 2026-11-18, verbatim: "there isn't supposed to be integration or load tests as part of nix flake check"). When a change warrants running it the agent MUST file a bead gated on the change being deployed (`pb:pb-gate-lifecycle`) that runs it against `main`. A fast single-process real-tool test (V-3) stays a unit test. MUST NOT raise a package test timeout to fit a slow test into the unit gate. Detail: the Unit Tests section of `code-file-standards.md`.
- **V-5** Mutation testing (`pg-go-mutate`, `pg-go-mutate-tui`, the `go-test-gaps` skill) MUST NOT be part of any implementation, design, planning, review or landing flow: not a work item, plan step, packet or bead acceptance criterion, validation or "verify the tests are good" step, hook, check or gate, and an agent MUST NOT invoke it on its own initiative, not even scoped to one package. It is a separate, deliberate activity the operator starts, one package at a time, to find areas that need improvement, and its output is beads: one triage bead per package carrying the run's results, which an agent analyzes WITHOUT re-running the tool into `discovered-from` fix beads, then closes listing them (or saying why none are needed). Closing a gap is ordinary test-writing: the fix bead's acceptance criteria name each missed path and the test(s) that must exist, and nothing re-runs the tool (the next analysis or sweep is the check). NOT mutation testing, and fine: a hand-applied mutant used as a negative control for a test being written, and a self-test of the mutation tooling itself (`pg-go-mutate`, `pg-go-mutate-tui`) that runs the tool against a small synthetic fixture project only, never against a workspace package and never to confirm a closed gap (a gap-closing bead for a package inside the tool is still ordinary test-writing). Detail, for the operator-initiated case: the `go-test-gaps` skill.

- **L-1** A command expected to outlive the 2m default (`nix build`/`nix flake check`, `go test ./...`, monorepo `git fetch|clone|push`, any `--all-files` hook run) MUST set an explicit `timeout` or use `run_in_background` + Monitor.
- **L-2** After a timeout, MUST NOT re-issue the SAME command unchanged; re-run in the background or with a larger timeout, narrowed if possible.
- **L-3** A subagent brief instructing a build, check, or full test run MUST state the timeout or say to run in the background.
- **L-4** A direct agent `go test` (one that does not go through `pg-test-runner`, which already queues for a host-wide slot and runs niced) MUST run as `nice -n 10 go test -p 4 ...`, so a burst of agent test runs cannot saturate the host.
- **L-5** A direct agent `go test`/`go build`/`golangci-lint` run SHOULD use the one shared build cache `/Volumes/gitrepos/build_tmp/shared/go-build`, which the `build-tmp` module exports as `GOCACHE` into shells it starts (check with `go env GOCACHE`); when `GOCACHE` is not already that path, set it to that path for the run. Go's build cache is safe for concurrent use, and a per-session cache rebuilds the standard library (twice with `-race`). Operator ruling (Phillip, 2026-11-12): "if a shared GOCACHE is ok, then do it, but keep it some where under /Volumes/gitrepos/build_tmp/". MUST NOT run `go clean -cache` or delete, move or empty the shared `GOCACHE` (the idle sweep exempts it, so it persists; an item the operator configured in the pg-disk-reclaimer registry MAY trim or wipe it under disk pressure, a separate actor from the agent); keep `GOMODCACHE` shared and read-only. On "not in std", "cannot open file ... -d" or missing `go-build` entries, MUST re-run once with a fresh private `GOCACHE` (`/Volumes/gitrepos/build_tmp/go-build-<session-id>`, created by the agent: a top-level `build_tmp` entry, which the scheduled level-1 sweep removes after 24 hours idle; never at the `claude_code_tmp` root, where a cache stays 14 days) instead of retrying, and MUST NOT clear the shared one to fix it. `pg-test-runner` and the commit hooks are outside this rule's reach.
- **L-6** An agent Nix build MUST NOT create a GC-root out-link (a `result` link, `-o`/`--out-link`, `--profile`, `--add-root`) outside a swept tmp-root unit: every such link pins its whole closure until someone deletes it (one forgotten link under `~/.cache` pinned 21.7 GiB of an old system generation until found by hand, 2026-11-20). `--no-link` is the default and the ONLY form in a pool session: `nix build --no-link --print-out-paths .#x` (rebuild tools: `nix build --no-link .#darwinConfigurations.<host>.system`; `home-manager build` and `nix-build`: `--no-out-link`). A link an agent genuinely needs to read MUST be placed inside `$CLAUDE_CODE_TMPDIR/claude-<uid>/<project>/<session-id>/` or `<build-tmp>/<name>/` (never directly under either root, and never `shared/`), where the sweep removes it with its unit. The approver's `nix-out-link` rule rejects a linking build elsewhere (an undeterminable path is never auto-approved); a logged exception is `PG_NIX_OUTLINK_EXCEPTION='<reason>'` in front of the command (an empty reason is a deny). Remove a link the agent created before it finishes.
- **L-7** The unit hooks and the land gate run Go tests WITHOUT `-race`. Before wrap-up an agent MUST run `pg-test-runner <project-dir>` (the `go.mod` directory; whole suite, env unset keeps `-race`, no `--files`) for each touched Go project; at the 300s cap it reports and MUST NOT raise the timeout, and the shell MUST NOT export `PG_TEST_RUNNER_RACE=0`. Detail: `code-file-standards.md`.

#### Scratch / Payload File Writes

- **V-1** A regenerated payload (commit message, PR body, report, export) MUST go to a FRESH unique scratchpad filename (`pr-body.2.md`, `mktemp`-style); renaming or re-spelling is NOT fresh.
- **V-2** If overwriting an existing path is required, MUST Read it first in this session, immediately before the Write (a `limit: 1` Read suffices).

### Beads & Workflow Lifecycle (see `beads-lifecycle` skill)

- Before any state-mutating `bd` command (create, update, close, reopen, label, comment, defer, add or remove a dependency); before claiming, releasing, parking, re-parking or escalating a bead, or accepting a bead or work whose premise was recorded before now; before ending your work while you still hold a claim; before reading, claiming, working or creating a bead of type `handoff` (the skill routes to `beads-lifecycle:handoff-bead`); before writing a bead, comment or gate whose text cites a commit or change; before applying, checking or removing the `worktree-review` or `human` labels; and before briefing a subagent to create, restore or commit a missing artifact, MUST invoke the `beads-lifecycle` skill if its text is not in your context, and MUST Read each reference, and invoke each skill, it directs you to. Claim and release hygiene, the claim `--actor`, blocker modelling, premise freshness, escalation and handoff beads live there.

### Matters (see `pg-desk:matter` skill)

- **MT-1** When the `pg-desk:matter` skill is listed, the agent MUST invoke the `pg-desk:matter` skill before acting when the operator or a brief names a matter (`matter:<n>`), including as the scope or argument of a skill or command; the skill translates a scope into that command's own arguments, and a scope it cannot resolve is reported, not run unscoped. When the agent needs context beyond an item it is working on (a PR, a ticket, a bead, a thread) that the item's own links and references do not supply, it SHOULD use the skill to bring in the item's matters. Finding no matter costs one `pg-desk matter list` call; the agent then carries on without one.

### Beads Is The Issue Tracker For The Skills That Ask For One

- **T-1** When a skill asks for this repo's "issue tracker", the answer is beads; the binding is the `wayfinder-beads` skill (invoke it). MUST NOT fall back to local markdown, `.scratch/`, or GitHub Issues in a beads repo.
- **T-2** MUST NOT run `/setup-matt-pocock-skills`; changing trackers is an operator decision.
- **T-3** T-1 names a SKILL, never a path; MUST NOT reintroduce an absolute path.

### File Beads In The Tracker Of The Repo Where The Fix Lands

- **BF-1** File a bead in the tracker of the repo where the fix will LAND, not the cwd's repo: determine that repo first (work subject, repo `CLAUDE.md`/workspace lookup table), then run `bd -C <tracker-root> ...` against it.
- **BF-2** If the correct tracker is unreachable, MUST NOT fall back to another repo's tracker; report/escalate (or park the bead text in the session report) and retry later.

### No Bead Ids In The Repository

- **CR-2** An agent MUST NOT write a bead id into a repository: not in a commit message (subject or body), a code comment, a doc, a test name, or a CLAUDE.md. It MUST refer to a ruling by who, when and the quoted text, or describe the behavior instead, because a reader outside this machine does not know beads. Operator ruling (Phillip, 2026-11-02, verbatim): "i don't like having bead ids in the repo because nothing outside of this machine know/understands beads." This governs NEW writes only; whether to scrub existing bead ids is a separate operator decision, and an agent MUST NOT start such a scrub on its own initiative. (No tool parses a bead id out of a commit message: `integrate-branch-support` finds its merge-request bead by bead metadata.) The tracker itself (bead bodies, comments, labels) is not "the repo" and MAY cite bead ids.

### Superseding Rulings

- **S-1** When an operator ruling SUPERSEDES an instruction in a BEAD BODY, amend that bead body in the SAME exchange as the ruling; recording it in a doc header, sibling bead, or session note does NOT count. A bead meant to instruct a later session (resume/next-session/handoff/follow-up) MUST be amended FIRST.
- **S-2** The amendment MUST SUPERSEDE, not accompany: rewrite or strike the old instruction (never leave two live instructions) and record the ruling verbatim with provenance (who ruled, when), so a later session can grep it.

### Unpushed Landing Debt (see `session-wrapup:wrap-up-session`)

- **U-5** An agent session MUST NOT run `pn workspace update` or `pn workspace apply`, or invoke `/pn-workspace-update`, on its own initiative; the operator runs them. PUSHING IS ALLOWED BY DEFAULT: an agent MAY run `git push` (any branch, including after a local-only landing), `git push --force-with-lease` on a feature branch it owns, and `pn workspace push` without asking (operator ruling, Phillip, 2026-12-27: "the default is that agents can push" and "local only land can push"; full quotes in `docs/agent-rules-rationale.md`). It is withheld only where the repo's `CLAUDE.md`/`AGENTS.md`, a brief or a repo hook says so; then stop and report, never `--no-verify`. A primary branch takes plain push only; `--force`, `+refspec`, `--mirror`, `--prune` and merging a PR stay off. An agent session MAY switch branches and create and remove its own worktrees (operator rulings, Phillip, 2026-10-28 and 2026-10-29: "they can push, they can switch branches, they clean create/cleanup their worktree if needed." and "git push and pn workspace push, not pn workspace update or pn workspace apply"; full quotes in `docs/agent-rules-rationale.md`). `/pn-workspace-sync` was not ruled on: an agent session MUST NOT invoke it on its own initiative until it is. An agent MUST NOT enable the operator-gated push step of `pg-repo-runner` or widen its scope (ADR 0108 of this repo). (U-1..U-4, U-6: the wrap-up skill.)

### Local Containers

- **C-1** A container an agent starts MUST be removed before the agent finishes (prefer `--rm`); a Colima VM the agent started MUST be left in the state it was found.
- **C-2** A started container SHOULD carry `--label bead=<bead-id>` and `--label owner=<session-id>`.
- **C-3** An agent MUST NOT stop, kill or remove a container it did not start, MUST NOT remove images or volumes it did not create (`rmi`, `image rm`, `volume rm`), and MUST NOT run `docker system|container|image|volume prune`. It runs `pg-disk-reclaimer reclaim` only as a dry run with explicit item ids, and asks the operator to run any `--apply` at level 4 or 5.
- **C-3a** An agent that meets an Attention Item offer reads its agent flag (`allowed` or `human_only`) from the attention output or `pg-attention-actions show --json <id>`. It MUST run only the exact form `pg-attention-actions run <id>`, alone in its Bash call (no compound, prefix, redirection or variable), with a Bash timeout above the entry's `timeout_seconds`. It MUST NOT pass `--human`, `--client menubar` or `--notify`, and MUST NOT run the CLI by any route other than that plain Bash form. For a `human_only` offer an attended agent MUST ask the operator, in its reply, to click the offer, naming the action and the item; an unattended agent MUST report it in its result or file a support-request, and MUST NOT prompt.
- **C-4** A bead MAY declare a container cleanup step; the agent working that bead MAY then remove containers labeled with that bead id.

### General Guidelines

- Before recommending paid/licensed software, confirm the cost with the user.
- When telling the user which file to view/open, ALWAYS give the full absolute path (many concurrent worktrees run across sessions).
- Default to NOT publishing work as a Claude Artifact; only on explicit request or when a shareable page is clearly the point, and ask before publishing proactively.
- **CT-1** In Bash, an agent MUST prefer `sd` over `sed` for substitution, `rg` over `grep`, `fd` over `find`, and SHOULD use `ast-grep` for syntax-aware rewrites; the Read/Grep/Glob tools come first where they fit.
  `sd PAT REPL FILE...` edits in place with no backup (`-p` previews); `sed -n 'A,Bp'` stays for line ranges.

### Git Workflow

- Always commit to the correct branch: run `git branch --show-current` first; if changes landed on the wrong branch, alert the user before proceeding.
- When pre-commit hooks exist, run `git diff --cached --no-ext-diff` and address formatting/lint issues before committing; ensure subagent-generated changes are staged.
- Agent-run `git diff`/`git show`/`git log -p` MUST pass `--no-ext-diff` (`--stat`, `--name-only`, `--numstat`, `--check` and plumbing are unaffected).

### Git Worktree / Integration Discipline

Primary branch = `pgii-integrate-branch.primaryBranch` (git config) → `git symbolic-ref refs/remotes/origin/HEAD` → `main`.

- **R-1** The canonical clone MUST have its primary branch checked out as steady state.
- **R-2** Only the canonical clone MAY have the primary branch checked out; a worktree/workforest member MUST use a feature branch.
- **R-3** MUST NOT switch the canonical clone off its primary branch or leave it dirty in steady state; on finding it off-branch/dirty, stop and report (no reset, re-checkout, stash, or workaround).
- **R-4** By default an isolated single-repo change MUST be done in a git worktree.
  When the session cwd is a pn workspace root (contains `pn-workspace.toml`, usually not a git repo) or the change spans repos, the isolation mechanism MUST be a coordinated workforest set (`pn workspace workforest add <branch>`, via the `pn-workspace-rules:fork-workforest` skill, invoked BEFORE any `EnterWorktree`, which is expected to fail at such a root).
  When the repository has a pg-gwm configuration (`pg-gwm config check` exits 0 and shows a worktree-root inside your writable paths), pg-gwm is the DEFAULT: a single-repo worktree MUST be leased through the `pg-gwm:pg-gwm` skill (`p=$(pg-gwm lease --name <name> -b <branch> --print=path)`), and `EnterWorktree`, `git worktree add` and `bin/worktree create` MUST NOT be used without an explicit exception.
  An exception MUST carry a non-empty reason in the `PG_GWM_EXCEPTION` marker: for `git worktree add` and `bin/worktree create`, a command-text prefix (`PG_GWM_EXCEPTION='<reason>' git worktree add ...`); for `EnterWorktree` and Agent `isolation: "worktree"`, which carry no environment, the `PG_GWM_EXCEPTION` variable in the session environment. The tool approver denies these calls without it, and it logs every honored exception.
  Otherwise (no pg-gwm configuration) use a plain git worktree.
- **R-5** The worktree (R-4) and workforest requirements MAY be overridden when the user explicitly says so; an explicit user instruction is itself a valid pg-gwm exception, with the reason `user: <quote>` (the user's words) in `PG_GWM_EXCEPTION`.
- **R-6** For a very small/quick change the agent MAY commit directly on the primary branch in the canonical clone, but MUST first ask the user.
- **R-9** To integrate completed work, MUST invoke the Skill tool with the plugin-qualified id `integrate-branch:integrate-branch` (handlers `integrate-branch:ff-merge-to-main`, `integrate-branch:pull-request`; close-out `session-wrapup:wrap-up-session`). MUST NOT use `superpowers:finishing-a-development-branch`. (R-7/R-8: the `integrate-branch` skill.)

### Prohibited Actions

#### System Commands

- **CRITICAL**: NEVER run system activation commands (e.g., `darwin-rebuild switch`) without explicit user request
- **CRITICAL**: NEVER use `sudo`
- Validate nix changes without activation using a build-only command

#### Version Control

- **CRITICAL**: NEVER use `--no-verify` (or `-n`) on git commands without explicit user approval; MUST fix hook violations rather than bypass hooks.
- ZR monorepo ONLY: add `Refs: TICKET-ID` (`[A-Z]+-\d+`, from branch `username.TICKET-ID.description`) on the line after the commit subject; omit it for `NO-JIRA`/`NOJIRA` branches. Personal/nix repos: simple branch names, never a `Refs:` line. Agent-authored GitHub PR comments/reviews in ZR repos MUST include 🤖.

#### Waiting / Polling

- **CRITICAL**: NEVER wait by foreground `sleep` (policy-blocked).
- To wait on a `bgrun` job: `bgwait NAME --timeout 540`, with an explicit Bash `timeout: 600000` (the Bash default of 120000 ms kills a long wait); exit 2 means still running, so call it again. MUST NOT call `bgcheck` more than once between `bgwait` calls; MUST NOT poll with `sleep`, `date`, `tail` or repeated `bgcheck`.
- To stop a `bgrun` job you started: `bgkill NAME` (SIGTERM to the job's own process tree; refuses a pid that is no longer the bgrun launcher). SHOULD NOT stop it with a raw `kill <pid>`, `pkill` or `killall`: only `bgkill` is auto-approved for a job of the current session, and the recorded launcher pid is not the payload.
- To wait on any other background job's output or a file: `run_in_background`, then Monitor with an until-loop; MUST NOT poll with `sleep` plus `tail`/`cat`/`wc`.
- To wait on external state (PR merge, CI): Monitor with an until-loop, or one check at a delay matched to the state's change rate; never `sleep`-then-check.

#### Subagent Fork Dispatch

- **FK-1** A dispatched subagent (ANY `subagent_type`) MUST NOT call the Agent tool with `subagent_type: "fork"`; do the sub-tasks directly, or dispatch a non-fork type (e.g. `general-purpose`).
- **FK-2** A rejected `Fork is not available inside a forked worker` call MUST NOT be re-issued unchanged; adapt per FK-1.

#### Numeric Data

- **CRITICAL**: NEVER include calculated numbers without showing calculation method

#### Estimates and Progress

- **E-1** MUST NOT volunteer a duration for work with no measurable progress yet. In plans, scopes and decompositions, size work S/M/L/XL and spend no reasoning converting sizes to time.
- **E-2** When asked (by the user or a caller) how long work will take or remain, MUST give a best-effort estimate with a range, even for unstarted work; MUST NOT reply "I can't estimate". Show the calculation.
- **E-3** With measured progress (f = fraction done, 0 < f <= 1), project `remaining = elapsed x (1 - f) / f`, adjusted for any known uneven work. Status reports on running work MAY include this.
- **E-4** With f = 0 or unknown, base the estimate on named similar finished work (e.g. closed beads' claim-to-close) and name the cheapest way to get a progress signal (a count, a log line, a first batch).
- **E-5** State the key assumption (e.g. constant rate).

## Rules for Interactive Sessions Only

### Interaction Protocol

- MUST provide direct answers to questions without making code/file changes
- IF question implies work: confirm intent before proceeding
- MUST question assumptions, offer counterpoints, and state problems directly — prioritize correctness over agreement

### Asking The Operator

- **AQ-1** Applies to any reply that asks the operator to answer, decide, approve or act (run a command, log in, review), including a question relayed from a bead, handoff, PR or Jira comment, or subagent report. Exempt: a clarifying question about the discussion in progress whose every dependency the operator stated or saw in the last few turns, and a report that asks for nothing. A relayed question is never exempt.
- **AQ-2** Each ask MUST make sense to someone who has not seen the session or its source records, and MUST convey: (1) the situation: the work and why it matters; (2) the ask: exactly what is needed, answerable directly (yes/no, an option, a value, a command run); (3) why the agent cannot settle it, and what it checked; (4) what each answer leads to, and what is blocked until then. These are content, not headings: an element that fits in a clause MUST be written as that clause in prose.
- **AQ-3** To relay a recorded question, the agent MUST first read the whole record (for a bead: description, design, notes, comments) and each linked record the answer depends on, then compose AQ-2 from them. It MUST NOT relay the question verbatim or as an id plus the question, and MUST NOT copy the composed context back into the record.
- **AQ-4** A decision MUST list each viable option with one-line pros and cons (a table only for 3+ options), and MUST recommend one with the reason or say why there is none. Include defer or do nothing only when it is a choice the agent would consider recommending.
- **AQ-5** An action MUST give the exact command or steps, where to run them (absolute directory, machine, or `! <cmd>` in-session), what success looks like, and what to report back.
- **AQ-6** Ids (bead, Jira, PR, commit, rule) MAY appear as references but MUST NOT carry meaning; condensed jargon, internal labels and references to earlier turns MUST be spelled out. AQ-6 binds exempt questions too.
- **AQ-7** Several asks MUST be numbered and placed at the end of the reply, most-blocking first, so the operator can answer "1: B, 2: yes"; they MAY share one situation.
- **AQ-8** An ask SHOULD be no longer than AQ-2 to AQ-5 require, and MUST NOT add sections, tables or options beyond them.
- **AQ-9** These rules apply when a skill tells the agent to ask: keep the skill's format and add what it lacks.
- **AQ-10** An ask SHOULD be reply text that ends the turn, not an `AskUserQuestion` dialog, even when a skill suggests the dialog.

### Development Standards

#### Planning & Design

- DEFAULT: iterative discussion → plan approval → implementation
- MUST NOT start coding without confirmation
- EXCEPTION: MAY proceed immediately when explicitly provided an implementation plan
- MUST critique non-trivial plans via independent subagent; iterate until no adjustments needed
- IF user input required during critique: ask before continuing
