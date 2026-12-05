# pg-assistants sessions deny prompts and cannot ask questions

**Status**: Accepted (the operator, Phillip, ruled 2026-12-05; the preferred approach was implemented)
**Date**: 2026-12-05
**Deciders**: Phillip Green II

## Context

On 2026-12-05 the `drain` assistant session sat on a permission prompt for about a day. It held an
in-progress bead whose lease had expired, and that bead blocked seven siblings. `pg-assistants status`
showed the session as running, and the stale claim surfaced only in a sweep. The operator ruled,
verbatim: "if questions are allowed, we need to detect that quicker. alternatively, we can disallow
questions, which is the preferred approach."

## Decision

Every assistant session starts with `--permission-mode dontAsk --disallowed-tools AskUserQuestion`
(`supervisor.NoPromptFlags`, added to `LaunchArgv` after the `--allowed-tools` values).

- `dontAsk` (a mode of the installed claude CLI, checked 2026-12-05) denies a tool call that no allow
  rule, settings entry or approving hook covers, instead of showing a prompt. The operator's own
  settings and hooks still approve what they approve, so existing assistants keep working; only a call
  that would have prompted is now refused and the model carries on.
- Removing `AskUserQuestion` means the session cannot pose a multiple-choice question; the session
  prompt already tells it to write open questions into its notes.
- `--permission-prompts none` was rejected: it applies to `--print` only.

Detection (the fallback) is not built: with no prompt possible, the remaining stall is a turn that ends
with no exit request, which the existing idle ladder already covers (`IDLE` in `NOTE`, nudge,
interrupt, kill).

## Claim whose session ended

A session that ends or is killed leaves its bead claim to the claim's own lease: the lease expires and
the unstick sweep releases it. This decision adds no release path inside pg-assistants, which does not
know which bead a session holds.

## Consequences

- A tool call that needs a prompt is a denial the session sees; an assistant that needs a new tool
  gets it through `allowed_tools` (`allowedReads` in the module) or the operator's settings.
- Test: `TestLaunchArgv*` (unit) and `TestRealClaudeDeniesInsteadOfPrompting` (integration tag, real
  `claude -p` with the same flags) which shows a would-prompt command is denied and does not run.
