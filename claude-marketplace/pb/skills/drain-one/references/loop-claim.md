# Claim queue and container guard: rationale

Read this when the command's Container guard or `--exclude-type epic` text leaves you unsure why a rule exists, or when a claim keeps returning the same container. The command carries the rules themselves; this file carries the reasoning and the full demotion argument. The release call is the one the command's Container guard section shows.

**`--exclude-type epic` is load-bearing, not cosmetic** (the reason follows). In this workspace's convention every epic — sampled across all
open and closed epics, no exception found — decomposes into children that carry
the actual closeable work; the epic bead itself is never the direct target of
implementation (a container has no deliverable of its own). Left unfiltered,
`bd ready`'s tie-break for equal priority sorts by `created_at` DESCENDING
(confirmed live against `bd` 1.0.4: `--sort priority`, the default, orders
same-priority issues newest-created-first, distinct from `--sort oldest`/
`hybrid`), so the single newest bead at a priority wins EVERY time and a
claim → observe-container-note → release cycle re-picks that SAME epic forever
— starving every other ready bead at that priority, exactly the busy-loop this
bead reported. `--exclude-type epic` removes the whole class from the atomic
claim so this hazard cannot surface via this path. It does not lock any epic
out of drain forever: the documented id-targeted safe path ("Optional scope
arguments" below, `bd update <id> --claim`) still reaches a specific epic
instance on the rare occasion one is genuinely meant to be claimed directly.

**Container guard — loop response.** The probe itself (the container-note
check and the children-existence probe, run on a claimed bead that is NOT type
`epic`) is the first step of the `pb:drain-one` skill, which you apply at step 2
below. It returns the outcome `container-hit` while you STILL HOLD the claim;
this section is what the loop does about it. The consecutive-hit budget below is
counted HERE: it counts `container-hit` outcomes within one CLAIM invocation and
resets on any other outcome. Where this response says "route to STUCK", follow
"STUCK routing" below.

A match on EITHER check means this is a dependency-shaped non-issue, not a
park: release it in ONE call (B-2/B-3: status and assignee together, no label change) —
then re-run the CLAIM sequence above. Bound the two checks to a SHARED budget
of 3 consecutive container-guard releases (a hit on either check counts)
within one CLAIM invocation; a 4th hit without making progress means the
guard itself isn't resolving the hazard — most often a non-`epic` container
that OUTRANKS every other ready bead on priority, so it re-wins the list
step's tie-break every single pass (live instance: a P1 container whose only live children were `human`-labeled
sat above every P2 ready bead and re-won the claim 4 times running). **D-9**
forbids the two mechanisms that would normally pull a bead out of this race
(a `--blocked-by` edge onto its own child, a `--defer`), so before routing
to STUCK, take the one D-9-compliant lever left: demote the container's own
priority to match its children's — but check BEFORE spending the write,
not after: read the child priority `<n>` off the check-2 listing (or run
that query now if only check 1 fired) and compare it to the container's
OWN current priority. If they already MATCH, the write is a known no-op —
it would read `<n>` and write that same `<n>` straight back, changing
nothing and guaranteeing the container re-wins the very next claim's
tie-break exactly as before — so skip it and route directly to STUCK now,
with a comment noting demotion was a no-op (same-priority) rather than
performing a self-priority write that changes nothing and waiting for a
4th hit to discover that. Only when the priorities DIFFER is the write
worth spending: `bd update <id> --priority <n> --actor "ID"`. This is
neither a blocking edge nor a defer, is non-destructive and reversible,
and stops the container from dominating the same priority tie next pass.
Release it (as above) and return to CLAIM — this alone resolves the common
case without ever reaching STUCK. Do NOT loop a third round of the
budget-of-3 on the same container waiting for it to recur that many times
again — a SINGLE post-demotion hit (or the same-priority no-op detected
above) is what routes it to STUCK, not a fresh budget of 3: record in the
STUCK findings (a bead comment, not a stop) the bead id, whichever check fired (the note verbatim for check 1, the child
ids and statuses for check 2), and either the priority already applied or
the same-priority no-op finding, rather than looping (P-4: a blocked
precondition MUST bound its repeats and name the escalation). A bead
surfaced to STUCK this way — whether after a genuine post-demotion hit or
via the same-priority no-op shortcut — is a candidate for having the
container-note marker added to its `notes` by whoever resolves it, so the
same parent does not need check 2 again on its next claim.
