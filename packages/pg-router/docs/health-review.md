# pg-router weekly health review procedure

The recurring pg-router health review verifies the router and ccpool from raw state, records one
verdict per section as it goes, and turns everything it cannot determine into follow-up beads. The
key words MUST, MUST NOT, SHOULD and MAY are used as in RFC 2119.

The review runs weekly. The automated defer of the recurring review bead is capped at one day, so a
run before the weekly date only re-defers the bead with a one-line comment; the full review runs on
or after the weekly date.

## Rules

1. **Snapshot first.** The reviewer MUST start by running `pg-router-health-snapshot` and MUST read
   the file whose path it prints instead of gathering state itself. The reviewer MUST NOT re-run
   the reads the snapshot already holds, and MUST NOT trust `pg-router status` as evidence. A
   section whose status is `denied: <reason>` MUST be reported as such, never as healthy.
2. **One comment per section.** After each section (`core`, `host`, `listeners`, `ccpool`,
   `beads`, `alerts`, in that order) the reviewer MUST write ONE bead comment on the review bead
   holding that section's verdict and its evidence before starting the next section, so a wrap-up
   keeps every finished section. The last comment is the roll-up: the overall verdict, a
   comparison against the prior review's open items, the defects filed, and the list of
   undetermined items.
3. **One bead per undetermined item.** Every item the review cannot determine MUST become its own
   small bead at the end of the run. The title MUST name the item and its section; the body MUST say
   what was tried and what blocked it. The reviewer MUST run `bd search` first and MUST NOT file a
   duplicate of an open bead. If the run ends before the beads are filed, the FIRST action of the
   next run MUST be to file them from the last comment's list.
4. **Wrap-up wins.** On seeing a wrap-up or reminder message the reviewer MUST write the roll-up
   comment and the list of undetermined items first, then stop. It MUST NOT start another section.

## Procedure by section

Each section's verdict is judged from the snapshot file.

- **core**: the daemon `com.phillipg.pg-router-daemon` is alive (`launchctl`, `ps`), listening on
  `:9820` and exporting OTLP to `:4317`, and `events.jsonl`, `queue.jsonl` and `launchd-stderr.log`
  carry recent timestamps. ERROR and warning counts are read grouped by message.
- **host**: load average (informational; there is no load gate) and disk free.
- **listeners**: every listener (`desk-pr`, `desk-issue`, `desk-heartbeat`, `ccpool-probe`,
  `pg-router-probe` and the escalation-triager roles) is dispatching and caught up. Backlog MUST be
  read ONLY from `pg_router_listener_pending{role}` and
  `pg_router_listener_oldest_pending_age_seconds{role}`. The reviewer MUST NOT read
  `pg_router_queue_depth`: it counts retained settled events until expiry and is not a backlog
  signal (see `decisions/observability.md` and "Reading backlog in a health review" in the package
  README).
- **ccpool**: the feedback, worker and review pools are launching real sessions rather than
  erroring (no-plugin-dir, disk I/O, worktree-add and launch-cwd failures). Pool capacity MUST be
  read from the `ccpool_pool_capacity` gauge and the pool state directories; the `pool-capacity.prom`
  file is retired and MUST NOT be consulted. Dead working sessions (state `working`, not live) MUST
  be counted with `ccpool zombies`: one read-only call that prints a JSON array of those rows across
  the default pool and every registered pool, each row carrying its `pool` name. A bare
  `ccpool list` reads only the default pool, which is empty on this host, and MUST NOT be read as
  "no sessions".
- **beads**: open P0 and P1 beads, open `human` beads matching pg-router, ccpool or escalat, and
  open probe-alert beads. The reviewer SHOULD confirm that recent alert-driven beads are being
  investigated and closed with real evidence, not only accumulating.
- **alerts**: firing Grafana alerts, and any alert name present in Grafana but absent from the
  `ALERTS` series in Prometheus, or the reverse.

## Defects found

Each new defect MUST be filed as its own bead, labeled `router-health-2026-10`, and linked from the
roll-up comment as discovered from the review bead. The review bead MUST be re-deferred to the next
review date, with the next due date recorded in its notes.
