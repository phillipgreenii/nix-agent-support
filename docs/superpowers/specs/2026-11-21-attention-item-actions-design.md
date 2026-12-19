# Attention Item actions — design

**Status**: Accepted (2026-12-19). The operator approved the design on 2026-12-19 (section 13,
the review-4 ruling). Nothing here is implemented and no decomposition has been filed yet. Every
operator question in section 13 is decided; only verification items for the decomposition remain.
**Date**: 2026-11-21, revised 2026-12-18 (the alert producer is now the Alertmanager backend, and
low disk uses the existing host disk alert rules), revised again 2026-12-18 after review 1 (fixed
argv with no parameters; one CLI, `pg-attention-actions`; matching, field placement, decoding,
menubar feedback and repo ownership specified), revised a third time 2026-12-18 after review 2
(fan-out decoding, merge-safe options, guarded contributor modules, menubar budget and last-run
row), and simplified 2026-12-18 by operator ruling (section 13, the simplification rulings): every
`argv[0]` is an absolute store path; the agent flag has two states; one `run` command, with
`--human` passed by the menubar and refused by one small CETA rule; the build-time CETA
consistency check and the `verdict` verb are removed; Hermes is denied the command. Hardened
2026-12-18 after review 3, inside that design: the CLI finds its registry beside its own store
path and never through the environment; the child gets an allowlisted environment; the CETA rule
rejects every `pg-attention-actions` call that is not an exact approved form, with a narrow
opaque-evaluator backstop; the CLI grammar is strict and `run --human` refuses inside a Claude
Code session; the guards land before the CLI is enabled; the agent rules carry the agent duties;
`timeout_seconds` on agent-allowed entries is capped at 540; a security argument opens section 5.
Revised 2026-12-19 after review 4 by operator ruling (option A): the `human_only` guard is stated
as preventing accidental agent execution, not as containing a hostile agent; the menubar's
`--run-action` mode is dropped in favour of `run --notify`; agents may not pass
`--client menubar` and the audit log is advisory; the reclaimer's own registry is pinned for action
children; the Hermes deny matches the name anywhere; section 1's CETA facts are corrected; the
remaining routes are documented limits; accepted the same day.

Like the other files under `docs/superpowers/specs/`, this file is an extraction source, not a
durable citation target. The key words MUST, MUST NOT, SHOULD, SHOULD NOT and MAY are used as in
RFC 2119. This repository is public: deployment specifics are deliberately absent.

## 0. Summary

Operator ask (2026-11-12, verbatim): "i would like it if there was a way for attention items to
have an optional set of possible actions to take with regards to the attention. ie, low disk space
may include a way to run the pg-disk-reclaimer. this action should include if the action is
something an agent can/should run or if it is human only."

Today an Attention Item says that something needs attention and never what to do about it. This
design adds **actions**: operator-defined, named commands with a fixed argv that a consumer MAY
offer next to an item. Each action carries a two-state **agent flag**: `allowed` (an agent MAY run
it) or `human_only`.

Chosen design, in one paragraph: action definitions live in an operator-owned nix registry (the
pattern `pg-disk-reclaimer` already uses). Each entry holds its whole command, every argument
included, with `argv[0]` an absolute `/nix/store/.../bin/<tool>` path; v1 has no parameters and no
substitution. Producers MAY name an action id, and never supply argv. A **match rule** in the same
registry attaches actions to items by an exact match key. The attention aggregator resolves ids to
**descriptive offers** and passes them to consumers through an additive `actions` field (attention
schema version 4). The offer carries no argv, only the action id, label and flags, so the wire
stays descriptive and stateless. One small CLI, `pg-attention-actions`, runs an action by id:
`run <id>` runs an `allowed` action and refuses a `human_only` one; `run <id> --human` runs any
action. The menubar passes `--human` on every click, because a click is a person. CETA's whole
part is one small rule that approves `run <id>` (and the read-only verbs) in one exact form and
rejects every other `pg-attention-actions` call an agent submits, `--human` in any spelling
included. The registry, not CETA, decides which actions an agent may run:
marking an action `allowed` is the operator approving it. The `human_only` guard prevents
accidental execution by agents that follow their rules; it does not contain a hostile or
deliberately evasive agent (section 5, Threat model).

## 1. Context and constraints

```mermaid
flowchart LR
    P[Producers: alert-alertmanager, alert-pagerduty, calendar, agent-session, issue-beads] -->|AttentionItem v3| A[pg-connector attention list]
    D[pg-desk attention evaluator] -->|AttentionItem v3| A
    A -->|aggregated JSON| M[lat-menubar SwiftBar plugin]
    A --> PD[pg-desk]
    A --> H[hand-to-human beads]
```

Facts this design builds on:

- The wire shape is `{type, id, summary}` plus optional `severity`, `url`, `group{key,label}`
  (`AttentionSchemaVersion = 3` in `packages/pg-connector/pkg/schema/attention.go`). The aggregated
  `pg-connector attention list --output json` adds `via[]`, `truncated`, `total_before_cap`,
  `sources[]` (`packages/pg-connector/internal/cli/attention.go`). Each field so far was one
  additive bump.
- The schema is deliberately stateless and descriptive: it MUST NOT carry acknowledge, hide or
  unhide state. Resolving a signal means doing the underlying thing, and the item clears when its
  producer stops reporting it. The `AttentionItem` doc comment also forbids aggregation fields on
  the per-source type; aggregation fields live on `MergedAttentionItem`, which embeds it.
- The aggregator keys each source's items by its backend name in `attention.sources` (for alerts,
  `pg-connector-alert-alertmanager`), decodes each source's result with `scriptout.Decode` into
  `[]schema.AttentionItem`, and marks the whole source degraded on a decode error. It then dedups
  by `{type, id}`; the merged item keeps only the winning contributor's fields.
- `pg-connector config validate` compares each backend's declared attention schema version with
  the umbrella's for exact equality (`checkSchemaVersions` in
  `packages/pg-connector/internal/cli/config_validate.go`). Every attention backend in this
  workspace takes the value from the one constant `schema.AttentionSchemaVersion`: the
  pg-connector backends directly, and `pg-desk-attention` through its local replace of the
  pg-connector module. No attention backend outside this repository was found.
- Alerts reach the attention list through the Alertmanager backend
  (`pg-connector-alert-alertmanager`). Its attention item carries `ID = idPrefix + fingerprint`,
  `summary`, `severity` and `url` only. The rule uid is on the full alert (`schema.Alert`,
  Alertmanager extension `rule_uid`, read from the `rule_uid` label with `__alert_rule_uid__` as
  the fallback) and is not on the attention item. Alert severity maps closed-table onto the
  attention enum: `critical` to `critical`, `error` to `high`, `warning` to `medium`, `info` to
  `low`. Suppressed (inhibited or silenced) alerts are dropped from the attention list.
- `pg-disk-reclaimer reclaim --aggressiveness N [ids]` is a dry run by default and mutates only
  with `--apply`. Under `--apply` a selection holding a level 4 or 5 variant asks one interactive
  confirmation on the terminal; with no terminal it runs nothing and exits 3, and `--apply --yes`
  answers it without asking. The operator rule on containers and reclaim (C-3) says agents run it
  only as a dry run with explicit item ids and ask the operator for any `--apply` at level 4 or 5.
- CETA judges an agent's direct `pg-disk-reclaimer` call with its own rule
  (`internal/rules/pgdiskreclaimer` in `packages/claude-extended-tool-approver`): a dry run with
  explicit ids is Approve, and only the bare executable name with no environment prefix is
  approved. For `--apply` the rule returns NotApplicable, so the chain continues and, with no other
  rule deciding, ends at NoOpinion (`internal/setup/pgdiskreclaimer_hook_test.go`). This design
  leaves that rule unchanged; it governs an agent that runs the tool directly.
- The reclaimer reads its registry through `XDG_CONFIG_HOME` and executes commands named by
  environment variables (`PGDR_NOW_CMD`, `PGDR_FREE_KB_CMD`), and a dry run runs each selected
  item's size command, so whoever controls a reclaimer process's environment controls what it
  executes. That is why the direct rule refuses an environment prefix.
- pg-router pool workers run Claude Code with `--permission-mode bypassPermissions`
  (`packages/ccpool/internal/launch/launch.go`), where a call CETA leaves at NoOpinion executes.
  A guard that only "does not approve" is therefore no guard in a pool worker; it MUST Reject.
- CETA's safe-commands rule approves `export` and `env` as builtins, and the xargs path abstains
  (NotApplicable) for an inner command it does not know; a separate earlier leaf can therefore
  change the environment of a later leaf in the same Bash call.
- CETA's rule chain (`internal/setup/factory.go`, `RuleChain`) is first-match per leaf: every
  decision a rule returns short-circuits the chain, and `config-rules` (a consumer's
  `approvedCommands` entries, argument-blind) is first today. A Bash command's leaves fold
  most-restrictive-wins. The parser unwraps the `env` and `command` prefixes and the runners
  `nohup`, `nice`, `stdbuf`, `timeout` and `bgrun`, so a rule sees the inner command; a leaf's
  `Executable` is the token as written, so an absolute-path invocation keeps its path. `bash -c`
  and `sh -c` are NOT unwrapped for rules in general (a rule that needs the inner script calls
  `cmdparse.UnwrapShellDashCChain` itself, which recognises only the literal `-c` flag), and
  `xargs` is deliberately not unwrapped by the parser. Many other launchers are not unwrapped
  either (`exec`, `caffeinate`, `script`, `watch`, `find -exec`, `fd -x`, `tmux new-window`,
  `osascript -e`, `python3 -c`, `perl -e`, `ksh -c`, `fish -c`, and others).
- A command the bash parser cannot parse (an unterminated heredoc, which bash still runs with a
  warning, or a construct of another shell) gets a NoOpinion floor, and no rule sees its leaves
  (`internal/engine/engine.go`, the unparseable branch of the expression evaluation). In a
  `bypassPermissions` worker that call executes.
- CETA judges shell text only for the Bash tool. Other Claude Code tools that run a shell command
  are approved without looking at the command: the `claudetools` rule approves `Monitor`
  unconditionally (`internal/rules/claudetools/claudetools.go`), and Monitor's command runs in the
  same shell environment as Bash.
- SwiftBar runs plugins with a minimal environment; the lat-menubar plugin's nix wrapper extends
  `PATH` itself.
- The lat-menubar plugin records that a "Triage to Agent" action was deliberately deferred. That
  action is out of scope here.

Non-goals: triage-to-agent, acknowledging or hiding items, any state on the attention wire,
parameterised actions (deferred, section 4.3), and a general remote-execution facility.

## 2. Motivating journey and agent eligibility

```mermaid
sequenceDiagram
    participant S as Alertmanager backend
    participant A as Aggregator
    participant U as lat-menubar
    participant O as Operator
    participant G as Agent
    participant C as CETA
    S->>A: item {type: alert, id, match_key: host-disk-low}
    A->>U: item + offers [disk-reclaim-dry-run (allowed), disk-reclaim-apply (human_only)]
    O->>U: opens dropdown, sees both offers inline under the item
    G->>C: Bash: pg-attention-actions run disk-reclaim-dry-run
    C-->>G: Approve (no --human)
    G->>G: run executes the allowed dry run
    G->>C: Bash: pg-attention-actions run disk-reclaim-apply --human
    C-->>G: Reject (agents may not pass --human), so the agent asks the operator to click
    O->>U: clicks disk-reclaim-apply (menubar runs run --human, a terminal opens, the reclaimer asks its own confirmation)
    S-->>A: stops reporting the item once space is freed
```

Under C-3 the same tool has two offers with different agent flags. The flag therefore belongs on
the **action**, not the tool. Every argument is fixed in the registry entry, and `argv[0]` is the
tool's absolute store path (shown here as `.../bin/pg-disk-reclaimer`):

| Action id (example)            | argv (fixed in the entry)                                                    | Agent flag   | Why                                                                    |
| ------------------------------ | ---------------------------------------------------------------------------- | ------------ | ---------------------------------------------------------------------- |
| `disk-reclaim-dry-run`         | `.../bin/pg-disk-reclaimer reclaim --aggressiveness 4 <item id> ...`         | `allowed`    | A dry run with explicit ids mutates nothing; C-3 permits it for agents |
| `disk-reclaim-apply`           | `.../bin/pg-disk-reclaimer reclaim --aggressiveness 4 --apply <item id> ...` | `human_only` | C-3 forbids agent apply at level 4 or 5                                |
| `disk-reclaim-list` (optional) | `.../bin/pg-disk-reclaimer list`                                             | `allowed`    | Read-only                                                              |

`<item id> ...` stands for literal `pg-disk-reclaimer` registry item ids that the operator writes
into the entry. A different level or selection is a different registry entry. A dry run is not a
separate flag state: it is an `allowed` entry whose argv is the dry run.

Agent-eligible parts: running `allowed` offers. Human-only parts: every `--apply`, and every
action that needs an interactive session (login flows, confirmations).

## 3. Candidate designs and the choice

| Option                          | Idea                                                                        | Pros                                                           | Cons                                                                                                          |
| ------------------------------- | --------------------------------------------------------------------------- | -------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------- |
| A                               | Producers fill an `actions` array with argv on the item (schema v4)         | One command for all consumers; additive pattern                | Couples producers to tools; argv on the wire is a trust question; imperative field against a stateless schema |
| B                               | Registry in nix config maps a match to actions, attached at read time       | Argv operator-owned; producers stay dumb                       | Matching needs its own design; needs an owner                                                                 |
| C                               | Annotations or bead metadata carry actions                                  | Zero config                                                    | REJECTED: a command-injection surface for anyone with alert-rule or bead edit rights                          |
| D                               | A separate `pg-connector actions list` capability keyed by item             | Attention wire stays strictly stateless                        | Every consumer makes a second call and must join by item key; races between the two calls                     |
| **B plus passthrough (chosen)** | B for definitions, additive v4 `actions` offer field on the aggregated item | Argv off the wire; one call; matches the additive bump pattern | Needs a matcher owner and a v4 bump                                                                           |

Decision: **B plus passthrough**, approved by the operator on 2026-12-18 (section 13, question 1).
Option D stays documented as the fallback should descriptive offers ever be judged to violate the
stateless principle.

Rationale as design patterns: the registry is a **Registry** plus **Command** pattern (a named,
parameterless command object resolved by id); the match rules are a **Specification** (each rule is
a predicate over the item, and every satisfied rule contributes); the aggregator attaches offers as
a **Decorator** over the item, leaving producers unchanged; `pg-attention-actions` is a **Facade**
over resolution, the agent/human gate, timeout and audit; the CETA rule is a **Guard** on the one
flag an agent must not pass; consumers are **Adapters** that render offers in their own medium.

## 4. Architecture

```mermaid
flowchart TB
    subgraph nixcfg[Operator nix config - sole definition site]
        REG[action registry: id -> label, absolute argv, agent flag, other flags]
        RULES[match rules: source, type, exact match keys -> action ids]
    end
    PROD[Producer item: type, id, summary, optional match_key and action_ids] --> AGG[Aggregator: resolve per contributor, merge, decorate]
    REG --> AGG
    RULES --> AGG
    AGG -->|item + offers v4, no argv| CON[Consumer: lat-menubar or agent]
    CON -->|"menubar click: run id --human"| CLI["pg-attention-actions run"]
    CON -->|"agent Bash call: run id"| CETA["CETA rule: reject --human, approve run id"]
    CETA -->|"approved: exact form only, everything else rejected"| CLI
    CLI -->|"read the registry beside its own store path, refuse human_only without --human"| REG2[registry baked into the configured CLI package]
    CLI -->|"exec absolute argv0, allowlisted env, timeout, audit line"| TOOL[tool]
```

### 4.1 Action definition (registry, nix only)

Each registry entry has these fields. The registry is the only place argv exists.

| Field                  | Type                                                          | Required                                                                                                  | Meaning                                                                                                                                                                                                                                                            |
| ---------------------- | ------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `id`                   | string matching `^[a-z0-9][a-z0-9-]*$`                        | yes                                                                                                       | Stable identifier producers and match rules reference                                                                                                                                                                                                              |
| `label`                | string                                                        | yes                                                                                                       | Human-readable row text                                                                                                                                                                                                                                            |
| `argv`                 | non-empty list of strings, one definition only (`types.uniq`) | yes                                                                                                       | The whole command, every argument fixed. `argv[0]` is an absolute store path, written in nix as `"${pkgs.<tool>}/bin/<tool>"`. MUST NOT be a shell string. v1 has no substitution                                                                                  |
| `agent`                | enum `allowed`, `human_only`                                  | yes                                                                                                       | Whether `run` without `--human` may run it (section 5)                                                                                                                                                                                                             |
| `confirm`              | bool                                                          | no, default `false`                                                                                       | `run --human` MUST ask on the terminal before running                                                                                                                                                                                                              |
| `destructive`          | bool                                                          | no, default `false`                                                                                       | Consumers style it as destructive and order it after non-destructive offers                                                                                                                                                                                        |
| `requires_interactive` | bool                                                          | no, default `false`                                                                                       | The action needs a terminal and a person (a login, a tool's own confirmation); implies `agent = human_only`                                                                                                                                                        |
| `timeout_seconds`      | positive int                                                  | no; default 300 when not interactive; MUST be absent when interactive; at most 540 when `agent = allowed` | `run` kills the process after this long, counted from the moment the child starts, so after any `confirm` prompt. An interactive action has no timeout, so a login is never killed mid-flow. The 540 cap keeps an agent's run inside the Bash tool's 600 s ceiling |
| `env`                  | attrset of string to string                                   | no, default empty                                                                                         | Fixed environment variables added to the child's allowlisted environment (section 7); a value is a literal, never read from the caller                                                                                                                             |
| `passEnv`              | list of variable names                                        | no, default empty; only on `human_only` entries                                                           | Names `run --human` copies from the caller's environment (for example a login needing the desktop session); never copied without `--human`                                                                                                                         |
| `description`          | string                                                        | no                                                                                                        | Tooltip or help text                                                                                                                                                                                                                                               |

Validation at nix evaluation time (the module's `assertions` and `warnings`):

- ids MUST be unique and MUST match the id regex; two modules giving one id different values MUST
  fail evaluation. The scalar fields already do (a `str` or `bool` option with two differing
  definitions is a conflict), but a plain `listOf str` would concatenate two definitions of
  `argv`, so `argv` MUST use a type that accepts one definition only (`types.uniq`);
- `argv[0]` MUST start with the nix store directory (`builtins.storeDir` followed by `/`) and
  contain `/bin/`; a relative path or a bare name MUST fail. The check reads only the string, so it
  needs no build and no import from derivation; that the file exists is checked by `run` at run
  time (section 7);
- `requires_interactive = true` with `agent != human_only` MUST fail;
- `confirm = true` with `agent = allowed` MUST produce a warning: without `--human`, `run` never
  prompts and refuses a `confirm` action (section 7), so an agent could never run it;
- `timeout_seconds` on an interactive action MUST fail, and above 540 on an `allowed` entry MUST
  fail;
- `passEnv` on an `allowed` entry MUST fail;
- no argv element MAY equal a forbidden flag, so no action can answer a tool's own confirmation.
  The forbidden set is a built-in list in the module (`--yes`) plus the option
  `programs.pg-attention-actions.extraForbiddenArgs` (a list that concatenates across modules).
  The built-in list is not an option default, because any definition of an option replaces its
  default; a tool module that has another confirmation-bypass flag adds it to `extraForbiddenArgs`;
- `destructive = true` with `confirm = false` and `requires_interactive = false` MUST produce a
  warning (a destructive action with no confirmation of any kind).

An action whose tool asks its own confirmation on the terminal sets `confirm = false` and
`requires_interactive = true`, so the person confirms once, in the tool. The reclaimer asks only
when the selection holds a level 4 or 5 variant, so the reclaimer module, which contributes the
reclaim entries and holds the reclaimer registry in the same evaluation, MUST assert for each of
its entries that every item id in `argv` exists in that registry, and, for an `--apply` entry, set
`requires_interactive = true` when some selected item has a variant at level 4 or 5 within the
entry's `--aggressiveness` ceiling, and `confirm = true` otherwise. Every reclaim `--apply` entry
is `human_only`.

**Pinning the tool's own config.** The reclaimer reads its registry from
`${XDG_CONFIG_HOME:-$HOME/.config}/pg-disk-reclaimer/registry.json` and has no registry flag, and a
dry run runs each selected item's size command. With the child's `XDG_CONFIG_HOME` derived from
`HOME` (section 7), a user-writable file there would decide what the allowed dry run executes and
what the operator's apply click deletes. So every reclaim entry MUST set `env.XDG_CONFIG_HOME` to
a store directory holding the module's rendered registry at `pg-disk-reclaimer/registry.json` (a
`linkFarm` of the same `.source` the module installs), and the reclaimer module MUST assert that
each of its entries does. The general rule is in section 4.4 (Location).

**Contributing modules.** A module other than this one that contributes actions or rules (the
reclaimer module, the private login module) MUST define them only when the option is declared,
gating the attribute on `options.phillipgreenii.programs ? pg-attention-actions` (the pattern
`home/programs/pg-task-focus` uses for pg-connector), because defining an undeclared option fails
evaluation even under `mkIf false`, and tests such as `tests/tmp-root-registry.nix` evaluate the
reclaimer module without this one.

### 4.2 Match rules and the matching key

The matching-key gap (the Alertmanager attention item has no rule uid) is closed by an optional,
additive, descriptive item field in the same v4 bump:

- `match_key` (string, optional, omitempty): a producer-chosen, opaque, stable key naming the
  _kind_ of condition, not the instance. The Alertmanager backend fills it with the alert's rule
  uid, using the same lookup it already uses for the full alert (the `rule_uid` label, falling back
  to `__alert_rule_uid__`), so every native alert rule, the host disk rules included, is matchable
  by its uid. The key is descriptive and the producer MUST NOT put argv or action ids into it. v1
  fills it in the Alertmanager backend only; no other producer sets it (the beads source's
  attention labels are a list, so a single key for it is left to a later design).
- `action_ids` (list of strings, optional, omitempty): a producer MAY name registry ids directly
  for a remedy it knows, without a rule.

A rule has these fields; every present field MUST hold for the rule to match:

| Field          | Matches                                                                                            | Absent means          |
| -------------- | -------------------------------------------------------------------------------------------------- | --------------------- |
| `source`       | exact backend name as listed in `attention.sources` (for alerts `pg-connector-alert-alertmanager`) | any source            |
| `type`         | exact item `type`                                                                                  | any type              |
| `match_keys`   | non-empty list; the item's `match_key` MUST equal one entry exactly (no globs)                     | not allowed: required |
| `min_severity` | one of `low`, `medium`, `high`, `critical` (validated at nix evaluation); item rank at or above    | no severity floor     |
| `action_ids`   | non-empty list of registry ids this rule offers                                                    | not allowed: required |

An item with a missing or invalid `severity` never satisfies a rule that sets `min_severity`, and
satisfies one that does not. A rule naming an id absent from the registry MUST fail evaluation.

Resolution order, in the aggregator:

1. **Per contributor, before the merge.** For each source's raw items, in `attention.sources`
   order, the aggregator evaluates every rule against each item with that item's own source,
   type, `match_key` and severity. Every matching rule contributes (there is no first-match-wins);
   their `action_ids` are concatenated in rule-list order, then the item's own producer
   `action_ids` are appended. Unknown ids are dropped with a diagnostic (section 8).
2. **Merge.** `mergeAttentionItems` groups by `{type, id}` as today. The merged item's offer ids
   are the contributors' resolved lists concatenated in `attention.sources` order, de-duplicated
   keeping the first occurrence. Resolving before the merge means a losing contributor's key still
   counts, although the merge discards its other fields.
3. **Order.** Offers are emitted in that order with every `destructive` offer moved after every
   non-destructive one (a stable partition). This is the only ordering rule; consumers render in
   wire order.
4. **Cap.** `--cap` truncates the merged, sorted list afterwards and does not affect offers.

The merged output keeps `match_key` (the winner's, descriptive) and drops `action_ids`.

Alternative considered for the key: matching on `summary` text. Rejected as brittle (summaries are
human prose and change). Globs were dropped too: a glob such as `host-disk-*` would also catch any
future rule sharing the prefix.

### 4.3 Argv safety

v1 rules:

- Execution is argv-form `exec` (no `sh -c`, no `eval`). `run` executes the registry argv
  unchanged, `argv[0]` being the absolute store path, and never looks a program up on `PATH`, so
  neither SwiftBar's minimal environment nor a changed `PATH` can choose a different binary.
- No item-derived value ever reaches argv: v1 has no parameters. The registry entry is the whole
  command, so a producer, an alert rule or a bead cannot change what runs.
- `show` renders argv to one POSIX shell line, quoting each element that needs it with single
  quotes; it is for reading only.
- The config surface is nix only: no alert annotations, no bead metadata, no producer-supplied
  argv. Producer-supplied strings are limited to `match_key` and `action_ids`, which select from the
  registry and never become argv.

Parameters are deferred to a later version. Any future parameter design MUST meet this bar:

- the only item-derived values permitted in argv are **registry-validated ids** supplied through
  declared parameters, each with a validator that is an enum of ids drawn from a registry or a
  strict anchored regex such as `^[a-z0-9][a-z0-9-]*$`; a value failing its validator MUST abort
  the action before exec;
- substitution replaces a whole argv element, MUST NOT splice into an element that contains other
  text, and MUST NOT introduce new argv elements from one value (no word splitting), so a list of
  ids needs its own design;
- it MUST name where each value comes from (the item, the offer or the person pressing) and why
  marking the action `allowed` stays a safe approval for every value it can take.

### 4.4 Registry and match-rule delivery

Sections 4.1 and 4.2 define what the registry and rules contain; this section defines how they
reach each machine. The operator declined to approve an earlier version on 2026-12-04, verbatim:
"this is an incomplete plan, i cannot approve it. it needs more discussions. now is not the time to
do that. move on". The missing piece was this delivery definition.

**Generated file.** One nix-rendered JSON file, `actions.json`, holding both the registry and the
match rules (they are versioned and consumed together, so one file avoids a skew between two
files). JSON, not TOML, because every reader already parses JSON (Go `encoding/json` in the
aggregator and the CLI, `jq` in lat-menubar) and the nix side renders it with `builtins.toJSON` and
`pkgs.writeText`.

```json
{
  "schema_version": 1,
  "actions": [
    {
      "id": "disk-reclaim-dry-run",
      "label": "Reclaim disk (dry run)",
      "argv": [
        "/nix/store/<hash>-pg-disk-reclaimer/bin/pg-disk-reclaimer",
        "reclaim",
        "--aggressiveness",
        "4",
        "example-cache"
      ],
      "agent": "allowed",
      "env": {
        "XDG_CONFIG_HOME": "/nix/store/<hash>-pg-disk-reclaimer-config"
      },
      "timeout_seconds": 300
    },
    {
      "id": "disk-reclaim-apply",
      "label": "Reclaim disk",
      "argv": [
        "/nix/store/<hash>-pg-disk-reclaimer/bin/pg-disk-reclaimer",
        "reclaim",
        "--aggressiveness",
        "4",
        "--apply",
        "example-cache"
      ],
      "agent": "human_only",
      "env": {
        "XDG_CONFIG_HOME": "/nix/store/<hash>-pg-disk-reclaimer-config"
      },
      "destructive": true,
      "requires_interactive": true
    }
  ],
  "notifier": "pg-osx-notify",
  "rules": [
    {
      "source": "pg-connector-alert-alertmanager",
      "type": "alert",
      "match_keys": ["host-disk-low", "host-disk-early-warning"],
      "action_ids": ["disk-reclaim-dry-run", "disk-reclaim-apply"]
    }
  ]
}
```

`example-cache` stands for a literal reclaimer registry item id whose variants reach level 4. The
rendered file carries every 4.1 field with its default filled in; the example omits defaults for
brevity.

**Writer.** A home-manager module in this repo, `home/programs/pg-attention-actions`, exposes
`phillipgreenii.programs.pg-attention-actions` with `enable`, `actions` (attrset id to the 4.1
fields), `rules` (list), `extraForbiddenArgs`, `notifier` (the notification command for
`run --notify`, default `pg-osx-notify`, looked up on the child's fixed `PATH` unless absolute, as
the Hermes module's notifier option does; rendered into the file as the top-level `notifier`) and a
read-only `package`. It renders one `actions.json` and uses it twice:

- **Baked into the CLI.** The module builds the configured package `package`, a small
  `runCommand` that copies the base `pg-attention-actions` binary to `$out/bin/` and the rendered
  file to `$out/share/pg-attention-actions/actions.json`, and installs that package through
  `home.packages`. The base binary is the overlay attribute `pg-attention-actions`, built by its
  own `packages/pg-connector/pg-attention-actions.nix` with its own fileset (the pg-connector
  derivation builds only `cmd/pg-connector`, so each binary has its own file, as the backends do).
- **For the aggregator.** It also writes the same file to
  `xdg.configFile."pg-attention-actions/actions.json".source`, which only the aggregator reads.

The 4.1 and 4.2 assertions live beside it. Because `actions` is an attribute set and `rules` a list, any home-manager module MAY
contribute entries through the module system's merge, so a tool's own module can ship its actions
and rules beside the tool (the disk reclaimer module its reclaim actions, the login helper's module
its login action).

**Location.** The CLI MUST locate its registry only from its own executable: the real path of
`os.Executable()` after resolving symlinks, then `../share/pg-attention-actions/actions.json`
beside it, which MUST itself resolve inside the nix store. It MUST NOT read `XDG_CONFIG_HOME`,
`HOME` or any variable or flag to find the registry, outside a test build of the CLI (a Go build
tag used by its own tests, where the loader's constructor takes the path). The registry is the
enforcement point for which actions an agent may run (section 5): an environment variable acts as
an override (`export XDG_CONFIG_HOME=/tmp/x` before the call), and "any file inside the store"
admits an old generation's file, a test fixture, or a file an agent produced with an approved
`nix build`. Tying the file to the binary's own store path removes both from the accident path: a
different registry means a different binary, which the CETA rule rejects in plain Bash unless it is
the bare name on `PATH` (section 5). The base binary with no registry beside it refuses every verb
(exit 2).

The same trust-anchor rule extends to an action's own tool: when the tool reads configuration that
decides what it executes or deletes (a registry, a command list), the entry MUST pin that
configuration to a store path (through a flag in `argv` or a literal in `env`), and the module that
contributes the entry MUST assert it. The reclaimer entries do this (section 4.1).

The aggregator reads the XDG config path `$XDG_CONFIG_HOME/pg-attention-actions/actions.json`
(default `~/.config/...`), a store symlink managed by home-manager. SwiftBar plugins and launchd
jobs do not inherit the interactive shell environment, so an environment variable is not reliably
present for every reader, whereas the XDG path resolves with no environment setup. The aggregator
only produces descriptive offers and executes nothing, so an environment-redirected file there can
at worst offer wrong actions, which the CLI then resolves against its own baked registry (unknown
ids refused).

**Precedent.** The same mechanism already delivers the sibling configs of this workspace:
`xdg.configFile."pg-disk-reclaimer/registry.json"` (a nix-rendered JSON registry read by a Go
tool; see `flake.nix` around the `registryFile` definitions and `tests/tmp-root-registry.nix`),
`xdg.configFile."pg-desk/config.yaml"` (`darwin/modules/pg-desk-serve/default.nix`), and CETA's
`$XDG_CONFIG_HOME/claude-extended-tool-approver/rules.json`
(`packages/claude-extended-tool-approver/README.md`, "Consumer configuration").

**Readers.** The aggregator resolves
`${XDG_CONFIG_HOME:-$HOME/.config}/pg-attention-actions/actions.json`; the CLI reads only its
baked copy. There is one Go loader, in `packages/pg-connector/pkg/attentionactions`, used by both
with the path passed in.

| Reader                                                                                    | When                       | Use                                                                                                            |
| ----------------------------------------------------------------------------------------- | -------------------------- | -------------------------------------------------------------------------------------------------------------- |
| Attention aggregator (`pg-connector attention list`)                                      | each call                  | Resolves `match_key` and `action_ids` into wire offers; reads rules and registry                               |
| `pg-attention-actions` CLI                                                                | each `show`, `list`, `run` | Resolves an id to its entry; reads the registry only                                                           |
| lat-menubar (the private work-deployment repo, `modules/local-alert-triage/lat-menubar/`) | each render and each click | At render, drops offers whose id its local registry lacks (through the CLI); at click, runs `run <id> --human` |
| Agents                                                                                    | when acting on an offer    | Submit `pg-attention-actions run <id>` through Bash; CETA's one rule judges it (section 5)                     |

For the menubar's render-time check the CLI offers `pg-attention-actions show --json <id>...`,
which prints one JSON array holding an object per known id (id, label, agent and the 4.1 flags,
never argv) and omits an unknown id (exit 0; `[]` when none is known), so the plugin needs one call
per refresh, within its own time budget (section 9).

**Version field and degradation.** `schema_version` is an integer, bumped only for a breaking
change; additive fields do not bump it. It is independent of the attention wire version. Each
reader's behaviour, extending section 8:

| Condition                                     | Aggregator                                        | CLI and menubar                                          |
| --------------------------------------------- | ------------------------------------------------- | -------------------------------------------------------- |
| `schema_version` higher than the reader knows | Treat as missing: attach no offers, log once      | Treat as missing: show and run nothing, log once         |
| `schema_version` lower than known, but known  | Read it                                           | Read it                                                  |
| File missing or unreadable                    | No offers, log once, items flow unchanged         | No actions; `run` refuses; items render as today         |
| File malformed JSON                           | As missing                                        | As missing                                               |
| Baked file absent or outside the nix store    | n/a (reads the XDG file)                          | Refuse every verb (exit 2), items render with no actions |
| `XDG_CONFIG_HOME` or `HOME` pointed elsewhere | Reads the other file (offers only)                | Ignored: the CLI never reads them for the registry       |
| Rule names an id not in `actions`             | Drop that id with a diagnostic; keep other offers | n/a (the wire carries only resolved ids)                 |
| Wire offer id not in the local registry       | n/a                                               | Not rendered; `run` refuses it (section 8)               |

The last row covers aggregator and consumer registries that differ (for example the consumer
machine applied an older registry): the id is dropped, so a stale copy loses actions and never
runs a wrong one.

**Change propagation.** The aggregator and the CLI re-read the file on each invocation. The file
is small and read-only, so there is no cache to invalidate and no daemon restart; a long-lived
consumer process (a future central run verb) MUST re-read on file mtime change. A registry change
reaches a machine only after `pn workspace apply` (home-manager switch) rewrites the symlink; the
operator, not an agent, runs it. Between apply on machine A and apply on machine B the degradation
table above applies.

## 5. The agent flag, `--human` and CETA

The flag has two states:

| State        | `run <id>` (no `--human`)               | `run <id> --human` | Meaning for an agent                                                                                                                                               |
| ------------ | --------------------------------------- | ------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `allowed`    | Runs it                                 | Runs it            | MAY run it with `run <id>`                                                                                                                                         |
| `human_only` | Refuses it with exit 5 and runs nothing | Runs it            | MUST NOT run it. An attended agent asks the operator in its reply to click the offer; an unattended agent reports it or files a support-request, and never prompts |

**Threat model** (operator ruling, 2026-12-19, option A; section 13). The `human_only` guard
prevents ACCIDENTAL execution of a `human_only` action by agents that follow their rules: an agent
that reads an offer, misjudges it, or copies a command it saw. It does NOT contain a hostile or
deliberately evasive agent: an agent that sets out to get a `human_only` action run can do so by
the documented routes below, just as it can already run most tools directly. The three parts of
the guard are the CLI refusing a `human_only` action without `--human`, CETA rejecting `--human`
in a plain Bash call, and the agent rule telling agents never to pass it. A hard guarantee would
need real proof that a person is present (a native confirmation dialog or Touch ID); that is the
documented upgrade path, not v1 (section 13).

**Security argument.** The property v1 holds is: an agent that follows its rules, or makes an
ordinary mistake, does not get a `human_only` action run. Every route, the guard against accidents
on it, and what remains:

| Route an agent could try                                                                                                         | Accident guard (what v1 does)                                                                                                                                                                                                             | Documented limit (what v1 does not stop)                                                                                                                                                     |
| -------------------------------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Flag spelling in plain Bash: `--human`, `--human=x`, `-human`, other case, any position                                          | CETA Rejects every `pg-attention-actions` leaf that is not an exact approved form (below); the CLI's strict grammar accepts only the exact token `--human` and exits 2 on anything else (section 7)                                       | None for a call CETA can parse                                                                                                                                                               |
| The parsed wrappers (`env`, `command`, `nohup`, `nice`, `stdbuf`, `timeout`, `bgrun`), an absolute path, a compound, redirection | The parser unwraps them, the rule matches the executable's basename, and any form other than the bare name alone with exact arguments is Rejected                                                                                         | Odd spellings the parser models differently (for example `env -S`, unusual `timeout` durations)                                                                                              |
| Opaque evaluators the backstop names: `bash -c`, `sh -ec`, `eval`, `xargs`, `source`, a heredoc fed to a shell                   | The backstop: such an evaluator whose text mentions the word `pg-attention-actions` is Rejected                                                                                                                                           | Launchers and interpreters it does not name: `exec`, `caffeinate`, `script`, `watch`, `find -exec`, `fd -x`, `tmux new-window`, `osascript -e`, `python3 -c`, `perl -e`, `ksh -c`, `fish -c` |
| Unparseable command text (an unterminated heredoc, another shell's syntax)                                                       | None                                                                                                                                                                                                                                      | The engine floors it at NoOpinion and no rule sees its leaves; it executes in a `bypassPermissions` worker                                                                                   |
| Non-Bash tools that run a shell command (`Monitor`, approved unconditionally)                                                    | None                                                                                                                                                                                                                                      | CETA does not see the command                                                                                                                                                                |
| Environment: `export XDG_CONFIG_HOME=...` or `HOME=...` before the call, tool variables such as `PGDR_NOW_CMD`                   | The CLI finds its registry beside its own store path (section 4.4), starts the child with an allowlisted environment (section 7), and pins a tool's own executable config to the store (section 4.1); `argv[0]` is an absolute store path | None known for the CLI's own lookups                                                                                                                                                         |
| Registry substitution: another store file, an old generation, a registry built with `nix build`                                  | Only the file beside the configured binary counts; another binary is a different path, which CETA Rejects in plain Bash unless it is the bare name on `PATH`                                                                              | A renamed copy, or a path assembled at run time                                                                                                                                              |
| Assembled commands: a variable holding the flag or the program, a script file written and run                                    | `run --human` refuses when `CLAUDECODE` is set (an accident guard; verification item V2)                                                                                                                                                  | Not seen by CETA; `CLAUDECODE` is removable with `env -u CLAUDECODE` on any route CETA does not parse                                                                                        |
| The menubar plugin as a deputy                                                                                                   | The plugin has no mode that runs an action (section 9); nothing but a menubar click row adds `--human`                                                                                                                                    | Running the CLI by a route CETA does not parse, as above                                                                                                                                     |
| Spoofing the menubar in the log: `--client menubar`                                                                              | CETA Rejects `--client menubar` from agents (below); the audit log is advisory (section 7)                                                                                                                                                | The log file is user-writable                                                                                                                                                                |
| Direct tool invocation, bypassing the CLI                                                                                        | The tool's own CETA rule, unchanged (for the reclaimer, `--apply` ends at NoOpinion)                                                                                                                                                      | In a `bypassPermissions` worker a NoOpinion call executes: today's posture for every tool, neither weakened nor fixed by this design                                                         |
| Another policy engine                                                                                                            | Hermes's policy denies any command containing `pg-attention-actions` (below); a new agent runtime MUST deny it the same way before it is given attention output                                                                           | An engine nobody configured                                                                                                                                                                  |
| Claude Code allow rules (settings, `--allowed-tools`)                                                                            | CETA's own `approvedCommands` cannot override the rule (it runs first); no allow list may name `pg-attention-actions`                                                                                                                     | Whether a hook Reject beats a Claude Code allow rule (verification item V1)                                                                                                                  |

**Trust model.** The registry is the enforcement point for which actions an agent may run. It is
baked into the configured CLI package in the nix store (section 4.4), so only the operator's nix
configuration decides an entry's flag, and marking an action `allowed` is the operator approving it
for agents. CETA no longer judges the underlying command when an agent runs an allowed action: it
sees only `pg-attention-actions run <id>`. An agent that runs the underlying tool directly instead
still meets that tool's existing CETA rule (for the reclaimer, `internal/rules/pgdiskreclaimer`),
unchanged by this design. `--human` is self-asserted: `run` cannot tell who passed it. What keeps
an agent from passing it by accident is the agent rule, CETA's one rule below in a plain Bash
call, and, for an agent under another policy engine, that engine's own deny (Hermes, below).
Nothing but a menubar click row adds `--human`: no plugin mode, script or other tool may add it.

**The CETA rule** (`packages/claude-extended-tool-approver/internal/rules/pgattentionactions`, a
rule module plus its unit test, and CETA's only part in this feature). It is reject-unless-exact,
because a pool worker runs in `bypassPermissions` where anything not Rejected may execute. It
judges Bash calls the parser can read; the routes it cannot see are the documented limits above.
For a Bash call:

- **Approve** only when the whole command is one plain leaf (no compound, no environment
  assignment, no redirection, no live expansion, no comment) whose executable is the bare name
  `pg-attention-actions` and whose arguments are exactly one of: `run <id>`,
  `run <id> --client <name>`, `show <id>`, `show --json <id>...`, `list` or `list --json`, each
  `<id>` and `<name>` a token matching the id regex and `<name>` not `menubar`.
- **Reject** every other leaf whose executable basename is `pg-attention-actions` (bare or by any
  path, reached directly or through the prefixes the parser unwraps), whatever its arguments: an
  extra or unknown argument, `--human` in any spelling, `--client menubar`, `--notify`, a
  redirection, an environment assignment, a live expansion, or membership in a compound with any
  other leaf. The reason text says to run the approved form alone, and for `--human` to ask the
  operator to click the offer.
- **Reject (backstop)** a leaf that is an opaque evaluator and whose argument text, or the heredoc
  or here-string it reads, contains the word `pg-attention-actions`. An opaque evaluator is `eval`,
  `source`, `.`, `xargs`, or `bash`, `sh`, `zsh` or `dash` with any flag containing `c` or reading
  a heredoc or here-string. A word is the string bounded on each side by the start or end of the
  text or a character other than a letter, digit, `-`, `_` or `.` (so a `/` before it counts as a
  boundary and `/nix/store/x/bin/pg-attention-actions` matches). The backstop needs no `--human` in
  the text: `printf -- '--hu%s' man | xargs pg-attention-actions run x` assembles the flag, and
  agents have no reason to call the CLI through an evaluator. It does not fire on a command that
  only mentions the word as data, such as `git commit -m "pg-attention-actions: add --human gate"`,
  `rg -- --human packages/`, a `bd comments add` text or a CETA `evaluate` replay, because their
  executables are not evaluators; those reach the rest of the chain as today.
- Anything else is NotApplicable, so the rest of the chain decides as today.
- The Rejects hold in every permission mode (`default`, `acceptEdits`, `auto`, `dontAsk`,
  `bypassPermissions`), attended sessions included; there is no Ask path.
- **Placement.** The rule MUST be registered first in `RuleChain`, before `config-rules`: the chain
  is first-match per leaf and `config-rules` approves a consumer's `approvedCommands` entry
  argument-blind, so a later position would let such an entry approve `run --human`.

The backstop and the `CLAUDECODE` refusal are cheap accident guards. Neither closes the
documented limits: the backstop names only a few evaluators, and `CLAUDECODE` can be removed with
`env -u CLAUDECODE` on any route CETA does not parse. Known limits, accepted by the operator's
ruling (option A) with no fix in v1: other tools that run a shell command (`Monitor`), unparseable
command text, launchers and interpreters the parser does not unwrap, and commands assembled at run
time (a variable holding the path, a script file written and then run, a renamed copy). Each gets
whatever the rest of the chain decides, and in a `bypassPermissions` worker that can mean it
executes. That is the same posture as running the underlying tool directly: `--human` is a guard
against an agent following an offer by mistake, not a sandbox.

**Claude Code's own allow rules.** CETA is a Claude Code PreToolUse hook that judges Bash calls, so
it runs on every agent Bash call in a session where it is installed. Whether a hook's Reject
overrides a matching Claude Code allow rule (a settings allow list, or a session's
`--allowed-tools`) is UNVERIFIED. The decomposition MUST settle it by a test against the real
Claude Code, or by citing its documentation, before the rule is relied on; until then, and for good
if an allow rule wins, no allow list may name `pg-attention-actions`.

**Hermes.** The Hermes gateway reads pg-connector under its own tool policy, not CETA. Its policy
(`home/programs/hermes/policy.nix`) MUST deny, in v1, any command whose text contains
`pg-attention-actions`, with the glob `*pg-attention-actions*`. Hermes matches fnmatch globs
against whole normalised command forms, so the whole-command pair (`pg-attention-actions` and
`pg-attention-actions *`) would miss a launcher in front (`caffeinate pg-attention-actions ...`)
and possibly an absolute path. The broad glob also blocks a command that only mentions the name;
Hermes has no reason to issue one. Hermes MAY display offers and MUST NOT run actions.

**Delivering the agent duties.** The agent MUSTs of this section and section 7 (never pass
`--human`, `--client menubar` or `--notify`, and never run the CLI by any route other than the
plain Bash form; ask the operator to click a `human_only` offer; when unattended, report it or file a
support-request and never prompt; run only the exact approved form, alone in its Bash call, with a
Bash timeout above the entry's `timeout_seconds`) MUST be delivered as an always-on agent rule
beside C-3 in `home/programs/agent-rules/pgii-agent-rules.md`, and in the CLI's tldr page.

## 6. Reconciliation with the stateless wire principle and field placement

The schema forbids state, not information. An offer is a descriptive statement ("this item has
these remedies"); it records no acknowledgement, no run result, and nothing changes the item's
identity or severity. The reconciliation rules:

- The wire `actions` offer carries only `id`, `label`, `agent` (`allowed` or `human_only`),
  `confirm`, `destructive`, `requires_interactive`. It carries **no argv**.
- Running an action MUST NOT change attention state. The item clears only when its producer stops
  reporting it. (Confirmed by the operator on 2026-12-18; question 2 in section 13.) Run results
  live only in the CLI's local audit log (section 7), never on the wire.
- The bump is v3 to v4 and adds three fields at once (`match_key`, `action_ids`, `actions`), a
  deliberate departure from one bump per field because they ship and are tested together. A v3
  JSON consumer ignores them; a v4 consumer tolerates their absence.

Field placement (`packages/pg-connector`):

| Field        | Type                                                                               | Where                                                     | In aggregated output                       |
| ------------ | ---------------------------------------------------------------------------------- | --------------------------------------------------------- | ------------------------------------------ |
| `match_key`  | `string`, omitempty                                                                | `schema.AttentionItem` (per-source, descriptive)          | Kept (the winning contributor's)           |
| `action_ids` | `[]string`, omitempty                                                              | `schema.AttentionItem` (per-source)                       | Cleared by the aggregator after resolution |
| `actions`    | `[]schema.AttentionActionOffer`, omitempty (new type in `pkg/schema/attention.go`) | `MergedAttentionItem` in `internal/cli/attention.go` only | Present when non-empty                     |

Because `actions` is not a field of `schema.AttentionItem`, a producer that emits an `actions` key
has it ignored when its result is decoded, so a producer cannot supply offers. The published
`client` package carries no attention types today and is not changed.

**Tolerant decode.** A source's result is decoded as a whole into `[]schema.AttentionItem`, so a
type error in one new field would degrade the whole source and drop all its items. To keep section
8's promise, the tolerance lives in the aggregator's fan-out, not on the type.
`schema.AttentionItem` MUST NOT get an `UnmarshalJSON` method: Go promotes an embedded type's
method, so `MergedAttentionItem` (and any consumer struct that embeds `schema.AttentionItem`, such
as the decoder in `pg-desk-attention`'s end-to-end test) would decode through it and silently drop
`via` and `actions`. Instead `fanOutAttentionList` decodes a source's result into
`[]json.RawMessage` and each element with a dedicated function, `schema.DecodeAttentionItem`,
which reads `match_key` and `action_ids` as `json.RawMessage` in a private auxiliary struct: a
non-string `match_key` or a non-list `action_ids` is dropped, a non-string entry in `action_ids`
is dropped, and the defect is returned beside the item so the aggregator writes one diagnostic
line on stderr per source. The source row stays `succeeded`. Every other field keeps today's
strict decoding, so any other decode error still degrades the source as it does today.

Other code changes: the version comment and constant in `pkg/schema/attention.go` (4 = adds
`match_key` and `action_ids` per source and `actions` on the aggregated item) and
`attention_test.go`. `versions.go` already reads the constant
(`"attention": AttentionSchemaVersion`) and needs no edit.

**The v4 bump lands in one change.** `config validate` requires each backend's declared attention
version to equal the umbrella's, so a v3 backend beside a v4 umbrella fails validation. Every
attention backend in this repository reads the one constant (section 1), so bumping it in one
commit bumps the umbrella, every pg-connector attention backend and `pg-desk-attention` together,
and one `pn workspace apply` deploys them together. An attention backend added outside this
repository later MUST follow the same constant.

## 7. Execution and audit: the `pg-attention-actions` CLI

Consumer-side execution for v1, with a central `pg-desk action run` verb deferred (question 2).
One small CLI owned by this repository, `pg-attention-actions`, is the only code that resolves an
id to argv and runs it. It is a Go binary in the pg-connector module
(`packages/pg-connector/cmd/pg-attention-actions`), sharing the registry loader in
`pkg/attentionactions` with the aggregator, built by its own
`packages/pg-connector/pg-attention-actions.nix` (overlay attribute `pg-attention-actions`) and
installed, with its registry beside it, by the section 4.4 module.

**Strict grammar.** The CLI parses its arguments by hand against exactly these forms, with no
abbreviations, no `--flag=value` spellings, no repeated flags and no unknown arguments:
`show <id>`, `show --json <id>...`, `list`, `list --json`,
`run <id> [--human] [--client <name>] [--notify]` (the optional flags in any order after the id). Anything else (`-human`, `--Human`, `--human=yes`, an extra argument) exits 2 and runs
nothing.

| Verb                                         | Used by                                                                                 | Does                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                      |
| -------------------------------------------- | --------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `show <id>`                                  | people, agents                                                                          | Prints the POSIX-quoted command line of the entry and exits 0; an unknown id exits 2 with a message on stderr. It runs nothing and writes no audit line                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                   |
| `show --json <id>...`                        | lat-menubar, agents                                                                     | Prints one JSON array with an object per known id (the offer fields plus `timeout_seconds`, never argv); an unknown id is omitted; exit 0                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                 |
| `list [--json]`                              | people, agents                                                                          | Prints every entry's offer fields, never argv; `--json` prints one JSON array                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                             |
| `run <id> [--human] [--client N] [--notify]` | agents (no `--human`), lat-menubar (`--human`, and `--notify` for non-terminal entries) | Loads and validates its baked registry; refuses an unknown id; without `--human` refuses a `human_only` entry and any `confirm` entry and never opens the terminal; with `--human` refuses when `CLAUDECODE` is set in its environment, honours `confirm` (asks `Run "<label>"? [y/N]` on the terminal, never stdin; a declined answer runs nothing) and refuses a `confirm` or `requires_interactive` entry when there is no terminal; refuses an `argv[0]` that is not an existing absolute store path; executes argv-form with no `PATH` lookup, the allowlisted environment and the home directory as working directory; starts the `timeout_seconds` clock when the child starts and kills it then; writes one audit line; prints a one-line outcome |

`run` exit status: the child's status when the child ran; otherwise 2 (a grammar error, an unknown
id, a registry missing, invalid or not beside the binary in the store, or an `argv[0]` that is not
an existing store path), 3 (no terminal for a confirm or interactive action, or a `confirm` action
without `--human`), 4 (declined), 5 (`human_only` action without `--human`), 6 (`--human` inside a
Claude Code session, `CLAUDECODE` set) or 124 (killed at the timeout, the `timeout(1)`
convention). Because a child may also exit 2 to 6, consumers read the outcome from the audit line,
not the status.

**Terminal.** "A terminal" means that `run` can open `/dev/tty`. It decides where a prompt goes,
not who is calling: a pool session running in tmux may have a controlling terminal. The agent/human
split rests on `--human` and its guards, never on the terminal check.

**Child environment.** The child never inherits the caller's environment. `run` builds it from a
fixed allowlist: `HOME`, `USER` and `LOGNAME` from the password database for the current uid;
`PATH` set to the fixed value
`/etc/profiles/per-user/<user>/bin:/run/current-system/sw/bin:/usr/bin:/bin:/usr/sbin:/sbin`;
`TMPDIR` from the system (the per-user temporary directory on darwin, `/tmp` elsewhere), never from
the caller; `XDG_CONFIG_HOME`, `XDG_STATE_HOME`, `XDG_CACHE_HOME` and `XDG_DATA_HOME` derived from
that `HOME`; `LANG` set to `C.UTF-8` unless the entry's `env` says otherwise; `TERM` copied only
for a `--human` run with a terminal; then the entry's `env` (literal values from nix), then, for a
`--human` run of a `human_only` entry, the names in its `passEnv`. A variable such as
`PGDR_NOW_CMD` or `XDG_CONFIG_HOME` set by the caller therefore never reaches the tool.

**Notification.** With `--notify`, `run` itself posts one notification when it finishes, through
the registry's `notifier` command (section 4.4): the title is the entry's label and the body is the
outcome and at most the last five lines of the child's output, cut to 240 characters. Because the
CLI reports its own run, no other process has to find the right result afterwards, and a
concurrent agent run cannot put its result in the operator's notification.

**Locking.** `run` takes an exclusive lock on `runs.jsonl.lock` beside the log around each
rotate-and-append, and writes the last-output file through a temporary file and a rename under the
same lock.

**Audit log.** `run` appends one JSON line per invocation to
`${XDG_STATE_HOME:-$HOME/.local/state}/pg-attention-actions/runs.jsonl`: `ts` (RFC 3339 with the
local offset), `action_id`, `client` (from `--client`, default `cli`), `human` (whether `--human`
was passed), `outcome` (`ran`, `declined`, `timeout`, `refused`), `reason` (for `refused`), `exit`
(the child's status, or null) and `duration_ms`. The log is ADVISORY, not the authoritative record:
the file is user-writable and `client` is self-asserted (CETA only stops an agent from passing
`--client menubar` in plain Bash). It feeds the menubar's "last run" row; CETA's own decision log of
the `run <id>` call is the better record of what an agent submitted. Retention: before appending, `run` rotates the file to `runs.jsonl.1`
(replacing any older one) once it exceeds 1 MiB, so at most two generations exist.

**Last output.** For a run whose stdout and stderr are not a terminal (the menubar's
`terminal=false` `--notify` path and agent runs), `run` copies the child's combined output to its own stdout
and stderr as it streams and also writes it, truncated to its last 256 KiB, to
`${XDG_STATE_HOME:-$HOME/.local/state}/pg-attention-actions/last-output/<id>.txt`, replacing the
previous one for that id. An interactive run's output went to its terminal and is not saved.

**Agents.** An agent that meets an offer reads its `agent` flag from the attention output (or
`show --json`, `list --json`):

- `allowed`: submit exactly `pg-attention-actions run <id>`, alone in its Bash call (no compound,
  prefix, redirection or variable; anything else is Rejected), with a Bash timeout longer than the
  entry's `timeout_seconds` (at most 540 s for an `allowed` entry, so 600 s always suffices). CETA's rule approves it; `run` executes the absolute argv, so
  the agent's `PATH` needs only `pg-attention-actions`, not the tool. A pg-router pool session gets
  its `PATH` only from its role's wrap spec (the `claudeBaseline.extend { extraPathPkgs = [ ... ]; }`
  of the role's handler module), so a role meant to act on offers MUST list `pg-attention-actions`
  there; otherwise the command fails as not found, which is safe but useless.
- `human_only`: an agent MUST NOT pass `--human` (CETA rejects it, section 5). An attended agent
  tells the operator in its reply to click the offer, naming the action and the item; an unattended
  agent reports it in its result or files a support-request through the `support-request` command,
  and MUST NOT prompt.

## 8. Consumer degradation (absent, empty, malformed)

Consumers MUST degrade to today's behaviour:

- Field absent or `null`, or empty list: render the item exactly as today.
- Field not a list, or an entry not an object: ignore the whole field and render as today; log one
  diagnostic.
- An entry with a missing or empty `id`, an unknown `agent` value, or a non-boolean flag: drop that
  entry only.
- An action id not found in the consumer's local registry: drop that entry (never run, never
  guess).
- Unknown extra fields, an injected `argv` key included: ignore (forward compatibility; argv is
  never read from the wire).
- Failure to load the registry at all: render with no actions.

The aggregator applies the same rules to producer-supplied `action_ids` and `match_key` (section
6, tolerant decode): unknown ids are dropped with a diagnostic, and a malformed value never fails
the source or the attention list.

## 9. Menubar rendering (lat-menubar)

Constraints: the SwiftBar plugin conventions of its repo apply (wide and narrow title, primary
state only in the title). Actions MUST NOT appear in the menu-bar title. All of this is in the
private work-deployment repo (`modules/local-alert-triage/lat-menubar/`).

- **Placement.** An item row's `--` children already hold Open, Severity and ID rows, so offers are
  inline in that submenu after a submenu separator, not in a third-level "Actions" submenu. One
  `--<label>` row per offer, in wire order (section 4.2 step 3). A `destructive` offer's label gets
  a warning prefix. The separator spelling for a second-level menu MUST be confirmed against
  SwiftBar during implementation.
- **Clicking.** Every click row runs the CLI directly (its absolute store path in `bash=`) as
  `pg-attention-actions run <id> --human --client menubar`, whatever the action's agent flag,
  because a click is a person; the row's parameters carry only the action id and those fixed flags,
  never argv, and the row need not know the agent flag. The plugin chooses `terminal=` from the
  local `show --json` flags (the baked registry), not from the wire: `confirm` and
  `requires_interactive` entries run with `terminal=true`, so the confirmation prompt, a login or
  the tool's own prompt has a terminal, and the CLI's final outcome line stays in that terminal.
  Other entries run with `terminal=false` and add `--notify`, so the CLI posts its own result
  (section 7). Both use `refresh=true`.
- **No deputy mode.** The plugin MUST NOT have any mode, flag or helper that runs an action or adds
  `--human` (an earlier draft's `--run-action <id>` mode is dropped): a click row is the only place
  `--human` is written, so the plugin itself offers no deputy path to an agent that can call it.
- **Marking.** A `human_only` offer's label carries a person marker (the glyph is the plugin's
  choice), so the operator can see which offers an agent will hand to them.
- **Confirmation.** SwiftBar has no confirm dialog; confirmation is the CLI's terminal prompt
  (`confirm`) or the tool's own prompt (`requires_interactive`, `confirm = false`), never both
  (section 4.1).
- **Feedback.** Under each offer whose latest audit line is less than one hour old, a grey row
  shows it with who ran it (from the line's `client`) and a relative age:
  `you ran 3 min ago: exit <n>` for a menubar click, `agent ran 3 min ago: exit <n>` for any other client, `timed out`,
  `declined`, or `refused: <reason>` (unknown action, registry missing, no terminal). An agent's
  refused attempt at a `human_only` action (exit 5) reads `agent asked 3 min ago`, so it does not
  look like a failed click. The row is advisory, read from the user-writable audit log (section
  7). An older line shows nothing, so a run from weeks ago is not shown under
  a new alert. An alert stays visible after a
  successful fix until the next rule evaluation and the next refresh (the plugin refreshes every
  minute), and this row tells the operator the action already ran, whether a click or an agent ran
  it. When a saved last output exists for that run (section 7), a `Show last output` row opens it
  in a text viewer, so output beyond the notification's 240 characters is not lost.- **Stale render.** When the plugin renders its last-known cache marked STALE, offers are shown
  grey with no action parameter (not clickable), because their items may already have cleared.
- **Unknown ids.** At render, one `pg-attention-actions show --json` call over the offered ids
  drops any offer the local registry lacks; when the call fails or overruns its budget, no offers
  are rendered.
- **Time budget and PATH.** The plugin's refresh is one minute and its existing call budgets
  already sum to 50 s (connector 40 s, links 5 s, freshness 5 s, per the plugin's own comments),
  which its refresh-interval check pins below 60 s. The `show --json` call gets its own budget of
  3 s, bringing the worst case to 40 + 5 + 5 + 3 = 53 s, and the refresh-interval check MUST be
  extended to include it. The click rows name the CLI by its absolute store path; the notifier the
  CLI runs for `--notify` MUST be reachable on the child's fixed `PATH` or be absolute (section
  4.4, `notifier`). Both are private-repo work.
- With no offers the row is unchanged from today.

## 10. Low-disk and login examples

Both examples use alerts that already exist, so neither needs a new attention producer.

| Example  | Producer and match                                                                                                                                                                      | Exercises                         | Notes                                                                                                                                                                                                      |
| -------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | --------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Login    | The existing expired-auth alert, through the Alertmanager backend, matched by its rule uid                                                                                              | `human_only` only                 | The entry is `requires_interactive = true` with no timeout. Its argv is employer-specific and lives in the private work-deployment repo, which contributes the entry and its rule through the module merge |
| Low disk | The existing host disk alert rules, through the Alertmanager backend, matched by `match_keys` `host-disk-low` (critical) and `host-disk-early-warning` (warning, so attention `medium`) | Both flag states, agent and click | The thresholds are the rules' own; no new one. The rule sets no `min_severity`                                                                                                                             |

Order, decided 2026-12-18: ship the **login example first** (it proves the match key, the registry,
the CLI and the rendering, and a consumer already waits on it), then the **low-disk example**, the
operator's stated motivating case and the only one exercising both flag states and an agent run.

The tracked work item that already waits on the login action predates this design: its acceptance
criteria ask for argv parameters on the menubar row and a press test against a fake login tool,
and it still names the retired Grafana alert backend. Rows here carry only the id and fixed flags,
so the decomposition MUST rewrite that item to this design (id-only rows with `--human`, the
Alertmanager backend, the CLI) rather than implement it as written.

The low-disk rule MUST list both host disk rule uids exactly. `host-disk-early-warning` is
inhibited while `host-disk-low` fires, and the attention list drops suppressed alerts, so exactly
one of the two is visible at a time and the reclaim offers attach to whichever it is. The
free-space thresholds stay in the host disk rules' configuration; this design adds none.

## 11. Test plan

Deterministic parts MUST be covered by automated tests that stay in the repo and run against the
real code. "Unit" below means the unit gate (the module's Go tests, a `checks.<system>` entry, the
commit hook); "opt-in" means a `//go:build integration` test or a check under
`legacyPackages.<system>.integration-checks`, outside `checks`, built on demand.

| Test                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    | Tier                                                                                                        | Lives in                                                                                                                                                                                      |
| ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Schema round trip: v4 items with and without `match_key`, `action_ids`, `actions`; a v3 decoder ignores them; `AttentionSchemaVersion` and `CurrentSchemaVersions` agree                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                | unit                                                                                                        | `packages/pg-connector/pkg/schema/attention_test.go`                                                                                                                                          |
| Tolerant decode: a malformed `action_ids` or `match_key` from one producer keeps the source `succeeded` and all its items, with one diagnostic; any other decode error still degrades the source                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                        | unit                                                                                                        | `pkg/schema/attention_test.go` (`DecodeAttentionItem`) and `internal/cli/attention_test.go`                                                                                                   |
| No promoted decoder: a `MergedAttentionItem` JSON round trip keeps `via` and `actions`; `schema.AttentionItem` has no `UnmarshalJSON` method                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                            | unit                                                                                                        | `internal/cli/attention_test.go`                                                                                                                                                              |
| Matching: exact keys, source and type, severity floor, missing severity, every-rule union, producer ids appended, de-dup, destructive partition, unknown ids dropped, no-match                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                          | unit                                                                                                        | `packages/pg-connector/internal/cli` (new aggregator actions test)                                                                                                                            |
| Per-contributor resolution: a losing contributor's `match_key` still adds its offers; `--cap` does not change offers                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    | unit                                                                                                        | same                                                                                                                                                                                          |
| Low disk: early warning alone gets the offers; early plus suppressed low, and the reverse, puts them on the visible item only                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                           | unit                                                                                                        | Alertmanager backend test plus an aggregator fixture test                                                                                                                                     |
| Alertmanager backend fills `match_key` from `rule_uid` and from the `__alert_rule_uid__` fallback                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                       | unit                                                                                                        | `packages/pg-connector/cmd/pg-connector-alert-alertmanager/internal/backend_test.go`                                                                                                          |
| The wire never carries argv; `action_ids` never appear in aggregated output; a producer-emitted `actions` key is ignored; the offer's `agent` is `allowed` or `human_only`                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                              | unit                                                                                                        | `internal/cli` aggregator test                                                                                                                                                                |
| Running an action does not change attention output: the aggregated golden is identical before and after an audit line exists                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                            | unit                                                                                                        | `internal/cli` aggregator test (temp `XDG_STATE_HOME`)                                                                                                                                        |
| Registry file degradation rows of section 4.4 (higher `schema_version`, missing, malformed, outside the store) for the loader, the aggregator and the CLI; XDG path resolution                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                          | unit                                                                                                        | `pkg/attentionactions` Go table test; bats over the built CLI in `checks.<system>.test-pg-attention-actions-cli`                                                                              |
| `show` quoting: elements with spaces, quotes and shell metacharacters print as one POSIX word each; `show --json` and `list --json` never print argv                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    | unit                                                                                                        | `cmd/pg-attention-actions` Go tests                                                                                                                                                           |
| The agent/human gate: `run` without `--human` refuses a `human_only` entry with exit 5 and runs nothing; `run --human` runs the same entry; `run` without `--human` runs an `allowed` entry, and refuses a `confirm` entry without reading the terminal                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                 | unit                                                                                                        | `cmd/pg-attention-actions` Go tests (injected runner)                                                                                                                                         |
| `run` logic, the child an injected runner and the terminal a seam: unknown id refused, declined confirm runs nothing, no terminal refused, the answer read from the terminal and never from piped stdin, the timeout clock starting after confirmation, an interactive action never killed, the absolute `argv[0]` handed to the runner with no `PATH` lookup, a missing or non-store `argv[0]` refused                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                 | unit                                                                                                        | `cmd/pg-attention-actions` Go tests                                                                                                                                                           |
| `run` and `show` exit codes: `show` unknown id 2; `run` 2, 3, 4, 5 and 124 as in section 7, and the child's own status                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                  | unit (Go table test)                                                                                        | `cmd/pg-attention-actions` Go tests                                                                                                                                                           |
| Audit line golden: every field, `human` true and false, `ts` with the local offset, `client` defaulting to `cli`; rotation to `runs.jsonl.1` past 1 MiB; last output saved and truncated for a non-terminal run, not saved for an interactive one                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                       | unit                                                                                                        | `cmd/pg-attention-actions` Go tests (temp `XDG_STATE_HOME`, fixed clock and zone)                                                                                                             |
| `run` against a real child: a sleeping child is killed after a 1 s timeout; an argument with metacharacters reaches the child as one literal argument; the audit line matches the real exit                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                             | opt-in                                                                                                      | `//go:build integration` in `cmd/pg-attention-actions`, run by `integration-checks.pg-connector-integration-tests`                                                                            |
| Registry evaluation checks: unknown id in a rule fails; two modules giving one id a different `argv` fail (the `types.uniq` negative fixture) and a different label fails; id regex; an `argv[0]` that is relative or a bare name fails and a store path passes; `agent` outside the two values fails; `requires_interactive` with `agent = allowed` fails; `confirm` with `agent = allowed` warns; interactive timeout; `timeout_seconds` above 540 on an `allowed` entry fails; `passEnv` on an `allowed` entry fails; `--yes` forbidden, and still forbidden when another module adds an `extraForbiddenArgs` entry; `min_severity` outside the enum; destructive with no confirmation warns                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                         | unit                                                                                                        | `tests/pg-attention-actions-registry.nix`, `checks.<system>.test-pg-attention-actions-registry`                                                                                               |
| Reclaimer-side rules: an `--apply` entry at level 4 whose selection reaches a level-4 variant without `requires_interactive` fails; a level-2 `--apply` entry without `confirm` fails; an `--apply` entry marked `allowed` fails; an item id absent from the reclaimer registry fails; the reclaimer module still evaluates without the actions module (gated on the option's declaration)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                              | unit                                                                                                        | `tests/pg-attention-actions-registry.nix` fixtures, plus the existing `tests/tmp-root-registry.nix` unchanged                                                                                 |
| CETA rule table test, each case in `default`, `acceptEdits`, `auto`, `dontAsk` and `bypassPermissions`, attended and unattended. Approve: `run x`, `run x --client y`, `show x`, `show --json x y`, `list`, `list --json`. Reject (not an exact form): `run x --human`, `run --human x`, `run x --human=yes`, `run x -human`, `run x --Human`, `--human` before the verb; the CLI by absolute path, with or without `--human`; behind `env`, `env FOO=1`, `command`, `nice`, `timeout 5`, `bgrun n --`, each with `--human`; `run x` with a redirection, with `$VAR` or `$(...)` as an argument, with an extra argument, with an `env` prefix; `export XDG_CONFIG_HOME=/tmp/x && pg-attention-actions run x` and any other compound; inside `bash -c '...'`, `sh -c '...'` nested, `sh -ec '...'`, `eval '...'`, `source f` naming it, a heredoc fed to `bash`; `printf -- '--hu%s' man \| xargs pg-attention-actions run x`. Also Reject: `run x --client menubar`, `run x --notify`. NotApplicable (the rest of the chain decides): other tools; `git commit -m "pg-attention-actions: add --human gate"`; `rg -- --human packages/`; `bd comments add x "pg-attention-actions run y --human"`; a CETA `evaluate` replay naming it. Placement: with a fixture `approvedCommands` entry naming `pg-attention-actions`, `run x --human` is still Reject | unit                                                                                                        | `packages/claude-extended-tool-approver/internal/rules/pgattentionactions` Go tests, plus one engine-level case in `internal/setup` (real rule chain, as `pgdiskreclaimer_hook_test.go` does) |
| Registry trust anchor: the CLI reads only the file beside its resolved executable; with `XDG_CONFIG_HOME` or `HOME` pointed at a hostile registry it still runs its baked entries; a copy of the binary outside the store, or the base binary with no registry beside it, refuses every verb                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                            | unit                                                                                                        | `pkg/attentionactions` and `cmd/pg-attention-actions` Go tests; bats over the configured package in `checks.<system>.test-pg-attention-actions-cli` with the variables set                    |
| Hostile ambient environment never reaches the child: a fake tool that dumps its environment, run with `PGDR_NOW_CMD`, `XDG_CONFIG_HOME`, `PATH`, `TMPDIR` and `LD_PRELOAD`-style variables set by the caller, sees only the allowlist, the entry's `env`, and `passEnv` names only on a `--human` run of a `human_only` entry; the working directory is the home directory                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                              | unit                                                                                                        | bats in `checks.<system>.test-pg-attention-actions-cli`                                                                                                                                       |
| CLI grammar: unknown flags, extra arguments, `-human`, `--human=yes`, `--Human`, repeated flags and abbreviations each exit 2 and run nothing; `run --human` with `CLAUDECODE` set exits 6 and runs nothing                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                             | unit (Go table test)                                                                                        | `cmd/pg-attention-actions` Go tests                                                                                                                                                           |
| `show --json` framing: one JSON array; an unknown id omitted, `[]` when none is known, exit 0                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                           | unit                                                                                                        | `cmd/pg-attention-actions` Go tests                                                                                                                                                           |
| Concurrent audit append and rotation: parallel `run` processes and a rotation at the size limit lose no line and interleave none                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                        | unit                                                                                                        | `cmd/pg-attention-actions` Go tests (temp `XDG_STATE_HOME`)                                                                                                                                   |
| Hermes policy denies any command containing `pg-attention-actions`                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                      | unit                                                                                                        | the Hermes deny check (`test-hermes-matrix-deny` or a sibling over `home/programs/hermes/policy.nix`)                                                                                         |
| Menubar: no actions in the title; every click row passes `run <id> --human --client menubar`, for `allowed` and `human_only` offers alike; `terminal=true` for `confirm` and `requires_interactive`; only the id and the fixed flags passed to the CLI; destructive placement; an injected `argv` key unused; no offers leaves output unchanged; stale render not clickable; last-run row from a fixture audit log shown within one hour with a relative age and hidden when older; `Show last output` row only when a saved output exists; section 8 cases (field not a list, entry not an object, missing id, unknown agent, non-boolean flag) each degrade as stated; the refresh-interval check covers the new `show --json` budget; a non-terminal click row adds `--notify` and the plugin posts no notification of its own; the plugin has no `--run-action` or other mode that runs an action or writes `--human` (only click rows contain it); `terminal=` follows the local `show --json` flags even when the wire flags differ; a `human_only` offer carries the person marker; the last-run row reads `you ran`, `agent ran` or `agent asked` by client and outcome                                                                                                                                                                         | unit (hermetic bats, fixture JSON, stub CLI)                                                                | the private work-deployment repo, `modules/local-alert-triage/lat-menubar/tests/`                                                                                                             |
| `run --notify`: the CLI calls the registry's `notifier` once with the label as title and the outcome plus at most five output lines, cut to 240 characters, as body (a fake notifier recording its arguments); without `--notify` it posts nothing                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                      | unit                                                                                                        | bats in `checks.<system>.test-pg-attention-actions-cli`                                                                                                                                       |
| Reclaimer config pin: a reclaim entry without `env.XDG_CONFIG_HOME` pointing at the module's store directory fails evaluation; run with a hostile `~/.config/pg-disk-reclaimer/registry.json` under a temporary `HOME`, the dry-run action still reads the pinned registry (a fake reclaimer printing the registry path it resolved)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    | unit                                                                                                        | `tests/pg-attention-actions-registry.nix` fixture; bats in `checks.<system>.test-pg-attention-actions-cli`                                                                                    |
| Hermes deny glob `*pg-attention-actions*` matches `pg-attention-actions run x`, `caffeinate pg-attention-actions run x` and `/nix/store/x/bin/pg-attention-actions run x`                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                               | unit                                                                                                        | the Hermes deny check over `home/programs/hermes/policy.nix`                                                                                                                                  |
| Documented limits, asserting today's non-blocking behaviour so a change is noticed: an unparseable command mentioning `pg-attention-actions run x --human` (an unterminated heredoc) ends at the NoOpinion floor, not Reject; `Monitor` is still approved without looking at its command                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                | unit                                                                                                        | one engine-level case each in `packages/claude-extended-tool-approver/internal/setup`                                                                                                         |
| The private login module evaluates without the actions module (gated on the option's declaration)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                       | unit (eval test)                                                                                            | the private work-deployment repo                                                                                                                                                              |
| Whether Claude Code's Bash tool sets `CLAUDECODE` in the commands it runs (so the exit-6 refusal fires for agents), and whether an `export` persists between Bash calls                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                 | verification in the decomposition: a test against the real Claude Code, opt-in, or a documentation citation | decided by the decomposition                                                                                                                                                                  |
| Whether a CETA Reject overrides a matching Claude Code allow rule (section 5)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                           | verification in the decomposition: a test against the real Claude Code, opt-in, or a documentation citation | decided by the decomposition                                                                                                                                                                  |
| Menubar click against a real SwiftBar, and a real low-disk condition                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    | opt-in, manual                                                                                              | not in any gate                                                                                                                                                                               |

## 12. Rollout order and ownership

```mermaid
flowchart LR
    CR["CETA rule: reject unless exact form, first in chain"] --> EN
    HP[Hermes policy: deny the command] --> EN
    AR[agent rule beside C-3 + tldr page] --> EN
    S[schema v4 + tolerant decode + offer type] --> L[registry loader + nix module + eval checks]
    L --> CLI["pg-attention-actions CLI: strict grammar, baked registry, env allowlist, --human gate"]
    S --> AG[aggregator: resolve per contributor + decorate]
    L --> AG
    S --> GF[Alertmanager backend fills match_key]
    CLI --> EN[private flake enables the module]
    AG --> MB["lat-menubar rendering + run --human"]
    EN --> MB
    GF --> EX1[login example]
    MB --> EX1
    EX1 --> EX2[low-disk example: reclaim actions on the host disk rules, agent dry run]
```

| Step                                                                                                                                                                                                                                                                                                          | Repository                                    | Notes                                                                                                                                                                                                                                                                                                                   |
| ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | --------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Schema v4, tolerant decode, offer type, version bump for every attention backend                                                                                                                                                                                                                              | nix-agent-support                             | One commit: the shared constant bumps the umbrella, every pg-connector attention backend and `pg-desk-attention` together (section 6)                                                                                                                                                                                   |
| Registry loader, home-manager module, evaluation checks (absolute `argv[0]`, two-state flag)                                                                                                                                                                                                                  | nix-agent-support                             |                                                                                                                                                                                                                                                                                                                         |
| `pg-attention-actions` CLI (strict grammar, `show`, `list`, `run` with the `--human` gate and `CLAUDECODE` refusal, registry beside its own store path, environment allowlist, run id and log lock), its own `pg-attention-actions.nix` and overlay attribute, and the configured package built by the module | nix-agent-support                             |                                                                                                                                                                                                                                                                                                                         |
| CETA rule `pgattentionactions` (reject unless exact, opaque-evaluator backstop), registered first in the chain, with its table test                                                                                                                                                                           | nix-agent-support                             | CETA's only change for this feature; lands before or with the module's enablement                                                                                                                                                                                                                                       |
| Hermes policy deny of any command containing `pg-attention-actions` (`*pg-attention-actions*`)                                                                                                                                                                                                                | nix-agent-support (`home/programs/hermes`)    |                                                                                                                                                                                                                                                                                                                         |
| Aggregator resolution and decoration                                                                                                                                                                                                                                                                          | nix-agent-support                             |                                                                                                                                                                                                                                                                                                                         |
| Alertmanager backend `match_key`                                                                                                                                                                                                                                                                              | nix-agent-support                             |                                                                                                                                                                                                                                                                                                                         |
| Agent rule beside C-3 in `home/programs/agent-rules/pgii-agent-rules.md` and the CLI's tldr page (section 5, Delivering the agent duties)                                                                                                                                                                     | nix-agent-support                             | Lands with or before the CLI                                                                                                                                                                                                                                                                                            |
| Enabling the module                                                                                                                                                                                                                                                                                           | the composing (private work-deployment) flake | MUST wait until the CETA rule, the Hermes deny and the agent rule are in the same apply or an earlier one: both guards are text-only and cost nothing to land first, while a CLI deployed without the CETA rule leaves `run --human` at NoOpinion, which executes in a `bypassPermissions` pool worker. No other wiring |
| Login action entry and its rule, gated on the option's declaration; rewriting the existing login work item to this design                                                                                                                                                                                     | the private work-deployment repo              | The argv is employer-specific                                                                                                                                                                                                                                                                                           |
| lat-menubar rendering, click rows with `--human` (and `--notify` for non-terminal entries), no deputy mode, last-run row and saved-output row, stale handling, the `show --json` budget and its refresh-interval check, bats                                                                                  | the private work-deployment repo              | The plugin lives there                                                                                                                                                                                                                                                                                                  |
| `pg-attention-actions` on the PATH of any pool role meant to act on offers                                                                                                                                                                                                                                    | the repository that defines the role          | Only when such a role is wanted; none is in v1                                                                                                                                                                                                                                                                          |
| Reclaim action entries, gated on the option's declaration, and the reclaimer-side assertions (item ids exist; every entry pins `env.XDG_CONFIG_HOME` to the store; every `--apply` entry `human_only`; `--apply` reaching level 4 or 5 needs `requires_interactive`, otherwise `confirm`)                     | nix-agent-support (the disk reclaimer module) | The low-disk example; its rule names the host disk rule uids                                                                                                                                                                                                                                                            |
| Settle the two verification items: whether a CETA Reject overrides a Claude Code allow rule, and whether the Bash tool sets `CLAUDECODE` (section 13)                                                                                                                                                         | the decomposition                             | Before the CETA rule is relied on                                                                                                                                                                                                                                                                                       |

No production code lands with this document. The design is accepted; the decomposition into
implementation work is the next step, and none has been filed yet.

## 13. Questions for the operator

Every question below is decided. Two verification items remain for the decomposition, not
operator choices:

- **V1.** Whether a CETA Reject overrides a matching Claude Code allow rule (a settings allow list,
  or a session's `--allowed-tools`). Settle by a test against the real Claude Code or a
  documentation citation; until settled, no allow list may name `pg-attention-actions` (section 5).
- **V2.** Whether Claude Code's Bash tool sets `CLAUDECODE` in the commands it runs, which decides
  whether the `run --human` refusal (exit 6) fires for agents, and whether an `export` persists
  between Bash calls. Settle the same way. The refusal is a cheap accident guard only (it is
  removable with `env -u CLAUDECODE`); the CETA rule does not depend on it.

Questions 2 to 8 were decided by the operator on 2026-12-18, verbatim: "the rest of the
recommendations look good", accepting each recommendation below. Question 1 was decided the same
day, then the review-1 decisions, then the simplification rulings, the review-3 hardening and
the review-4 ruling, which supersede parts of earlier answers as marked.

1. **Design (DECIDED: B plus passthrough).** The operator asked on 2026-12-18 whether actions can
   be part of the attention response and whether other systems can specify actions; after the
   clarification below the operator approved B plus passthrough, verbatim: "this looks good". C
   stays rejected and D stays the documented fallback. What B plus passthrough supports:
   - **Actions in the attention response:** yes. Each aggregated item carries its offers in the
     v4 `actions` field (id, label and flags, no argv), so a consumer gets items and their actions
     in one call.
   - **Other systems naming actions:** yes, by id. A producer MAY emit `action_ids` for a remedy it
     knows (section 4.2), and a match rule can attach actions to any producer's items.
   - **Other systems defining actions:** yes, through nix. Any home-manager module MAY contribute
     registry entries and rules (section 4.4, Writer), so a tool ships its actions with its module.
   - **Not supported:** a system defining a new command at runtime (argv on the item, in an alert
     annotation or in bead metadata). That is option A or C, rejected because anyone able to edit
     that system could make a consumer run an arbitrary command.
2. **Execution and state (DECIDED: as recommended).** Consumer-side exec for v1, with a central
   `pg-desk action run` verb deferred. Running an action does NOT change attention state; the item
   clears when its producer stops reporting it.
3. **First example and low disk (DECIDED: as recommended, revised).** Login action first, then low
   disk. Low disk needs no new source and no new threshold: it matches the existing host disk alert
   rules by rule uid (section 10).
4. **Wire detail (DECIDED: accepted).** The offer carries the `agent` and `confirm` flags on the
   wire so consumers render without a registry round trip; the registry stays the source of truth
   for argv.
5. **Match key ownership (DECIDED: as recommended).** `match_key` is a v4 item field, filled by the
   Alertmanager backend from the alert's rule uid.
6. **Registry file layout (DECIDED: one file).** One `actions.json` holding registry and rules: no
   skew between them, one version field; a rule edit rewrites the registry file too.
7. **Registry location (DECIDED: XDG config path, amended by the review-3 hardening).** It matches
   the disk reclaimer and CETA precedents and works for launchd and SwiftBar with no environment;
   it is per-user, not shared. It is now the aggregator's copy only: the CLI reads the same
   rendered file baked beside its own store path, because an environment variable must not decide
   which registry the enforcement point reads (section 4.4).
8. **Unknown-version behaviour (DECIDED: as recommended, amended by the simplification).** A higher
   `schema_version` is treated as "missing" by runtime readers (no actions, one log line): actions
   are a convenience, so they fail soft at runtime. The earlier "and fails the CETA check" half is
   void, because the simplification removed that check.

Review-1 decisions, by the operator on 2026-12-18, verbatim: "1 a 2 a 3 a".

- **1A (parameters, DECIDED, stands).** v1 actions are fixed argv only; each registry entry holds
  its full command, level and item ids included; parameters and substitution are deferred, with
  section 4.3's rules kept as the bar a future design must meet.
- **2A (CETA consistency check, SUPERSEDED by simplification ruling S3).** It required a build-time
  derivation running the real CETA engine over the rendered registry and `rules.json`. That check,
  the `verdict` verb and the `cetaCheck` options are removed; CETA's part is now the one rule of
  section 5.
- **3A (execution path, DECIDED, amended by simplification ruling S3).** One small CLI in this
  repository; an unattended agent that meets a `human_only` action reports it or files a
  support-request, and never prompts. The `show`-then-Bash path for agents is replaced: agents
  submit `pg-attention-actions run <id>`, and `run` serves agents and the menubar alike.

Simplification rulings, by the operator (Phillip) on 2026-12-18 in an interactive session,
verbatim: "1) that feels complicated, can we do something with absolute paths instead? 3) i feel
ceta is too involved with this feature. how can we simplify things so it doesn't have to do so
much? i think some like like a common run subcommand but some kind of flag which distinguishes if
human or not. i.e., the run command must include a --human-only flag or something like that for
human only commands. this woudl be part of the clickable item in the swiftbar. if an agent tries to
run the command with teh flag, then ceta can reject it. if the run subcommand is run without it,
and the action is human only, thne the run subcommand would reject it." The operator then answered
"yes" to the concrete form recorded here:

- **S1 (DECIDED).** One command, `pg-attention-actions run <id>`. The menubar passes `--human` on
  every click, so the row need not know the action's flag (sections 7 and 9).
- **S2 (DECIDED).** `run` without `--human` refuses a `human_only` action with its own exit code
  (5); with `--human` it runs any registry action (section 7).
- **S3 (DECIDED).** CETA's whole involvement is one small rule: Reject any `pg-attention-actions run`
  carrying `--human` (any position, `--human=...`, by absolute path, inside wrappers), in attended
  sessions too with no Ask path; Approve `run <id>` without it and the read-only verbs (section 5).
- **S4 (DECIDED).** Each entry's `argv[0]` is an absolute `/nix/store/.../bin/<tool>` path, checked
  at nix evaluation; `run` execs it directly with no `PATH` lookup. The `package` and `exec`
  indirection of the previous revision is removed (section 4.1).
- **S5 (DECIDED).** The agent flag has two states, `allowed` and `human_only`; `dry_run_only` and
  `dry_run_of` are removed, and a dry run is an `allowed` entry whose argv is the dry run (sections 2
  and 4.1).
- **S6 (DECIDED).** The build-time CETA consistency check is removed entirely. The registry is the
  enforcement point; marking an action `allowed` is the operator approving it; `--human` is
  self-asserted and the CETA rule is what keeps agents from passing it in plain Bash (an accident guard, per the review-4 ruling); an agent running the underlying
  tool directly still meets that tool's CETA rule (section 5, Trust model).
- **S7 (DECIDED).** Hermes's own policy denies `pg-attention-actions` (v1 rule, section 5). The
  earlier open question on Claude Code's allow rules becomes verification item V1 above.

Review-3 hardening (2026-12-18), inside the design above; the coordinator directed that these
fixes keep the operator's design (one `run`, `--human` from the menubar, CETA denying `--human`, the
CLI enforcing `human_only`, absolute store paths, two agent states) and that values the operator
never chose are recorded here as defaults the decomposition MAY tune, not as open questions:

- **Registry trust anchor.** The CLI reads only the registry beside its own resolved store path,
  never through `XDG_CONFIG_HOME` or `HOME` (section 4.4).
- **Child environment allowlist (default).** `HOME`, `USER`, `LOGNAME` from the password database;
  the fixed `PATH` of section 7; `TMPDIR` from the system; the four `XDG_*` base directories from
  `HOME`; `LANG=C.UTF-8`; `TERM` only for a `--human` run with a terminal; then the entry's `env`
  and, for `--human` runs of `human_only` entries, its `passEnv` (section 7).
- **Reject-unless-exact CETA rule and opaque-evaluator backstop** (section 5), with
  `acceptEdits` and `bypassPermissions` in the test matrix.
- **Strict CLI grammar** (exit 2) and the **`CLAUDECODE` refusal** of `run --human` (exit 6,
  default code), subject to V2.
- **`timeout_seconds` cap of 540 s on `allowed` entries (default)**, chosen to stay inside the Bash
  tool's 600 s ceiling.
- **Rollout:** the CETA rule, the Hermes deny and the agent rule land before or with the module's
  enablement in the private flake (section 12).
- **Agent duties delivered** as an agent rule beside C-3 and in the tldr page (section 5).
- **Log lock** (the run id added here was dropped by the review-4 ruling, because `run --notify`
  reports its own result), client-aware last-run row, `human_only` marker, `terminal=` from the
  local flags (sections 7 and 9).
- **Packaging and framing:** the CLI's own `.nix` file and overlay attribute, JSON-array output
  for `--json`, and `show --json` exit 0 with unknown ids omitted (sections 4.4 and 7).

Review-4 ruling and acceptance, by the operator (Phillip) on 2026-12-19 in an interactive
session. A security-focused review found routes the previous revision claimed closed (`Monitor`
and other non-Bash shell tools, unparseable commands, unlisted wrappers and evaluators, the menubar
plugin as a deputy, the reclaimer's own config, `--client` spoofing, `CLAUDECODE` removal, the
Hermes glob). The operator chose option A, verbatim: "a". The options were:

- **A (DECIDED).** Guard against accidents, and say so: keep the design (the CLI refuses
  `human_only` without `--human`; CETA denies `--human` in plain Bash; the agent rule tells agents
  never to pass it); make only the cheap or simplifying fixes; document the rest as an honest
  known limit.
- **B (rejected).** Guard against a determined agent through CETA engine changes.
- **C (not chosen; the documented upgrade path).** Real human-presence proof, a native
  confirmation dialog or Touch ID, if a hard guarantee is ever wanted.

What A changed: the threat model and the security-argument table of section 5 now say the guard
prevents accidental execution and list the limits; the menubar's `--run-action` mode is dropped and
the CLI posts its own notification with `run --notify`, and nothing but a click row adds `--human`
(section 9); CETA rejects `--client menubar` and `--notify` from agents and the audit log is
advisory (sections 5 and 7); each reclaim entry pins the reclaimer's registry through
`env.XDG_CONFIG_HOME`, enforced by an assertion, and the trust-anchor rule covers an action's own
tool config (sections 4.1 and 4.4); the Hermes deny is `*pg-attention-actions*` (section 5);
section 1's CETA facts now include the unparseable floor and the approval of non-Bash shell tools
such as `Monitor`. Documented limits with no fix: non-Bash shell tools, unparseable commands,
unlisted wrappers and evaluators, and `CLAUDECODE` removal on any route CETA does not parse. The
operator approved the design with this ruling; Status is Accepted as of 2026-12-19.
