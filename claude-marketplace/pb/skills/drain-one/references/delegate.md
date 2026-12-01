# drain-one reference: DELEGATE THE WORK (step 4)

Read in full when step 4 of `SKILL.md` applies. `ID`, `<work-branch>` and the inputs are defined in `SKILL.md`.

4. **DELEGATE THE WORK** to a subagent (REQUIRED — this preserves your context).

   **Curated-packet check (first action of this step):**
   `bd show <id> --json | jq -c '(if type=="object" and has("data") then .data else . end)[0].metadata.pd_curated_rev'`.
   A non-null result means this bead is a `plan-decompose` work packet: Read
   `references/delegate-curated.md` in full now and take its CURATED PATH. `null` (the common
   case) means take the UNCURATED PATH below. A stamp refusal (the implementer's report saying its
   stamp check refused the packet, or your own metadata read finding `pd_curated_rev` ≠ the
   docket's `pd_rev`, `pd_stale` set, or a malformed stamp) also sends you to that file's STAMP
   REFUSAL: Read it before acting, and never implement the packet by any path that pass.

   **Report statuses (both paths).** Every implementation report, CURATED or UNCURATED, is
   classified as exactly one of these four statuses, and VALIDATE (step 5) judges it by these
   definitions (the `pb:drain-implementer` agent definition carries the same text for its side):
   - `done` — implemented, all gates PASS, and every acceptance criterion is confirmable NOW
     (nothing requires the change to be live).
   - `done-pending-apply-verification` — implemented, all pre-apply gates PASS,
     but one or more acceptance checks can only be confirmed once the change is
     APPLIED to the live machine. MUST enumerate the concrete post-deploy checks
     (what to run/observe after apply).
     If it cannot name them, it is NOT this status — it is `stuck`.
   - `stuck` — underspecified, needs a human decision, or the pre-apply gates
     cannot be made to pass.
   - `needs-more-repos` — the change must span additional repos.

   A report is NEVER just "waiting" or "still running": if a gate the subagent started is still
   resolving when it must end its turn, its report MUST still include the COMMIT SHA plus the EXACT
   pending gate command and how to check it (a sentinel path, a `Monitor` target). Every report
   also carries what changed, the gate commands with their pass/fail evidence, and the repos
   touched. The implementer lands nothing; the LANDER subagent (step 6) does.

   **pg-gwm worktree (both paths; when ISOLATE reported `isolation=pg-gwm`).**
   The worktree path in the brief MUST be the LEASED absolute path from ISOLATE's `worktree=` field,
   stated once, and the brief MUST say the worktree is leased and owned by pg-gwm (the
   `pb:drain-implementer` definition carries the prohibitions: no `git worktree remove` or
   `unlock`, no `rm -rf`, no `pg-gwm` lease verbs; the orchestrator renews and releases the
   lease). A CURATED-path brief states the prohibitions too.

   **UNCURATED PATH.** Dispatch to the agent named by the rule "Which agent receives a drain dispatch" in `references/rules.md` (`pb:drain-implementer`; pass no `model` or `effort`). The brief is a POINTER, not a payload: that agent's definition carries the standing constraints and the report block. The brief MUST contain exactly:
   - the bead id, with the instruction to run `bd show <id>` ITSELF for the full
     description, acceptance criteria and comments (its text output prints them);
   - the absolute repo root and the worktree/set path (state the root once —
     A-3), and, for a pg-gwm worktree, that it is LEASED (the note above);
   - the ISOLATE `precommit=` state when it is `stale`, `missing` or `broken`
     (the commit gate is not in force; `SKILL.md` step 3), and nothing about hooks
     for `bundle` or `n/a`;
   - the paths of any docs the bead references, and, when one applies, that a
     `TRIAGER-ANSWER:` comment on the bead is binding;
   - bead-specific scope limits, any named exception to the agent's network rule
     (read-only contact with named live hosts or services, e.g. a read-only API
     GET or a `terraform plan`; no other standing constraint takes an exception),
     and extra report fields, if any;
   - the fixed sentence below, on ONE physical line, with `<AGENT-FILE>` replaced
     by the absolute path of the installed implementer definition,
     `$HOME/.local/share/pgii-marketplaces/phillipgreenii-nix-agent-support-marketplace-local/pb/agents/drain-implementer.md`
     with `$HOME` expanded (Read needs an absolute path; MUST NOT `readlink -f` it):

     `Standing constraints version drain-sc-v1: if your agent definition lacks the line "Standing constraints version: drain-sc-v1", Read <AGENT-FILE> first and follow its Standing constraints and Report block; if that Read fails, report stuck and change nothing.`

   The sentence heals version skew across a `pn workspace apply` (ADR 0132). The brief MUST NOT
   restate the standing constraints or the report format, MUST NOT ask for mutation testing
   (`pg-go-mutate`, the `go-test-gaps` skill; V-5), MUST NOT tell an agent that dispatches Agent
   children to do anything but wait for them by ending its turn, and MUST NOT transcribe the bead
   description, doc content, or plan steps: pasting more than paths and ids is doing the
   subagent's reading for it.

   Re-dispatch with guidance if the report is incomplete (same agent, per the rule "Which agent receives a drain dispatch" in `references/rules.md`). If it reports
   `needs-more-repos`, re-ISOLATE as a `pn-workspace-rules:fork-workforest` set and
   re-dispatch.

   **Stall-phrase check — run on EVERY report from a dispatched subagent, this
   step's or LAND's (step 6), BEFORE trusting its content.** Scan the report for a
   phrase suggesting the agent ended its turn expecting a notification ("I'll wait",
   "once it resolves", "when the notification arrives", "I'll resume once", "I'll continue
   once", or similar; a heuristic, not an enumeration). A match MUST NOT be treated as final:
   immediately resend a correction via `SendMessage` to that SAME agent, telling it there is no
   notification mechanism for a dispatched subagent and it MUST keep calling tools (a `Monitor`
   until-loop) until the work genuinely resolves. Do NOT proceed to VALIDATE (step 5) or record
   a LAND verdict (step 6) on a stalled report: wait for a SUBSEQUENT report, final only once it
   carries concrete evidence (exit codes, command output, a verified SHA) and no stall phrasing.
   An agent that dispatches Agent children waits for them by ending its turn; do not correct that.
