# drain-one reference: DELEGATE THE WORK (step 4)

Read in full when step 4 of `SKILL.md` applies. Moved verbatim from /drain-beads step 4; `ID`, `<work-branch>` and the inputs are defined in `SKILL.md`.

4. **DELEGATE THE WORK** to a subagent (REQUIRED — this preserves your context).

   **Curated-packet check (first action of this step):**
   `bd show <id> --json | jq -c '(if type=="object" and has("data") then .data else . end)[0].metadata.pd_curated_rev'`. A non-null result means
   this bead is a `plan-decompose` work packet — take the CURATED PATH just below. `null` (the
   common case today) means take the UNCURATED PATH — the ad-hoc brief, exactly as before this
   check existed.

   **CURATED PATH.** Dispatch the `plan-decompose:packet-implementer` agent instead of
   composing a brief yourself. This is an OPTIMIZATION, never a requirement (ADR 0058's
   Decision, D1: agents are never load-bearing — a curated packet's own content is
   self-contained, so a packet whose stamp is CURRENT is also workable via the UNCURATED PATH
   below; if this agent is unavailable in this session, or its dispatch does not come back with
   a usable report of the shape described below, that is NOT a bead failure — fall back to the
   UNCURATED PATH for this bead instead, after first running the stamp check yourself per
   STAMP REFUSAL below, since the UNCURATED PATH has none of its own). That fallback covers an
   unavailable agent or an unusable report ONLY — it MUST NOT be used to override a stamp
   refusal. When it IS available, its brief MUST contain exactly: the bead id (it
   re-derives everything else — the packet content, the docket, the stamp check — itself via
   `bd show`; never transcribe the packet body or metadata); and the absolute repo root and the
   worktree/set path from ISOLATE. Layer these two overrides on top of its own stock procedure
   (its other steps stand as documented in its own agent file):
   - You already hold the claim (from the caller) — it MUST NOT re-claim or derive its own actor id
     for claiming.
   - It MUST NOT close or re-`defer` the bead at closeout (its step-2 stamp-refusal release is
     not closeout and stands — see STAMP REFUSAL below). CLAIM/LAND/CLEANUP/CLOSE stay in
     THIS session (see "Rules" → "Orchestrator vs subagent"). Instead it MUST end its turn with
     a report classified into the four statuses of **Report statuses (both paths)** below
     (`done` / `done-pending-apply-verification` / `stuck` / `needs-more-repos`), carrying the
     gate-evidence and repos-touched requirements stated there.

   Its own agent file explicitly leaves isolation/landing/cleanup/claim-hygiene "environment
   conventions" to whoever dispatches it, so the brief ALSO carries, written out inline, the
   commit-then-gate ordering constraint (explicit timeouts or `run_in_background` for
   builds/checks only, never for git commits; COMMIT the change as soon as it is ready, THEN run
   any gate that still needs to run standalone, never the other order: drain lands nothing until
   the orchestrator VALIDATES and LANDS it, so a gate that turns red after the commit is handled
   by amending that commit or parking the bead) AND the no-unauthorized-network-contact
   constraint (MUST NOT open network connections to hosts outside the isolated worktree/repo on
   its own initiative; if a live-host fact seems necessary, say so in the report and let the
   orchestrator decide), plus the **pg-gwm worktree** note below when it applies. Do NOT also
   paraphrase report-content requirements into the brief — its own procedure (step 4) already
   states directly how to run a validation command that outlives a turn and what its report
   must contain if it ends before that resolves.

   **STAMP REFUSAL (curated packets only).** A stamp refusal is either the implementer's report
   saying its stamp check refused the packet, or — before any UNCURATED fallback — your own two
   metadata reads (`bd show <id> --json | jq -c '(if type=="object" and has("data") then .data else . end)[0] | {parent, metadata}'`, then the same
   `.metadata` read on that parent, the docket; never a design read) finding `pd_curated_rev` ≠
   the docket's `pd_rev` (compare as numbers), `pd_stale` set, or a malformed stamp. On a stamp
   refusal you MUST NOT implement the packet by ANY path this pass — not via the UNCURATED
   PATH, and not by re-dispatching with a brief that waives the check — and MUST NOT
   second-guess the stamp from the docket's reconcile reports or its design: a mismatch means a
   reconcile is unfinished or owed, never that the packet was merely untouched by an amendment.
   Nor is it a STUCK trigger: each `pb:drain-stuck` exit either closes the bead or releases it
   with `--status open` (DEFER-ON-EVENT's `--defer +1d` is only a timer), which UNDOES the defer
   and returns the packet to the open pool, where every queue consumer claims, checks, and
   releases it in an endless cross-session spin (the `plan-decompose` skill's
   `references/reconcile.md`, "Stamp-mismatch releases"). Instead:
   1. Run `pb drain reclaim --bead <id> --repo <abs-canonical-clone-path> --actor "ID"` first
      (the RECLAIM section of `pb:drain-stuck`): a refused packet usually left an empty
      worktree, which it removes and notes; a worktree holding anything is left alone. Then
      release it DEFERRED, in ONE call that also clears the assignee (B-2/B-3, and B-4: a move
      out of `in_progress` to `deferred` is a release too, so it MUST clear the assignee):

      ```bash
      bd update <id> --status deferred --assignee "" --actor "ID"
      ```

      Run it even when the implementer already deferred the packet: it is idempotent, and it
      clears the assignee a bare `bd defer` leaves behind (`pg2-bbiag`). If the packet's
      `pd_stale` is still unset, add `--set-metadata pd_stale=<the docket pd_rev you found>` to
      that SAME call; never overwrite a `pd_stale` already set (`reconcile-pending` and
      reconcile's HOLD marker are what reconcile reads). NEVER `--status open` here.

   2. Unless the report confirms the implementer already posted it, comment one line on the
      docket that a reconcile is owed — the `plan-decompose` skill's mode `reconcile`
      (`references/reconcile.md`), whose "Stamp catch-up (no amendment)" is the remedy when the
      docket's last reconcile completed:

      ```bash
      bd comment <docket> "stamp check refused <id> (pd_curated_rev=<n>, pd_rev=<R>): reconcile owed (stamp catch-up if the last reconcile completed)" --actor "ID"
      ```

   3. Add NO `human` label and wire NO `bd dep` edge: a reconcile run — not a person, not
      another bead — clears it (its step 5 clears `pd_stale` and undefers the packet). Leave
      ISOLATE's worktree as it is (it holds no commits; a later claim reuses it) and return to
      the caller with outcome `released`.

   (Provenance: `pg2-wceuh`. Incident `pg2-om899.3`, 2026-09-30: an orchestrator judged a
   `3 ≠ 7` stamp refusal a false positive from the docket's reconcile reports and re-dispatched
   the packet via the UNCURATED PATH.)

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

   A report is NEVER just "waiting" or "still running" with no other content —
   that has cost a drain session ~856k subagent tokens for zero delivered report
   while 18 files sat uncommitted. If a gate the subagent started (a
   backgrounded slow test suite, or the commit's own pre-commit hook run) is
   still resolving when it must end its turn, its report MUST still include
   everything already COMMITTED — the commit SHA, which per the commit-then-gate
   ordering should almost always exist by the time any standalone gate runs — PLUS the
   EXACT gate command still pending and how to check it (a sentinel path, a
   `Monitor` target). The orchestrating session cannot resume this work without
   at least a commit SHA to anchor on. Every report also carries what changed, the
   gate commands + their pass/fail evidence, and the repos touched. The implementation
   subagent lands nothing — the LANDER subagent (step 6) does.

   **pg-gwm worktree (both paths; when ISOLATE reported `isolation=pg-gwm`).** The
   worktree path in the brief MUST be the LEASED absolute path from ISOLATE's
   `worktree=` field, stated once, and the brief MUST say the worktree is leased
   and owned by pg-gwm. The subagent MUST NOT run `git worktree remove`,
   `git worktree unlock` or `rm -rf` on it (or on any worktree), and MUST NOT
   lease, renew, release or expire (`pg-gwm`): the orchestrator renews the lease
   at each step boundary and gives it back in FINISH. A CURATED-path brief carries
   that whole sentence; the `pb:drain-implementer` agent definition already carries
   the prohibitions, so an UNCURATED brief only says the worktree is leased.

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
     with `$HOME` expanded to the absolute home path (Read needs an absolute
     path; equivalently, this skill's base directory two levels up, then
     `agents/drain-implementer.md`). MUST NOT `readlink -f` it:

     `Standing constraints version drain-sc-v1: if your agent definition lacks the line "Standing constraints version: drain-sc-v1", Read <AGENT-FILE> first; then follow its Standing constraints and Report block; builds and checks run with explicit timeouts (bgrun, then bgwait NAME --timeout 540 with Bash timeout 600000), never polled; if that Read fails, report stuck and change nothing.`

   The sentence heals version skew across a `pn workspace apply`: a session loads
   agent definitions at its start but reads this file from disk later, so the brief
   is the newer side and an older definition reads the current one (ADR 0132).

   The brief MUST NOT restate the standing constraints or the report format. A
   brief MUST NOT ask for mutation testing (`pg-go-mutate`, the `go-test-gaps`
   skill; V-5): a gap-closing bead points at its named paths and tests. An agent
   that dispatches Agent children (e.g. the plan-decompose decomposer agents)
   waits for them by ending its turn, and a brief MUST NOT tell it otherwise. The
   brief MUST NOT transcribe the bead description, doc content, or plan
   steps — if you are pasting more than paths and ids, you are doing the
   subagent's reading for it.

   Re-dispatch with guidance if the report is incomplete (same agent, per the rule "Which agent receives a drain dispatch" in `references/rules.md`). If it reports
   `needs-more-repos`, re-ISOLATE as a `pn-workspace-rules:fork-workforest` set and
   re-dispatch.

   **Stall-phrase check — run on EVERY report from a dispatched subagent, this
   step's or LAND's (step 6), BEFORE trusting its content** (bead `tc-33p4`,
   following `tc-wklt`'s brief-wording fix (now in the agent definitions), which alone proved
   insufficient: the exact stall — a subagent ending its turn instead of
   continuing to block on its own backgrounded work — recurred TWICE in one
   drain session even with that wording live, each time requiring the
   orchestrator to notice the stall itself by reading the prose closely and
   manually resend a correction via `SendMessage`, after which the agent
   completed correctly). Scan the report text for a stall-indicating phrase — a
   heuristic pattern-match, not an exhaustive enumeration — e.g. "I'll wait",
   "once it resolves", "when the notification arrives", "I'll resume once",
   "I'll continue once", or similar phrasing suggesting the agent ended its turn
   expecting an external notification rather than continuing to call tools. This
   check covers backgrounded shell commands; an agent that dispatches Agent
   children (e.g. the plan-decompose decomposer agents) waits for them by ending
   its turn, and a brief MUST NOT tell it otherwise. A
   match MUST NOT be treated as final: immediately (same turn, before doing
   anything else with the report) resend a correction via `SendMessage` to that
   SAME agent, addressed by its id/name, telling it there is no notification
   mechanism for a dispatched subagent and it MUST keep calling tools — a
   `Monitor` until-loop — until the work genuinely resolves (the identical
   correction the `pb:drain-implementer` and `pb:drain-lander` agent definitions already give it up front). MUST NOT
   proceed to VALIDATE (step 5) below, or record a LAND verdict (step 6), on a
   stalled report — wait for a SUBSEQUENT report, and that report is only
   final once it carries concrete evidence (exit codes, command output, a
   verified SHA) backing its classification, with no stall phrasing of its own.
