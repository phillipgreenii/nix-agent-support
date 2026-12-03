# drain-one reference: CURATED PATH and STAMP REFUSAL (step 4)

Read in full ONLY when step 4's curated-packet check returned a non-null `pd_curated_rev`, or when a report or your own metadata read shows a stamp refusal. `ID`, `<work-branch>` and the inputs are defined in `SKILL.md`; the UNCURATED PATH, the report statuses and the pg-gwm note are in `delegate.md`.

**CURATED PATH.** Dispatch the `plan-decompose:packet-implementer` agent instead of
composing a brief yourself. This is an OPTIMIZATION, never a requirement (ADR 0058's
Decision, D1: agents are never load-bearing — a curated packet's own content is
self-contained, so a packet whose stamp is CURRENT is also workable via the UNCURATED PATH in `delegate.md`; if this agent is unavailable in this session, or its dispatch does not come back with
a usable report of the shape described in `delegate.md`, that is NOT a bead failure — fall back to the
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
  a report classified into the four statuses of **Report statuses (both paths)** in `delegate.md`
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
orchestrator decide), plus the **pg-gwm worktree** note in `delegate.md` when it applies. Do NOT also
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

1.  Run `pb drain reclaim --bead <id> --repo <abs-canonical-clone-path> --actor "ID"` first
    (the RECLAIM section of `pb:drain-stuck`): a refused packet usually left an empty
    worktree, which it removes and notes; a worktree holding anything is left alone. Then
    release it DEFERRED, in ONE call that also clears the assignee (B-2/B-3, and B-4: a move
    out of `in_progress` to `deferred` is a release too, so it MUST clear the assignee):

    <!-- release-site: commented -->

    ```bash
    bd update <id> --status deferred --assignee "" --actor "ID"
    ```

    Run it even when the implementer already deferred the packet: it is idempotent, and it
    clears the assignee a bare `bd defer` leaves behind . If the packet's
    `pd_stale` is still unset, add `--set-metadata pd_stale=<the docket pd_rev you found>` to
    that SAME call; never overwrite a `pd_stale` already set (`reconcile-pending` and
    reconcile's HOLD marker are what reconcile reads). NEVER `--status open` here.

2.  Unless the report confirms the implementer already posted it, comment one line on the
    docket that a reconcile is owed — the `plan-decompose` skill's mode `reconcile`
    (`references/reconcile.md`), whose "Stamp catch-up (no amendment)" is the remedy when the
    docket's last reconcile completed:

    ```bash
    bd comment <docket> "stamp check refused <id> (pd_curated_rev=<n>, pd_rev=<R>): reconcile owed (stamp catch-up if the last reconcile completed)" --actor "ID"
    ```

3.  Add NO `human` label and wire NO `bd dep` edge: a reconcile run — not a person, not
    another bead — clears it (its step 5 clears `pd_stale` and undefers the packet). Leave
    ISOLATE's worktree as it is (it holds no commits; a later claim reuses it) and return to
    the caller with outcome `released`.
