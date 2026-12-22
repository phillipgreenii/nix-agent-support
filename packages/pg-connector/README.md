# pg-connector

`pg-connector` is the unified, pluggable connector umbrella for PR/issue/CI/SCM state: one
user-facing CLI, backed by a config-driven registry of small backend binaries, so no other tool
in this repo talks to GitHub/Jira/beads/git directly. It replaces the overlapping GitHub/Jira/beads
sync and correlation logic that the retired PR tool, `pg-router`, and `work-activity-tracker` each used to
reimplement independently.

> **Behavior:** what pg-connector guarantees about the wire protocol, the registry, the CLI's own
> exit codes, and the boundary between the umbrella and its backends lives in the
> [behavior docs](docs/behavior/README.md) — read that for the full, RFC 2119 contract. This file
> is a practical how-to-use-it reference. The architecture decision this package implements is
> recorded in
> [`docs/adr/0062-pg-connector-tier1-tier2-connector-architecture.md`](../../docs/adr/0062-pg-connector-tier1-tier2-connector-architecture.md).

## Architecture: one umbrella, N pluggable backends

pg-connector is a **Tier 1 umbrella**: it owns the four entity-type schemas (`pr`, `issue`, `ci`,
`scm`), the wire protocol, and the only user-facing CLI surface. It knows nothing about GitHub,
Jira, beads, or git — that knowledge lives entirely in a **Tier 2 backend**, one thin binary per
(capability, external system) pair, registered under a config-driven registry and reached only
through the wire protocol. In design-pattern terms: the umbrella is a **Facade** over N
interchangeable backends; each capability's own Go interface (`pr.Provider`, `issue.Provider`,
`ci.Provider`, `scm.Provider`) is a **Strategy** the registry selects among; each backend is a
process-boundary **Adapter** translating one external system into that capability's generic wire
contract.

```mermaid
flowchart LR
    OP["you (human or automation)"] -->|"pg-connector pr/issue/ci/scm/auth/config ..."| UMB
    subgraph UMB["pg-connector (Tier 1 umbrella)"]
      REG["registry: connector.&lt;type&gt; -> backend name(s) and command(s)"]
      DISP["dispatch + outcome reporting"]
      REG --> DISP
    end
    DISP -->|"one JSON request/response per call"| BE1["pg-connector-pr-github"]
    DISP -->|"..."| BE2["pg-connector-issue-beads"]
    DISP -->|"..."| BE3["pg-connector-ci-github-actions"]
    DISP -->|"..."| BE4["pg-connector-scm-git"]
    BE1 -.-> GH["GitHub"]
    BE2 -.-> BD["bd (beads)"]
    BE3 -.-> GHA["GitHub Actions"]
    BE4 -.-> GIT["local git"]
```

Adding a fifth backend, or a second backend for an existing capability (e.g. a Forgejo PR
backend), is a **registry-config change** — one more `connector.<type>` entry and one more
binary on `PATH` — never a change to pg-connector's own code.

## Registry (`connector.<type>`)

Backends are named in the same YAML config `pg-pr` already reads (resolution order:
`$PG_PR_CONFIG`, else `$XDG_CONFIG_HOME/pg-pr/config.yaml`, else `~/.config/pg-pr/config.yaml` —
the env var and directory name deliberately stay `pg-pr`, so one config file can serve both
binaries on a host running each):

```yaml
connector:
  pr: [pg-connector-pr-github] # list-valued
  issue: [pg-connector-issue-beads] # list-valued
  ci: [pg-connector-ci-github-actions] # list-valued
  scm: pg-connector-scm-git # single-valued (scm has no multi-backend future)
```

Every value is either a bare binary name on `PATH` or an instance `{name, command}`: `command` is
an argv list whose first word is a bare binary name and whose other words are arguments to it (for
example `{name: pg-connector-issue-beads-zr, command: [pg-connector-issue-beads, --beads-dir,
/path/to/tracker]}`). `name` labels the instance everywhere (`sources[]`, `--backend`,
`backends.<name>`), and a name used in several registrations carries the same command each time.
There is no `exec:`-prefix or other built-in/external distinction, since nothing is compiled into
the umbrella itself. The same shape works under `attention.sources`, `search.sources` and
`activity.sources`.

**Renaming a backend orphans its change ledger** (and cache): both are filed under the name, so a
renamed backend starts empty and its first `changes` run re-emits every live entry as `added`, a
burst of change events. Declare the old name on the new entry and the ledger is adopted on first
use:

```yaml
- name: pg-connector-issue-beads-zr
  command: [pg-connector-issue-beads, --beads-dir, /path/to/zr-tracker]
  previous_names: [pg-connector-issue-beads]
```

When the new name has no ledger yet, the ledger of the same type, query and instance discriminator
(the `PG_CONNECTOR_ISSUE_BEADS_DIR` tracker, for the beads backend) under the first previous name
that has one is copied under the ledger lock; an existing ledger is never overwritten and the old
file stays in place. Only ledgers are adopted, not the cache (it re-warms). The home-manager module
exposes the key as `previousNames` on an instance.

One binary registered twice, a plain-string list next to an instance list:

```yaml
connector:
  pr: [pg-connector-pr-github] # plain string: name = binary
  issue:
    - pg-connector-issue-jira
    - name: pg-connector-issue-beads-pg2 # instance: one beads tracker per process
      command: [pg-connector-issue-beads, --beads-dir, /path/to/pg2-tracker]
    - name: pg-connector-issue-beads-zr
      command: [pg-connector-issue-beads, --beads-dir, /path/to/zr-tracker]
backends:
  pg-connector-issue-beads-pg2: { activity_actors: [Example Person] } # keyed by NAME
  pg-connector-issue-beads-zr: { activity_actors: [Example Person] }
```

`pg-connector-issue-beads` also answers `search` (a wrapped `bd search`) and a label-driven
`list_attention`. Register each instance under `search.sources` and `attention.sources`, and name
the labels per instance with `attention.perBackend.<name>.attentionLabels` in the home-manager
module (rendered as `backends.<name>.attention_labels`); with no labels it answers `unavailable`
naming `attention_labels`.

`pg-connector-issue-beads` takes its tracker from `--beads-dir DIR`, then
`$PG_CONNECTOR_ISSUE_BEADS_DIR`, then `$BEADS_DIR`; with none of the three it refuses to run.

The beads backend also keeps a **bd budget** that caps its own load on the tracker's dolt server.
It counts the `bd` processes in flight and the ones started in the last minute, shared by every
instance that names the same group. A call that cannot get a slot within the wait bound is not run:
the backend answers the wire error `unavailable`, which is **retryable**, so a caller repeats the
call after a pause. Five optional flags on the backend's argv set the budget:
`--bd-max-concurrent N` (processes in flight; default 9), `--bd-max-per-minute N` (starts per
minute; default 92), `--bd-wait-bound DURATION` (how long a call waits before it is denied;
default 5s), `--bd-write-reserve N` (slots only writes may take; default 2) and `--budget-group NAME`
(the budget's name; two trackers served by one dolt server share one budget by naming the same
group, and the default is a group derived from the tracker directory). The slot files live in the
state directory `~/.local/state/pg-connector-issue-beads/budget/<group>` (taken from the account's
home, not from `$XDG_STATE_HOME`), which `PG_CONNECTOR_ISSUE_BEADS_BUDGET_DIR` overrides. The wait
bound MUST stay shorter than the shortest poll interval of a caller that pins a beads instance: the
probes and routers that pass `--backend` poll every 10 to 60 seconds, so 10 seconds is the one to
stay under, and a denied poll then ends before the next one starts. The budget caps only the
connector's own load; a direct `bd` call by an agent or a person bypasses it. In the home-manager
module the flags are `phillipgreenii.programs.pg-connector.bdBudget.{maxConcurrent, maxPerMinute,
waitBound, writeReserve, group}`, appended to every registration of `pg-connector-issue-beads`;
with none set nothing is rendered and the defaults above apply.

`pg-connector-thread-slack` execs `claude -p` against a Slack MCP server that its own config
block declares (the umbrella copies `backends.<name>` into every `show` and `list` request; the
home-manager `backends` option passes it through untouched). Every `claude` key is optional:

```yaml
backends:
  pg-connector-thread-slack:
    queries:
      involving-me: ["is:thread after:-14d"]
    claude:
      cwd: /work/root # the directory the claude child runs in; unset: inherited
      model: example-model # passed as --model; unset: claude's default model
      mcp_config: '{"mcpServers":{"slack":{"type":"http","url":"https://mcp.example.invalid/mcp"}}}'
      max_turns: 16 # passed as --max-turns; unset: 6; 1 to 30, anything else is invalid_argument
```

`mcp_config` is an inline JSON string or the path of a JSON file, passed as `--mcp-config`. When it
is set the child also gets `--strict-mcp-config`, `--setting-sources user` and
`--disable-slash-commands`, so it loads only that server and none of the working directory's
project settings, hooks or plugins. The server MUST be named `slack`. Unset, none of those flags
is passed and claude resolves MCP servers from its own configuration, which from a working
directory with none declared reaches no Slack tool at all. The child is only ever allowed the five
read tools (`mcp__slack__slack_search_public`, `slack_search_channels`, `slack_read_thread`,
`slack_read_channel`, `slack_read_user_profile`), comma-separated in one `--allowed-tools`
argument, so no send, schedule, draft or canvas tool is pre-approved. A relative `after:-Nd` in a
query is rewritten per call to an absolute `after:YYYY-MM-DD` (UTC; other relative forms pass
through), because Slack search reads dates, not offsets.

`max_turns` bounds the claude child's tool round trips (`--max-turns`). The default of 6 fits a
single `show` lookup but not the full `list` prompt, which measured runs needed 6, 12 and 13 turns
for, so a deployment that polls with `list` sets a higher value. A negative value or one above 30
is rejected as `invalid_argument` rather than clamped, so a typo cannot lift the cap on a runaway
run. A `claude` run is slower than the shared per-op defaults; raise this backend's deadline with
the `timeouts.list` / `timeouts.show` / `timeouts.list_history` keys of the same config block (described under the
per-backend deadline override).

Decision record: the `list` poll's per-call work (bead `pg2-lacaev`). A deployed `thread-me`
source (30 minute period, `claude -p` with `max_turns: 16`, a 120 s list deadline) saw about 90
percent of its polls killed at the deadline: a successful call took about 100 s with 5 turns,
while 3-turn runs took 11 to 43 s, so the turn count drives the duration. Two fixes were on the
table: (1) cut the per-call work in this backend, or (2) raise the deployment's `timeouts.list`
toward the 300 s cap. Option (1) was chosen: it lands in this repo, it attacks the cause (turns)
rather than hiding it behind a longer stall of the serial tick (the router has no per-source
timeout, so a failing poll stalls every later source), and the alert rule stays untouched.
`listPrompt` now demands exactly one `slack_search_public` call, forbids every other tool and
further result pages, and tells the model to omit a field the search response does not carry
instead of looking it up (so `reply_count` may read 0, `mentions_me` false and `participants`
empty for such an item). The sizing guard is `TestListPollIsBoundedByTheSourcePeriod` and its
siblings (`sizing_test.go`): the worst poll (turn cap times the slowest measured turn, cut at the
longest deadline a config may arm, plus the kill margin) must stay within half the source period.
The deployment's `max_turns` can be lowered once a day of polls shows the new turn count.

## Subcommands

| Command                                                           | Description                                                                                                                                                                                                                                                                                      |
| ----------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `pr show <id>`                                                    | show a PR's current full state, including comments/review-thread entries (targeted)                                                                                                                                                                                                              |
| `pr review publish <id> [--review-digest D] [--any-author]`       | publish the acting identity's PENDING review (op `review_publish`, `submit` stays pending-only); refuses `not_own_pr` (exit 21) and `digest_mismatch` (exit 22) writing nothing; `no_pending` exits 0; an agent MUST NOT pass `--any-author` without the operator's explicit approval (targeted) |
| `pr reply <id> (--thread T \| --comment C) --from-file F`         | post a reply IMMEDIATELY, outside the pending review, stamped with the `pg-reply` marker (op `reply`); `posted` or `already_present`, both exit 0; refused (`invalid_argument`, non-zero, nothing posted) while the identity holds a pending review on the PR; no author check (targeted)        |
| `issue show <id> [--fresh] [--watch]`                             | show an issue's current state (targeted); `--watch` also asks the serving backend to watch it and always reaches the backend                                                                                                                                                                     |
| `issue create --title <t> [--priority] [--labels] [--issue-type]` | create a new issue (targeted)                                                                                                                                                                                                                                                                    |
| `issue comment <id> --body <b>`                                   | add a comment to an issue (targeted)                                                                                                                                                                                                                                                             |
| `issue transition <id> --state <s>`                               | transition an issue to a backend-declared target state (targeted)                                                                                                                                                                                                                                |
| `ci list <pr-id>`                                                 | list CI runs for a PR, fanned out across every registered `ci` backend (fan-out)                                                                                                                                                                                                                 |
| `ci logs <run-id>`                                                | get the raw logs for a CI run (targeted)                                                                                                                                                                                                                                                         |
| `ci rerun-failed <pr-id>`                                         | rerun a PR's failed CI runs (targeted)                                                                                                                                                                                                                                                           |
| `scm worktree add <branch-or-ref>`                                | add a local git worktree for a branch or ref — **never** a PR number (targeted)                                                                                                                                                                                                                  |
| `scm worktree remove <path>`                                      | remove a local git worktree by path (targeted)                                                                                                                                                                                                                                                   |
| `scm worktree list`                                               | list local git worktrees (targeted; `scm` is single-valued, so there is no fan-out here)                                                                                                                                                                                                         |
| `scm branch detect [cwd]`                                         | resolve a working directory to its repo and current branch (defaults to the process's own cwd) (targeted)                                                                                                                                                                                        |
| `<type> capabilities [--backend B]`                               | report each backend's capabilities and every configured query's `watched` value (fan-out)                                                                                                                                                                                                        |
| `auth status`                                                     | fan `auth_status` out across every registered backend, regardless of capability (fan-out)                                                                                                                                                                                                        |
| `config validate`                                                 | fan `auth_status` **and** `capabilities`/schema-version checks out across every registered backend (fan-out)                                                                                                                                                                                     |
| `--output json\|human`                                            | persistent flag on every command above: `json` (default; the stable envelope scripts already parse) or `human` (readable text)                                                                                                                                                                   |
| `version`                                                         | print the version and exit                                                                                                                                                                                                                                                                       |

The retired PR tool's `pr open <PR#>` has no equivalent in `pg-connector` (see the ADR's "Negative"
consequences and the design's own Appendix A/B).

`config show` and `config validate` validate the **whole** registry up front, including the
`attention.sources`, `search.sources` and `activity.sources` entries: a malformed entry there (a
bad `{name, command}` mapping, a name the registry rejects, a YAML alias) fails those two verbs
with the registry error, even though no connector fan-out exercises those keys.

Wanting a PR checked out for review composes two calls rather than one command doing both:
`pg-connector pr show <id>` to resolve the branch, then `pg-connector scm worktree add <branch>` —
`scm` is deliberately generic, never PR-aware.

## The wire protocol, in brief

Every Tier-2 backend speaks one small protocol: JSON on stdin (`{"op": "...", "args": {...}}`),
JSON on stdout (`{"protocolVersion", "schemaVersion", "result": ...}` on success, or
`{"protocolVersion", "schemaVersion", "error": {"code", "message"}}` on failure), and a process exit of `0` on
success or, on failure, the shared exit code for the error's category (see the next section). `error.code` is drawn from a closed six-value taxonomy — `not_found`,
`unauthenticated`, `unavailable`, `unknown_op`, `version_mismatch`, `invalid_argument` — each
mapped to a Go sentinel error (`pkg/scriptout`) so a caller uses `errors.Is` rather than
substring-matching a message. Two independent version numbers travel on every response
(`protocolVersion` for the envelope shape, `schemaVersion` per schema-bearing capability), so an
unrelated capability's schema break never forces every backend to redeploy together. Full contract:
[`docs/behavior/interfaces.md`](docs/behavior/interfaces.md)'s `INTF-WIRE`.

**A Tier-2 backend MUST NOT exec `pg-connector` itself, or a sibling backend binary, to satisfy
its own op** — a cross-capability data need is resolved through that backend's own direct system
access instead. See [`docs/behavior/invariants.md`](docs/behavior/invariants.md)'s `INV-COMP-1`.

## Backend process exit codes

A backend's process exit comes from the workspace's shared exit codes (`github.com/phillipgreenii/x/exitcode`,
inventory in that repo's `docs/exit-codes.md`). The wire `error.code` names do not change; only the process exit
for each does. A backend exits `1` only for a failure with no classifiable error (such as a failed response write).

| Wire `error.code`      | Exit | Shared name | Notes                                                         |
| ---------------------- | ---- | ----------- | ------------------------------------------------------------- |
| (success)              | 0    | OK          |                                                               |
| `not_found`            | 4    | NotFound    |                                                               |
| `unauthenticated`      | 8    | Denied      |                                                               |
| `unavailable`          | 3    | Unavailable |                                                               |
| `unknown_op`           | 20   | app         | `scriptout.ExitUnknownOp`: this backend does not know the op  |
| `version_mismatch`     | 11   | Conflict    |                                                               |
| `invalid_argument`     | 2    | Usage       |                                                               |
| `query_not_recognized` | 2    | Usage       | shares the code with `invalid_argument`: the request is wrong |

Process-level codes that precede any request, on `pg-connector-github` and `pg-connector-issue-jira`: a command
line the binary does not accept exits 2 (Usage); a config that cannot be loaded, or an `--instance` that differs from
the config's, exits 7 (Config); a `serve` that refuses to start or fails while draining exits 3 (Unavailable);
the shutdown watchdog exits 10 (ShutdownOverrun). The `status` subcommand exits 0 healthy, 5 (Degraded) degraded,
3 (Unavailable) down. The umbrella does not branch on a backend's exit code; it reads the JSON body.

## pg-connector's own CLI exit codes

A different, higher layer than the backend process exit codes above — pg-connector's own
process exit code is never built from it. It splits by whether the invoked op is a **fan-out**
(queries every registered backend of a type) or **targeted** (resolves to one backend):

| Op shape | `0`                  | Other codes                                                                                                                                            |
| -------- | -------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------ |
| Fan-out  | every source healthy | `5` Degraded (some healthy, some not); `3` Unavailable, total failure (none healthy, including zero registered)                                        |
| Targeted | success              | `4` NotFound; `8` Denied (`unauthenticated`); `3` Unavailable; `2` Usage (`invalid_argument`, `query_not_recognized`); `7` Config; `1` any other error |

`7` Config is the one code shared by both shapes: a config file that cannot be found, read, parsed or validated
exits `7` before any op runs (a missing backend registration or an ambiguous one stays `1`).

Every fan-out response also carries a `sources[]` row per backend actually queried
(`{source, status, count, reason}`) — never collapsed into one pass/fail signal, and never
reported only as a stderr line. Full contract:
[`docs/behavior/invariants.md`](docs/behavior/invariants.md)'s `INV-EXIT-1`/`INV-EXIT-2`/`INV-OUT-1`.

A fan-out calls its backends **in parallel** (bead `pg2-55k6y`, `INV-FANOUT-1`), so a down or slow
backend delays only its own row, but it still reports them in registration order. The number of
simultaneous backend calls is capped by `state.fanout_concurrency` in the shared config file
(default 8; `1` runs them one after another). An id-keyed targeted op's try-each resolution across
several registered backends stays sequential.

## Package layout

```
packages/pg-connector/
  pkg/
    schema/       shared JSON wire shapes (pr.go, issue.go, ci.go, scm.go)
    provider/     per-capability Go interfaces (pr.Provider, issue.Provider, ci.Provider, scm.Provider)
                  + the optional AuthChecker sub-interface
    scriptout/    the wire protocol itself (envelope, versioning, error taxonomy, serve loop)
    eventlog/     shared writer mechanics behind each backend's OWN event log (see below)
    connectord/   shared library for a daemon-backed connector; store/ is its SQLite store (WAL,
                  versioned migrations, move-aside of a corrupt store, refusal of a newer one);
                  governor/ is its budget governor (three buckets on one token, priority classes
                  1 to 5, hard caps, background share, reserve, secondary-limit pauses, spend
                  kept in the store's budget table so a restart keeps the hour in progress)
  cmd/
    pg-connector/                        umbrella; imports pkg/schema + pkg/provider + pkg/scriptout only
    pg-connector-github/                 daemon-backed GitHub connector (serve, pr, ci modes); internal/config loads its rendered config;
                                         internal/ratefeed feeds the governor (GraphQL rateLimit, `gh api --include` headers);
                                         internal/metered is the Provider's governor-metered gh runner and the shared
                                         error mapping onto the wire taxonomy (rate limits are never auth failures);
                                         internal/ops/passthrough serves the metered pass-through ops search and
                                         list_activity (class 1, purpose passthrough, nothing stored);
                                         internal/serve assembles the daemon (startup order, ops table, origin gateway,
                                         the group engine and its six fetchers, revalidation, the write path's sidecar and drain)
                                         and internal/servetest runs the real binary against a counting fake gh in tests
                                         (its fixtures cover every group, the review writes and the rerun)
    pg-connector-pr-github/internal/     backend-private
    pg-connector-issue-beads/internal/
    pg-connector-ci-github-actions/internal/
    pg-connector-scm-git/internal/
```

Only `pkg/schema`, `pkg/provider` (and its per-capability subpackages), `pkg/scriptout`, and
`pkg/eventlog` are importable across backend boundaries — a backend's own code lives in `main` or under its own
`internal/`. `cmd/pg-connector/layout_convention_test.go` backstops this mechanically.

## Router backend (`pg-connector-router-pg-router`)

The `router` capability is a read-only view of a work router's dispatch history. `pg-connector router
dispatches [--role R]... [--since T] [--until T] [--outcome ok|retried|failed]` lists the dispatch
records (one per attempt, oldest first, each with its outcome, failure class and reported result
verbs), and `pg-connector router summary` (same filters) reports per role the dispatch count, the
errors by failure class, the re-runs and the count of each result verb. `--since` and `--until` take a
duration back from now (`2h`, `3d`) or an RFC 3339 time and are passed to the router as written. Both
verbs fan out across the backends registered under `connector.router` and use the ordinary exit
codes; there is no cache fallback, so an unreadable log is a `degraded` source, not an empty list.

The backend `pg-connector-router-pg-router` runs `pg-router dispatches --json` (adding `--summary`
for the summary) and decodes its output; `pg-router` reads its own event log and rotations for these
verbs and never starts or contacts a core. Its one config key, under `backends.<name>`, is `command`
(the `pg-router` binary name or absolute path, default `pg-router`). Failure mapping: a usage error
from `pg-router` (exit 2, for example an unparsable `--since`) is `invalid_argument`; anything else
(an unreadable log, a missing binary, a timeout, malformed output) is `unavailable`. The home
module's `phillipgreenii.programs.pg-connector.connector.router` registers it; the `pg-router`
binary it calls must be on the backend's `PATH` or named by `command`. No verb changes a router.

## Alertmanager alert backend

`pg-connector-alert-alertmanager` lists the standalone Alertmanager's active and suppressed alerts and reads
history from Prometheus' `ALERTS` series; its config keys, the `pg-router-probe` flags that select the same
source, the normalized alert fingerprint and the golden vector file `testdata/alert-fingerprint-vectors.json`
are documented in [`docs/alertmanager-backend.md`](docs/alertmanager-backend.md).

## Backend observability (each backend owns its own)

A backend that fronts an external service owns its own rotating JSONL event log, and the Loki log
source plus Grafana alert rules for it are registered in that backend's own nix module under
`darwin/modules/`, never through pg-connector's config (the umbrella is not bound to OTel).
`pg-connector-pr-github` is the first: it appends one event per call to
`${XDG_STATE_HOME}/pg-connector-pr-github/events.jsonl` (override with
`PG_CONNECTOR_PR_GITHUB_EVENTS_FILE`; `off` disables it), rotated at 5 MiB to `events.jsonl.1`. Each
event carries `time`, `level`, `msg`, `op`, `error_code`, `duration_ms` and, on calls that read the
GraphQL budget, `graphql_remaining`, `graphql_reset_at`, `graphql_reserve` and `graphql_headroom`.
Every `op=list` event also carries a numeric `graphql_cost`: the points that one list call spent on
its search requests, summed over every page of every search string (0 for an `--ids-only` call; a call
refused below the reserve logs the cost of the one search whose response carried the reading). The row names no query, so attribute cost to one search string by
running a single list call at a time. Every `op=show`, `op=files` and `op=commits` event carries
`graphql_cost` too (bead `pg2-ir8bs`), summed over the GraphQL documents the connector itself sends:
every page of the files or commits connection, and for `show` the review, review-thread and
issue-comment pages. A `show` refused below the reserve spent nothing and logs 0; a `files` or
`commits` refused below the reserve logs the 1 point of the page whose response carried the reading
(see the reserve paragraph below). `show`'s own `gh pr
view` metadata read is built by gh, whose query cannot select `rateLimit`, so a `show` row's cost
excludes that one read and is a lower bound.
The retired rules file `pr-github-alerts.yaml` (auth failure, sustained `unavailable`, budget under
`rate_reserve_points`) is gone (bead `pg2-4pfrkm`): the stream ended at the daemon cutover, and
the deleteRules file that removed the provisioned rules was deleted in Phase 6b. The daemon path is covered by
`pg-conn-github-unavailable-ratio` in `alerting/github/loki-rules.yaml`. Writing the log is best effort and
never changes an op's result.

The `pg-connector-pr-github` PR list is deliberately cheap. Its batched GraphQL search selects the
fields in `schema.PRListFields` (identity, state, body, labels with their `label_count`, the
comment, review and `review_thread_count` totals, head SHA and a `statusCheckRollup { state }`
rollup) and every search request also selects `rateLimit { cost remaining resetAt }`. The list MUST
NOT select `reviewRequests` (a nested connection that adds 3 points per page), `mergeStateStatus`
(it made the search answer HTTP 502 or 504 on strings matching 24 or more PRs; it stays on `show`)
or any other CI detail. Cost per 100-PR page is 2 points however many PRs match, and a string
matching nothing still costs 2 points.

Points budget rule: the non-list GitHub spend per hour, plus the number of PR search strings times
the cost per page times the list calls per hour (the 60 PR-cadence polls plus the 12 other list
calls, so `60 + 12`), MUST stay at or under the 4,000 points per hour usable ceiling. Recompute it
whenever the string count or the list field set changes, using the logged `graphql_cost` rather than
an estimate.

Detail refetches are non-list spend. The detail group is queued at class 2 by every summary
fingerprint change except a title-only or label-only one (head, base, review count or decision,
draft, state, CI rollup, mergeability, or anything that queues conversation). A refetch is a
`nodes(ids:)` batch booked at cost 1 per request (`detail/fetch.go`), so the cost is at most one
point per queue and less when several ids share a batch. The measurable log is `events.jsonl` rows
with `kind=origin`, `group=detail`, `batch_size` and `graphql_cost`. Measured 2026-12-02 on the
operator's daemon (`events.jsonl.1` plus `events.jsonl`, 11 complete UTC hours from 2026-12-01
22:00 to 2026-12-02 08:59; 2 search queries; 180 watched PRs of 191 tracked in `store.sqlite`):

- All GraphQL origin calls: 9,465 requests, each logged at `graphql_cost` 1, so 9,465 / 11 = 860
  points per hour, which is 21.5 percent of the 4,000 points per hour ceiling (860 / 4,000 = 0.215).
- Detail refreshes: 458 requests (`group=detail`, `purpose=refresh`), so 458 / 11 = 41.6 per hour on
  average and 67 in the busiest hour (2026-12-02 06:00), carrying 1,662 PR ids over 512 requests
  (about 3 ids per request, so batching already helps). The busiest hour is 67 / 4,000 = 1.7 percent
  of the ceiling.
- List spend (`group=query`): 3,617 requests, so 3,617 / 11 = 329 per hour, near the 2 x 2 x (60 + 12) = 288 per hour the formula predicts for 2 strings at 2 points per page.

The earlier assumption (200 PRs changing 6 times an hour for 1,200 queues per hour, with 20 search
strings) does not describe this deployment: the detail group is queued about 42 times an hour, not
1,200. The whole GraphQL spend fits with a wide margin, so the update-time and comment-count
triggers in `revalidate.Decide` stay. The daemon binary changed at 2026-12-02 04:33 UTC, and the
detail rate rose from about 22 to 64 to 67 per hour in the hours after it, which is consistent with
the new triggers being live but not proven; recompute from the logged detail `graphql_cost` after
the next deploy or when the string or watched-PR count grows. If a recount does not fit, drop the
update-time and comment-count triggers and let a bare re-request stay bounded by the detail hard age.

End-to-end latency from a detail refetch to the pg-desk panel (measured 2026-12-01 on two PRs, from
`events.jsonl` of this daemon, the `change_log` and `consumer` tables of its `store.sqlite`, and the
pg-router `events.jsonl`; times are UTC). The path is: the detail refetch commits its change row
(or the settle barrier appends the pending row); the `pr-changes` pull source of pg-router reads
`changes` about once a minute and enqueues a `pr.changed` item (0 to about 70 seconds of poll
wait); the `pr-change` role waits for a dispatch slot (19 to 44 seconds seen) and runs (7 to 14
seconds seen, most of it the `show` call into the daemon, which is a cache hit for a settled row but
up to 20 seconds when it has to refetch). Measured: PR A, row committed 21:28:37, enqueued
21:29:11, flipped about 21:29:47 (70 seconds); PR B, cap-forced detail refetch committed its
`review_requests` row at 21:29:47, enqueued 21:30:21, delivered 21:30:41 to 21:30:48 (about 60
seconds). The later 21:34:36 detail refetch of PR B was a read-through from a `show` call and
produced no change row, and the 21:39:03 pg-desk `change_log` row is the next, separate row (the
operator's own pending review, committed 21:38:11). pg-desk writes a `change_log` row only when a
row carries kinds, and a row that moves only `review_requests` or `merge_state_status` has no kinds,
so the earlier reinterpretation left no `change_log` mark; the interpretation was then overwritten
at 21:39:03, which is why that time looked like the flip. So there is no 4.5-minute defect in the
settle barrier, feed delivery or hydration: the budget is about a minute to a minute and a half
(poll wait plus dispatch wait plus run), inside the two-minute target. Do not read a panel flip
from `change_log` alone for a field-only row.

An event's `error` field is capped at 1024 bytes. A longer message keeps its first 256 bytes (the
failing command) and its last bytes (the `gh` stderr, which names the cause), with an
`...[N bytes elided]...` marker between them, so a connect failure, an HTTP 502/503/504, a timeout
and a truncated response stay distinguishable in the log.

`pg-connector-pr-github` retries transient `gh` failures on its read-only calls (show, files,
commits, list and search reads): a connection error, an HTTP 502/503/504, an HTTP/2 stream
CANCEL, or a response that is empty or cut off mid-JSON. It makes at most 3 attempts, backing off 500ms and then 1s, and never
starts a retry that would not leave at least 5s of the call's own deadline. Auth failures, 4xx
answers, rate-limit errors and not-found answers are final on the first attempt, and writes are
never retried. Before every retry the same GraphQL reserve check that guards `list` runs again, and
a refusal ends the retrying. When every attempt fails the call still answers `unavailable`, with
the last attempt's stderr and a note of the earlier attempts in `error`.

The GraphQL reserve (`config.rate_reserve_points`, default 1000) guards every per-PR read of
`pg-connector-pr-github`, not only `list` and `search`: `show`, `files`, `commits` and
`review_pending` each check the reserve before using any GitHub data and answer `unavailable` when the
remainder is below it (bead `pg2-8wg9a`); `show_many` (bead `pg2-12yur`) judges each of its GraphQL
documents' own reading, like `list`. `show` and `review_pending` take one uncharged `rateLimit`
probe before their first read, so a refusal reads nothing. `files` and `commits` take NO probe: their
own paged GraphQL documents select `rateLimit { cost remaining resetAt }` and each page's reading is
judged before that page is used or the next requested, the same fold `list` uses (bead `pg2-msgvt`:
the separate probe is a whole extra `gh` process, about 300ms of every `files`/`commits` call). The
price is that a `files`/`commits` call below the reserve spends the one page that carried the reading
(1 point) before it refuses, and returns no partial result. (The guard's origin: the
2026-10-07 attribution showed pg-desk's gather, which issues about 2 `show`s plus 1 `files` and 1
`commits` per desk-pr dispatch, was the unguarded majority of the daily spend). The reading is
logged on the event like any guarded call. `review_submit`, `review_publish` and `reply` (writes) are deliberately unguarded.
`pg-connector-ci-github-actions` applies the same reserve (same `config.rate_reserve_points` key and
default) to its one GraphQL read, the `gh pr view --json headRefName` that resolves a PR id to its
head branch for `list_runs` and `rerun_failed` (bead `pg2-ir8bs`): it takes one uncharged
`rateLimit` probe first and answers `unavailable` without reading when the remainder is below the
reserve; its other calls (`gh run list/view/rerun`) are REST and unguarded. That backend keeps no
event log, so a refusal shows only as the `unavailable` answer.

`pg-connector-thread-slack` follows the same pattern: it appends to
`${XDG_STATE_HOME}/pg-connector-thread-slack/events.jsonl` (override with
`PG_CONNECTOR_THREAD_SLACK_EVENTS_FILE`; `off` disables it), same rotation, with the common fields
plus `claude_calls`, `failure_stage` (where the `claude -p` round trip broke: `exec`, `envelope`,
`claude_error`, `reply_decode`, `reply_incomplete`) and `failure_class` (`auth` when claude's own
failure text looks like an authentication problem; the wire `error_code` stays `unavailable`). When
`claude -p` exits non-zero (`failure_stage` `exec`), its JSON envelope on stdout is still decoded and
its `subtype`/`result` text is appended to the error (redacted of credential-like strings and capped
at 2 KiB) after the stderr tail, so the cause is named even when stderr is empty; empty or non-JSON
stdout leaves the error text as it was.
Every `list` and `show` row also carries four numeric fields (bead `pg2-xrbik`; `0` when the call
returned or spent nothing, so "0" is distinguishable from "not logged"): `item_count` (items the
call returned: for `list` the deduplicated threads, also when ids-only; for `show` 1 when found),
`num_turns` (sum of the claude `num_turns` over the call's executions), `max_num_turns` (the largest
single execution's, the figure to compare with `claude.max_turns`, which caps each execution
separately) and `cost_usd` (sum of `total_cost_usd`). An `is_error` envelope such as
`error_max_turns` still logs its turns and cost; a call that failed before claude answered logs 0.
`packages/pg-connector/alerting/thread-slack/loki-rules.yaml` alerts on auth failure and sustained
`unavailable`. There is deliberately NO quota alert: the backend reads no Slack rate-limit header or
`Retry-After` (claude's envelope is decoded for `result`/`is_error`/`num_turns`/`total_cost_usd` only), so it has no quota reading
to log.

`pg-connector-issue-jira` follows the same pattern: it appends to
`${XDG_STATE_HOME}/pg-connector-issue-jira/events.jsonl` (override with
`PG_CONNECTOR_ISSUE_JIRA_EVENTS_FILE`; `off` disables it), same rotation, with the common fields plus
`pjira_calls` (how many `pjira` runs the call made), `auth_state` (on `auth_status` calls: `pjira
auth-status`'s own state, since that op answers with a well-formed result even for a bad credential)
and `failure_class` (`auth` for a 401/403 or an `auth_status` of `MISSING`/`UNAUTHENTICATED`/
`FORBIDDEN`; `rate_limited` when pjira's error text carries an HTTP 429; the wire `error_code` stays
`unavailable` for a 429). `packages/pg-connector/alerting/issue-jira/loki-rules.yaml` alerts on
auth failure, sustained `unavailable` (excluding throttling) and repeated 429s. There is deliberately
NO remaining-budget alert on THIS (stateless) backend: it reads no Jira quota figure, header or `Retry-After`, so the 429
itself is the only quota signal it can see. The daemon below does read them (`pjira` conveys them on stderr) and has the
remaining-budget alert `pg-conn-jira-below-floor`; see "The Jira daemon", "Budget".

The daemon behind `pg-connector-issue-jira --config <file>` (serve, client and status modes) is described in
"The Jira daemon (pg-connector-issue-jira)" below. With no `--config` the binary stays the old stateless backend that
the paragraph above describes.

`pg-connector-issue-beads` follows the same pattern: it appends to
`${XDG_STATE_HOME}/pg-connector-issue-beads/events.jsonl` (override with
`PG_CONNECTOR_ISSUE_BEADS_EVENTS_FILE`; `off` disables it), same rotation, with the common fields plus
`bd_calls` (how many `bd` runs the call made), and `bd_slowest_ms` / `bd_slowest_argv` (the longest
single `bd` run and its argv). Since bead `pg2-eclw3j.2` the final event also carries these JSON fields (never Loki
labels, to avoid cardinality):

| Field             | Meaning                                                                                                                                                                                                                                                                             |
| ----------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `query`           | The named query of a `list` call (absent for other ops). Group by this: `bd_slowest_argv` embeds per-PR values. Capped at 64 bytes.                                                                                                                                                 |
| `caller`          | The tool that made the call, read from the `PG_CONNECTOR_CALLER` environment variable (the backend inherits the umbrella's environment): `decider`, `poller`, `pg-desk` or `probe`. Unset records `unknown`. Capped at 64 bytes. There is no `--caller` flag yet; set the variable. |
| `bd_durations_ms` | The duration of each `bd` run of the call, in run order, capped at 16 entries (`bd_calls` still counts all). For a `list` call each element is one query expression.                                                                                                                |

LogQL that normalises per-PR argv (group by `query` and `caller`, never by `bd_slowest_argv`; the repo and PR number
embed in argv):

```logql
sum by (query, caller) (
  count_over_time({service_name="pg-connector-issue-beads"} | json | op="list" | caller!="" [1h])
)
```

```logql
quantile_over_time(0.95,
  {service_name="pg-connector-issue-beads"} | json | op="list" | unwrap bd_slowest_ms [15m]
) by (query)
```

```logql
sum by (query, caller) (
  count_over_time({service_name="pg-connector-issue-beads"} | json | bd_timeouts > 0 [15m])
)
```

Reading the baseline (epic `pg2-eclw3j`). Read it only after enough lookups AND at least one host-load episode have
been logged (the 30-40 s kills only reproduced above host load 65; load 27-39 showed 0.3-1.3 s per call). Capture, at a
recorded host load: `bd_slowest_ms` for `op=list` grouped by `query` (the second query), call counts per `caller` (the
first), and `bd_timeouts` per 15 minutes (the third). Record them as a table (query, op, calls, slowest ms,
timeouts, load) in a comment on `pg2-eclw3j`. The `pg-pr-change` lookup-duration field belongs to epic `pg2-ch5dm7`;
consume it, do not duplicate it here. The log is registered as a Loki source in
`darwin/modules/pg-connector-issue-beads`; no alert rule ships with it, and the generic error-rate alert
is off, because its purpose is to make slow and killed calls attributable by query, not to page.

Deadlines and killed calls (bead `pg2-5dyz2`). A backend's own per-request deadline is
`scriptout.DefaultBackendTimeout` (30s): the whole-call budget every op and its `gh`/`git`/`bd` children
run inside. The umbrella gives each backend exec `scriptout.DefaultExecTimeout` (35s,
`DefaultBackendTimeout` plus `BackendDeadlineMargin`) and kills it with SIGKILL at that deadline, so the
backend normally answers first. The margin is added on the umbrella's side, never taken out of the
backend's budget (bead `pg2-27z7j`: a 25s backend deadline failed 33% of `pg-connector-pr-github`'s
team-search `list` calls, which page serially for about 27s). When the backend's deadline expires its
error reads `deadline exceeded after <elapsed> (limit <limit>) in op=<op> args=<args>: <handler error>`
and keeps the `unavailable` wire code. When the umbrella's kill still wins (a backend wedged before or
after its handler), the umbrella's error reads `scriptout: <binary>:
op=<op> elapsed=<elapsed> (umbrella deadline <limit> exceeded; backend killed) args=<args>: signal:
killed`; other exec failures carry `op=` and `elapsed=` without the args. `args` is the request's args
JSON compacted and capped at 256 bytes. `pg-connector-pr-github` and `pg-connector-issue-beads` also
write in-flight rows to their event log: a `phase":"start"` row before each call and a
`phase":"heartbeat"` row (with `elapsed_ms`) every 10s while it is still running. These rows carry no
`duration_ms` or `error_code`, so latency and error-rate queries over the final rows are unaffected. A
call with a start row and no final row (same `pid`, `op` and `args`) was killed or crashed, and its last
heartbeat's `elapsed_ms` is a lower bound on how long it ran.

Per-backend deadline override (bead `pg2-apllc`). A backend whose `list` or `show` cannot fit its op's
default budget (`list` 40s, `show` 30s; `list_activity` has its own 60s) can raise it for that one op in
its own config block, as a Go duration string at the exact key `timeouts.list`, `timeouts.show` or `timeouts.list_history` (the alert capability's history op, default 120s):

```yaml
backends:
  pg-connector-thread-slack:
    timeouts:
      list: 60s # the backend's deadline for list; the umbrella kills it at 65s
```

The umbrella copies the block into every request, so BOTH sides read the same bytes through one parser
(`scriptout.configuredTimeout`): the backend arms the configured value, the umbrella arms it plus
`BackendDeadlineMargin` (5s), so the backend still answers first. Only that op changes: `show`,
`list_activity` and every other op keep their default whatever `timeouts.list` says (and the
other way round). A value is valid from `1s` to `300s`. The cap exists because `pg-router` has no
per-source timeout and runs its sources serially ahead of dispatch, so a typo such as `1h` would stall
the whole tick for an hour, once per poll. An invalid or out-of-range value (not a duration, below `1s`,
above `300s`, or not a string) makes the BACKEND answer `invalid_argument` naming the key (for example
`config timeouts.list "1h" is outside the allowed range 1s to 5m0s`) before it runs the handler; the
umbrella cannot judge it first, so it arms the op's default and the backend's answer arrives first.
`pg-connector config validate` does NOT surface it (it calls only `auth_status` and `capabilities`, which
are not configurable ops); the first `list` or `show` does. Precedence: the config value, then the
swappable test variables in `pkg/scriptout/limits.go`, then the constants; unset changes nothing for any
backend. `timeouts` is read by `pkg/scriptout` alone, so a backend that decodes its own config strictly
MUST allow the key: `pg-connector-github`'s `internal/config/config.go` uses `DisallowUnknownFields`, so a
`timeouts` key there would be rejected (harmless, it needs none).

The writer mechanics the backends share (the common event fields, size-based rotation, the path
rule, call timing) live in `pkg/eventlog`; each backend still owns its log path, its event shape and
its alert rules. Other external-service connectors are expected to follow the same pattern.

## Parameterized named queries (`issue list --param`)

A list query in a backend's config MAY declare parameters, so a caller can read one PR's work items instead of
listing the whole tracker (bead `pg2-eclw3j.3`). Names, expressions and parameter patterns live in the backend's
config only (`INV-ERR-3`, `INV-STATE-1`); a request supplies values only.

```json
{
  "queries": {
    "work-items-for-pr": {
      "expr": [
        "list --all --metadata-field repo={repo} --metadata-field pr_number={pr_number}",
        "list --all --title-contains {repo}#{pr_number}"
      ],
      "params": {
        "repo": "[A-Za-z0-9][A-Za-z0-9_.-]*/[A-Za-z0-9][A-Za-z0-9_.-]*",
        "pr_number": "[0-9]{1,9}"
      }
    }
  }
}
```

```sh
pg-connector issue list --query work-items-for-pr --param repo=Example-Org/work-repo --param pr_number=113446
```

- `--param name=value` is repeatable; on the wire it is the list request's `params` member (`map[string]string`),
  sent only when a `--param` was given.
- Each value MUST fully match its declared regex (anchored at both ends). A missing, unknown or non-matching
  param is `invalid_argument` naming the param (and the regex), before any `bd` call. A query declaring `params`
  MUST NOT be `watched`; the config is rejected otherwise.
- Substitution happens AFTER an expression is split into argv, so a value is part of exactly one argv element and
  cannot add a flag; a token that did not start with `-` is refused if its value would make it start with one. Any
  `{...}` left in an expression after substitution (an undeclared placeholder) is refused as `unavailable`; `bd` is
  never called with a literal brace. This applies to every expression of this backend, parameterized or not.
- Capability gate: the backend declares `vocabulary.query_params: true`. The umbrella reads capabilities only when
  `--param` is given and refuses with `invalid_argument` when the key is absent, so an older backend (which would
  silently drop `params`) is never sent them. An older umbrella has no `--param` flag, so its caller fails closed.
- Help and tldr: `pg-connector issue list --help` documents `--param`; the `pg-connector-issue-list` tldr page
  (`share/tldr/pages.common`, registered by the home module when `programs.tldr` is enabled) shows the per-PR
  call. Callers SHOULD pin `--backend`, because `--param` fails against a backend without `query_params`.
- Nix: `phillipgreenii.programs.pg-connector.backends.<name>.queries.<q>` takes `{ expr; params; }`; the module
  fails evaluation for a query that has both `params` and `watched = true`, and pg-desk never derives such a query
  as watched (`tests/pg-desk-watch-render.nix`).
- Version skew: new config with an OLD backend binary makes the old strict query decoder reject the `params` key,
  so EVERY named query on that backend answers `query_not_recognized`. The backend binary and its config MUST ship
  in the same apply. Tests: `pkg/provider/issue/dispatch_params_test.go` (wire skew),
  `cmd/pg-connector/query_params_test.go` (capability gate).
- Cache: a parameterized call still writes every returned entity to the umbrella's shared entity cache (about 22
  entities for one PR, not the 3,740 of a full-tracker listing). The cache fallback on `unavailable` is keyed by
  query-ledger membership, which exists only for watched queries, so a parameterized call has none and is skipped.
- Failure: a backend runs a query's expressions serially under one deadline, and the first failing expression
  fails the whole source (`status` other than `succeeded`), never a partial union; a caller such as the decider
  then fails closed.
- Real-`bd` semantics of the per-PR expressions (string and number `pr_number`, keyless legacy beads, closed beads
  with `--all`, focus items by `source_type`+`source_id`, title-substring false positives) are pinned by
  `TestBackend_List_PerPRExpressions_RealBD` under `-tags contract`.

## The Jira daemon (pg-connector-issue-jira)

`pg-connector-issue-jira` is a daemon-backed backend (docket `pg2-2qyyh.2`). One long-lived process owns a SQLite
store of Jira issues, a request budget on the origin tool (`pjira`) and the change feed; the binary the umbrella execs
is the thin client of that process. Like the GitHub daemon it has no shadow harness and no shadow run: it is built as
the primary and replaces the old stateless Jira backend at the cutover. The home-manager options, the launchd entry,
the alerts and the checks are in the repository's `CLAUDE.md`
("pg-connector-issue-jira daemon (`phillipgreenii.programs.pg-connector.jira`)").

### The modes of the binary

| Invocation                                                | Mode                                                                                                                                           |
| --------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------- |
| `pg-connector-issue-jira --config <file> serve`           | The daemon. Takes the single-instance lock, opens the socket, opens and migrates the store, then serves until SIGTERM (a drain).               |
| `pg-connector-issue-jira --config <file> --instance <n>`  | The client the umbrella execs: one request on stdin, one response on stdout.                                                                   |
| `pg-connector-issue-jira --config <file> status [--json]` | The health report. Exit 0 healthy, 5 degraded, 3 down (the static report is printed when the daemon is down).                                  |
| `pg-connector-issue-jira` with no `--config`              | The old stateless backend, unchanged, kept until the registry flip. Any other argument without `--config` is ignored by it, exactly as before. |

`--version` and `--help` work in every form. An `--instance` that differs from the config's `instance`, and a config
that cannot be loaded, exit 7 (Config); a `serve` that refuses to start (lock held, socket path too long, store newer than the
binary) exits 3 (Unavailable); any other `--config` form is a usage error (exit 2).

The client answers `capabilities` itself from compiled-in values, the config and the link-types cache file, never from
the daemon (the umbrella fails open when `capabilities` fails, so a forwarded call to a down daemon would silently
re-enable its cache) and never from Jira. The answer declares `owns_changes`, `cache_opt_out`, the state and priority
vocabularies, `activity_kinds`, `dependency_types` and `queries`
(an object from each configured query name to `{"watched": <bool>}`). The seven writes (`create`, `comment`,
`transition`, `update`, `close`, `dep_add`, `dep_remove`) run in the calling process, under the caller's own environment, so a writer keeps
working while the daemon is down; around each one the client sends the daemon the two notices `write_begin` and
`invalidate`, each bounded by `write_notice_timeout`, and a notice never fails a write. Every other op is forwarded over
the socket. A forwarded op with the daemon down answers `unavailable` naming the socket, the supervisor and its restart
hint (and appends a `daemon_unreachable` row to the client log); while the daemon migrates it answers `unavailable`
beginning `migrating:`. A caller MUST treat `unavailable` as retryable.

`dependency_types` are the Jira instance's own issue link types, read with `pjira link-types`: `blocks` (Jira's
`Blocks` link type) first when the instance has one, then every other link type name verbatim and sorted, never
`parent-child` (an instance type named `Parent Child` is listed under that name). The list is kept in
`<state_dir>/link-types.json` (0600, written atomically): the daemon refreshes it one minute after start and then
daily (a failure is logged as `link_types_refresh_failed`, or `link_types_refresh_skipped` while the credential guard is
degraded, leaves the file as it was and is retried an hour later), and any process that reads the list live rewrites
it (a failed write is logged where the process has a logger and never fails the call). `capabilities` declares the
file's list at any age, and the compiled defaults (`blocks`, `Cloners`, `Duplicate`, `Relates`) only while the file is
absent or unreadable. A dependency write, a create with `deps` and a `deps --type` filter check the file's list; a type
missing from a file older than 60 seconds triggers one live read per process, so a type added in Jira is accepted
within a minute. A failed `pjira link-types` fails the call closed with its classified error (an older pjira without
the verb answers `unavailable`). The stateless form (no `--config`) keeps no file: its `capabilities` declares the
compiled defaults and each process reads the list live once for a write that needs it.

### The op catalog

The daemon registers these ops under the router instance `issue`:

| Op                                    | What it does                                                                                                                                                                                                         |
| ------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `show`                                | One issue from the store with read-through freshness. Args `{id, fresh?, watch?}`; `watch: true` watches the issue as a one-off. Annotated with `served_from`, `stale`, `age_seconds`, `groups[]` and `entity_meta`. |
| `list`                                | A configured query's stored members (`{query, cursor?, ids_only?}`); the name must be one the daemon's own config defines, else `query_not_recognized`.                                                              |
| `children`, `search`, `list_activity` | Live pass-through reads through the governor; nothing they return is stored.                                                                                                                                         |
| `deps`                                | A live pass-through walk of the issue links (one origin read per issue reached) with the `type`, `direction` and `depth` filters and `edges`; an unknown or non-Jira id answers `not_found`.                         |
| `auth_status`                         | The origin tool's authentication state.                                                                                                                                                                              |
| `changes`, `changes_ack`              | The change feed (view `issue`): `{consumer, query?, next_seq}`; one cursor per consumer, delivery by the watched flag, `cursor_expired:` when a position is outside retention.                                       |
| `write_begin`, `invalidate`           | The write notices (`{id}` or `{instance}`): a per-entity hold bounded by `write_lease`, so no refresh begun before or during a write can store older content.                                                        |
| `explain`                             | Why one issue is stale or silent, from the store and scheduler alone (no origin call).                                                                                                                               |
| `status`                              | The health report (the same document the status mode prints).                                                                                                                                                        |

The seven writes and `capabilities` are the client's own.

Dependencies are Jira issue links, written and read through `pjira link-create`, `link-delete`, the `links` of `pjira
issue` and `pjira create --link`. An edge `{from, to, type}` reads "from depends on to". `blocks` is stored as the `Blocks`
link with `from` on its inward ("is blocked by") side; every other declared type is stored under its own link type name
with `from` on the outward side (`from` clones, duplicates or relates to `to`). pjira cannot list a tenant's link types, so
only the four declared types are accepted on a write; a link of another type still reads back, under its raw name, in
`show`'s `deps`. `show` and the daemon's stored detail carry the edges the issue depends on, so a link change is a
`deps_changed` row. The issue's Jira `parent` field is not an issue link and stays its own `parent` field, but `show`'s
`deps` also lists it as a `parent-child` edge (`INV-DEP-5`: the parent edge stays visible on read); the recursive `deps`
walk follows links only, and `parent-child` is never written through `dep_add`. A create with dependencies passes them as `--link`; when the issue exists but a link failed, the
error names the created key and the edges not written and is never `not_found`. Both endpoints must be Jira keys
(`invalid_argument` otherwise, `not_found` for an unknown one); the connector runs no cycle check.

A change row has a `change` word (`added`, `removed` or `changed`), the delivered entity (the summary-level issue as
stored now, with `version` set to the row's OWN version), a `seq`, the `kinds` and the `fields` changed. The kinds are
`closed`, `reopened`, `status_changed`, `assignee_changed`, `priority_changed`, `labels_changed`, `parent_changed`,
`title_changed`, `description_changed`, `deps_changed`, `comments_changed`, `renamed`, `removed`, `fields_changed` (the
catch-all, which names its fields) and the first-observation kind `added`; `entered_query` and `left_query` are
membership words, never stored rows. Every `changes` and `changes_ack` answer carries `store_identity`, which differs
after the store is replaced, so a consumer MUST key its redelivery marker on it as well as on `seq`.

**The watched flag on a read (`entity_meta`).** Every entity a `show` or `list` answer returns carries
`entity_meta: {"watched": <bool>}`, the daemon's stored watched flag for that entity, so a consumer reads whether an
entity is watched from the connector instead of keeping its own copy. (The flag belongs to the ENTITY, not to a query:
a consumer does not need to know which query an entity came from.) It is metadata BESIDE the entity, never part of its
normalised content, and the rules are:

- `true` for a member of a watched query and for an entity a read of that one entity watched (`show` with `watch: true`;
  the answer states the flag AFTER that watch was applied); `false` for an entity that was only read or is tracked only.
  The flag is sticky after the entity leaves every query and is cleared only when the daemon evicts the entity (the row
  is deleted), after which a read states `false` until the entity is watched again.
- Exposing the flag only READS it: a read without `watch` never sets it, and stating it changes nothing that is watched.
  A change of the flag never bumps `version`, never appends a change row and never produces an event; a consumer that
  compares an entity for change MUST drop the whole `entity_meta` key, as it drops `as_of`, `stale`, `served_from` and
  `age_seconds`. (A one-off `watch` of an entity the daemon already holds does append the one `added` row the late watch
  is specified to append; that row is the watch's, not the exposure's.)
- The shape is additive (issue schema version 12). `watched` is stated whenever the daemon consulted its store; an
  answer from a daemon that predates the field, or one that could not consult its store, omits `entity_meta` (or
  `watched` in it), and a reader MUST read an absent `watched` as "not stated", NEVER as `false`
  (`schema.EntityMeta.WatchedState` returns `stated`). `ids_only` list answers carry no entities and so no flag.
- The shared library builds it once (`feedop.EntityMetaOf` over the store's entity row), so another daemon on the hoisted
  store states the flag the same way.
- The GitHub daemon states it the same way (bead `pg2-xxcdow`, `PRSchemaVersion` 15): the `pr` `show` answer and every
  entity of a `pr` `list` answer carry `entity_meta.watched`, read from the entity row with `feedop.EntityMetaOf`
  (`show` states it AFTER a `watch: true` of that call was applied). The key is a derived field of `schema.PR` (no
  group stores it, so the change-detection normaliser and a change row's entity never see it), and the `list` result
  declares `fingerprint_excludes: ["entity_meta"]` so the umbrella's list fingerprint does not move when the flag does.
  Behavior: `INV-GH-FRESH-13` in `docs/behavior/github/invariants.md`. Tests: `internal/serve/entity_meta_test.go`
  (real daemon binary over the fake `gh`; integration tier, `//go:build integration`, run with `-tags integration`), `internal/ops/prread/entitymeta_test.go`, `internal/ops/list/entitymeta_test.go`.

**Where a consumer learns a query's baseline time.** The feed wire's `sources_freshness[]` carries only `query`,
`last_success_at` and `last_error`; the baseline marker time is NOT on it. A consumer that must know whether a query's
baseline exists, or for how long it has been open, MUST read the `status` op: `queries[].baseline_at` once the
baseline is stored, `queries[].baseline_open_age_seconds` (measured from daemon start) while it is not. The umbrella's
`pg-connector <type> health [--backend <name>]` verb returns each backend's own `status` document unmodified
(`INTF-WIRE-HEALTH-1`), so a caller reads those members through it. This was
decided against adding `baseline_at` to the wire (bead `pg2-sdmhx`): `SourceFreshness` is the one shared type behind
the GitHub daemon's `pr` and `ci` wires and the generic `ChangesResult`, so a new field would change those wires and
their schema versions for no consumer need; the only consumer of the baseline (the open-too-long doctor gate) needs the
open AGE, which only the status report computes and a stored `baseline_at` alone cannot give while the baseline is
still open. Adding the field later is a schema bump on every wire that embeds the type (the pin is
`TestSourceFreshness_OmitsEmptyTimesAndError` plus `TestConformanceBaselineTimeIsOnTheStatusOpNotTheFeedWire`).

### Config keys and defaults

The file is rendered by the home-manager module (`jira.settings` merges extra keys; an unknown key fails the load and
names it). The daemon reads NO environment variable except the opt-in profiler address. `state_dir` and `pjira_path`
have no default and MUST be absolute.

| Key                       | Default                                       | Meaning                                                                                                                       |
| ------------------------- | --------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------- |
| `state_dir`               | none (required)                               | The state directory.                                                                                                          |
| `socket_path`             | `<state_dir>/sock`                            | The unix socket.                                                                                                              |
| `pjira_path`              | none (required)                               | Absolute path of `pjira`.                                                                                                     |
| `pjira_env`               | `{}`                                          | The ONLY environment every `pjira` process gets.                                                                              |
| `token_link`              | unset (handoff off)                           | Opt-in keychain token handoff. An absolute path INSIDE `state_dir`: the stable symlink `pjira` reads its token through.       |
| `keychain_service`        | `zr-jira`                                     | The login-keychain item read for the token; used only with `token_link`.                                                      |
| `keychain_account`        | none; REQUIRED when `token_link` is set       | The keychain account of that item.                                                                                            |
| `instance`                | `pg-connector-issue-jira`                     | The registry name of the backend.                                                                                             |
| `supervisor_label`        | `com.phillipg.pg-connector-issue-jira-daemon` | The launchd label shown in a down report.                                                                                     |
| `otel_endpoint`           | unset (no export)                             | OpenTelemetry endpoint.                                                                                                       |
| `queries`                 | `{}`                                          | Name to a JQL string, a list of them, or `{expr, watched}`; none is built in.                                                 |
| `request_rate_per_second` | 2                                             | Cap of the one `requests` bucket (one-second window, 0.9 background share).                                                   |
| `rate_reserve_requests`   | 20                                            | The floor: nothing spends while fewer requests than this are left in the origin's burst window (0 refuses only at none left). |
| `concurrency`             | 2                                             | Concurrent `pjira` processes.                                                                                                 |
| `default_pause`           | 60s                                           | Pause after a 429 that states no `Retry-After` (doubles with jitter); a stated `Retry-After` is the first pause's floor.      |
| `write_notice_timeout`    | 500ms                                         | Bound of each write notice.                                                                                                   |
| `write_lease`             | 30s                                           | Longest hold a `write_begin` takes.                                                                                           |
| `summary_ttl`             | 5m                                            | Freshness of the summary group.                                                                                               |
| `detail_ttl`              | 30m                                           | Freshness of the detail group.                                                                                                |
| `detail_max_age`          | 90m                                           | Longest the detail group is served stale.                                                                                     |
| `query_ttl_default`       | 5m                                            | Query freshness; `query_ttl.<name>` overrides it per query.                                                                   |
| `terminal_ttl`            | 24h                                           | An issue is refreshed until this long after it closes.                                                                        |
| `expiry`                  | 168h (7 days)                                 | An issue is evicted this long after it closes.                                                                                |
| `tracked_set_alert_size`  | 55                                            | The tracked-set size the alert fires over (the rule renders from it).                                                         |
| `settle_timeout`          | 30s                                           | How long a change waits for its groups before it is recorded anyway.                                                          |
| `change_log_retention`    | 336h (14 days)                                | How long change rows are kept.                                                                                                |
| `consumer_stale_after`    | 168h (7 days)                                 | A cursor not seen for this long is dropped.                                                                                   |
| `change_body_cap`         | 4 KiB                                         | Cap of a recorded change body.                                                                                                |
| `fill_horizon`            | `summary_ttl`                                 | A short batch is topped up with entries due within this horizon.                                                              |
| `batch_size`              | 74                                            | Issues per background `pjira` search.                                                                                         |
| `workers`                 | `concurrency`                                 | Scheduler workers.                                                                                                            |

Durations are Go duration strings. The state directory holds `store.sqlite`, `sock`, `daemon.lock`, `events.jsonl`,
`daemon.log.jsonl` and `client.log.jsonl`. The profiler is off unless `PG_CONNECTOR_ISSUE_JIRA_PPROF_ADDR` is set (the
launchd entry sets it to `<state_dir>/pprof.sock` unless `jira.pprof.enable` is false).

### Operational notes

- **Read before you watch.** A query declared `watched` marks its members watched. Its first complete run is a baseline
  (the members become watched, no row is appended); every later member is one `added` row. A query flipped from
  unwatched to watched therefore emits one `added` row per member already known to be open (the late-watch burst), so
  read the known open members of a query (`list`) BEFORE flipping it, and be ready for that burst on the feed.
- **A moved-aside store loses flags and baselines.** A corrupt store, or one whose migration fails, is moved aside with a
  timestamp and the daemon starts empty; a store newer than the binary is refused (exit 3) and left untouched. Nothing
  restores watched flags: the members of a watched query become watched again at that query's next run, as a baseline
  run, and a one-off `watch` is not restored. The store identity changes, so every cursor's first poll answers
  `cursor_expired:`.
- **`pjira` needs an absolute path and its own environment.** The daemon execs `pjira` ONLY by the absolute `pjira_path`
  and gives it ONLY `pjira_env`: launchd supplies no `PATH`, and the daemon never inherits the process environment, so
  anything `pjira` needs (a credential or config location) MUST be in `pjira_env`. The client's writes are the
  opposite: they run under the CALLER's environment.
- **Token handoff (opt-in).** With `token_link` unset the daemon reads no keychain and writes no file (and `pjira`
  runs its own credential command per launch). With it set, the daemon reads the token from the login keychain ONCE at
  start, writes it to an owner-only file in an owner-only subdirectory of the per-user temp directory (`TMPDIR`, which
  launchd supplies per job and the daemon reads once at start), and makes `token_link` (inside `state_dir`) a symlink
  to that file. `pjira` is configured, outside this daemon, to read its token through `token_link` (the nix module's
  `jira.tokenFile` is the one value both the daemon config and that `pjira` config render from). The daemon removes the
  file and the link on shutdown and any leftover at the next start. A 401 from `pjira` re-reads the keychain; an
  unchanged token marks the daemon degraded for auth (`token_rejected`); the daemon then rechecks with one authenticated
  probe (`pjira auth-status`, through the request rate cap) 5 min, 15 min and 1 h after the latch, then hourly, re-reading
  the keychain first so a rotated token is picked up. A successful probe clears the degraded state without a restart; a
  failed one keeps it and schedules the next. Each probe is logged (`token_probe`: attempt, result, next probe time).
  `token_unavailable` keeps its 1, 2 and 5 minute keychain retries and `token_file` its keepalive retry, then both wait
  for a restart. The token never appears in config, logs, metrics or process arguments.
- **Budget.** The request rate and concurrency are internal and conservative, and the origin's own rate-limit reading
  is an input (bead `pg2-doihln`). `pjira` conveys it on stderr, one `pjira-ratelimit: ` line of compact JSON per
  response that carried a header (`status`, and when present `limit`, `remaining`, `near_limit`, `retry_after_seconds`,
  `reset`, `reason`; the last line of a run is the freshest; the owner's format is `pjira`'s README, "Rate-limit
  headers"). The daemon takes each reading from every run, a 429 included, and keeps it out of the failure text. A
  `pjira` that predates the lines, or a tenant that sends no header, gives no reading: nothing changes, nothing fails.
  Four things follow from a reading:
  - **The floor.** `rate_reserve_requests` (default 20) is the Jira analogue of the GitHub daemon's
    `rate_reserve_points`. Its unit is requests remaining of the burst window (Atlassian meters API-token traffic per
    second, not by the hourly points quota), and the governor refuses a request of EVERY class (background and
    interactive, as the GitHub reserve does) when the estimated remaining, less the requests already in flight, less
    this one, would fall below it. The estimate is the last reading less what the daemon has spent since; a reading is
    in force for one burst window (1 second) after it was taken, or until the reset a 429 stated when that is later,
    and then the bucket counts as full again, so a refusal lasts at most that long and its `RetryAt` is the end of it.
    A background refusal holds that class group until then; an interactive one is answered stale where the store holds
    content, and otherwise `unavailable` naming `below reserve`. A reading with no `remaining`, and one whose `limit` is
    at or below the floor (enforcing it would refuse everything), is shown but never enforced. The reading is the last
    response's, whichever endpoint it came from (the two endpoints the daemon uses have separate counters in
    Atlassian's text), so the floor is one bucket's approximation, not a per-endpoint one.
  - **The pause.** A 429 that states `Retry-After` pauses background work for at least that long (it is a minimum
    delay); the first pause is the stated delay, doubled with jitter on each consecutive 429. Without it,
    `default_pause` applies as before. Interactive calls made during the pause are refused and stored content is
    served stale where there is some.
  - **The metrics and the status op.** `origin.remaining`, `origin.limit`, `origin.near_limit` (1 or 0),
    `origin.reset` (Unix time of a stated reset), `origin.floor`, `origin.headroom` (remaining less the floor; negative
    means the floor is breached) and `origin.reading_age_seconds`, in the `pg_connector_issue_jira_*` catalog. They
    report the last reading only while it is no older than 5 minutes (a quiet daemon drops out instead of latching an
    old breach), and a key the reading did not carry is unreported, not 0; `origin.floor` always reports. The `status`
    op carries the same in its `rate_limit` block (`floor`, `limit`, `remaining`, `near_limit`, `headroom`,
    `below_floor`, `reset_at`, `reason`, `last_status`, `reading_age_seconds`), and a reading below the floor makes
    the report degraded. Each origin row of `events.jsonl` carries the origin's `remaining` after the call.
  - **The alert.** `pg-conn-jira-below-floor` (warning) fires when the 10-minute mean of `origin.headroom` is below 0
    for 5 minutes: the shared tenant, not this daemon, is using the burst allowance. One dip is the floor working and
    does not fire. A deployment that passes its own `--rule-uid` list to the router probe MUST add the uid.

  Background work spends at most `floor(request_rate_per_second x 0.9)` requests per second (1 with the default rate of 2,
  4 at the rate of 5 the operator set), however many `workers` there are: a worker whose request the budget refuses only
  because another worker's request is in flight retries when that request finishes, so the background throughput is that
  cap, not one request per 30 s. A `workers` value above the cap logs one `workers_over_background_cap` warning at
  start-up, in `daemon.log.jsonl`, naming `workers`, `background_cap` and `request_rate_per_second`; raise the rate or
  lower `workers` to silence it.

- **Why the floor is 20, and what the daemon's share is.** Atlassian's documented burst limit for GET and POST is 100
  requests per second per tenant per endpoint, and `X-RateLimit-NearLimit` turns true below 20% of capacity, that is
  below 20% x 100 = 20 requests. The floor is that same point: the daemon stops spending when Atlassian itself starts
  to say the tenant is near its limit, so the two signals agree. The daemon's own cap is 5 requests per second (5 / 100
  = 5% of the limit), so even if the reading it holds is a full second old, the daemon alone cannot take the remainder
  below 20 - 5 = 15 requests, 15% of the limit, which stays with the tenant's other users. A lower floor (10) would
  leave the daemon spending until the tenant is within 10% of a 429; a higher one (50) would stop it at ordinary
  tenant load, 100 - 50 = 50 requests used by others.
- **Refresh cadence and the request budget.** The defaults were slowed (bead `pg2-doihln`) because Jira consumers do
  not need the GitHub daemon's one-minute freshness; a change to a watched issue now reaches the feed within one
  `summary_ttl` (5 minutes) instead of one minute, and `show` with `fresh` is unaffected. Both kinds of knob
  changed: the per-group windows (`summary_ttl` 60s to 5m, `detail_ttl` 10m to 30m, `detail_max_age` 30m to 90m, each
  kept at its old ratio to its neighbour) and the default of the per-query window (`query_ttl_default` 120s to 5m).
  `query_ttl.<name>` is unchanged: it still overrides the default for one query, and none is added. The steady demand
  with the 196 tracked members and `batch_size` 74, in requests per second:

  | Source                | Before                                 | After                                  |
  | --------------------- | -------------------------------------- | -------------------------------------- |
  | summary (batched)     | ceil(196 / 74) / 60 = 3 / 60 = 0.0500  | 3 / 300 = 0.0100                       |
  | detail, floor         | 196 / 1800 = 0.1089                    | 196 / 5400 = 0.0363                    |
  | detail, ceiling       | 196 / 600 = 0.3267                     | 196 / 1800 = 0.1089                    |
  | **total, floor**      | 0.0500 + 0.1089 = 0.1589               | 0.0100 + 0.0363 = 0.0463               |
  | **total, ceiling**    | 0.0500 + 0.3267 = 0.3767               | 0.0100 + 0.1089 = 0.1189               |
  | share of the cap of 5 | 0.1589 / 5 = 3.2% to 0.3767 / 5 = 7.5% | 0.0463 / 5 = 0.9% to 0.1189 / 5 = 2.4% |
  | per configured query  | P / 120                                | P / 300                                |

  The detail floor is one re-pull per issue per `detail_max_age` (an unchanged `updated` token extends the stored
  detail up to the maximum age), the ceiling one per `detail_ttl` (every issue changing each time). P is the pages one
  query run takes (`ceil(members / page size)`), so each query adds P / 300 requests per second, which is 2.5 times
  fewer than P / 120. Summing the floor of the table, the total fell by a factor of 0.1589 / 0.0463 = 3.4, and the
  ceiling by 0.3767 / 0.1189 = 3.2. Both ceilings are far inside the background cap of floor(5 x 0.9) = 4 requests per
  second (0.1189 / 4 = 3.0%) and the documented limit of 100 (0.1189 / 100 = 0.12%).

- **Closed issues.** An issue is stamped closed when it reaches the done status category, is refreshed until
  `terminal_ttl` after that and evicted `expiry` after it (the flag goes with it); a reopen clears the stamp.

### Callers and `unavailable` (audit before the registry flip)

`INV-JIRA-ERR-1` requires every caller to treat `unavailable` (daemon down, or a `migrating:` message) as retryable.
This is the record of the caller audit the client package doc (`cmd/pg-connector-issue-jira/internal/client/doc.go`)
points at. Scope: every caller in this repository of the umbrella's `issue` verbs, of the adapters that wrap them, and
of the prompts and skills that name them; callers in other repositories were read only. The wire code reaches a caller
as an exit code classified by the wire error (`3` for `unavailable`) plus an `error.code` in the body on a targeted verb, and as a `degraded` `sources[]` row (exit `5` or `3`)
on a fan-out verb, so a caller MUST read the body, not the exit code, to tell it from other failures.

**Retryable as built (no change needed).**

| Caller                                                                                                   | How it retries                                                                                                 |
| -------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------- |
| umbrella `changes` forward (`cmd/pg-connector/changes_forward.go`, `forwardChangesOne`)                  | The source is degraded, nothing is delivered and nothing is acknowledged, so the next poll redelivers.         |
| umbrella `changes` refresher and ledger refresh (`changes_refresher.go`, `ledger.go`)                    | The pass stops and leaves the ledger untouched; the next pass retries.                                         |
| umbrella `issue show`/`list` (`cache_dispatch.go`, `fanout.go`)                                          | The answer is passed through (`unavailable`, or a degraded row); the cache fallback is off for this backend.   |
| `pg-desk` sync (`internal/sync/retry.go`, `Classify`)                                                    | `unavailable` is transient: exponential backoff, bounded, then marked exhausted.                               |
| `pg-desk` refresh and reconcile (`internal/changes/refreshclass.go`, `internal/pipeline/pipeline.go`)    | Class `transient`; reconcile defers the candidate up to three passes.                                          |
| `pg-desk` gather and `changes` (`internal/gather`, `cmd/pg-desk/changes.go`)                             | A failed input degrades the run; a failed list leaves the entity different, so the next call finds it again.   |
| `pg-router-source-pg-connector`, `pg-router-source-pg-desk` (`exec.go`, `changes.go`)                    | A failed poll exits `1` with nothing on stdout; `pg-router` backs the source off and polls again.              |
| `pg-router` handler retry (`internal/orchestrator/retry.go`)                                             | A failure text carrying `unavailable` is retried with backoff.                                                 |
| `pg-decider` `pr-change` hydrate stage and apply writes (`internal/prchange/class.go`, `internal/apply`) | Transient classes carry the router's `unavailable` word; a failed write is a partial run the next run retries. |

**Not reachable by the Jira backend (pinned to the beads backend, or beads-only).** `pg-router-probe`, `ccpool-probe`,
`pg-rescue` (`internal/beadhandler`), `work-report` writes (`internal/degraded`), `hand-to-human` (it deliberately does
not retry, but only a beads tracker is its target), and the escalation prompts, which pass `--backend` on every call.
They MUST keep passing `--backend`: an unpinned id-keyed read is the case below.

**Callers that treat `unavailable` as terminal.** One caller still does; the other two named by the first audit were
re-checked against the current code (bead `pg2-2qyyh.3.22`) and retry. Callers MUST retry `unavailable` (a degraded
run, retried), and there is NO local `not_found` shortcut for a non-Jira id (operator ruling, Phillip, 2026-10-25, bead
`pg2-962xg`: the Jira client answers `unavailable` for every read while its daemon is down, and options (a), (b) and
(c) of the first audit were declined).

1. **Unpinned id-keyed reads of an id the Jira backend does not own.** The umbrella's try-each resolution
   (`dispatchTargetedFor`, `dispatchShowWithCacheOpts`) stops at the first answer that is not `not_found`
   (`INV-REG-2`), so with the Jira daemon down or migrating an unpinned `issue show|children|deps <bead-id>` answers
   `unavailable` for the whole outage instead of reaching a beads backend registered after it. The umbrella is NOT to
   change; the callers that can meet a non-Jira id either pin `--backend` or retry. `pg-desk` gather (`gatherDeps`,
   `issue deps <bead-id> --full`, no `--backend`) already degrades the run and retries it. Still terminal, tracked by
   bead `pg2-kwjze2` (`umbrella try-each treats unavailable as terminal (retry required)`; code and prompt changes
   belong to it).
2. **`pg-decider` work-item lookup** (`internal/apply/lookup.go`, `ReadLookup`). Already retries: a `lookup-unavailable`
   exit `4` maps to the retryable class `transient` (exit `32`, `internal/prchange/class.go`, `internal/prchange/run.go`),
   whose failure line carries the router's `unavailable` word, and `docs/behavior/pg-decider/pr-change.md` states it.
3. **`work-report pull`** (`internal/pull/pull.go`). Already retries: a `degraded` row whose reason is a deadline or
   the umbrella's `scriptout: unavailable: ...` is retried once in the run (`isDeadlineReason`, `isUnavailableReason`).

The manual acknowledgement a feed consumer uses is built: `<type> changes --no-ack` forwards and writes the answer
but sends no `changes_ack` (a source whose position lives in the umbrella's own ledger is reported `disabled`, and the call
fails `invalid_argument` when every queried backend is such a source), and `<type> changes-ack --consumer C [--query Q]
--next-seq N [--backend B]` sends the acknowledgement and prints the backend's own answer unchanged (`pr`, `ci`, `issue` and
`calendar`; behavior: `INTF-WIRE-ACK-1`, `INTF-WIRE-ACK-2`). The `pg-desk` feed consumer that uses them
is built (`pg-desk issue changes`); it retries on `unavailable` and does not acknowledge a poll that failed.

## Profiling (pg-connector-github)

The `pg-connector-github` daemon (`serve` only, never `pr`, `ci` or `status`) can expose Go's runtime
profiler (`net/http/pprof`) for diagnosing CPU or memory use. It is off unless
`PG_CONNECTOR_GITHUB_PPROF_ADDR` is set; with it unset the daemon opens no listener. This variable is
an operator diagnostic, not a setting: no config key reads it, and it is the one environment variable
the daemon reads besides the five config overrides. The launchd agent sets it by default
(`phillipgreenii.programs.pg-connector.github.pprof.enable`, default `true`) to the unix socket
`$XDG_STATE_HOME/pg-connector-github/pprof.sock` (resolved to the absolute path by the Nix module),
created with mode `0600`. The implementation is the shared package
`github.com/phillipgreenii/x/pprofserver`.

`go tool pprof` cannot dial a unix socket, so fetch the profile with `curl`, then read the file:

```bash
SOCK="$XDG_STATE_HOME/pg-connector-github/pprof.sock"
curl --unix-socket "$SOCK" 'http://pprof/debug/pprof/profile?seconds=30' -o cpu.pb.gz
go tool pprof -top cpu.pb.gz
```

Do not send SIGQUIT to get a goroutine dump: this daemon traps only SIGTERM and SIGINT, so on SIGQUIT
the Go runtime dumps goroutines and exits. Fetch `http://pprof/debug/pprof/goroutine?debug=2` over the
socket instead.

The runbook `docs/go-daemon-profiling-runbook.md` in `phillipg-nix-repo-base` is the authoritative
home of how to capture and read a profile. The listener accepts only an absolute socket path or a
loopback `host:port`; any other value is refused with a line on stderr and the daemon keeps running.

## Backend PATH for pg-wrap specs (HM module)

The umbrella execs every Tier-2 backend by BARE name, so whoever runs `pg-connector` under a strict
base environment (`PATH=/usr/bin:/bin:/usr/sbin:/sbin`, as a pg-wrap spec gives) must put the backend
bin directories on `PATH` itself. The home-manager module exposes them as a read-only function,
`phillipgreenii.programs.pg-connector.lib.backendBinDirs`:

```nix
# { includeSelf ? false } -> [ "<store>/bin" ... ]
let
  connector = config.phillipgreenii.programs.pg-connector;
in
lib.concatStringsSep ":" (connector.lib.backendBinDirs { includeSelf = true; } ++ [ "/usr/bin" "/bin" ])
```

It lists the `bin` directory of every backend the module installs (the `pg-connector-*` Tier-2
backends, plus `pg-connector-github` when `github.enable` is set); `includeSelf = true` puts the
umbrella's own `package` first. The helper reads the same `backendPackages` list that feeds
`home.packages`, so a new backend added to that list reaches every spec with no edit. The helper names
no consumer tool (`bd`, `pjira`, `claude` stay with the consumer). `test-pg-connector-home-rendering`
(`tests/pg-connector-home-render.nix`, `backendBinDirsCases`) fails when a package reaches
`home.packages` without being in the helper, and when `backendPackages` differs from the pinned
`expectedBackendNames` list in the same test file (so a backend dropped from `backendPackages` is
caught too). Adding or removing a backend therefore means editing both lists in one change; the
failure message names the backend and the file to edit.

## Versioning

Per-source content digest (this repo's own "Versioning of Custom Packages" convention):
`mkGoApp` stamps `main.Version`. Refresh third-party deps with
`go mod tidy && nix run github:nix-community/gomod2nix -- generate`.

## Tests

```bash
cd packages/pg-connector
go test ./...
```

That is the UNIT tier: what the commit-time `run-unit-tests` hook, `pg-hooks run pre-land` and
`nix build .#checks.<system>.pg-connector-go-tests` run. `nix build .#pg-connector` alone only
compiles `cmd/pg-connector` and does not exercise every backend's own tests.

### Integration tier (on demand)

A test that starts the real daemon (`servetest.NewDaemon`, `StartDaemon`, `Binary`), builds or runs
a binary as a subprocess (`go build`, `go vet`, `go test -c`, an `exec.Command` of a built binary),
or needs a real external tool (`bd`, `dolt`, `tmux`, `ccpool`) is NOT a unit test (operator ruling,
2026-10-26: "the integration tests are taking way too long. they should not be running as typical
unit tests and in typical unit test situations like commit or landing"). Its file carries
`//go:build integration`, so the unit tier does not compile it. The `contract` tag (real `bd`, real
credentials) is a separate on-demand tier excluded the same way. The tag was chosen over an
environment switch (the load test's `PG_CONNECTOR_LOAD_TEST`) because it keeps the tests out of the
unit build entirely, it is the mechanism `pg-test-runner` already registers (`integration` is one of
its non-unit labels, so the hook excludes it with no runner change), and a per-file tag splits a
package test by test, which a package-level `TestMain` gate cannot.

Run it when the daemon, the umbrella or a connector's wire contract changes:

```bash
nix build .#integration-checks.pg-connector-integration-tests   # runs exactly the tagged tests, under -race, 60m; not part of any hook or land gate
# or, from packages/pg-connector (all tests of every package, tagged ones included):
nice -n 10 go test -p 4 -count=1 -tags integration ./...
# or one package:
nice -n 10 go test -p 4 -count=1 -tags integration ./cmd/pg-connector-github/internal/serve/
```

Classification is per test, not per package: a pure-logic test next to a daemon test stays in the
unit tier, in an untagged file. `TestUnitTierHasNoIntegrationTests` (`cmd/pg-connector/unit_tier_guard_test.go`, unit tier, with its fixture tests; like `TestGHExecChokePoint` and `TestBackendFilesetCoversImports` it scans the whole module but is kept cheap: a file is parsed only when its text can carry a finding, the parses run in parallel, and `go/build` results are memoized across backends, about 0.2 s without `-race` and under 1.5 s with it)
fails when an untagged test file starts the daemon, execs a built binary or Go tool, or execs a real
external tool, and `nix build .#checks.<system>.pg-connector-integration-tests-gating` proves against
the real `go` tool that the tag splits every integration package and that both builds vet. A fast
single-process test is a unit test even when it is real (a `git` fixture repo, an in-process serve
loop, the re-exec-the-test-binary helper process).

**Second-registration tier (on demand).** The shared connector-daemon tests (`engine`, `enginetest`,
`query`, `feed`, `feedop`) run over two registrations of invented names (`enginetest/vocab`). The
second run re-executes each package test binary, so it is not a unit test: `TestWholeSetOverASecondRegistration`
sits in a `second_registration_test.go` file tagged `//go:build secondregistration`, and the unit
tier runs the set over the first registration only. Run the second one when a vocabulary-sensitive
test, the vocab table or one of those packages changes:
`nix build .#checks.<system>.pg-connector-second-registration` (not part of any hook or land gate),
or `go test -tags secondregistration -run '^TestWholeSetOverASecondRegistration$' ./pkg/connectord/...`.
The check fails if the unit tier lists that test, if the tagged build does not, or if it does not report PASS.

**Live-API contract tests (on demand).** `cmd/pg-connector-alert-pagerduty/internal/contract_test.go`
(`//go:build contract`) calls the real PagerDuty REST API with the operator's own key (Keychain
service `pd-schedule-manager`, account `pagerduty-api`, or `PAGERDUTY_API_TOKEN`), so it can run
only where a person started it: not in a build sandbox, not from a hook or a land gate. It proves the
key resolves and is accepted, a bogus key is `unauthenticated`, the incident and alert JSON still has
the shape `client.go` decodes, every alert severity PagerDuty sends is one of critical, error, warning
or info, and the backend's mapped severity agrees with the raw alert severities it reports in
`extensions.pagerduty.alert_severities`. A missing key fails the run loudly. Run it when the
PagerDuty backend or its mapping changes, or to confirm the API still behaves as assumed:

```bash
nix run .#pg-connector-contract    # the whole contract tier
# or just this suite, from packages/pg-connector:
go test -tags contract -count=1 -v ./cmd/pg-connector-alert-pagerduty/internal/
```

`checks.<system>.pg-connector-integration-tests-gating` vets the contract build, so the file keeps
compiling even though nothing runs it automatically.

A daemon a test starts MUST NOT outlive the test process (bead `pg2-qupkv0`: `t.Cleanup` does not
run when the test binary is killed by a timeout or SIGKILL, so daemons were orphaned for days). Every
`pg-connector-github` and `pg-connector-issue-jira` binary the daemon's `servetest` harness builds,
and the re-exec'd serve in each `main_test.go`/`serve_test.go`, carries the link-time serve hook
`parent_watch=250ms`: the daemon polls its parent pid and drains like a SIGTERM when it changes
(`parentwatch.ExitWithParent` in `pkg/connectord/parentwatch`, shared by both daemons; bead
`pg2-krpw80` wired the Jira one). Shipped builds never set the hook, so a deployed daemon is
unaffected. A new test that starts a daemon by another route MUST build it through
`servetest.Binary` (or add `servetest.ParentWatchHook` to its `serveHooks`).
`TestDaemonExitsWhenItsParentIsKilled` (integration tier, one per daemon's `servetest` package) is the
regression test.

The scheduler/governor/change-engine load test
(`cmd/pg-connector-github/internal/loadtest`) is NOT part of that run. It simulates nineteen
minutes of fake time over 150 pull requests and takes tens of minutes under `-race`, so it is an
on-demand load test, not a unit test (operator ruling 2026-10-25): the package's `TestMain` skips
every test in it unless `PG_CONNECTOR_LOAD_TEST=1`, so `go test ./...`, `go test -short`, the hooks
and `pg-connector-go-tests` leave it out (as they do the integration tier above). Run it by hand when the scheduler, governor or change
engine changes:

```bash
nix build .#integration-checks.pg-connector-load-test     # fails if a scenario fails; not part of any hook or land gate
# or, from packages/pg-connector:
PG_CONNECTOR_LOAD_TEST=1 nice -n 10 go test -p 4 -count=1 -race -timeout 60m ./cmd/pg-connector-github/internal/loadtest/
```

`nix build .#checks.<system>.pg-connector-load-test-gating` is the cheap regression guard that the
opt-in gate still skips by default and runs when opted in.
