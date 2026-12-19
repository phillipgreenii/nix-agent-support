# Attention Item actions — design

**Status**: Proposed. This is a draft for operator review. Nothing here is implemented, no
decomposition has been filed, and every choice marked "Open question" is the operator's to make.
Questions 2 to 8 in section 13 were decided by the operator on 2026-12-18; question 1 is open.
**Date**: 2026-11-21, revised 2026-12-18 (the alert producer is now the Alertmanager backend, and
low disk uses the existing host disk alert rules).

Like the other files under `docs/superpowers/specs/`, this file is an extraction source, not a
durable citation target. The key words MUST, MUST NOT, SHOULD, SHOULD NOT and MAY are used as in
RFC 2119. This repository is public: deployment specifics are deliberately absent.

## 0. Summary

Operator ask (2026-11-12, verbatim): "i would like it if there was a way for attention items to
have an optional set of possible actions to take with regards to the attention. ie, low disk space
may include a way to run the pg-disk-reclaimer. this action should include if the action is
something an agent can/should run or if it is human only."

Today an Attention Item says that something needs attention and never what to do about it. This
design adds **actions**: operator-defined, named, argv-form commands that a consumer MAY offer next
to an item. Each action carries a three-state **agent flag** (`ok`, `dry_run_only`, `human_only`).

Chosen design, in one paragraph: action definitions live in an operator-owned nix registry (the
pattern `pg-disk-reclaimer` already uses). Producers MAY name an action id, and never supply argv.
A **match rule** in the same registry attaches actions to items by a match key. The attention
aggregator resolves ids to **descriptive offers** and passes them to consumers through an
additive `actions` field (attention schema version 4). The offer carries no argv by default, only
the action id, label and flags, so the wire stays descriptive and stateless. Consumers execute
argv-form, resolving the id against the registry on the consumer's own machine. Enforcement stays
in CETA and role tool grants; the flag is advisory and a consistency test ties the two together.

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
  (`AttentionSchemaVersion = 3`). The aggregated `pg-connector attention list --output json` adds
  `via[]`, `truncated`, `total_before_cap`, `sources[]`. Each field so far was one additive bump.
- The schema is deliberately stateless and descriptive: it MUST NOT carry acknowledge, hide or
  unhide state. Resolving a signal means doing the underlying thing, and the item clears when its
  producer stops reporting it.
- Alerts reach the attention list through the Alertmanager backend
  (`pg-connector-alert-alertmanager`), which replaced the Grafana alert backend in the alerting
  migration to Prometheus and a standalone Alertmanager. Its attention item carries
  `ID = idPrefix + fingerprint`, `summary`, `severity` and `url` only. The rule uid is on the full
  alert (`schema.Alert`, Alertmanager extension `rule_uid`, read from the alert's `rule_uid` label)
  and is not on the attention item. Suppressed (inhibited or silenced) alerts are dropped from the
  attention list.
- `pg-disk-reclaimer reclaim --aggressiveness N [ids]` is a dry run by default and mutates only
  with `--apply`; at level 4 or above `--apply` needs interactive confirmation. The operator rule
  on containers and reclaim (C-3) says agents run it only as a dry run with explicit item ids and
  ask the operator for any `--apply` at level 4 or 5.
- The lat-menubar plugin records that a "Triage to Agent" action was deliberately deferred. That
  action is out of scope here.

Non-goals: triage-to-agent, acknowledging or hiding items, any state on the attention wire, and a
general remote-execution facility.

## 2. Motivating journey and agent eligibility

```mermaid
sequenceDiagram
    participant S as Source (low-disk check)
    participant A as Aggregator
    participant U as lat-menubar
    participant O as Operator
    participant G as Agent
    S->>A: item {type: disk, id, summary, action ids: reclaim}
    A->>U: item + offers [reclaim-dry-run (ok-dry), reclaim-apply (human_only)]
    O->>U: opens dropdown, sees both offers
    G->>G: MAY run reclaim-dry-run (explicit ids, no --apply)
    O->>U: presses reclaim-apply (interactive confirmation)
    S-->>A: stops reporting the item once space is freed
```

Under C-3 the same tool has two offers with different agent flags. The flag therefore belongs on
the **action**, not the tool:

| Action id (example)            | argv shape                                                   | Agent flag     | Why                                                                              |
| ------------------------------ | ------------------------------------------------------------ | -------------- | -------------------------------------------------------------------------------- |
| `disk-reclaim-dry-run`         | `pg-disk-reclaimer reclaim --aggressiveness N <ids>`         | `dry_run_only` | A dry run mutates nothing. An agent MAY run it with explicit registry ids.       |
| `disk-reclaim-apply`           | `pg-disk-reclaimer reclaim --aggressiveness N --apply <ids>` | `human_only`   | `--apply` at level 4 or 5 needs the operator, and C-3 forbids agent apply there. |
| `disk-reclaim-list` (optional) | `pg-disk-reclaimer list`                                     | `ok`           | Read-only.                                                                       |

Agent-eligible parts: running read-only and dry-run offers. Human-only parts: every `--apply`, and
every action that needs an interactive session (login flows, confirmations).

## 3. Candidate designs and the choice

| Option                          | Idea                                                                        | Pros                                                           | Cons                                                                                                          |
| ------------------------------- | --------------------------------------------------------------------------- | -------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------- |
| A                               | Producers fill an `actions` array with argv on the item (schema v4)         | One command for all consumers; additive pattern                | Couples producers to tools; argv on the wire is a trust question; imperative field against a stateless schema |
| B                               | Registry in nix config maps a match to actions, attached at read time       | Argv operator-owned; producers stay dumb                       | Matching needs its own design; needs an owner                                                                 |
| C                               | Annotations or bead metadata carry actions                                  | Zero config                                                    | REJECTED: a command-injection surface for anyone with alert-rule or bead edit rights                          |
| D                               | A separate `pg-connector actions list` capability keyed by item             | Attention wire stays strictly stateless                        | Every consumer makes a second call and must join by item key; races between the two calls                     |
| **B plus passthrough (chosen)** | B for definitions, additive v4 `actions` offer field on the aggregated item | Argv off the wire; one call; matches the additive bump pattern | Needs a matcher owner and a v4 bump                                                                           |

Recommendation: **B plus passthrough**. Option D remains the documented fallback if the operator
judges that even descriptive offers violate the stateless principle (Open question 1).

Rationale as design patterns: the registry is a **Registry** plus **Command** pattern (a named,
parameterless-by-default command object resolved by id); the match rules are a **Strategy**
chosen by key; the aggregator attaches offers as a **Decorator** over the item, leaving producers
unchanged; consumers are **Adapters** that render offers in their own medium.

## 4. Architecture

```mermaid
flowchart TB
    subgraph nixcfg[Operator nix config - sole definition site]
        REG[action registry: id -> label, argv template, flags]
        RULES[match rules: key pattern -> action ids]
    end
    PROD[Producer item: type, id, summary, optional match_key and action_ids] --> AGG[Aggregator: resolve and decorate]
    REG --> AGG
    RULES --> AGG
    AGG -->|item + offers v4| CON[Consumer]
    CON -->|resolve id locally| REG2[registry copy on consumer machine]
    REG2 -->|argv-form exec| TOOL[tool]
    CETA[CETA + role grants] -.enforces for agents.-> TOOL
```

### 4.1 Action definition (registry, nix only)

Each registry entry has these fields. The registry is the only place argv exists.

| Field                  | Type                                    | Meaning                                                                |
| ---------------------- | --------------------------------------- | ---------------------------------------------------------------------- |
| `id`                   | string, unique, `[a-z0-9-]+`            | Stable identifier producers and match rules reference                  |
| `label`                | string                                  | Human-readable button text                                             |
| `argv`                 | list of strings                         | Command and fixed arguments. MUST NOT be a shell string                |
| `params`               | map name -> validator                   | Declared substitution slots; see 4.3. Absent means no parameters       |
| `agent`                | enum `ok`, `dry_run_only`, `human_only` | Advisory agent flag (section 5)                                        |
| `confirm`              | bool                                    | Consumer MUST ask for confirmation before running                      |
| `destructive`          | bool                                    | Consumer SHOULD style it as destructive and MUST NOT default-select it |
| `timeout_seconds`      | int                                     | Consumer MUST kill the process after this long                         |
| `requires_interactive` | bool                                    | The action needs a TTY or a person; implies `agent = human_only`       |
| `description`          | string, optional                        | Tooltip or help text                                                   |

Validation at nix evaluation time: `requires_interactive = true` with `agent != human_only` MUST
fail the build; `destructive = true` SHOULD imply `confirm = true`; ids MUST be unique.

### 4.2 Match rules and the matching-key gap

A rule maps a match key to action ids. The matching-key gap (the Alertmanager attention item has
no rule uid) is closed by an optional, additive, descriptive item field in the same v4 bump:

- `match_key` (string, optional, omitempty): a producer-chosen, opaque, stable key naming the
  _kind_ of condition, not the instance. The Alertmanager backend fills it with the alert's rule
  uid (the `rule_uid` label it already reads for the full alert), so every native alert rule, the
  host disk rules included, is matchable by its uid; the beads source fills it with the matched
  attention label. The key is descriptive and the producer MUST NOT put argv or action ids into it.
- A rule matches on `(source, type, match_key glob, minimum severity)`. First match wins per
  rule list, and all matched rules' action ids are unioned, de-duplicated, preserving order.
- A producer MAY also emit `action_ids` (a list of registry ids) directly. Unknown ids are
  dropped (section 8). This lets a source that knows its own remedy name it without a rule.

Alternative considered for the key: matching on `summary` text. Rejected as brittle (summaries are
human prose and change).

### 4.3 Argv safety

- Argv MUST NEVER be built by interpolating item fields into a shell string. Execution is
  argv-form `exec` (no `sh -c`, no `eval`).
- The only item-derived values permitted in argv are **registry-validated ids** supplied through
  declared `params`. Each param has a validator that is an enum of ids drawn from a registry (for
  the disk example, the `pg-disk-reclaimer` registry item ids) or a strict anchored regex such as
  `^[a-z0-9][a-z0-9-]*$`. A value failing its validator MUST abort the action before exec.
- Substitution replaces a whole argv element; it MUST NOT splice into the middle of an element
  that contains other text, and MUST NOT introduce a new argv element from one value (no word
  splitting).
- The config surface is nix only: no alert annotations, no bead metadata, no producer-supplied
  argv. Producer-supplied strings are limited to ids and keys, which are validated.

### 4.4 Registry and match-rule delivery

Sections 4.1 and 4.2 define what the registry and rules contain; this section proposes how they
reach each machine. It is a draft for the operator design session (Status stays Proposed). The
operator declined to approve this document on 2026-12-04, verbatim: "this is an incomplete plan, i
cannot approve it. it needs more discussions. now is not the time to do that. move on". The
missing piece was this delivery definition.

**Generated file.** One nix-rendered JSON file, `actions.json`, holding both the
registry and the match rules (they are versioned and consumed together, so one file avoids a skew
between two files). JSON, not TOML, because every reader already parses JSON (Go `encoding/json`
in the aggregator, `jq` in lat-menubar, the CETA data is `rules.json`) and the nix side renders it
with `builtins.toJSON`/`pkgs.writeText`.

```json
{
  "schema_version": 1,
  "actions": [
    {
      "id": "disk-reclaim-dry-run",
      "label": "Reclaim disk (dry run)",
      "argv": ["..."],
      "agent": "dry_run_only"
    }
  ],
  "rules": [
    {
      "source": "alertmanager",
      "type": "alert",
      "match_key": "host-disk-*",
      "min_severity": "warning",
      "action_ids": ["disk-reclaim-dry-run"]
    }
  ]
}
```

`actions` entries carry the section 4.1 fields; `rules` entries carry the section 4.2 match tuple
and the action ids they offer.

**Writer.** A home-manager module in this repo exposes `programs.pg-attention-actions` with
`enable`, `actions` (attrset id to the 4.1 fields) and `rules` (list). It writes
`xdg.configFile."pg-attention-actions/actions.json".source`. Build-time assertions from section 4.1
(unique ids, `requires_interactive` implies `human_only`) and the section 5 consistency check live
beside it; a rule naming an id absent from `actions` MUST fail the build. Because `actions` is an
attribute set and `rules` a list, any home-manager module MAY contribute entries through the
module system's merge, so a tool's own module can ship its actions and rules beside the tool (the
disk reclaimer module its reclaim actions, a login helper's module its login action); two modules
giving the same id different values fail evaluation.

**Location.** The XDG config path `$XDG_CONFIG_HOME/pg-attention-actions/actions.json` (default
`~/.config/...`), a store symlink managed by home-manager. Why not a store path exported through
an env var: SwiftBar plugins and launchd jobs do not inherit the interactive shell environment,
so an env var is not reliably present for the menubar helper, whereas the XDG path resolves
identically for every reader with no environment setup. Readers MAY honour an override variable,
`PG_ATTENTION_ACTIONS_FILE`, for tests only.

**Precedent.** The same mechanism already delivers the sibling configs of this workspace:
`xdg.configFile."pg-disk-reclaimer/registry.json"` (a nix-rendered JSON registry read by a Go
tool; see `flake.nix` around the `registryFile` definitions and
`tests/tmp-root-registry.nix`), `xdg.configFile."pg-desk/config.yaml"`
(`darwin/modules/pg-desk-serve/default.nix`), and CETA's
`$XDG_CONFIG_HOME/claude-extended-tool-approver/rules.json`
(`packages/claude-extended-tool-approver/README.md`, "Consumer configuration").

**Readers and discovery.** Every reader resolves `PG_ATTENTION_ACTIONS_FILE` if set, else
`${XDG_CONFIG_HOME:-$HOME/.config}/pg-attention-actions/actions.json`.

| Reader                                                                                           | Use                                                                                     |
| ------------------------------------------------------------------------------------------------ | --------------------------------------------------------------------------------------- |
| Attention aggregator (pg-connector)                                                              | Resolves `match_key` and `action_ids` into wire offers; reads rules and registry        |
| lat-menubar helper (the private work-deployment repo, `modules/local-alert-triage/lat-menubar/`) | Resolves an action id to argv at press time; reads the registry only                    |
| Agents                                                                                           | Resolve an id the same way, then still submit the argv through CETA (section 5)         |
| CETA consistency check (`packages/claude-extended-tool-approver`; build or test time)            | Reads the rendered file from the nix store (the module's `.source`), never from `$HOME` |

The helper and agents SHOULD use a shared library (section 7) so there is one loader.

**Version field and degradation.** `schema_version` is an integer, bumped only for a breaking
change; additive fields do not bump it. It is independent of the attention wire version. Each
reader's behaviour, extending section 8:

| Condition                                     | Aggregator                                        | Consumer (helper, agent)                              | CETA check                     |
| --------------------------------------------- | ------------------------------------------------- | ----------------------------------------------------- | ------------------------------ |
| `schema_version` higher than the reader knows | Treat as missing: attach no offers, log once      | Treat as missing: render and run no actions, log once | Fail the check (stale tooling) |
| `schema_version` lower than known, but known  | Read it                                           | Read it                                               | Read it                        |
| File missing or unreadable                    | No offers, log once, items flow unchanged         | No actions, items render as today                     | Fail if the module is enabled  |
| File malformed JSON                           | As missing                                        | As missing                                            | Fail                           |
| Rule names an id not in `actions` (mismatch)  | Drop that id with a diagnostic; keep other offers | n/a (the wire carries only resolved ids)              | Cannot occur (build assertion) |
| Wire offer id not in the consumer's registry  | n/a                                               | Drop that offer, never run (section 8)                | n/a                            |

The last row covers aggregator and consumer registries that differ (for example the consumer
machine applied an older registry): the id is dropped, so a stale copy loses actions and never
runs a wrong one.

**Change propagation.** Both the aggregator and each consumer re-read the file on each invocation:
the aggregator per `attention list` call and the helper per menu refresh or press. The file is
small and read-only, so there is no cache to invalidate and no daemon restart; a long-lived
consumer process (a future central run verb) MUST re-read on file mtime change. A registry change
reaches a machine only after `pn workspace apply` (home-manager switch) rewrites the symlink; the
operator, not an agent, runs it. Between apply on machine A and apply on machine B the
degradation table above applies.

## 5. The agent flag, CETA and role grants

The flag has three states:

| State          | Meaning for an agent                                                                              |
| -------------- | ------------------------------------------------------------------------------------------------- |
| `ok`           | The argv MAY be run by an agent as-is                                                             |
| `dry_run_only` | An agent MAY run only the dry-run form; the registry entry's argv MUST itself be the dry-run form |
| `human_only`   | An agent MUST NOT run it; it MUST ask the operator                                                |

The flag is **advisory metadata**. Enforcement stays where it is today: CETA (the approver, whose
policy is per-machine `rules.json` data, `docs/ARCHITECTURE.md`) and the role tool grants. The
flag MUST NOT be the thing that allows a command.

Keeping them consistent (Dependency Injection of one source of truth, plus a conformance check):

1. The registry and the CETA data are both rendered from nix. A **consistency check** (a nix
   evaluation-time assertion where the data allows it, and otherwise a unit test over rendered
   JSON) MUST evaluate each action's argv against what CETA and the role grants decide:
   - `ok`: the argv MUST be allowed (auto-approved) for the agent roles that may see it.
   - `dry_run_only`: the dry-run argv MUST be allowed, and the matching apply action MUST NOT be.
   - `human_only`: the argv MUST NOT be auto-approved for any agent role (it MUST resolve to
     ask or reject).
2. A divergence (an `ok` argv that CETA denies, or a `human_only` argv that CETA approves) MUST
   fail the check. The remedy is to change the flag or the CETA data, never to weaken the check.
3. At runtime an agent consumer MUST treat the flag as a hint and still submit the command through
   the normal CETA path; CETA's verdict wins over the flag in both directions.

```mermaid
flowchart LR
    REG[registry entry: argv + flag] --> CHK{consistency check}
    CETA[rendered CETA rules.json + role grants] --> CHK
    CHK -->|ok and denied, or human_only and approved| FAIL[build/test fails]
    CHK -->|consistent| PASS[pass]
```

## 6. Reconciliation with the stateless wire principle

The schema forbids state, not information. An offer is a descriptive statement ("this item has
these remedies"); it records no acknowledgement, no run result, and nothing changes the item's
identity or severity. The reconciliation rules:

- The wire `actions` offer carries only `id`, `label`, `agent`, `confirm`, `destructive`,
  `requires_interactive`. It carries **no argv** by default.
- Running an action MUST NOT change attention state. The item clears only when its producer stops
  reporting it. (Confirmed by the operator on 2026-12-18; question 2 in section 13.)
- The field is an additive bump (v3 to v4), following the existing one-bump-per-field convention.
  A v3 consumer ignores it; a v4 consumer tolerates its absence. `match_key` and `action_ids` are
  producer-side optional fields in the same bump; the aggregated output drops `action_ids` after
  resolution and keeps only the resolved `actions`.
- The Go change goes in `pkg/schema/attention.go` (struct and version comment), `versions.go`
  (the `CurrentSchemaVersions` entry follows the constant) and `attention_test.go`.

Fallback, if the operator rejects any actions field on the wire: Option D, a separate
`pg-connector actions list` capability keyed by item id, which leaves `AttentionItem` untouched.

## 7. Execution and audit

Two models:

| Model              | Description                                                                    | Pros                                                 | Cons                                              |
| ------------------ | ------------------------------------------------------------------------------ | ---------------------------------------------------- | ------------------------------------------------- |
| Consumer-side exec | The consumer resolves the id against its local registry copy and runs the argv | Smallest change; lat-menubar and agents run directly | No central audit; each consumer needs a validator |
| Central run verb   | A `pg-desk action run <id> [--param k=v]` verb validates and executes          | One validator, one audit record                      | More code; a new always-needed daemon path        |

Recommendation: **consumer-side exec for v1**, because the first actions are a menubar press and
an agent-run dry run, with the central verb deferred. The consumer MUST resolve by id (never take
argv from the wire), MUST validate params, MUST apply `timeout_seconds`, MUST honour `confirm`,
and SHOULD log one JSON line per run (action id, param ids, timestamp, exit status, who invoked)
to the consumer's own state directory as the interim audit trail. A shared consumer library SHOULD
hold the validator and the log writer so the central verb can adopt them later (Template Method
over the same steps).

## 8. Consumer degradation (absent, empty, malformed)

Consumers MUST degrade to today's behaviour:

- Field absent or `null`, or empty list: render the item exactly as today.
- Field not a list, or an entry not an object: ignore the whole field and render as today; log one
  diagnostic.
- An entry with a missing or empty `id`, an unknown `agent` value, or a non-boolean flag:
  drop that entry only.
- An action id not found in the consumer's registry: drop that entry (never run, never guess).
- Unknown extra fields: ignore (forward compatibility).
- Failure to load the registry at all: render with no actions.

The aggregator applies the same rules to producer-supplied `action_ids` and `match_key`: unknown
ids are dropped with a diagnostic, and a malformed value never fails the whole attention list.

## 9. Menubar rendering (lat-menubar)

Constraints: the SwiftBar plugin conventions of its repo apply (wide and narrow title, primary
state only in the title). Actions MUST NOT appear in the menu-bar title; they are dropdown rows.

- Under each item row, a submenu "Actions" lists offers in registry order.
- `human_only` and `requires_interactive` actions run in a terminal the plugin opens
  (`terminal=true`), so confirmations and logins have a TTY. `ok` and `dry_run_only` MAY run
  with `terminal=false` and show the output in a notification.
- `destructive` actions are rendered with a warning prefix and are never the first row.
- A `confirm` action asks first; the plugin passes the action id, never argv, to its helper
  script, which resolves the id (section 7).
- With no offers the row is unchanged from today.

## 10. Low-disk and login examples

Both examples use alerts that already exist, so neither needs a new attention producer. (The first
draft proposed a new low-disk source; the host disk alert rules make it unnecessary.)

| Example  | Producer                                                                                                                                                                           | Exercises             | Notes                                         |
| -------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | --------------------- | --------------------------------------------- |
| Login    | The existing expired-auth alert, through the Alertmanager backend, matched by its rule uid, offering a login action                                                                | `human_only` only     | The producer and the alert already exist      |
| Low disk | The existing host disk alert rules `host-disk-low` (critical) and `host-disk-early-warning` (warning), through the Alertmanager backend, matched by `match_key` glob `host-disk-*` | All three flag states | The thresholds are the rules' own; no new one |

Order, decided 2026-12-18: ship the **login example first** (it proves the match key, the registry
and the rendering, and a consumer already waits on it), then the **low-disk example**, the
operator's stated motivating case and the only one exercising all three flag states.

The low-disk match MUST cover both host disk rules. `host-disk-early-warning` is inhibited while
`host-disk-low` fires, and the attention list drops suppressed alerts, so exactly one of the two is
visible at a time and the reclaim offers MUST attach to whichever it is. The free-space thresholds
stay where they are, in the host disk rules' configuration; this design adds none.

## 11. Test plan

Deterministic parts MUST be covered by automated tests that stay in the repo, run against the real
code (no mock of the tool whose semantics matter), in the unit gate:

- **Schema round trip and version bump**: encode and decode v4 items with and without `actions`;
  a v3 decoder ignores `actions`; `AttentionSchemaVersion` and `CurrentSchemaVersions` agree.
- **Match rules**: golden cases for key glob, severity floor, union and ordering, no-match.
- **Malformed input degradation**: every case in section 8 as a table test.
- **Argv validation**: valid ids, regex rejects (spaces, `;`, `$(`, newline, leading dash,
  empty), whole-element substitution only, no word splitting, argv-form exec confirmed by a test
  that a value containing shell metacharacters reaches the child as one literal argument.
- **Registry build-time checks**: duplicate ids, `requires_interactive` with a non-human flag.
- **CETA and role-grant consistency**: the check in section 5 over the rendered registry and
  rendered CETA data (`ok` argv allowed, `dry_run_only` dry-run allowed and apply not, `human_only`
  never auto-approved for agents).
- **Aggregator**: producer `action_ids` plus rules produce the expected offers; unknown ids are
  dropped; `action_ids` never appear in aggregated output.

Slow, end-to-end or cross-process checks (menubar press against a real SwiftBar, a real
low-disk condition) are not unit tests and MUST NOT run in the unit gate; they belong behind an
opt-in switch if wanted.

## 12. Rollout order

```mermaid
flowchart LR
    S[schema v4 + offer type + tests] --> R[registry nix option + build checks]
    R --> C[CETA consistency check]
    R --> AG[aggregator: match + decorate]
    S --> AG
    AG --> GF[alertmanager backend fills match_key]
    AG --> MB[lat-menubar rendering + helper]
    GF --> EX1[login example]
    MB --> EX1
    EX1 --> EX2[low-disk example: reclaim actions on the host disk rules]
```

No production code lands with this document. The decomposition into implementation work waits for
operator approval of this document.

## 13. Open questions for the operator

Questions 2 to 8 were decided by the operator on 2026-12-18, verbatim: "the rest of the
recommendations look good", accepting each recommendation below. Question 1 is still open.

1. **Design (OPEN).** Approve B plus passthrough (recommended), or choose A, or the
   separate-capability option D, if even descriptive offers on the attention wire are unwanted. C
   stays rejected. The operator asked on 2026-12-18 whether actions can be part of the attention
   response and whether other systems can specify actions. What B plus passthrough supports:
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
