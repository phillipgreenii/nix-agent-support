# Drain subagents carry their standing constraints and report block in their agent definitions

**Status**: Accepted — operator approved in an interactive session on 2026-11-29, verbatim: "doing B
seems like a good thing to do, even if we do A. So, lets do B right now. As it is a simple win."
Amends ADR 0113 without superseding it.
**Date**: 2026-11-29
**Deciders**: the operator (Phillip), in an interactive session on 2026-11-29

## Context

A `/drain-beads` orchestrator applies `pb:drain-one` inline for every bead; only implementation
(`pb:drain-implementer`) and landing (`pb:drain-lander`) run in subagents (ADR 0113). Everything the
orchestrator reads, composes or receives per bead stays in its context. Measured on one drain session
(2026-11-29, Sonnet 5.5, context per turn = `input_tokens + cache_read_input_tokens +
cache_creation_input_tokens`), context grew from 63.8K to 215.7K tokens over 13 claimed beads, and one
fully landed bead cost 202.6K − 191.8K = 10.8K tokens.

Measured inputs from the same transcript (characters; 2.48 characters per token, from the
`delegate.md` Read: 20,767 characters of tool result added 8,364 tokens, 20,767 ÷ 8,364 = 2.48):

| Item                                   | Measured                                                          |
| -------------------------------------- | ----------------------------------------------------------------- |
| Implementer brief                      | average 2,178 characters over 7 briefs                            |
| Lander brief                           | average 1,659 characters over 5 briefs                            |
| Hand-back report (incl. harness frame) | 11 reports, sum 40,808, average 3,710                             |
| Bead read, text vs projected JSON      | 3,935 vs 2,580; 15,743 vs 10,192; with a design 129,140 vs 37,767 |

Most of each brief restated the same standing constraints, and each report was free-form prose.

## Decision

1. **Version token.** One token names the agent-side contract version. It appears only as the exact
   line `Standing constraints version: <token>` in each drain agent body and in the fixed brief
   sentences, and is bumped whenever the agent-side contract changes. Nothing goes into the frontmatter
   `description:`.
2. **Implementer standing constraints** move from `references/delegate.md` into a
   `## Standing constraints` section of `agents/drain-implementer.md`, with the same MUST/MUST NOT force:
   scratch location, timeouts, commit before gate, no network contact, no persistent `cd`, the one-turn
   and `bgwait`/`Monitor` wait rules (the `Monitor` pattern verbatim), no mutation testing, the gate
   order, the exhaustive orchestrator-only verb list, no bead ids in the repository, the pg-gwm lease
   prohibitions and the four report statuses. A brief MAY grant a named exception only to the
   network rule. The brief-composer rules (a brief MUST NOT ask for mutation testing, MUST NOT tell an
   agent with Agent children otherwise, MUST NOT transcribe the bead) stay in `delegate.md`.
3. **Lander standing constraints** move from `references/land.md` into `agents/drain-lander.md`, merged
   with its existing bullets and settled toward the stricter form: literal absolute paths only (the
   `"$WT"` and subshell forms are dropped, since they contradict the bare-command rule), the branch
   precheck, no handler named, the handler's own retry bound, the FF-1b and FF-1c hard gates with each
   step its own bare call, no PR merge and no primary push, and the one-turn wait rule. `land.md` keeps
   what the orchestrator acts on.
4. **Terse report blocks.** Both agent files define the final report as a fixed plain-text block
   (implementer target at most 1,500 characters, lander at most 900); narrative belongs in the commit
   message body.
5. **Pointer briefs with a self-healing version guard.** Both briefs carry ids, paths, the hook state
   when the commit gate is not in force, bead-specific scope and one fixed sentence: when the agent
   definition lacks the current version line, the subagent Reads the installed agent file first, and
   reports `stuck` if that Read fails. The brief MUST NOT restate the constraints or the report format.
6. **Compact bead read.** UNDERSTAND reads the bead through one projected `--json --include-comments`
   command that prints every comment untruncated and only the length of the design; the design is read
   in a second projected read only when the rest does not settle the target repos, the repo span or
   live-only acceptance checks.

## Consequences

- Expected saving per landed bead, assuming future briefs and reports resemble the sample: briefs
  (2,178 − ~900) + (1,659 − ~600) = 2,337 characters; reports 2 × 3,710 − ((1,500 + 450) + (900 + 450))
  = 4,120 characters; bead read 3,935 − 2,580 = 1,355 characters. Total about 7,800 characters ÷ 2.48
  ≈ 3.1K tokens of 10.8K, about 29%.
- **Version skew is self-healing.** A session loads agent definitions at session start but reads
  skill and reference text from disk later (first claim, or after compaction), so across a
  `pn workspace apply` the brief is the newer side. An older definition still treats the brief as
  authoritative, so it follows the fixed sentence and reads the current file from disk. The reverse
  skew (old brief, new agent) is harmless, because the old brief restates the constraints. If the Read
  is refused (a restricted unattended session), that one bead goes through normal STUCK; the next
  session loads current definitions.
- **A deliberate addition:** when `$CLAUDE_CODE_TMPDIR` is unset, the implementer uses a fresh
  directory under `/tmp`.
- The bead ids that cited the incidents behind the moved rules left `delegate.md` and `land.md` with
  the moved text; the incidents stay as short plain descriptions. No other file was scrubbed.
- The CURATED PATH (`plan-decompose:packet-implementer`) keeps its constraints inline in its brief,
  because that agent's own file leaves them to the dispatcher. Both paths share one statuses section
  and one pg-gwm note in `delegate.md`.
- `line-accounting.sh` (ADR 0089) is a historical one-time proof that already fails on `main` (its base
  `07890223` no longer exists; with `c81cb6981^` it exits 2 with 85 unaccounted lines) and is not
  extended.
- Text contract guard: `checks.<system>.test-pb-drain-brief-diet` (`tests/pb-drain-brief-diet.bats`),
  with a negative control per assertion; the projected read is covered by `test-pb-jq-envelope`
  against the real `bd`.
- Moving `drain-one` itself into a subagent is a separate, later decision.
