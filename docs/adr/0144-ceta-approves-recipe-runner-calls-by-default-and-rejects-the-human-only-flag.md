# CETA approves recipe runner calls by default and rejects the human-only flag

**Status**: Accepted (operator ruled 2026-12-30 and 2027-01-01; records an operator-ruled exception to ADR 0075 R1)
**Date**: 2027-01-01
**Deciders**: Phillip Green II

The key words MUST, MUST NOT, SHOULD, SHOULD NOT and MAY in this record are to be read as in RFC 2119.

## Context

A recipe runner such as `just` is the interface through which an agent builds, deploys and administers a
repository. CETA approves a runner call only when the recipe's name is listed per tool
(`buildtools.verbScopedApprovals`), so every new recipe starts as a prompt, and a name list says nothing
about the few recipes that are for a person: those that show a secret, remove something that cannot be
recovered, or need the operator's own login.

## Operator rulings (Phillip, verbatim)

- 2026-12-30, on the default: "this allows the default of allowing just commands for agents, but also
  allow few exceptions for humans to have helper just commands only for them."
- 2027-01-01, on the exceptions: "commands which display secrets are human only, but if a command pulls a
  secret and writes it to someplace secure, then an agent can run it. unrecoverable deletes/removals
  would require a human." and "removal of volumes should require confirmation and not be auto allowed".
- 2027-01-01, answering whether the change may be built in the old approver engine: "1 yes".

## Decision

1. **Approve by default.** A call of a configured recipe runner is approved unless a stated condition
   fails: the recipe file lies inside the configured roots, its repository carries the required guard, and
   the flags, variables, recipe name and arguments are ones the approver can judge. A condition that
   fails makes the call abstain, with a reason of its own. The approval belongs to the build-tools rule
   and lands as a change of its own after this one; until then a runner call is judged as before.
2. **The exception is a flag.** A human-only recipe requires the runner's human-only flag and fails
   without it. CETA MUST reject a runner call that carries the flag, in every permission mode: as an
   argument, anywhere in the command while the call has a live expansion, or in text or argv that another
   program runs.
3. **Secrets stay out of the transcript.** CETA MUST reject a configured display form (a recipe whose
   arguments make a program print secret values) when the output would reach the transcript. Into a pipe
   it abstains. Into a file the call goes on to the normal conditions.
4. **Policy is data.** The runner, its flag, roots, required guard, excluded recipes, display forms with
   their message, and allowed variables come from `buildtools.recipeRunners` in the consumer's
   `rules.json`. The code names no consumer recipe. Without an entry nothing changes. An entry without a
   tool, roots or human-only flag is dropped on load.
5. **The reject is its own rule, second in the chain.** `recipe-human-only` runs after
   `pg-attention-actions` and before `config-rules`, because an `approvedCommands` entry approves
   argument-blind (ADR 0040) and would otherwise approve the flag.
6. **Reasons are an interface.** Every verdict on a runner call starts with `recipe-runner/<slug>: `, so
   the decision log can be grouped by it. The rejects are `human-flag`, `human-flag-expansion`,
   `human-flag-evaluator` and `display-secret`; this rule's abstain is `display-pipe`.
7. **Exception to ADR 0075 R1.** R1 says the old engine receives no fixes. This change is built in
   `internal/rules` under the operator's "1 yes" above, because the old engine is what the live hook runs.
   The precedents are ADR 0104 and ADR 0129. The effect engine needs the same behaviour before it
   replaces the rule chain.

## Consequences

- The approver is one of two guards. The recipe itself refuses to run without the flag and inside an
  agent session, so a spelling the approver cannot see still meets the recipe's own check.
- Text that another program runs is parsed like a command, so a commit message, a search pattern or a
  file being written that names the tool and its flag is not rejected.
- The rule cannot see a flag that is not in the command: one assembled at run time from parts, read from
  a file or another variable, or written to a script that is run later. A command the parser cannot read
  ends at the no-opinion floor.
- A display call whose output the shell captures (`x=$(...)`) or a surrounding group redirects
  (`{ ...; } > f`) is rejected like a printing one. Redirecting the call itself to a file avoids it.
- A command that mentions the flag somewhere and calls the runner with an unrelated variable is rejected
  too; the reason says to run the call on its own.
