# drain-stuck reference: FILE REQUESTS

Read in full when STUCK step 3 leaves a blocker that an agent or a person must clear, before filing anything. The rules this file applies are `SR-9` to `SR-13` in the `beads-lifecycle` skill's `references/support-requests.md`; this file points at them by id and restates none. `ID`, `<id>`, `<work-branch>` and the step numbers are defined in `SKILL.md`.

## FILE REQUESTS (the stop exit)

Before any filing or release command below, Read the `beads-lifecycle` skill's `references/premise-freshness.md`, `references/premise-freshness-probes.md` and `references/escalation-labels.md` in full if you have not yet in this session.

The work bead gets no label, no `stuck:` comment and no description change (`SR-11`). What the old `stuck:` comment carried goes into requests:

- A `NEEDS: DECISION:` finding is a `question` or an `action` request (`SR-10`).
- A `NEEDS: SCOPE:` or `NEEDS: unknown` finding is a `fault` request. Its Evidence part (`--evidence-file`) carries what was tried, the step-2 `FRESHNESS:` line, the precondition and its `PRECONDITION-KEY:` (`references/escalate-precondition.md`), and its preserved-work part (`--preserved-file`) names the repository and `<work-branch>`.
- A second `fault` on a `PRECONDITION-KEY` that an earlier request of this bead already carries (step 5) is filed with `--label stale-precondition`, and its Evidence says the precondition may be unsatisfiable and what you observed now.

The order is fixed:

1. Per `SR-9`, run `support-request list --bead <id>`; per `SR-10`, run `support-request open` and `add-bead` instead of a duplicate.
2. File each ask with `support-request file --blocks <id> --kind question|action|fault --actor "ID"`, passing every id already filed for this stop as `--stop-filed <id>` (and every request this stop added the bead to as `--stop-linked <id>`), and remember each filed id. Pick the rung by `SR-11`.
3. Run `pb drain reclaim` for the worktree (`references/reclaim.md`). It runs BEFORE the claim is released, exactly as in every other exit.
4. Release once through the helper, after every edge exists (`SR-12`):

<!-- release-site: request-release -->

```bash
support-request release --bead <id> --actor "ID"
```

What the outcome means:

- `outcome=released` ends the stop. Return to the caller; the caller MUST NOT re-claim the bead.
- `outcome=kept` (`reason=no-open-blocker`) means every request has already closed. Keep the claim, re-enter `pb:drain-one` at its isolation step (the work is on the preserved branch) and continue under the lifecycle rule (`SR-2`).
- `outcome=failed` or `outcome=mismatch` leaves the requests filed. Release the bead with the lifecycle's plain release (one `bd update` that sets it open and clears the assignee) and add no label:

<!-- release-site: commented -->

```bash
bd update <id> --status open --assignee "" --actor "ID"
```

- `outcome=refused reason=not-claimant` means this session no longer holds the bead: the stop ends there.
- `outcome=usage`, or any other refusal, is a defect of this call: fix the call once and repeat it; if it still fails, take the plain release above and name the line in your report.

A failed `file` or `add-bead` rolls back the stop itself (its failure line carries `withdrawn`, `unlinked`, `kept` and `stranded`). A step that fails outside those two calls (a failed `pb drain reclaim`, or a helper call that was denied or did not run) is rolled back by the session: run `support-request rollback --bead <id> --actor "ID"` with every id you filed as `--withdraw <id>` and every id you linked as `--unlink <id>`, then take the DEGRADED EXIT in `SKILL.md`.

The session remembers every id it filed and passes each as `--skip <id>` to every later `pb drain claim-next` of the session: it never claims a request it filed (`SR-12`).

The DEGRADED EXIT (`SR-13`) applies when the helper prints `outcome=unregistered` (the line names a runbook; carry it into the comment), when a filing fails, and when the helper is absent or denied.

A moot bead that has an open support-request blocker is closed through `support-request cancel-work` (`references/close-as-moot.md`). The container exit files a `fault` through this same order (`references/container-park.md`).
