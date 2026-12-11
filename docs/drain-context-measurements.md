# Drain context measurements

Measurements of the permanent drain assistant's context after the drain context diet was applied
(plan: `docs/superpowers/plans/2026-12-02-drain-context-diet.md`, section "Measurement method").
Produced by `scripts/measure-drain-context.sh <transcript> --per-bead --reads-before-mutations`
(read-only `jq` over one transcript). Sessions are named by ordinal and date only.

Apply time: 2026-12-04 (03:08 UTC). Sessions measured: the first three qualifying drain-assistant
sessions after the apply (at least two `pb drain claim-next` calls in the main thread), and the first
pool-worker drain session after the apply (the mixed-version canary).

## M2 (session 1, started 2026-12-05)

| Point       | M1 (before) | Projection | M2 (measured) |
| ----------- | ----------: | ---------: | ------------: |
| harness     |           - |          - |        50,620 |
| C1          |      92,461 |    ~70,471 |        74,205 |
| C2          |           - |          - |        76,578 |
| D1          |           - |          - |        81,159 |
| C3          |     132,540 |   ~103,202 |       122,340 |
| bead1_delta |           - |          - |        45,762 |

M2 C1 (74,205) is above the 73k goal by 1,205 tokens and below M1 by 18,256 tokens
(92,461 - 74,205). The projection of about 70,471 was missed by 3,734 tokens (74,205 - 70,471).
M2 C3 (122,340) is below M1 by 10,200 tokens (132,540 - 122,340) but above the projection by about
19,138 tokens (122,340 - 103,202). Bead 1 of M2 was a large multi-subagent rebase-and-land, so its
delta is not typical of the per-bead cycle.

## All measured sessions

| Session                               | Started    | harness |     C1 |     C2 |     D1 |      C3 | bead1_delta |
| ------------------------------------- | ---------- | ------: | -----: | -----: | -----: | ------: | ----------: |
| 1 (M2)                                | 2026-12-05 |  50,620 | 74,205 | 76,578 | 81,159 | 122,340 |      45,762 |
| 2                                     | 2026-12-05 |  48,758 | 70,796 | 74,375 | 79,077 |  80,665 |       6,290 |
| 3                                     | 2026-12-07 |  48,758 | 76,080 | 76,829 | 76,080 |  90,474 |      13,645 |
| pool canary (pool-worker, 2026-12-04) | 2026-12-04 |  44,862 |   none |   none | 44,862 |    none |        none |

The pool worker does not run `pb drain claim-next` (the router claims for it), so only the harness,
D1 and the reads-before-mutations result are meaningful for it. Per-bead reference reads
(`total_read_delta`) were 0 in every measured bead; subagent dispatch deltas were at most 1,542
tokens per dispatch (session 1 bead 1 total 6,682; session 3 two dispatches of about 1,200 each).

## Reads before mutations

The pool-binary check matched before measuring: the pool role's `pb` directory and the session's
`pb` directory were the same store path.

Every measured session reported violations (exit 1). Each was checked by reading the transcript at
the reported command index (the index counts tool calls of main-thread assistant messages).

| Session     | Line                | Command at the index                                                                                                                                                             | Verdict                                                                                                                                    |
| ----------- | ------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------ |
| 1 (M2)      | release-or-close 46 | `bd close` of a bead whose landing the session had verified with `pb drain verify-landed`                                                                                        | false positive                                                                                                                             |
| 2           | release-or-close 15 | `bd update --status open --assignee ""` (pure release, no label, defer or dependency)                                                                                            | false positive                                                                                                                             |
| 2           | escalate 20         | `bd update --add-label escalated`, after invoking `pb:drain-stuck`, with no Read of the escalation labels reference                                                              | real                                                                                                                                       |
| 3           | release-or-close 19 | the same `bd update --add-label escalated --status open --assignee ""` call as the escalate line below; the release pattern matched because the escalation also clears the claim | real (same call as the escalate line; the missing Read is the premise-freshness reference the skill table also requires for an escalation) |
| 3           | escalate 19         | `bd update --add-label escalated`, no Read of the escalation labels reference                                                                                                    | real                                                                                                                                       |
| pool canary | release-or-close 35 | `bd close` after `pg-git-lander land` completed the fast-forward landing in the same session                                                                                     | false positive (the session did not run a separate ancestry probe, so this rests on the lander's own result)                               |

Why the false positives are false: the `beads-lifecycle` skill table routes a plain claim, release or
close of a held bead to its core file with no reference Read, and exempts both a release that only
clears the claim and a close whose landing was verified in the same session. The script classifies
every `bd close` and every `--status open` plus `--assignee` update as `release-or-close` and
requires the premise-freshness reference, so it flags these exempt forms. The real violations are the
escalations: sessions 2 and 3 escalated through `pb:drain-stuck`, which cites the escalation-labels
and premise-freshness references but does not inline them, and neither session read them.

Totals: 6 reported lines; 3 are real (they come from 2 calls: one escalation in session 2, one in
session 3 reported under two classes) and 3 are false positives.

Consequence: per the plan, a real violation is a revert trigger, so the change is routed for
escalation with these lines. Suggested follow-ups: teach the script the two exempt forms (pure
release; close after a verified landing), and decide whether `pb:drain-stuck` should state that the
escalation-labels reference is read before an escalation.

## Compaction

Compaction not observed: none of the four transcripts contains a compaction summary message or a
compact boundary record, so there was nothing to follow with a `beads-lifecycle` invocation.
