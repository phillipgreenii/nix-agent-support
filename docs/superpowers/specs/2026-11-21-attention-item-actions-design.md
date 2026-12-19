# Attention Item actions — design

**Status**: Proposed. This is a draft for operator review. Nothing here is implemented and no
decomposition has been filed. Questions 1 to 8 and the three review-1 decisions in section 13 were
decided by the operator on 2026-12-18; questions 9 and 10 are open. A fresh review decides whether
this becomes Accepted.
**Date**: 2026-11-21, revised 2026-12-18 (the alert producer is now the Alertmanager backend, and
low disk uses the existing host disk alert rules), revised again 2026-12-18 after review 1 (v1
actions are fixed argv with no parameters; the CETA consistency check is a build-time derivation
over the real engine; one CLI, `pg-attention-actions`, serves agents and the menubar; matching,
field placement, decoding, menubar feedback and repo ownership are now specified), and revised a
third time 2026-12-18 after review 2 (`run` executes a module-resolved store path; tolerant decode
moves into the aggregator's fan-out; the check runs the machine's wrapped CETA with its rendered
user-level files and an explicit unattended field; `rulesFile` defaults from the same
evaluation; nix merge rules for `argv` and forbidden flags; contributing modules gate on the
option's declaration; menubar budget, last-run window and saved output; Hermes raised as question
10, replacing the settled question on where the check lives).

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
offer next to an item. Each action carries a three-state **agent flag** (`ok`, `dry_run_only`,
`human_only`).

Chosen design, in one paragraph: action definitions live in an operator-owned nix registry (the
pattern `pg-disk-reclaimer` already uses). Each entry holds its whole command, every argument
included; v1 has no parameters and no substitution. Producers MAY name an action id, and never
supply argv. A **match rule** in the same registry attaches actions to items by an exact match key.
The attention aggregator resolves ids to **descriptive offers** and passes them to consumers through
an additive `actions` field (attention schema version 4). The offer carries no argv, only the
action id, label and flags, so the wire stays descriptive and stateless. One small CLI,
`pg-attention-actions`, resolves an id against the registry on the consumer's own machine: `show`
prints the command for an agent to run through the normal Bash and CETA path, and `run` executes it
for the menubar with validation, a timeout and an audit line. Enforcement stays in CETA; the flag is
advisory, and a build-time check runs the machine's real CETA over every registry entry so the two
cannot disagree for the inputs the check covers (section 5 names the gaps).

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
- CETA already decides these shapes (`internal/setup/pgdiskreclaimer_hook_test.go` in
  `packages/claude-extended-tool-approver`, real engine, unattended, `auto` and `dontAsk` modes):
  a dry run with explicit ids and `pg-disk-reclaimer list` are Approve; `--apply` in any position
  and a bare `reclaim` with no ids are NoOpinion, never Ask or Reject. The rule
  (`internal/rules/pgdiskreclaimer`) approves only the bare executable name: an absolute-path
  executable such as `/usr/bin/pg-disk-reclaimer list` abstains.
- SwiftBar runs plugins with a minimal environment; the lat-menubar plugin's nix wrapper extends
  `PATH` itself, so a bare command name resolves only to what that wrapper lists.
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
    S->>A: item {type: alert, id, match_key: host-disk-low}
    A->>U: item + offers [disk-reclaim-dry-run (dry_run_only), disk-reclaim-apply (human_only)]
    O->>U: opens dropdown, sees both offers inline under the item
    G->>G: pg-attention-actions show disk-reclaim-dry-run, then runs the printed command via Bash (CETA approves)
    O->>U: presses disk-reclaim-apply (terminal opens; the reclaimer asks its own confirmation)
    S-->>A: stops reporting the item once space is freed
```

Under C-3 the same tool has two offers with different agent flags. The flag therefore belongs on
the **action**, not the tool. Every argument is fixed in the registry entry:

| Action id (example)            | argv (fixed in the entry)                                            | Agent flag     | Why                                                                                                         |
| ------------------------------ | -------------------------------------------------------------------- | -------------- | ----------------------------------------------------------------------------------------------------------- |
| `disk-reclaim-dry-run`         | `pg-disk-reclaimer reclaim --aggressiveness 4 <item id> ...`         | `dry_run_only` | A dry run mutates nothing, and CETA approves it with explicit ids. `dry_run_of` names `disk-reclaim-apply`. |
| `disk-reclaim-apply`           | `pg-disk-reclaimer reclaim --aggressiveness 4 --apply <item id> ...` | `human_only`   | CETA never approves `--apply` (NoOpinion), and C-3 forbids agent apply at level 4 or 5.                     |
| `disk-reclaim-list` (optional) | `pg-disk-reclaimer list`                                             | `ok`           | Read-only.                                                                                                  |

`<item id> ...` stands for literal `pg-disk-reclaimer` registry item ids that the operator writes
into the entry. A different level or selection is a different registry entry.

Agent-eligible parts: running `ok` and `dry_run_only` offers. Human-only parts: every `--apply`,
and every action that needs an interactive session (login flows, confirmations).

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
over resolution, validation, timeout and audit; consumers are **Adapters** that render offers in
their own medium.

## 4. Architecture

```mermaid
flowchart TB
    subgraph nixcfg[Operator nix config - sole definition site]
        REG[action registry: id -> label, fixed argv, flags]
        RULES[match rules: source, type, exact match keys -> action ids]
    end
    PROD[Producer item: type, id, summary, optional match_key and action_ids] --> AGG[Aggregator: resolve per contributor, merge, decorate]
    REG --> AGG
    RULES --> AGG
    AGG -->|item + offers v4, no argv| CON[Consumer: lat-menubar or agent]
    CON -->|id only| CLI[pg-attention-actions show or run]
    CLI -->|resolve id in local registry| REG2[registry copy on consumer machine]
    CLI -->|run: argv-form exec, timeout, audit line| TOOL[tool]
    CLI -->|show: quoted command| BASH[agent Bash call]
    BASH --> CETA[CETA hook decides]
    CETA --> TOOL
    CHK[build-time CETA check over rendered actions.json and rules.json] -.gates apply.-> REG2
```

### 4.1 Action definition (registry, nix only)

Each registry entry has these fields. The registry is the only place argv exists.

| Field                  | Type                                                          | Required                                                              | Meaning                                                                                                                                                                                     |
| ---------------------- | ------------------------------------------------------------- | --------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `id`                   | string matching `^[a-z0-9][a-z0-9-]*$`                        | yes                                                                   | Stable identifier producers and match rules reference                                                                                                                                       |
| `label`                | string                                                        | yes                                                                   | Human-readable row text                                                                                                                                                                     |
| `argv`                 | non-empty list of strings, one definition only (`types.uniq`) | yes                                                                   | The whole command, every argument fixed, `argv[0]` the bare executable name. MUST NOT be a shell string. v1 has no substitution                                                             |
| `package`              | nix package (module input only)                               | yes                                                                   | The package providing `argv[0]`; the module renders `exec` from it and does not write the package itself                                                                                    |
| `exec`                 | absolute store path (rendered)                                | rendered by the module                                                | `${package}/bin/${argv[0]}`; the only path `run` executes. Never on the wire, never printed by `show`                                                                                       |
| `agent`                | enum `ok`, `dry_run_only`, `human_only`                       | yes                                                                   | Advisory agent flag (section 5)                                                                                                                                                             |
| `dry_run_of`           | action id                                                     | required when `agent = dry_run_only`, forbidden otherwise             | The apply action this entry is the dry run of; that action MUST exist and MUST be `human_only`                                                                                              |
| `confirm`              | bool                                                          | no, default `false`                                                   | `run` MUST ask on the terminal before running                                                                                                                                               |
| `destructive`          | bool                                                          | no, default `false`                                                   | Consumers style it as destructive and order it after non-destructive offers                                                                                                                 |
| `requires_interactive` | bool                                                          | no, default `false`                                                   | The action needs a terminal and a person (a login, a tool's own confirmation); implies `agent = human_only`                                                                                 |
| `timeout_seconds`      | positive int                                                  | no; default 300 when not interactive; MUST be absent when interactive | `run` kills the process after this long, counted from the moment the child starts, so after any `confirm` prompt. An interactive action has no timeout, so a login is never killed mid-flow |
| `description`          | string                                                        | no                                                                    | Tooltip or help text                                                                                                                                                                        |

Validation at nix evaluation time (the module's `assertions` and `warnings`):

- ids MUST be unique and MUST match the id regex; two modules giving one id different values MUST
  fail evaluation. The scalar fields already do (a `str` or `bool` option with two differing
  definitions is a conflict), but a plain `listOf str` would concatenate two definitions of
  `argv`, so `argv` MUST use a type that accepts one definition only (`types.uniq`);
- `baseNameOf exec` MUST equal `argv[0]`, and `argv[0]` MUST NOT contain a `/` (so `show` prints
  the bare name CETA approves and `run` executes the same program by store path);
- `requires_interactive = true` with `agent != human_only` MUST fail;
- `dry_run_of` MUST follow the rule in the table;
- `timeout_seconds` on an interactive action MUST fail;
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
entry's `--aggressiveness` ceiling, and `confirm = true` otherwise.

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

- Execution is argv-form `exec` (no `sh -c`, no `eval`). `run` executes the entry's rendered
  `exec` store path with the registry argv unchanged (`argv[0]` stays the bare name) and never
  looks the program up on `PATH`, so neither SwiftBar's minimal environment nor a changed `PATH`
  can choose a different binary.
- No item-derived value ever reaches argv: v1 has no parameters. The registry entry is the whole
  command, so a producer, an alert rule or a bead cannot change what runs.
- `show` renders argv (not `exec`) to one POSIX shell line, quoting each element that needs it
  with single quotes, so the string an agent submits is exactly the registry argv with the bare
  executable name CETA approves, and CETA judges that string. The agent's own `PATH` resolves it
  (section 7, Agents).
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
- it MUST name where each value comes from (the item, the offer or the person pressing) and how
  the CETA check covers every value it can take.

### 4.4 Registry and match-rule delivery

Sections 4.1 and 4.2 define what the registry and rules contain; this section defines how they
reach each machine. The operator declined to approve an earlier version on 2026-12-04, verbatim:
"this is an incomplete plan, i cannot approve it. it needs more discussions. now is not the time to
do that. move on". The missing piece was this delivery definition.

**Generated file.** One nix-rendered JSON file, `actions.json`, holding both the registry and the
match rules (they are versioned and consumed together, so one file avoids a skew between two
files). JSON, not TOML, because every reader already parses JSON (Go `encoding/json` in the
aggregator and the CLI, `jq` in lat-menubar, the CETA data is `rules.json`) and the nix side
renders it with `builtins.toJSON` and `pkgs.writeText`.

```json
{
  "schema_version": 1,
  "actions": [
    {
      "id": "disk-reclaim-dry-run",
      "label": "Reclaim disk (dry run)",
      "argv": [
        "pg-disk-reclaimer",
        "reclaim",
        "--aggressiveness",
        "4",
        "example-cache"
      ],
      "exec": "/nix/store/<hash>-pg-disk-reclaimer/bin/pg-disk-reclaimer",
      "agent": "dry_run_only",
      "dry_run_of": "disk-reclaim-apply",
      "timeout_seconds": 300
    },
    {
      "id": "disk-reclaim-apply",
      "label": "Reclaim disk",
      "argv": [
        "pg-disk-reclaimer",
        "reclaim",
        "--aggressiveness",
        "4",
        "--apply",
        "example-cache"
      ],
      "exec": "/nix/store/<hash>-pg-disk-reclaimer/bin/pg-disk-reclaimer",
      "agent": "human_only",
      "destructive": true,
      "requires_interactive": true
    }
  ],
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
fields), `rules` (list), `extraForbiddenArgs` and `cetaCheck` (section 5). It installs the CLI
through `home.packages` and writes `xdg.configFile."pg-attention-actions/actions.json".source`,
whose value is the output of the section 5 check derivation. The 4.1 and 4.2 assertions live
beside it. Because `actions` is an attribute set and `rules` a list, any
home-manager module MAY contribute entries through the module system's merge, so a tool's own
module can ship its actions and rules beside the tool (the disk reclaimer module its reclaim
actions, the login helper's module its login action).

**Location.** The XDG config path `$XDG_CONFIG_HOME/pg-attention-actions/actions.json` (default
`~/.config/...`), a store symlink managed by home-manager. SwiftBar plugins and launchd jobs do not
inherit the interactive shell environment, so an environment variable is not reliably present for
the menubar, whereas the XDG path resolves identically for every reader with no environment setup.
There is no override variable: an environment-redirected file could make `run` execute arbitrary
argv. `show` and `run` MUST refuse a registry whose resolved real path is outside the nix store;
only a test build of the CLI (a Go build tag used by its own tests) lifts that check. Go tests
inject the path through the loader's constructor.

**Precedent.** The same mechanism already delivers the sibling configs of this workspace:
`xdg.configFile."pg-disk-reclaimer/registry.json"` (a nix-rendered JSON registry read by a Go
tool; see `flake.nix` around the `registryFile` definitions and `tests/tmp-root-registry.nix`),
`xdg.configFile."pg-desk/config.yaml"` (`darwin/modules/pg-desk-serve/default.nix`), and CETA's
`$XDG_CONFIG_HOME/claude-extended-tool-approver/rules.json`
(`packages/claude-extended-tool-approver/README.md`, "Consumer configuration").

**Readers.** Every runtime reader resolves `${XDG_CONFIG_HOME:-$HOME/.config}/pg-attention-actions/actions.json`.
There is one Go loader, in `packages/pg-connector/pkg/attentionactions`, used by the aggregator and
the CLI.

| Reader                                                                                    | When                              | Use                                                                                                             |
| ----------------------------------------------------------------------------------------- | --------------------------------- | --------------------------------------------------------------------------------------------------------------- |
| Attention aggregator (`pg-connector attention list`)                                      | each call                         | Resolves `match_key` and `action_ids` into wire offers; reads rules and registry                                |
| `pg-attention-actions` CLI                                                                | each `show` or `run`              | Resolves an id to argv; reads the registry only                                                                 |
| lat-menubar (the private work-deployment repo, `modules/local-alert-triage/lat-menubar/`) | each render and each press        | At render, drops offers whose id its local registry lacks (through the CLI); at press, passes the id to the CLI |
| Agents                                                                                    | when acting on an offer           | Run `pg-attention-actions show <id>`, then submit the printed command through Bash and CETA                     |
| CETA consistency check (build time, section 5)                                            | each build of the home generation | Reads the rendered store file (the module's `.source`), never from `$HOME`                                      |

For the menubar's render-time check the CLI offers `pg-attention-actions show --json <id>...`,
which prints one JSON object per known id (id, label, agent and the 4.1 flags, never argv or
`exec`) and nothing for an unknown one, so the plugin needs one call per refresh, within its own
time budget (section 9).

**Version field and degradation.** `schema_version` is an integer, bumped only for a breaking
change; additive fields do not bump it. It is independent of the attention wire version. Each
reader's behaviour, extending section 8:

| Condition                                     | Aggregator                                        | CLI and menubar                                         | CETA check                     |
| --------------------------------------------- | ------------------------------------------------- | ------------------------------------------------------- | ------------------------------ |
| `schema_version` higher than the reader knows | Treat as missing: attach no offers, log once      | Treat as missing: show and run nothing, log once        | Fail the check (stale tooling) |
| `schema_version` lower than known, but known  | Read it                                           | Read it                                                 | Read it                        |
| File missing or unreadable                    | No offers, log once, items flow unchanged         | No actions; `run` refuses; items render as today        | Fail if the module is enabled  |
| File malformed JSON                           | As missing                                        | As missing                                              | Fail                           |
| File outside the nix store                    | Read it (offers are descriptive only)             | Refuse (`show` and `run`), items render with no actions | n/a (reads the store file)     |
| Rule names an id not in `actions`             | Drop that id with a diagnostic; keep other offers | n/a (the wire carries only resolved ids)                | Cannot occur (build assertion) |
| Wire offer id not in the local registry       | n/a                                               | Not rendered; `run` refuses it (section 8)              | n/a                            |

The last row covers aggregator and consumer registries that differ (for example the consumer
machine applied an older registry): the id is dropped, so a stale copy loses actions and never
runs a wrong one.

**Change propagation.** The aggregator and the CLI re-read the file on each invocation. The file
is small and read-only, so there is no cache to invalidate and no daemon restart; a long-lived
consumer process (a future central run verb) MUST re-read on file mtime change. A registry change
reaches a machine only after `pn workspace apply` (home-manager switch) rewrites the symlink; the
operator, not an agent, runs it. Between apply on machine A and apply on machine B the degradation
table above applies.

## 5. The agent flag and CETA

The flag has three states:

| State          | Meaning for an agent                                                                                                                                     |
| -------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `ok`           | The command MAY be run by an agent as-is                                                                                                                 |
| `dry_run_only` | The entry is the dry run of the `human_only` action named by `dry_run_of`; an agent MAY run this entry and MUST NOT run its counterpart                  |
| `human_only`   | An agent MUST NOT run it. An attended agent asks the operator in its reply; an unattended agent reports it or files a support-request, and never prompts |

`ok` and `dry_run_only` grant the same thing to an agent; `dry_run_only` exists so the check can
prove the pair (the dry run approved, its apply not), and so a reader sees which mutating action a
dry run previews.

The flag is **advisory metadata**. Enforcement stays where it is today, in CETA, whose verdict
comes from its Go rule modules and embedded command specs, its per-machine `rules.json` data
(`approvedCommands` and `blockedCommands`, plus structured blocks such as `buildtools` with its
`verbScopedApprovals`, `kubectl`, `ssh`, `vault`, `curl` and `monorepo`), and the hook input (tool,
permission mode, the unattended signal and the cwd). The flag MUST NOT be the thing that allows a
command. An earlier draft also named "role tool grants"; CETA has no role concept, so the term is
dropped (see question 9 for the per-session Claude Code allow rules that sit beside CETA).

**The consistency check** (operator decision 2A, section 13) is a build-time derivation, not an
evaluation-time assertion: running the Go engine during evaluation would be import from
derivation, which this repository forbids.

- **Engine entry point (this repo).** A new CETA verb, `claude-extended-tool-approver verdict`,
  reads JSON lines on stdin and prints, per line, the engine's verdict and the delivered decision
  (`EvaluateHookBoth`). A line is its own small type, not a hook payload:
  `{"tool": "Bash", "command": "...", "permission_mode": "...", "unattended": true|false, "cwd": "..."}`.
  It needs the explicit `unattended` field because `hookio.HookInput.Unattended` is `json:"-"` (a
  hook payload must never assert it; the live hook sets it from the process environment). The verb
  sets that field out of band from the line, builds the engine exactly as the live hook does
  (`NewEngineForCWDLive` attended, `NewEngineForCWDLiveUnattended` unattended), and writes no
  decision log, ask log or tool event. It is an offline evaluation verb and MUST NOT be wired as a
  hook.
- **Builder (this repo).** `pg-attention-actions` gains a CETA spec in this repository so that
  `show` (read-only) is Approve and `run` is never approved, and the module provides the check
  derivation, exposed read-only as `cetaCheck.derivation`. Its inputs, all from the same
  home-manager evaluation:
  - the rendered `actions.json` (before the check);
  - the CETA module's `finalPackage`, the wrapper the live hook runs, so its `CETA_*` root
    variables apply;
  - `cetaCheck.rulesFile`, which defaults to
    `config.xdg.configFile."claude-extended-tool-approver/rules.json".source` when that file is
    rendered (the composing flake renders it per machine), so no wiring is needed. When the CETA
    module is enabled and no `rules.json` is rendered, evaluation MUST fail unless the composing
    flake sets `cetaCheck.baseRulesOnly = true`, stating that the machine has no consumer rules;
  - every other file the generation renders under `~/.config/claude-extended-tool-approver/`
    (user-level command and path specs, which CETA reads from `HOME`, never from
    `XDG_CONFIG_HOME`) and under `~/.config/claude-extended-tool-approver-engine/` (the engine
    config).
    The build sets `HOME` to a build-local directory holding exactly those files at their home
    paths, sets `XDG_CONFIG_HOME` to `$HOME/.config`, and uses an empty build-local directory with no
    `.ceta/` as the cwd. Because `configrules.Load` silently returns an empty config for a missing
    or malformed file, the check MUST first fail when `rules.json` does not parse as a JSON object,
    and when `actions.json` has a `schema_version` it does not know.
- **Gaps the check does not cover.** A repository's own `.ceta/` specs (they depend on the session
  cwd, so a repo could approve a `human_only` command for sessions started in it); a CETA file
  placed by hand rather than rendered by nix; the parts of the wrapper's roots that resolve at run
  time (a `$TMPDIR` prefix root resolves in the build sandbox); and Claude Code's own allow rules
  (question 9). Within those limits the check's verdicts are the live hook's.
- **Cases.** For every action, the command string is the output of
  `pg-attention-actions show <id>`, evaluated as a Bash tool call in each of: permission mode `default` attended, `auto`
  attended, `auto` unattended, and `dontAsk` (always unattended). For every id it also evaluates
  `pg-attention-actions run <id>` in the same modes.
- **Pass.** Every `ok` and `dry_run_only` command is Approve as both verdict and delivered
  decision in every case. No `human_only` command is Approve as either, in any case; NoOpinion, Ask
  and Reject are all acceptable. No `pg-attention-actions run <id>` is Approve. A failure names the
  action, the case and CETA's reason. The remedy is to change the flag or the CETA data, never to
  weaken the check.
- **Gating apply (the composing flake).** `rules.json` is rendered per machine in the composing
  (work-deployment) flake, and the module reads it from the same evaluation, so the check is
  evaluated there with that machine's data. The builder and the CETA entry point live in this
  repository (their fixture test needs no private data); the composing flake only enables the
  module and lists `cetaCheck.derivation` in its own `checks`. The module makes the installed
  `actions.json` the output of the check derivation (a copy of the rendered file produced only on
  a pass), so the home-manager generation, and with it `pn workspace apply`, cannot build while
  the check fails. Referencing the rendered files' store paths inside a derivation is not import
  from derivation.

At runtime an agent MUST treat the flag as a hint and still submit the command through the normal
Bash and CETA path; CETA's verdict wins over the flag in both directions.

```mermaid
flowchart LR
    REG[rendered actions.json] --> SHOW[pg-attention-actions show per id]
    SHOW --> V[wrapped claude-extended-tool-approver verdict, real engine]
    RJ[rendered rules.json, user specs and engine config of this machine] --> V
    V --> CHK{"ok and dry_run_only Approve, human_only and run never Approve"}
    CHK -->|any mismatch| FAIL[derivation fails: home generation and apply fail]
    CHK -->|all consistent| PASS[checked actions.json installed]
```

## 6. Reconciliation with the stateless wire principle and field placement

The schema forbids state, not information. An offer is a descriptive statement ("this item has
these remedies"); it records no acknowledgement, no run result, and nothing changes the item's
identity or severity. The reconciliation rules:

- The wire `actions` offer carries only `id`, `label`, `agent`, `confirm`, `destructive`,
  `requires_interactive`. It carries **no argv**.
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
One small CLI owned by this repository, `pg-attention-actions` (operator decision 3A), is the only
code that resolves an id to argv. It is a Go binary in the pg-connector module
(`packages/pg-connector/cmd/pg-attention-actions`), sharing the registry loader in
`pkg/attentionactions` with the aggregator, and installed by the section 4.4 module.

| Verb                    | Used by             | Does                                                                                                                                                                                                                                                                                                                                                                                                                                                                                   |
| ----------------------- | ------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `show <id>`             | agents              | Prints the POSIX-quoted command line of the entry, nothing else, and exits 0; an unknown id exits 2 with a message on stderr. It runs nothing and writes no audit line                                                                                                                                                                                                                                                                                                                 |
| `show --json <id>...`   | lat-menubar, agents | Prints one JSON object per known id: the offer fields plus `timeout_seconds` and `dry_run_of`, never argv                                                                                                                                                                                                                                                                                                                                                                              |
| `run <id> [--client N]` | lat-menubar         | Loads and validates the registry, refuses an unknown id, honours `confirm` (asks `Run "<label>"? [y/N]` on the controlling terminal; a declined answer runs nothing), refuses a `confirm` or `requires_interactive` action when there is no terminal (the answer is read from the terminal, never from stdin), executes the entry's `exec` argv-form, starts the `timeout_seconds` clock when the child starts and kills it then, writes one audit line, and prints a one-line outcome |

`run` exit status: the child's status when the child ran; otherwise 2 (unknown id or registry
missing, invalid or outside the store), 3 (no terminal for a confirm or interactive action), 4
(declined) or 124 (killed at the timeout, the `timeout(1)` convention). Because a child may also
exit 2, 3 or 4, consumers read the outcome from the audit line, not the status.

**Audit log.** `run` appends one JSON line per invocation to
`${XDG_STATE_HOME:-$HOME/.local/state}/pg-attention-actions/runs.jsonl`: `ts` (RFC 3339 with the
local offset), `action_id`, `client` (from `--client`, default `cli`), `outcome` (`ran`,
`declined`, `timeout`, `refused`), `reason` (for `refused`), `exit` (the child's status, or null)
and `duration_ms`. The file is the interim audit trail and the source of the menubar's "last run"
row. Retention: before appending, `run` rotates the file to `runs.jsonl.1` (replacing any older
one) once it exceeds 1 MiB, so at most two generations exist. Agent runs do not pass through
`run`; they are recorded by CETA's own decision log and the session transcript.

**Last output.** For a run whose stdout and stderr are not a terminal (the menubar's
`terminal=false` path), `run` also writes the run's combined output, truncated to its last 256 KiB,
to `${XDG_STATE_HOME:-$HOME/.local/state}/pg-attention-actions/last-output/<id>.txt`, replacing
the previous one for that id. An interactive run's output went to its terminal and is not saved.

**Agents.** An agent that meets an offer reads its `agent` flag from the attention output (or
`show --json`):

- `ok` or `dry_run_only`: run `pg-attention-actions show <id>`, then submit the printed line as a
  Bash call with the entry's `timeout_seconds` as the Bash timeout. CETA judges the real command.
  An agent MUST NOT call `run` (CETA never approves it, section 5). The printed line uses the bare
  executable name, so the agent's `PATH` MUST provide both `pg-attention-actions` and the tool. A
  pg-router pool session gets its `PATH` only from its role's wrap spec (the
  `claudeBaseline.extend { extraPathPkgs = [ ... ]; }` of the role's handler module), so a role
  meant to act on offers MUST list both there; otherwise the command fails as not found, which is
  safe but useless.
- `human_only`: an attended agent tells the operator in its reply, naming the action and the item;
  an unattended agent reports it in its result or files a support-request through the
  `support-request` command, and MUST NOT prompt.

These rules assume a Claude Code session behind CETA. An agent that reads attention output under
another policy engine (the Hermes gateway reads pg-connector under its own policy, not CETA) is
not covered by the section 5 check; question 10 asks how to treat it.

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
- **Pressing.** The row's parameters pass only the action id, never argv. `human_only`, `confirm`
  and `requires_interactive` offers run `pg-attention-actions run <id> --client menubar` with
  `terminal=true`, so the confirmation prompt, a login or the tool's own prompt has a terminal; the
  CLI's final outcome line stays in that terminal. Other offers (`ok`, `dry_run_only` without
  `confirm`) run through the plugin's own `--run-action <id>` mode with `terminal=false`: it calls
  the CLI, then posts a notification with `pg-osx-notify` whose title is the label and whose body
  is the outcome from the audit line and at most the last five lines of output, cut to 240
  characters. Both use `refresh=true`.
- **Confirmation.** SwiftBar has no confirm dialog; confirmation is the CLI's terminal prompt
  (`confirm`) or the tool's own prompt (`requires_interactive`, `confirm = false`), never both
  (section 4.1).
- **Feedback.** Under each offer whose latest audit line is less than one hour old, a grey row
  shows it with a relative age: `last run 3 min ago: exit <n>`, `timed out`, `declined`, or
  `refused: <reason>` (unknown action, registry missing, no terminal). An older line shows
  nothing, so a run from weeks ago is not shown under a new alert. An alert stays visible after a
  successful fix until the next rule evaluation and the next refresh (the plugin refreshes every
  minute), and this row tells the operator the press already ran. When a saved last output exists
  for that run (section 7), a `Show last output` row opens it in a text viewer, so output beyond
  the notification's 240 characters is not lost.
- **Stale render.** When the plugin renders its last-known cache marked STALE, offers are shown
  grey with no action parameter (not clickable), because their items may already have cleared.
- **Unknown ids.** At render, one `pg-attention-actions show --json` call over the offered ids
  drops any offer the local registry lacks; when the call fails or overruns its budget, no offers
  are rendered.
- **Time budget and PATH.** The plugin's refresh is one minute and its existing call budgets
  already sum to 50 s (connector 40 s, links 5 s, freshness 5 s, per the plugin's own comments),
  which its refresh-interval check pins below 60 s. The `show --json` call gets its own budget of
  3 s, bringing the worst case to 40 + 5 + 5 + 3 = 53 s, and the refresh-interval check MUST be
  extended to include it. `pg-attention-actions` and `pg-osx-notify` MUST be on the PATH the
  plugin's nix wrapper builds. Both are private-repo work.
- With no offers the row is unchanged from today.

## 10. Low-disk and login examples

Both examples use alerts that already exist, so neither needs a new attention producer.

| Example  | Producer and match                                                                                                                                                                      | Exercises             | Notes                                                                                                                                                                                                      |
| -------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | --------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Login    | The existing expired-auth alert, through the Alertmanager backend, matched by its rule uid                                                                                              | `human_only` only     | The entry is `requires_interactive = true` with no timeout. Its argv is employer-specific and lives in the private work-deployment repo, which contributes the entry and its rule through the module merge |
| Low disk | The existing host disk alert rules, through the Alertmanager backend, matched by `match_keys` `host-disk-low` (critical) and `host-disk-early-warning` (warning, so attention `medium`) | All three flag states | The thresholds are the rules' own; no new one. The rule sets no `min_severity`                                                                                                                             |

Order, decided 2026-12-18: ship the **login example first** (it proves the match key, the registry,
the CLI and the rendering, and a consumer already waits on it), then the **low-disk example**, the
operator's stated motivating case and the only one exercising all three flag states.

The tracked work item that already waits on the login action predates this design: its acceptance
criteria ask for argv parameters on the menubar row and a press test against a fake login tool,
and it still names the retired Grafana alert backend. Rows here carry only the id, so the
decomposition MUST rewrite that item to this design (id-only rows, the Alertmanager backend, the
CLI) rather than implement it as written.

The low-disk rule MUST list both host disk rule uids exactly. `host-disk-early-warning` is
inhibited while `host-disk-low` fires, and the attention list drops suppressed alerts, so exactly
one of the two is visible at a time and the reclaim offers attach to whichever it is. The
free-space thresholds stay in the host disk rules' configuration; this design adds none.

## 11. Test plan

Deterministic parts MUST be covered by automated tests that stay in the repo and run against the
real code. "Unit" below means the unit gate (the module's Go tests, a `checks.<system>` entry, the
commit hook); "opt-in" means a `//go:build integration` test or a check under
`legacyPackages.<system>.integration-checks`, outside `checks`, built on demand.

| Test                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                       | Tier                                         | Lives in                                                                                                                                                                             |
| ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | -------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| Schema round trip: v4 items with and without `match_key`, `action_ids`, `actions`; a v3 decoder ignores them; `AttentionSchemaVersion` and `CurrentSchemaVersions` agree                                                                                                                                                                                                                                                                                                                                                                                                                                                                                   | unit                                         | `packages/pg-connector/pkg/schema/attention_test.go`                                                                                                                                 |
| Tolerant decode: a malformed `action_ids` or `match_key` from one producer keeps the source `succeeded` and all its items, with one diagnostic; any other decode error still degrades the source                                                                                                                                                                                                                                                                                                                                                                                                                                                           | unit                                         | `pkg/schema/attention_test.go` (`DecodeAttentionItem`) and `internal/cli/attention_test.go`                                                                                          |
| No promoted decoder: a `MergedAttentionItem` JSON round trip keeps `via` and `actions`; `schema.AttentionItem` has no `UnmarshalJSON` method                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                               | unit                                         | `internal/cli/attention_test.go`                                                                                                                                                     |
| Matching: exact keys, source and type, severity floor, missing severity, every-rule union, producer ids appended, de-dup, destructive partition, unknown ids dropped, no-match                                                                                                                                                                                                                                                                                                                                                                                                                                                                             | unit                                         | `packages/pg-connector/internal/cli` (new aggregator actions test)                                                                                                                   |
| Per-contributor resolution: a losing contributor's `match_key` still adds its offers; `--cap` does not change offers                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                       | unit                                         | same                                                                                                                                                                                 |
| Low disk: early warning alone gets the offers; early plus suppressed low, and the reverse, puts them on the visible item only                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                              | unit                                         | Alertmanager backend test plus an aggregator fixture test                                                                                                                            |
| Alertmanager backend fills `match_key` from `rule_uid` and from the `__alert_rule_uid__` fallback                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                          | unit                                         | `packages/pg-connector/cmd/pg-connector-alert-alertmanager/internal/backend_test.go`                                                                                                 |
| The wire never carries argv; `action_ids` never appear in aggregated output; a producer-emitted `actions` key is ignored                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                   | unit                                         | `internal/cli` aggregator test                                                                                                                                                       |
| Running an action does not change attention output: the aggregated golden is identical before and after an audit line exists                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                               | unit                                         | `internal/cli` aggregator test (temp `XDG_STATE_HOME`)                                                                                                                               |
| Registry file degradation rows of section 4.4 (higher `schema_version`, missing, malformed, outside the store) for the loader, the aggregator and the CLI; XDG path resolution                                                                                                                                                                                                                                                                                                                                                                                                                                                                             | unit                                         | `pkg/attentionactions` Go table test; bats over the built CLI in `checks.<system>.test-pg-attention-actions-cli`                                                                     |
| `show` quoting: elements with spaces, quotes and shell metacharacters print as one POSIX word each; `show --json` never prints argv                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                        | unit                                         | `cmd/pg-attention-actions` Go tests                                                                                                                                                  |
| `run` logic, the child an injected runner and the terminal a seam: unknown id refused, declined confirm runs nothing, no terminal refused, the answer read from the terminal and never from piped stdin, the timeout clock starting after confirmation, an interactive action never killed, `exec` (never a `PATH` lookup) handed to the runner                                                                                                                                                                                                                                                                                                            | unit                                         | `cmd/pg-attention-actions` Go tests                                                                                                                                                  |
| `run` and `show` exit codes: `show` unknown id 2; `run` 2 (unknown id, registry missing, invalid or outside the store), 3 (no terminal), 4 (declined), 124 (timeout), and the child's own status                                                                                                                                                                                                                                                                                                                                                                                                                                                           | unit (Go table test)                         | `cmd/pg-attention-actions` Go tests                                                                                                                                                  |
| Audit line golden: every field, `ts` with the local offset, `client` defaulting to `cli`; rotation to `runs.jsonl.1` past 1 MiB; last output saved and truncated for a non-terminal run, not saved for an interactive one                                                                                                                                                                                                                                                                                                                                                                                                                                  | unit                                         | `cmd/pg-attention-actions` Go tests (temp `XDG_STATE_HOME`, fixed clock and zone)                                                                                                    |
| `run` against a real child: a sleeping child is killed after a 1 s timeout; an argument with metacharacters reaches the child as one literal argument; the audit line matches the real exit                                                                                                                                                                                                                                                                                                                                                                                                                                                                | opt-in                                       | `//go:build integration` in `cmd/pg-attention-actions`, run by `integration-checks.pg-connector-integration-tests`                                                                   |
| Registry evaluation checks: unknown id in a rule fails; two modules giving one id a different `argv` fail (the `types.uniq` negative fixture) and a different label fails; id regex; `baseNameOf exec` equal to `argv[0]` and no `/` in `argv[0]`; `requires_interactive` with a non-human flag; `dry_run_of` rules; interactive timeout; `--yes` forbidden, and still forbidden when another module adds an `extraForbiddenArgs` entry; `min_severity` outside the enum; destructive with no confirmation warns; the installed `actions.json` source equals the check derivation's output; CETA enabled with no `rules.json` and no `baseRulesOnly` fails | unit                                         | `tests/pg-attention-actions-registry.nix`, `checks.<system>.test-pg-attention-actions-registry`                                                                                      |
| Reclaimer-side rules: an `--apply` entry at level 4 whose selection reaches a level-4 variant without `requires_interactive` fails; a level-2 `--apply` entry without `confirm` fails; an item id absent from the reclaimer registry fails; the reclaimer module still evaluates without the actions module (gated on the option's declaration)                                                                                                                                                                                                                                                                                                            | unit                                         | `tests/pg-attention-actions-registry.nix` fixtures, plus the existing `tests/tmp-root-registry.nix` unchanged                                                                        |
| CETA `verdict` verb: a line gives the same verdict as the live hook engine for the reclaimer shapes, attended and unattended (the `unattended` field honoured), and writes no log; called in-process through the command's function                                                                                                                                                                                                                                                                                                                                                                                                                        | unit                                         | `packages/claude-extended-tool-approver/cmd/claude-extended-tool-approver` Go tests; a variant that runs the built binary is a `*_integration_test.go` with `//go:build integration` |
| CETA check builder: a consistent fixture passes; negative controls fail: a `human_only` apply whose fixture `rules.json` lists `pg-disk-reclaimer` in `approvedCommands`; a fixture user-level spec that approves a `human_only` command; an `ok` action CETA does not approve; a `run` that is approved; a malformed `rules.json`; an `actions.json` with a higher `schema_version`. Isolation: a poisoned real-looking `HOME` or a `.ceta/` beside the build does not change the result                                                                                                                                                                  | unit (real binaries, no daemon)              | `checks.<system>.test-pg-attention-actions-ceta-check`                                                                                                                               |
| CETA check per machine: the same derivation over that machine's rendered files                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                             | build-time gate                              | the composing flake's home generation and its `checks`                                                                                                                               |
| Menubar: no actions in the title; `terminal=true` for `human_only`, `confirm` and `requires_interactive`; only the id passed to the CLI; destructive placement; an injected `argv` key unused; no offers leaves output unchanged; stale render not clickable; last-run row from a fixture audit log shown within one hour with a relative age and hidden when older; `Show last output` row only when a saved output exists; section 8 cases (field not a list, entry not an object, missing id, unknown agent, non-boolean flag) each degrade as stated; the refresh-interval check covers the new `show --json` budget                                   | unit (hermetic bats, fixture JSON, stub CLI) | the private work-deployment repo, `modules/local-alert-triage/lat-menubar/tests/`                                                                                                    |
| Menubar press against a real SwiftBar, and a real low-disk condition                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                       | opt-in, manual                               | not in any gate                                                                                                                                                                      |

## 12. Rollout order and ownership

```mermaid
flowchart LR
    S[schema v4 + tolerant decode + offer type] --> L[registry loader + nix module + eval checks]
    L --> CLI[pg-attention-actions CLI + CETA spec for show/run]
    S --> AG[aggregator: resolve per contributor + decorate]
    L --> AG
    S --> GF[Alertmanager backend fills match_key]
    CLI --> V[CETA verdict verb + check builder]
    V --> W[composing flake: enable module, list the check]
    AG --> MB[lat-menubar rendering + run-action]
    CLI --> MB
    GF --> EX1[login example]
    W --> EX1
    MB --> EX1
    EX1 --> EX2[low-disk example: reclaim actions on the host disk rules]
```

| Step                                                                                                                                                                                                      | Repository                                    | Notes                                                                                                                                 |
| --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | --------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------- |
| Schema v4, tolerant decode, offer type, version bump for every attention backend                                                                                                                          | nix-agent-support                             | One commit: the shared constant bumps the umbrella, every pg-connector attention backend and `pg-desk-attention` together (section 6) |
| Registry loader, home-manager module, evaluation checks                                                                                                                                                   | nix-agent-support                             |                                                                                                                                       |
| `pg-attention-actions` CLI and its CETA spec (`show` approved, `run` never)                                                                                                                               | nix-agent-support                             |                                                                                                                                       |
| Aggregator resolution and decoration                                                                                                                                                                      | nix-agent-support                             |                                                                                                                                       |
| Alertmanager backend `match_key`                                                                                                                                                                          | nix-agent-support                             |                                                                                                                                       |
| CETA `verdict` verb (engine entry point) and the check builder with its fixture check                                                                                                                     | nix-agent-support                             |                                                                                                                                       |
| Enabling the module and listing `cetaCheck.derivation` in its `checks` (or setting `cetaCheck.baseRulesOnly` on a machine with no consumer rules)                                                         | the composing (private work-deployment) flake | No `rules.json` wiring: the module reads the machine's rendered file from the same evaluation                                         |
| Login action entry and its rule, gated on the option's declaration; rewriting the existing login work item to this design                                                                                 | the private work-deployment repo              | The argv is employer-specific                                                                                                         |
| lat-menubar rendering, `--run-action`, last-run row and saved-output row, stale handling, the `show --json` budget and its refresh-interval check, the CLI and `pg-osx-notify` on the plugin's PATH, bats | the private work-deployment repo              | The plugin lives there                                                                                                                |
| `pg-attention-actions` and the target tools on the PATH of any pool role meant to act on offers                                                                                                           | the repository that defines the role          | Only when such a role is wanted; none is in v1                                                                                        |
| Reclaim action entries, gated on the option's declaration, and the reclaimer-side assertions (item ids exist; `--apply` reaching level 4 or 5 needs `requires_interactive`, otherwise `confirm`)          | nix-agent-support (the disk reclaimer module) | The low-disk example; its rule names the host disk rule uids                                                                          |

No production code lands with this document. The decomposition into implementation work waits for
a fresh review and operator approval of this document.

## 13. Questions for the operator

Questions 2 to 8 were decided by the operator on 2026-12-18, verbatim: "the rest of the
recommendations look good", accepting each recommendation below. Question 1 was decided the same
day, and the three review-1 decisions after it. Questions 9 and 10 are open.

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
7. **Registry location (DECIDED: XDG config path).** It matches the disk reclaimer and CETA
   precedents and works for launchd and SwiftBar with no environment; it is per-user, not shared.
8. **Unknown-version behaviour (DECIDED: as recommended).** A higher `schema_version` is treated as
   "missing" by runtime readers (no actions, one log line) and fails the CETA check: actions are a
   convenience, so fail soft at runtime and loud at build.

Review-1 decisions, by the operator on 2026-12-18, verbatim: "1 a 2 a 3 a".

- **1A (parameters).** v1 actions are fixed argv only; each registry entry holds its full command,
  level and item ids included; parameters and substitution are deferred, with section 4.3's rules
  kept as the bar a future design must meet.
- **2A (CETA check).** A `human_only` action MUST NOT be auto-approved; NoOpinion is acceptable.
  The check is a build-time derivation running the real CETA engine over the rendered
  `actions.json` and `rules.json` with stated inputs, evaluated in the composing flake and gating
  apply, with no import from derivation (section 5).
- **3A (execution path).** One small CLI in this repository: `show <id>` prints the POSIX-quoted
  command for an agent to run through the normal Bash and CETA path; `run <id>` validates, applies
  the timeout and writes the audit log, for the menubar. An unattended agent that meets a
  `human_only` action reports it or files a support-request, and never prompts (section 7).

9. **Claude Code allow rules beside CETA (OPEN).** Claude Code's own permission allow rules (a
   settings file's allow list, or a session's `--allowed-tools`, which some supervisors render)
   can approve a Bash command without CETA, so a `human_only` command named there would run
   unprompted although the section 5 check passes. Options: (a) accept and document it for v1,
   since no current allow list names an action command; (b) extend the check to read the rendered
   settings and allow lists of the same machine and fail on a match. Recommendation: (a) for v1,
   with (b) filed as follow-up, because the allow lists are rendered in several modules and (b)
   needs its own inventory of them.
10. **Agents outside CETA, such as Hermes (OPEN).** The Hermes gateway reads pg-connector under its
    own tool policy, not CETA, so nothing in section 5 proves that it would refuse a `human_only`
    action it saw in attention output. Options: (a) declare it out of scope for v1: Hermes MUST
    NOT run actions and MAY display offers, and its policy denies `pg-attention-actions` as a
    whole command; (b) extend the check to Hermes's policy as
    a second engine. Recommendation: (a), because the motivating actions are a menubar press and an
    agent dry run, neither of which needs Hermes, and (b) needs a separate design of how Hermes's
    policy is evaluated offline.

(The earlier question on where the check lives is settled by the design itself, section 5: the
builder and the CETA entry point live in this repository, the module reads the machine's
`rules.json` from the same evaluation, and the composing flake only enables the module and lists
the check, which gates its apply.)
