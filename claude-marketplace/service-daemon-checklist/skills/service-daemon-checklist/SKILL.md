---
name: service-daemon-checklist
description: >-
  Use before registering ANY new background service in this workspace's nix-darwin/NixOS/
  home-manager configuration: a `launchd.daemons`/`launchd.user.agents` entry, a
  `phillipgreenii.system.launchdServices.{daemons,userAgents}` registration, or a
  `systemd.services` entry. Walks through the eight-question authoring checklist before the
  registration is written — process identity (does it show its own name, not `bash`), log
  collection (otel `logSources`), log rotation (`manageLogs`), metrics/alerts, liveness
  alerting (`launchdHealthCheck`, `checkMode` for periodic jobs), restart-on-change, and
  cross-platform (Linux/`systemd`) support. Fires on intents like "add a new launchd service",
  "register a daemon", "create a LaunchAgent/LaunchDaemon for X", "add a systemd service", "wire
  up phillipgreenii.system.launchdServices", or any nix-darwin/NixOS module change introducing a
  new background process that should keep running. Do NOT use for debugging or modifying an
  EXISTING already-registered service that's misbehaving (that's ordinary troubleshooting, not
  an authoring checklist), for generic launchd/systemd conceptual questions unrelated to
  authoring a new registration, or for the beads/dolt server specifically (that has its own
  dedicated `beads-dolt-doctor` skill).
---

# Service/Daemon Authoring Checklist

Before writing any new `launchd.daemons`/`launchd.user.agents` entry, a
`phillipgreenii.system.launchdServices.{daemons,userAgents}` registration, or (once it exists) a
`systemd.services` entry, work through the eight questions below in order. Each one either names
the mechanism that already answers it, or states plainly that no mechanism exists yet for it —
skipping a question on the assumption that "the default is probably fine" is exactly the failure
mode this checklist exists to catch: the 2026-09-24 disk-full incident (`pg2-jw8ji`) traced back to
question 3 being skipped on a continuously-logging service.

**The canonical, load-bearing version of this checklist lives in `docs/service-daemon-checklist.md`
of the flake that declares `phillipgreenii.system.launchdServices` (the "launchd-services flake";
find it with `rg -l launchdServices` under the workspace root).** Read that file directly for the exact option names, file
paths, and worked reference examples (`ollama-probe`, `zr-local-proxy-probe`, `ccpool-reap`) — this
skill is a trigger + summary, not a fork of that content. If the underlying mechanisms change,
update the canonical doc, not this skill's body.

## The eight questions

1. **Does the process show its own name, not `bash`?** Register through
   `phillipgreenii.system.launchdServices.{daemons,userAgents}`
   (the launchd-services flake's `lib/options/launchd-services.nix`,
   `darwin/system/launchd-services.nix`). The default `script` wrapper is a shell script, so the
   FIRST loaded Mach-O image is `bash` — fine for most services, but macOS TCC's
   responsible-identity resolution for a personal-information consent prompt (Calendar/Contacts/
   etc.) keys on that first image, not on whatever the script later `exec`s. If this service will
   ever request such a permission, set `execPath = "${pkg}/bin/<name>";` instead of `script`
   (the launchd-services flake's ADR 0054) — mutually exclusive with `script`. An `execPath` USER
   AGENT may still set `manageLogs.enable = true` (hourly rotation only, no startup rotation;
   launchd-services flake ADR 0056); an `execPath` DAEMON that has log files MUST set `manageLogs.enable = false` (it gets
   neither rotation path, so the now-default-on option is an evaluation error).

2. **Will its logs be collected by otel?** Declare a
   `phillipgreenii.observability.logSources.<name>` entry (the observability flake's ADR
   0038, `darwin/modules/observability/registration.nix`) if this service emits a structured
   JSONL log worth shipping to Loki. This is a SEPARATE, manually declared registration from
   `launchdServices` — nothing wires it automatically, so you must add it yourself. A service with
   nothing worth shipping (e.g. a shared log-rotator daemon) can skip this, but make that a
   deliberate decision, not an oversight.

3. **Do its logs rotate?** Automatic: `manageLogs.enable` defaults to `true` on every
   `launchdServices` entry (launchd-services flake ADR 0056, pg2-27nja), so do nothing unless the tool cannot
   tolerate copy-truncate rotation. Bounds `StandardOutPath`/`StandardErrorPath` at a size threshold with a
   retained archive count, both at startup and — for user agents — via an hourly shared rotator.
   A service with no log files is a no-op. Opt out with `manageLogs.enable = false;` plus a one-line
   justification in the service's own module only when the tool truncates its own log with
   `exec >file`, tails it by byte offset, or a `logSources` glob would match the `<file>.<n>`
   archives.
   `execPath` user agents and Home-Manager-scoped agents (primary user) get the hourly pass only,
   with no startup rotation (launchd-services flake ADR 0056). Requires the log path to be STATIC at nix eval time. **This is the mechanism the 2026-09-24
   disk-full incident (`pg2-jw8ji`) existed to close** — a service that skips this and logs
   continuously WILL eventually fill the disk.

4. **What metrics/alerts does it need?** No generic mechanism answers this — it's inherently
   service-specific. Decide explicitly: what (if anything) it exports on `/metrics` and whether
   something already scrapes it; what Grafana panel(s)/dashboard would make its health legible at
   a glance; and what alert rule(s) beyond the generic "is it running" liveness check (question 5)
   it needs. Don't skip this by assuming the liveness check is enough — it only proves the process
   is running, not that it's doing its job correctly.

   **Grafana's 40-character UID limit.** Every alert-rule `uid`, and every contact-point receiver
   `uid`, MUST be at most 40 characters (counted in bytes). Grafana rejects a longer one and then
   refuses to start at all (2026-10-13: a 42-character rule UID crash-looped Grafana and aborted the
   apply). A rule `uid` MUST also be unique across every file registered in
   `phillipgreenii.observability.alertRuleFiles`. Write the UID to fit: a short descriptive slug, or
   a hashed UID when it is built from variable parts. Two guards catch a violation, and neither
   replaces counting the characters when you write the UID:
   - **Commit time:** the shared `check-grafana-alert-uids` pre-commit hook (nix-repo-base, bead
     `pg2-hlxmkk`) runs over `grafana/alerting/**/*.{yaml,yml}` (promtool `rule-tests*/` fixtures and
     `*.test.yaml` files are skipped). It rejects a rule UID over 40 characters, a rule UID repeated
     within one file, a receiver UID over 40 characters, and a file that does not parse. It does NOT
     check duplicates across files, and it does not see an alert file kept outside a
     `grafana/alerting/` directory, so put a package's alert YAML under `grafana/alerting/`. A clone
     picks the hook up only after its hook bundle is rebuilt: `pg-hooks status --porcelain` reports
     `state=stale` until then.
   - **System build:** the observability funnel validator `validate-grafana-alerting-uids`
     (nix-support-apps `darwin/modules/observability/alerting-validate.nix`, run from
     `alerting.nix`) fails the build, naming the file and UID, for a rule UID over 40 characters or
     repeated across any `alertRuleFiles` entries, and for a receiver UID over 40 characters in
     `notificationFiles`. It is the backstop for every producer in every repo, but it fires only
     when the whole system is built.

5. **Does it alert when it isn't running?** For anything registered via `launchdServices`, the
   watch-list is automatic — `phillipgreenii.observability.launchdHealthCheck`
   (the observability flake's `darwin/modules/observability/launchd-health.nix`) derives
   it, exports Prometheus metrics, and renders Grafana alert rules. Getting INTO that watch-list
   correctly still needs two things: classify periodic jobs correctly (a `StartInterval`-triggered
   job that exits between runs needs `checkMode = "periodic"`, or the activation-time check
   misreads the gap between runs as a failure), and override `healthCheckTimeoutSeconds`/
   `bootstrapSettleSeconds` if this service's startup is slower than the 10s default.

6. **Does it restart when its binary or config changes?** Automatic, for anything registered via
   `launchdServices` — the helper embeds the wrapper's own store-path hash into the plist, forcing
   nix-darwin's bootout/bootstrap on every rebuild that changes it. No action needed.

7. **Does it need to run on Linux too?** No implementation exists yet. The option API is
   nominally cross-platform (`phillipgreenii.system.launchdServices` is declared for every
   platform), but the IMPLEMENTATION is darwin-only — setting these options on NixOS is a silent
   no-op. If this service genuinely needs to run on Linux, that's new design work (a
   `systemd.services`-backed implementation of the same option API), not something to build ad
   hoc for one service. Ask first whether that work already exists on the operator's other
   (Linux) machine before starting it.

8. **Which scheduling band does it run in?** Personal ADR 0063. A job _serves_ when another
   process waits on it for an answer (a scrape, an RPC or HTTP call, a webhook, an OTLP push, a
   reverse-proxied port, a launchd `Sockets` or `MachServices` endpoint). A serving job MUST NOT
   run at `ProcessType = "Background"` (unset equals Standard) unless the operator decision is
   recorded in `backgroundBand.decision` (CR-2 form, no bead id). Push heavy work to
   `/usr/sbin/taskpolicy -b` children or a separate Background client job. Every Background job
   MUST declare `backgroundBand = { serves; reason; }` (registry entry) or
   `phillipgreenii.system.launchdServices.rawBackgroundBands.<label>` (raw job), with a one-line
   reason.

## When this doesn't fully apply

- A NEW otel-stack service currently inherits log rotation from the observability flake's
  `mkServiceWrapper.nix` startup-rotation preamble instead of `manageLogs`, because the migration
  of the otel-stack services themselves onto `launchdServices` hit a recursion bug and hasn't
  landed yet. Questions 1, 2, 4, and 6 still apply to such a service normally; see the canonical
  doc's status note under question 3 for the detail.
- This checklist covers the launchd/nix REGISTRATION layer only, not the service's own
  application-level correctness, nor the `keepAlive`/`RunAtLoad`/`launchOnlyOnce` choice for a
  service that isn't periodic in the question-5 sense (see the option docstrings in
  `lib/options/launchd-services.nix` directly for that).

## References

- The launchd-services flake's `docs/service-daemon-checklist.md` — the full checklist, kept
  current; read it for anything this summary abbreviates.
- The launchd-services flake's ADRs 0049, 0051, 0054 — stable-path indirection, off-PATH
  wrappers, `execPath` native-exec mode.
- The observability flake's ADR 0038 — observability app registration and JSONL logging.
