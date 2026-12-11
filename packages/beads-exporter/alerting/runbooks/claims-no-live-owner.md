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

Release the claim: `bd update <id> --status open --assignee "" --append-notes "dormant since <t>, may resume"`. Nothing releases a claim automatically. The alert clears when the claim is released or the bead is updated.
