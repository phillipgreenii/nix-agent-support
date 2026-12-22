# Capability-review lens: design (draft 3, approved with changes)

Status: DRAFT 3, 2026-12-22. The operator (Phillip, 2026-12-22) answered "b": approve with
changes, the changes being the 2026-12-19 pre-read findings, applied here by an agent. Draft 2,
2026-12-18, was written by an agent for the operator to approve, change or shelve.
Draft 2 applies an independent read-only review of draft 1 (section 12). Nothing here is
implemented. It amends `design.md` (the parent design) and follows its conventions: RFC 2119
language, mermaid diagrams, design-pattern names, and a synthetic-only example.

Every design choice below is marked **AGENT DECISION (reversible)**: an agent chose it because
the operator's ruling left it open, and the operator MAY overturn it. The operator's own ruling
(2026-11-05, verbatim: "wanted, not needed now") started the lens only after the phase 1 docket
shipped, and it did on 2026-11-21. Out of scope: implementation, and decomposition into packets.

## 1. Intent

Compare what Claude Code now provides against the custom code kept in this workspace, and turn
each credible overlap into a decision to RETIRE or REPLACE that custom code. The lens replaces the
cut capability provider of the earlier drafts: there is no separate provider for it (section 9).
It reuses the parent design wherever it can (run lifecycle, ledger, review item, renderer,
scheduling, metrics) and adds the pieces listed in section 2.

```mermaid
flowchart LR
  subgraph Prov["ONE evidence provider: pg-review-provider-capability-review (parent contract 1)"]
    R1["reader 1: what Claude Code provides"]
    R2["reader 2: what this workspace maintains"]
    PAIR["pairing step: scores pairs,<br/>drops the weak ones"]
  end
  R1 --> PAIR
  R2 --> PAIR
  PAIR --> ROWS["evidence rows: capability, custom, pair, pair-summary"]
  ROWS --> RUN["pg-review job run capability-review<br/>(normal path: staging, analyst, validator)"]
  RUN --> AN["analyst judges each pair"]
  AN --> FILE["pg-review agent file"]
  FILE --> LED[("ledger: one topic per<br/>custom-code subject and kind")]
  LED --> ITEM["review item: retire or replace?"]
  ITEM -->|"Adopted"| WB["one work bead in the workspace tracker,<br/>repo label of the repo that holds the code"]
```

## 2. What is new, and what is reused

Reused unchanged: the run lifecycle and lock, staging, the analyst backends, the ledger and its
topic identity, the review item sections (parent 5.5), the renderer, scheduling through the router,
and the metrics. Providers follow the Adapter pattern already used by `ccaudit`, `hook-decisions`
and `config-inventory`. The scoring of section 6 is a Specification pattern: deterministic
predicates computed by the provider, with the analyst limited to the judgment a script cannot make.

This is NOT a configuration-only change. **AGENT DECISION (reversible):** the implementing packets
MUST include this change list, found by reading the code on 2026-12-18:

1. `internal/builtin/builtin.go`: a new `Lens` and a new `Provider` literal (the built-ins are Go
   literals merged by `internal/config`), an `ArgsStyle` for the new provider (`DefaultArgsStyle`
   returns the inventory style only for the name `config-inventory`, so the new provider either
   sets `ArgsStyle` or that function changes), and a new `capability` family value.
2. One new binary under `cmd/` (`pg-review-provider-capability-review`) with its Nix packaging and
   `subPackages`, plus golden tests (parent 5.2 style).
3. `internal/config`: the scope table (`rawScope`: `name`, `prefixes`, `layers`) gains
   `custom_code_roots`, which the loader would otherwise ignore silently; `doctor --config-only`
   gains the check "a scope used by a lens whose provider needs `custom_code_roots` has them".
4. `internal/validate`: a new per-lens input (for example `RequiredEvidenceTypes`) and a new rule
   constant beside the existing ones, so a finding that cites no evidence row of a required type is
   rejected (section 5).
5. Embedded assets: `prompts/capability-review.md` and entries in the vocabulary file for the
   capability nouns (section 5), with a golden test that a changelog-citing item passes the
   glossary and raw-text validators.
6. One Appendix E amendment: the evidence row `type` values `capability`, `custom`, `pair` and
   `pair-summary` (section 3 and 6).
7. **A new args style (G5a).** `runner/evidence.go` passes only the cwd-prefix flags or the
   inventory flags, and `config/validate.go` rejects any other style. The provider needs the
   inventory flags plus `--scope-root`, so the packet adds a third style (for example
   `capability`) to `builtin.ArgsStyle*`, to the argument builder in `runner/evidence.go`, to the
   accepted values in `config/validate.go` and to the broker's style check (`internal/broker`).
8. **A scopes option in Nix (G5b).** `home/programs/pg-review/default.nix` declares scope options
   `prefixes` and `layers` only; the packet adds `custom_code_roots` to that option set and
   renders it into the `[[scope]]` entry, because the deployment sets its scopes through Nix.
9. **A per-lens reconsider-when default (G3).** Only the operator sets `reconsider-when`
   (`human rule --reconsider-when`) and a finding has no such field, so the lens prompt cannot
   enforce it. The packet adds a per-lens default `reconsider-when` (the `version-changed`
   clause, section 5) applied by the ledger or the ruling path when a Rejected or Deferred ruling
   on a topic of this lens gives none.
10. **Tracker repo prefixes in Nix (G9).** The filed bead's repo label comes from
    `[[tracker.repo]]` entries (`docs/config.md`, `docs/outbox.md`), and the Nix module renders no
    tracker table. The packet adds a `tracker.repos` option (prefix to label) to
    `home/programs/pg-review/default.nix`, rendered as `[[tracker.repo]]`, with one entry per
    scan root of section 4 whose label is the repo's bead label (a deployment value, not
    committed here); an unmatched target falls back to `default_label`.

## 3. The evidence provider: what Claude Code provides (point 1)

**AGENT DECISION (reversible):** ONE built-in provider, `capability-review`, whose command is this
package's own binary `pg-review-provider-capability-review`. The parent contract lets a provider
read nothing from another provider, and scoring a pair needs both sides, so both sides and the
pairing live in one provider with two readers (this section and section 4) and one pairing step
(section 6). Its canned queries for the lens are `capabilities`, `custom-code` and `pairs`.

Reader 1 (what Claude Code provides) reads three sources, in this order of authority:

| #   | Source                              | What it yields                                                                                                                                                              | Status                                                                                                                                                                                                                                                               |
| --- | ----------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 1   | The Claude Code changelog           | one row per release note line: release version, release date, text, and the capability nouns in it (tool, slash command, hook event, settings key, skill or plugin feature) | The workspace records the page `https://github.com/anthropics/claude-code/blob/main/CHANGELOG.md` (`docs/investigations/2026-10-13-claude-code-mods-spike.md`, line 238). That is an HTML page; this draft records no raw-file URL. Its content shape is UNVERIFIED. |
| 2   | Tool names observed in the recorder | the tool names sessions called in the window (`pg-ccaudit` `error-rate-by-tool`), used only as a hint that a capability noun exists on this machine                         | exists; needs the scope filter (parent 2.2). It lists every tool, custom and MCP included, so it is a hint and never proof of a built-in (section 6).                                                                                                                |
| 3   | The installed Claude Code version   | the output of `claude --version`, run by the provider with a short timeout                                                                                                  | **AGENT DECISION (reversible):** the provider runs it; when it cannot be read the version is "unknown", the availability predicate is skipped and each finding says so.                                                                                              |

Rules for reader 1:

- **Fetching.** **AGENT DECISION (reversible):** the changelog is read from a local cached file
  under the XDG cache directory. A refresh is a bounded fetch of the changelog that writes the
  cache atomically; the fetch method (raw file versus the GitHub API through `gh`) is a packet
  choice recorded in Q1, because this draft records no raw-file URL and invents none. A failed
  refresh with a cache younger than `changelog_ttl_days` (default 14) is not an error (the run
  lists it in `unverified`); with no usable cache it is a provider failure (exit 23). The fetch
  sends no transcript or configuration content. A test supplies a file with `--changelog-file`.
- **Provider CLI, cache and timeout.** **AGENT DECISION (reversible):** the provider takes the
  shared flags of the parent's `inventory` args style (`--since`, `--until`, `--scope`, plus
  `--scope-root` once per `custom_code_roots` entry) and these own flags: `--changelog-file <path>`
  (read this file, no fetch, for tests), `--cache-dir <dir>` (default
  `$XDG_CACHE_HOME/pg-review/capability-review`, falling back to `~/.cache/pg-review/capability-review`;
  the changelog is cached as `changelog.md`, written atomically) and `--changelog-ttl-days <n>`.
  `changelog_ttl_days` (default 14) is a CLI flag with that default in the provider, NOT a
  `config.toml` key, so no loader change is needed. The provider's `timeout_seconds` (builtin
  provider literal) covers the whole run INCLUDING the network fetch: the fetch gets at most half of
  it, the rest is left for reading and pairing; the packet sets the value (the runner default is 300
  seconds, `defaultProviderTimeout` in `runner/evidence.go`, and the Q1 spike measures the fetch).
- **Row bound.** The reader emits only releases inside the window plus releases newer than the
  oldest custom-code row's first-seen date, capped at `capability_rows_max` (default 200), newest
  first, and prints the count it cut in the `pair-summary` row. This keeps a first long-window run
  inside the evidence caps.
- **Row shape.** type `capability`; subject key `cap:<release version>:<short label>:<hash of the
normalized line>` (label rule as for signatures, parent 5.2); `defined_in` `claude-code:<release>`;
  metrics `released_days_ago`, `in_window` (1 or 0), `observed_calls` (source 2, 0 when none) and
  `version` (the release as a number, below). `first_seen` AND `last_seen` are the capability's
  release date, NOT the scan date. **AGENT DECISION (reversible):** the ledger takes the NEWEST
  `last_seen` of the cited rows (`TargetSeenAt` in `internal/ledger/file.go`) and fires
  `target-changed` when that date is after the decision, so a scan-date `last_seen` would fire on
  every recurrence, while a release date fires only when a newer capability is cited.
- **Where changelog text, nouns and name/description go.** **AGENT DECISION (reversible):** NO
  schema change. `evidence-row.schema.json` allows no extra fields and only numeric metrics, but it
  has a `samples` array of strings, which the parent keeps in the untrusted block. A `capability`
  row carries the paraphrase-safe changelog line and its extracted capability nouns as `samples`
  (the line first, then one `noun:<word>` sample per noun); a `custom` row carries
  `name:<name>` and `description:<first paragraph>` as `samples`. The pairing step reads them from
  its own in-memory rows, so nothing the analyst sees leaves the untrusted block (section 8).
- **Version encoding.** **AGENT DECISION (reversible):** the version is encoded as
  `major * 1000000 + minor * 1000 + patch`, so `2.1.45` is `2001045`. A release whose version does
  not parse as three integers is dropped with a count in `pair-summary`. The ledger stores
  `version` as a number and compares it for inequality (`internal/ledger/file.go`), so it needs a
  number. **Known limit (not fixed):** the encoding collides once a patch number reaches 1000. At
  the rate observed on 2026-12-19 (2.1.296 on 2026-10-13 to 2.1.346: 50 patches in 67 days, about
  0.75 a day), (1000 - 346) / 0.75 is about 870 days, assuming a constant rate.
- Row ids follow the parent's fixed sort rule (kind, then subject key). The reader reads no
  session text; nothing from a transcript appears in a capability row (parent 5.8).

## 4. The evidence provider: the custom-code inventory (point 2)

Reader 2 is separate from `config-inventory`. That provider answers "is this configuration healthy
in this scope" for the layers that load there; reader 2 answers "what custom code does this
workspace maintain that could duplicate a Claude Code feature", including code that never loads in
a session. It SHOULD reuse the existing provider's subject-key and `defined_in` rules
(`skill:<layer>:<name>`, symlink resolution, relative paths) so one skill is one subject in both
lenses.

Scanned areas, a closed list of four row types, all under the scope's `custom_code_roots`:

| Area     | `custom` row `subject` form | What is read                                                                                                      | Mechanical facts                                                |
| -------- | --------------------------- | ----------------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------- |
| plugins  | `plugin:<name>`             | each marketplace plugin's manifest: name, description, and the counts of skills, commands, agents, hooks it ships | counts; age from git history (below)                            |
| skills   | `skill:<layer>:<name>`      | each `SKILL.md`: name and description frontmatter                                                                 | calls in the window (`skill-calls` query); age                  |
| hooks    | `hook:<event>:<name>`       | each hook registered in a settings file or plugin: event, matcher, command name                                   | decisions in the window (hook decision database)                |
| packages | `package:<name>`            | each package directory under a configured packages root: name and its README's first paragraph                    | has a caller in the loaded layers; lines of code (a count only) |

- **AGENT DECISION (reversible):** a row carries NAME and DESCRIPTION text only, never a skill,
  hook script or package body, to keep the evidence small and private code out of the analyst's
  context. A finding's `targets` names the files a change would touch.
- **Roots (Q4, answered by the operator's ruling of 2026-12-22).** **AGENT DECISION
  (reversible):** the first scan covers these roots, each under `/Volumes/gitrepos/phillipg`:
  - `nix-agent-support`: `claude-marketplace/` (plugins), `packages/`, and the settings hooks under
    `home/programs`;
  - `nix-repo-base`: `capability-model/` and `pn-workspace-rules/` (plugins, top-level
    directories) and `modules/` (Go tools); it has no `packages/` or `claude-marketplace/`;
  - the private work-deployment repository: its own `claude-marketplace/`, `modules/` (hooks in the
    claude-code settings) and `pkgs/`; the deployment's scope configuration names it, never this
    repository;
  - `nix-support-apps`: `packages/`;
  - skipped: `nix-overlay` (third-party packaging), `nix-personal`, `x`, and the skills, plugins
    and hooks of `hermes-home`, which belong to Hermes and not to Claude Code.

  The installed marketplaces are read-only store symlinks, so age is read from these source repos,
  never from the installed copies. The roots are the scope's `custom_code_roots` (absolute,
  private, never in the repository; the repository names above are the operator's own workspace
  layout and a deployment supplies them as configuration); without that key the provider exits 2
  and `doctor --config-only` reports it (section 2, change 3).

- **`defined_in` and `layer`.** **AGENT DECISION (reversible):** `defined_in` is the path relative
  to its repo root, prefixed by the repo directory name and a colon, of the thing's defining file:
  a `plugin` row uses its `.claude-plugin/plugin.json`, a `package` row its package directory's
  `README.md` (or the directory itself without one), a `hook` row the settings file or plugin
  `hooks.json` that registers it, and a `skill` row its `SKILL.md` (symlinks resolved). The `layer` in a
  skill's subject `skill:<layer>:<name>` is `plugin` for a skill shipped by a marketplace plugin
  (the same `skill:plugin:<name>` form so one skill is one subject in both lenses), and the
  existing user or project layer name for a skill found there. `topic_id` hashes `defined_in`, so
  a renamed file starts a new topic.
- **Age.** File modification time is unreliable (store symlinks have a fixed epoch time and a
  checkout resets times). **AGENT DECISION (reversible):** age is the date of the last commit that
  touched the subject's directory, read with `git log -1` in the owning repo; when the root is not a
  git repository the age is "unknown" and every age predicate is skipped.
- Row type `custom`; `first_seen` and `last_seen` are the first and last commit dates (or the scan
  date when unknown), never a modification time.

## 5. Finding kinds and mapping to review items (point 3)

**AGENT DECISION (reversible):** a closed list of kinds, set on the lens as in parent 5.13. Because
the lens needs a built-in provider, a built-in lens entry and a prompt, the entry below is the
shape the implementing packet adds to `internal/builtin`; a deployment MAY override it key by key
(parent 5.13.1):

```toml
[[lens]]
id          = "capability-review"
family      = "capability"        # a new family value; see "Category" below
profile     = "deep-review"
base_prompt = "prompts/base.md"
prompt      = "prompts/capability-review.md"
providers   = ["capability-review"]
max_findings = 5
kinds = ["superseded", "partly-covered", "workaround-obsolete"]
```

| Kind                  | Meaning                                                                                                 | Typical options in the review item                          |
| --------------------- | ------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------- |
| `superseded`          | a built-in capability does what the custom code does, and the custom code adds nothing a user relies on | retire the custom code; keep it; keep it and record why     |
| `partly-covered`      | a built-in capability covers part of what the custom code does                                          | replace the covered part and keep the rest; keep it; defer  |
| `workaround-obsolete` | the custom code works around a missing capability or defect that a changelog line says is now gone      | remove the workaround; keep it until a named release; defer |

Mapping onto the parent's entities, so no new ledger structure is needed:

- **Subject:** the CUSTOM row's subject key; `topic_id = hash(defined_in, subject_key, kind)`
  (parent 5.4) names one decision about one piece of custom code. A second capability overlapping
  the same subject is a second occurrence of the same topic.
- **Evidence and the validator.** A finding MUST cite the custom row, at least one `capability`
  row and the `pair` row. The validator input today carries only the lens's kinds and the evidence
  rows (`internal/validate/types.go`), so the packet adds a per-lens input of required evidence
  row types and one rule constant ("cites no evidence row of type X"). The rule keys off the row
  `type` field of Appendix E, not its `kind`.
- **Review item:** the 13 sections of parent 5.5 apply unchanged. Situation states the capability
  (release and date) and the custom code (area, age, calls); Options always include "do nothing";
  `confirm_by` says how the next review confirms the replacement works.
- **Category.** The parent's 5.5 names the categories workflow and health. **AGENT DECISION
  (reversible):** a third category value `capability`; the packet MUST check that `category` and
  `family` are free text in `internal/render` and the schema and amend 5.5 if they are not.
- **Where the bead goes.** The parent files an Adopted ruling's bead "in the workspace tracker with
  the repo label of the repo where the change lands" (parent 5.4). This lens does the same: the
  `targets` of the finding decide the repo label. No change to `target_tracker`.
- **Reconsideration.** The ledger tags a topic `version_sensitive` when a cited row carries a
  `version` metric (`internal/ledger/file.go`), and a `version-changed` trigger exists, but for a
  Rejected topic the DEFAULT is the doubled-rate rule only, and capability findings have no rate.
  **AGENT DECISION (reversible):** because only the operator sets `reconsider-when` and a finding
  has no such field, the lens has a per-lens default (change list, point 9): every Rejected and
  Deferred ruling on a capability topic that gives no `reconsider-when` receives the
  `version-changed` clause, and the packet MUST add a test for that default. When a finding cites
  several capability rows, the ledger keeps the version of the LAST cited row in evidence order, so
  the prompt MUST cite the newest capability row LAST (the loop in `observe` overwrites the version
  on each cited row; the `last_seen` rule above takes the maximum regardless of order).
- **Vocabulary and glossary.** Capability nouns (tool, hook event and settings names) MUST be in
  the vocabulary file so the glossary validator demands an entry; a finding MUST paraphrase a
  changelog line and MUST NOT copy a command, URL or code span from it, which the raw-text rule
  would reject (parent 5.5, `rawAndCopies`).

## 6. Scoring and threshold rules (point 4)

**AGENT DECISION (reversible):** the provider's pairing step computes, from rows both readers
produced, a score for each candidate pair and emits a `pair` row for each pair that clears the
gate. Row type `pair`; subject key `pair:<custom subject key>:<capability subject key>`;
`defined_in` the custom row's; metrics `score`, and one 0 or 1 metric per predicate (`p_noun`,
`p_new`, `p_calls0`, `p_seen`, `p_unavailable`) so the analyst cites exactly why a pair scored.
One `pair-summary` row per run (subject key `pairs:summary`) carries `pairs_scored`, `pairs_dropped`,
`highest_dropped_score` and the counts cut by the row bound; it is never a finding subject, and it
is how the dropped-pair figures reach the run record (they are evidence like any row, so no
contract change beyond the new `type` values).

| Points | Predicate (`p_...`)                                                                                                                                                                                                                                                                                           |
| ------ | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| +3     | `p_noun`: the custom row's name or description (its `samples`, section 3) contains a capability noun from the capability row, as a whole word after lower-casing and stripping punctuation, and the noun is NOT on a maintained stop-word list of generic words (for example "plan", "hook", "skill", "tool") |
| +2     | `p_new`: the capability row is `in_window`, or the release date is later than the custom row's first-seen date from git (skipped when the age is unknown)                                                                                                                                                     |
| +1     | `p_seen`: source 2 saw a tool of that name called in the scope. A hint only: it adds one point and never decides a kind                                                                                                                                                                                       |
| +1     | `p_calls0`: the custom code had no calls or decisions in the window                                                                                                                                                                                                                                           |
| -3     | `p_unavailable`: the release is newer than the installed version (skipped when it is unknown)                                                                                                                                                                                                                 |

**The noun rule (G7).** **AGENT DECISION (reversible), provisional until the Q1 spike:** a
capability noun is extracted from a changelog line as (a) every span the line marks as code (a
backtick span), taken as one noun after lower-casing and stripping punctuation, and (b) every
word of a leading capitalized phrase naming a tool, hook event or settings key when the line has
no code span. Each noun is stored as a `noun:<word>` sample of the capability row. The rule
depends on the real line format, which no code in this workspace has read, so the Q1 spike MUST
confirm or replace it before the pairing packet is cut, and the golden test pins the final rule.

The maximum is 7. Gates, in order:

1. **Score gate.** A pair scoring under 4 is dropped (counted in `pair-summary`). The rest are
   ranked by score then subject key, and at most `candidate_max` (default 20) are emitted.
2. **Grounding gate.** Every pair has a changelog `capability` row by construction (source 2 gives
   no rows of its own), so a `superseded` or `workaround-obsolete` finding is always grounded in a
   changelog line. A pair whose noun is not a tool name (a slash command, hook event or settings
   key) cannot gain `p_seen`; that is intended, and such a pair reaches 6 at most.
3. **Confirmation gate.** The analyst MUST state, in `situation` and `problem`, what the custom
   code does that the capability does not, or that nothing is left. Outcome table, covering every
   case:

   | Score     | Remainder the analyst found                                                          | Outcome                                                   |
   | --------- | ------------------------------------------------------------------------------------ | --------------------------------------------------------- |
   | 4 or more | non-empty                                                                            | `partly-covered`                                          |
   | 5 or more | empty                                                                                | `superseded`                                              |
   | 4         | empty                                                                                | not filed; listed in `unverified` (weak lexical evidence) |
   | any       | the changelog line names a removed defect or former gap the custom code works around | `workaround-obsolete`                                     |
   | any       | the analyst cannot confirm                                                           | not filed; listed in `unverified`                         |

The thresholds (4, 5, `candidate_max` 20, `capability_rows_max` 200) and the stop-word list are
constants in the provider and prompt, not configuration, like the parent's workflow recurrence
rule (5.13). They are a first guess with no data behind them (Q3). The first live run per scope
MUST be read by the operator against `highest_dropped_score` in the `pair-summary` row, and the
numbers adjusted by amending this section. A finding is never produced for an area the provider
could not read (it goes in `unverified`). The lens inherits the parent's caps: at most 5 findings
per run and 12 pending items in total (parent A1), shared with the other lenses.

## 7. Schedule and scanned areas (point 5)

**AGENT DECISION (reversible):** a weekly run, window 7 days, scope `workspace` only at first,
declared like any other schedule (parent 5.10 and 5.13). The router stanza:

```toml
[[query]]
name    = "capability-review-workspace-weekly"
type    = "timer"
emits   = ["review.run"]
trigger = { kind = "calendar", at = "05:00", days = ["sat"], on_missed = "next-slot" }
metadata = { schedule_id = "capability-review-workspace-weekly", lens = "capability-review", scope = "workspace", window = "7d" }
```

and the matching Nix schedule entry (parent 5.13 option shape):

```nix
schedules.capability-review-workspace-weekly = {
  lens = "capability-review"; scope = "workspace"; schedule = "weekly";
  days = [ "sat" ]; at = "05:00"; window = "7d"; onMissed = "next-slot";
};
```

- Why weekly: Claude Code releases are frequent but a decision is cheap to postpone, the pending
  cap is shared with the other lenses, and the `in_window` point needs only a window that covers
  the interval between runs. A release is `in_window` for one scheduled run when runs are on time;
  a delayed or caught-up run uses its own window (parent 5.10), and the second predicate of
  `p_new` (release newer than the custom code) keeps such a pair visible.
- Why Saturday 05:00: the parent's examples use daily 02:00 and weekly Sunday 03:30; the router
  runs one analysis at a time in first-in first-out order, so a clash waits and does not fail.
- Why `workspace` only: the monorepo scope's custom code belongs to another deployment and
  tracker. A second schedule entry is a configuration change that needs its own `custom_code_roots`.
- Scanned areas: the four of section 4 under `custom_code_roots`. Source 2 of section 3 is
  filtered by scope; the changelog is scope-independent.
- A manual run is `pg-review job run capability-review --scope workspace --duration 7d`. A first
  run over a longer window (for example `--duration 90d`) MAY seed the ledger, subject to the cap.
- Metrics, alerts and the "lens not running" rule (parent 5.12) apply with `lens` set to
  `capability-review`; the lens adds no metric of its own.

## 8. Safety, privacy and risks

- Privacy: capability rows hold public changelog text; custom rows hold names and descriptions
  only. Neither holds transcript text. Workspace roots stay in the private configuration (parent
  R7).
- Prompt injection: changelog text is untrusted input (parent R6) and MUST go in the untrusted
  block of the staging directory; the analyst keeps its read-only tool list.
- Wrong-match risk: a lexical match can pair unrelated things. Mitigations: the stop-word list,
  the confirmation gate, the `unverified` list, the findings cap. The operator's ruling is the final
  check, and the job applies nothing.
- The changelog's shape can change without notice. Golden tests pin the shape the reader parses,
  and a non-empty file that parses to zero rows is a provider failure (exit 23), never an empty
  success.

## 9. How the three acceptance lines are met (point 6)

| Acceptance line                                                                                                               | How the design meets it                                                                                                                                                                    | How it is confirmed                                                                                                                                                                  |
| ----------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| 1. A lens exists that compares what Claude Code provides with custom code and files decisions to retire or replace it.        | The `capability-review` lens, its provider (sections 3, 4, 6) and the kinds of section 5; an Adopted ruling files one work bead.                                                           | `doctor --config-only` resolves the built-in lens and provider; a replay run files at least one `superseded` item from fixtures.                                                     |
| 2. It runs through the normal pg-review path (configured lens and scope, live run) and its output is valid, renderable items. | The run path is unchanged; the additions are exactly the change list of section 2 (a built-in lens and provider, one scope key, one validator rule, assets).                               | The replay harness (`internal/replay`) passes before the lens gets a schedule; one live run per lens and scope (parent C14) produces items that pass the validators and render.      |
| 3. It replaces the cut harness-capabilities provider; no separate provider remains.                                           | The lens is the replacement; `capability-review` is the lens's own provider, not a second provider of the cut kind. The mention is removed as specified below, by the implementing change. | The search below finds only the expected hits; `doctor` enumerates `builtin.Providers()` (checked by `doctor_test.go`, which runs each binary's `--help`) and lists no cut provider. |

**Removing the harness-capabilities mention (done by the implementing change, not by this
draft).** Found by searching `design.md` for `harness` on 2026-12-18; the live-text hits are:

1. About line 129, section 2 ("Deferred:" paragraph): rewrite the sentence "it replaces the cut
   `harness-capabilities` provider" to say the capability review is specified in
   `capability-lens.md`. Keep the operator ruling's verbatim words and date. This draft already
   added a pointer sentence after it and changed nothing else there.
2. About lines 54 and 55, the draft-12 CUT bullet (`harness-capabilities` provider and its
   `harness-drift` kind). The reading note keeps history as written. **AGENT DECISION
   (reversible):** reword it rather than delete it, so the record of the operator's cut stays and
   the name does not (for example "CUT: the evidence provider for harness capabilities, replaced by
   the capability-review lens").
3. About line 39 (draft 14 REMOVED line: "the harness capability provider (2.1, 5.2)"): reword to
   "the cut capability provider (replaced by the capability-review lens)".
4. About line 44 (draft 13: "the cut `harness` and `ask` leftovers"): reword the `harness` part
   the same way. (Draft 1 wrongly attributed the provider phrase to this line.)
5. Intentionally kept: about line 670 ("model or harness version change", the generic version
   trigger), the "replay harness" uses (about lines 832, 869, 1428 and `docs/live-runs.md`), and
   the "tool-call log" mention at about line 812. The provider table in 5.2 has no harness row.
6. This document (`capability-lens.md`) names the cut provider in section 1 only as "the cut
   capability provider", and in this list. Once the change lands, the confirming search is
   `rg -n 'harness-capabilities|harness-drift' packages/pg-review` (run at the repo root; the Go
   `internal` and `cmd` directories sit inside `packages/pg-review`) with the expected
   result "only `capability-lens.md` section 9, where it is quoted as the name being removed";
   alternatively the implementing packet rewords this section too, and the expected result is no
   hits.
7. Any `harness-capabilities` or `harness-drift` string in code, configuration, the validator
   vocabulary or a prompt MUST be removed; the packet SHOULD first run the case-insensitive search
   and record the hits. This draft found none in `internal` or `cmd`.

## 10. Example (synthetic)

A custom skill `skill:user:quillsort-helper` wraps a sorting command. A changelog row
`cap:9.9.9:quillsort now a built-in tool:3fa2c1` says release 9.9.9, released three days before the
window end, adds a built-in `Quillsort` tool. The pair scores `p_noun` +3 (the skill's description
names the noun `quillsort`, which is not on the stop-word list), `p_new` +2 (in window), `p_seen` +1
(a tool of that name was called in the scope), `p_calls0` +1 (the skill had 0 calls): 7 in total.
The analyst finds nothing left to the skill, so the finding kind is `superseded`, titled "Should the
quillsort-helper skill be retired now that Claude Code has a built-in quillsort tool?", with the
options "do nothing" and "retire the skill (one work bead, repo label of the repo that holds it)".

## 11. Open questions

- **Q1.** How does the reader fetch the changelog (raw file or the GitHub API through `gh`), and
  what is its real line format? This draft read neither; no raw-file URL is recorded in the
  workspace.
- **Q2.** Are the three kinds and four areas right? The operator's ruling named neither.
- **Q3.** Are the thresholds (4, 5, 20, 200) and the stop-word list right? A first guess; tuned from
  the first live run.
- **Q4 (answered, operator 2026-12-22).** The scan roots are listed in section 4.
- **Q5.** Is the public changelog the whole of "what Claude Code provides"? Release notes lag a
  feature's documentation, and some settings keys and skills may not appear in one. A documentation
  source MAY be added later. Documentation URLs under `https://code.claude.com/docs/` are recorded
  in `docs/adr/0071-claude-code-hook-router.md` and read by
  `home/programs/claude-settings/default.nix`; whether the changelog suffices is a judgment call
  for the first live run.

Q1 is the first packet; Q2 and Q3 stay open for the first live run.

## 11a. Packet order

**AGENT DECISION (reversible):** the decomposition MUST order the packets so the changelog-fetch
spike comes first, because it settles the fetch method, the cache and timeout figures, the line
format and the noun rule:

1. Q1 spike: fetch the changelog once, record its real line format, the fetch method and its
   duration, and confirm or replace the noun rule (section 6).
2. Config and plumbing: the new args style, the `custom_code_roots` scope key, the Nix scopes and
   tracker options, the Appendix E amendment (change list points 1, 3, 6, 7, 8, 10).
3. The provider binary: reader 1, reader 2, the pairing step, golden tests (points 2 and 5).
4. The validator rule, the per-lens reconsider-when default and the lens prompt (points 4 and 9).
5. The replay run and the schedule, then the mention removal of section 9.

## 12. Adversarial review of draft 1: findings and disposition

An independent read-only reviewer read draft 1 against the parent design and the code.

| #   | Finding                                                                                                                               | Disposition                                                                                                                  |
| --- | ------------------------------------------------------------------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------- |
| 1   | Pair scoring had no home: one provider cannot read another's rows, no pair row type, no channel for the dropped count                 | Fixed: one provider with two readers and a pairing step, `pair` and `pair-summary` rows (3, 6)                               |
| 2   | "Configuration only" was false; builtin literals, `DefaultArgsStyle`, `rawScope`, binaries and doctor needed changes                  | Fixed: explicit change list (2), "NOT configuration-only"                                                                    |
| 3   | The validator rule had no mechanism                                                                                                   | Fixed: per-lens required-evidence-type input and rule constant, keyed on row `type` (2, 5)                                   |
| 4   | Bead destination contradicted the parent                                                                                              | Fixed: parent wording, `targets` decide the repo label (1, 5)                                                                |
| 5   | Scoring inconsistent: gate 2 unreachable, mtime unreliable, observed names not proof, no outcome for score 5 or 6, compound predicate | Fixed: git-history age, `p_seen` is a one-point hint, stop-word list, split predicates, full outcome table (4, 6)            |
| 6   | The acceptance-3 search contradicted the draft; wrong claim that design.md hits were unrelated                                        | Fixed: exact search and expected hits, correct hit list (9)                                                                  |
| 7   | Wrong line attribution (44) and a fifth `harness` hit                                                                                 | Fixed (9)                                                                                                                    |
| 9   | Rejected default is the rate rule only; capability findings have no rate; version from last cited row                                 | Superseded in draft 3: a per-lens default adds `version-changed`; cite the newest row last (5)                               |
| 10  | `last_seen` of capability rows would fire `target-changed` on every release                                                           | Superseded in draft 3: `last_seen` is the release date (3)                                                                   |
| 11  | Changelog fetch method and row count unspecified                                                                                      | Partly fixed: row bound and cache rules decided; the fetch method stays Q1 because no raw URL is recorded                    |
| 12  | Glossary and raw-text validators vs. changelog nouns and quotes                                                                       | Fixed: vocabulary entries, paraphrase rule, golden test (2, 5)                                                               |
| 13  | Category and family mismatch with parent 5.5                                                                                          | Fixed: new category value, packet checks the renderer and amends 5.5 (5)                                                     |
| 14  | Scanned areas and version questions left open                                                                                         | Fixed: Q2 and Q3 of draft 1 decided (`claude --version`, numeric encoding); roots decided for this repo, other repos stay Q4 |
| 15  | `in_window` claim and missing Nix schedule shape                                                                                      | Fixed: claim qualified, Nix entry shown (7)                                                                                  |
| 16  | Doctor enumeration of providers                                                                                                       | Fixed: stated in the acceptance table (9)                                                                                    |
