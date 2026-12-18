# Bead claims not updated for the stale-claim age

## What it means

At least one claimed bead (open, in progress or hooked, with an assignee) in a database has an `updated_at` older than `staleClaimHours` (12 hours by default), and the exporter's stranded pass has reported it for 30 minutes (`beads-claims-no-live-owner`, warning). A bd comment does not move `updated_at`.

## Where to check

- The Beads dashboard: Claims and age, then Which beads.
- `bd list --label escalated`: an escalation consumer may already have filed a bead for it.

## Possible causes

- A session died or was abandoned while holding the claim.
- A long-running session is working the bead without updating it.

## Resolution

Release the claim: `bd update <id> --status open --assignee "" --append-notes "dormant since <t>, may resume"`. A claim held by a `<session-uuid>-drain` or `<session-uuid>-unblock` actor is released automatically by `pb claims reclaim-dormant` (run at the start of each `/pb:drain-beads` and `/pb:unblock-human-beads` claim cycle and in `/pb:unstick-beads`) once the session has no live process and its transcript has been idle for 6 hours; it leaves every other assignee alone, so a claim held by a person or a pool actor still needs the manual release above, and the alert fires until a loop runs. The alert clears when the claim is released or the bead is updated.
