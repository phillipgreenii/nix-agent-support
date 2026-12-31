# drain-one reference: DELEGATE THE WORK (step 4)

Read in full when step 4 of `SKILL.md` applies. `ID`, `<work-branch>` and the inputs are defined in `SKILL.md`.

4. **DELEGATE THE WORK** to a subagent (REQUIRED — this preserves your context).

   **Curated-packet check (first action):** `pb drain stamp-check --bead <id>`. `curated=no`: the UNCURATED PATH below. `curated=yes stamp=current`: a `plan-decompose` packet, so Read `references/delegate-curated.md` in full and take its CURATED PATH. `stamp=refused` (exit 29), or a report saying the implementer's own stamp check refused: Read that file's STAMP REFUSAL; never implement the packet by any path this pass.

   **Report statuses (both paths).** Every report is exactly one of these four statuses, and VALIDATE (step 5) judges it by them:
   - `done` — implemented, all gates PASS, every acceptance criterion confirmable NOW.
   - `done-pending-apply-verification` — all pre-apply gates PASS, but some acceptance check needs the change APPLIED to the live machine. MUST enumerate the concrete post-deploy checks. If it cannot name them, it is NOT this status — it is `stuck`.
   - `stuck` — a DEC-4 stop, or the pre-apply gates cannot pass (no DEC section loaded: stuck as before).
   - `needs-more-repos` — the change must span additional repos.

   A report is NEVER just "waiting": the Report block carries the commit SHA and any pending gate command.

   **pg-gwm worktree (both paths; when ISOLATE reported `isolation=pg-gwm`).** The brief carries the LEASED absolute path from `worktree=` and says it is leased (`--leased`; a CURATED-path brief states it too).

   **UNCURATED PATH.** Dispatch to the agent named by the rule "Which agent receives a drain dispatch" in `references/rules.md` (`pb:drain-implementer`; pass no `model` or `effort`). Compose the brief with `pb drain brief --role implementer --bead <id> --repo <abs> --worktree <abs> --precommit <value of precommit=>`, adding `--branch <work-branch>`, `--doc <abs>` per referenced doc (pointers only), `--leased`, `--triager-answer` when the bead has a binding `TRIAGER-ANSWER:` comment, and `--note-file <abs>` for bead-specific scope limits, any named exception to the agent's network rule (read-only contact with a named live host), extra report fields, and the operator's recorded words that approve a step, verbatim (who, when, quote, the ask answered). Pass the printed text unchanged as the prompt (a stderr skew notice is not an error; exit 4, agent definition not installed, routes to `pb:drain-stuck`). The brief MUST NOT restate the standing constraints or report format, ask for mutation testing (V-5), or transcribe the bead, doc content or plan steps.

   Re-dispatch with guidance (same agent, per that rule) if the report is incomplete. If it reports `needs-more-repos`, re-ISOLATE as a `pn-workspace-rules:fork-workforest` set and re-dispatch.

   **Stall-phrase check — run on EVERY report from a dispatched subagent, this step's or LAND's (step 6), BEFORE trusting its content.** A phrase suggesting the agent ended its turn expecting a notification ("I'll wait", "once it resolves", "when the notification arrives", or similar; a heuristic) is NOT final: resend a correction via `SendMessage` to that SAME agent (a dispatched subagent has no notification mechanism; it MUST keep calling tools, a `Monitor` until-loop, until the work resolves). Do NOT proceed to VALIDATE or record a LAND verdict on it: wait for a subsequent report with concrete evidence (exit codes, output, a verified SHA). An agent that dispatches Agent children waits by ending its turn; do not correct that.
