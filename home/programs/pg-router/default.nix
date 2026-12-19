{
  config,
  lib,
  pkgs,
  ...
}:
let
  cfg = config.phillipgreenii.programs.pg-router;

  tomlFormat = pkgs.formats.toml { };

  # Every config file handed to the daemon passes the packaged binary's own
  # loader at build time (see checked-config.nix).
  checkedConfigFile =
    (import ./checked-config.nix {
      inherit pkgs;
      inherit (cfg) package;
    }).mkChecked;

  # roles.<name> (pg2-12gr4.10.9): one declaration per role, joined by name
  # through module merging. The submodule's `name` is the attribute name and
  # becomes the rendered [[role]] table's `name`.
  roleModule = _: {
    options = {
      binds = lib.mkOption {
        type = lib.types.listOf lib.types.str;
        default = [ ];
        description = "The event types this role binds (TOML `binds`). Always rendered.";
      };
      enabled = lib.mkOption {
        type = lib.types.bool;
        default = true;
        description = "TOML `enabled`. Always rendered.";
      };
      handler = lib.mkOption {
        type = lib.types.nullOr lib.types.str;
        default = null;
        description = ''
          The role's own adapter: an ABSOLUTE path to the handler executable
          (TOML `handler`). `null` means the role is NOT rendered through
          `roles` (it is skipped from `renderedRoles`), so a consumer can
          declare binds/enabled before choosing an adapter. A relative path
          fails evaluation with an assertion naming the role.
        '';
      };
      config = lib.mkOption {
        inherit (tomlFormat) type;
        default = { };
        description = ''
          The opaque `[role.config]` table handed to the role's handler on
          stdin (any TOML-expressible attrs, e.g. `{ ccpool.actor = "x"; }`).
          Omitted from the rendered table when empty.
        '';
      };
      survivesShutdown = lib.mkOption {
        type = lib.types.bool;
        default = false;
        description = ''
          Rendered as the TOML `survives_shutdown` key; emitted only when
          true (the core defaults it to false).
        '';
      };
      requires = lib.mkOption {
        type = lib.types.listOf lib.types.str;
        default = [ ];
        example = [
          "disk >= OK"
          "git_auth_<remote> >= AVAILABLE"
        ];
        description = ''
          The role's `requires` clauses (TOML `requires`), each
          "<resource> <op> <LEVEL>" against the resource registry. Emitted only
          when non-empty: a role with no clause does not care about any
          resource. The router's config loader compiles and validates the
          clauses; this module only renders them.
        '';
      };
      extra = lib.mkOption {
        inherit (tomlFormat) type;
        default = { };
        description = ''
          Any other `[[role]]` keys, under their TOML spelling (for example
          `extra.retry`, `extra.description`,
          `extra.max_dispatch_retries`, `extra.max_redrives`,
          `extra.redrive_delay`), merged into the rendered table so a
          consumer never has to hand-write a `[[role]]` table for a role it
          also declares here.
        '';
      };
    };
  };

  renderRole =
    name: r:
    {
      inherit name;
      inherit (r) enabled binds;
    }
    // lib.optionalAttrs (r.handler != null) { inherit (r) handler; }
    // lib.optionalAttrs (r.config != { }) { inherit (r) config; }
    // lib.optionalAttrs r.survivesShutdown { survives_shutdown = true; }
    // lib.optionalAttrs (r.requires != [ ]) { inherit (r) requires; }
    // r.extra;

  # Roles with a handler, in attribute-name order (lib.mapAttrsToList sorts).
  renderedRoles = lib.concatLists (
    lib.mapAttrsToList (name: r: lib.optional (r.handler != null) (renderRole name r)) cfg.roles
  );

  resourceModule = _: {
    options = {
      scale = lib.mkOption {
        type = lib.types.listOf lib.types.str;
        example = [
          "PLENTY"
          "OK"
          "TIGHT"
          "EXHAUSTED"
        ];
        description = "The ordered level scale of the resource, best first (TOML `scale`).";
      };
      sensor = lib.mkOption {
        type = lib.types.str;
        description = "The sensor that answers for the resource (TOML `sensor`); a `levelQueries` entry of the same name answers for it.";
      };
      ignored = lib.mkOption {
        type = lib.types.str;
        default = "ANY";
        description = "What silence means for a role with no clause on the resource (TOML `ignored`): \"ANY\" or \"<op> <LEVEL>\".";
      };
      unknown = lib.mkOption {
        type = lib.types.enum [
          "best"
          "worst"
        ];
        default = "best";
        description = "What an absent or expired level reads as (TOML `unknown`).";
      };
      graceFactor = lib.mkOption {
        type = lib.types.nullOr lib.types.float;
        default = null;
        description = "Per-resource stale-grace factor (TOML `grace_factor`); null inherits [levels].grace_factor.";
      };
    };
  };

  renderResource =
    name: r:
    {
      inherit name;
      inherit (r)
        scale
        sensor
        ignored
        unknown
        ;
    }
    // lib.optionalAttrs (r.graceFactor != null) { grace_factor = r.graceFactor; };

  # A level-source query: a command query marked level_source = "<sensor>" whose
  # JSONL output answers for that sensor.
  levelQueryModule = _: {
    options = {
      argv = lib.mkOption {
        type = lib.types.listOf lib.types.str;
        example = [
          "/path/to/pg-router-sensors"
          "host-sensor"
        ];
        description = "The sensor command (TOML `[query.command] argv`); its stdout is JSONL.";
      };
      every = lib.mkOption {
        type = lib.types.str;
        default = "60s";
        description = "The pull period (`trigger.every`).";
      };
      deadline = lib.mkOption {
        type = lib.types.nullOr lib.types.str;
        default = null;
        description = "The per-pull deadline (TOML `deadline`); null keeps the router default.";
      };
      envAllow = lib.mkOption {
        type = lib.types.nullOr (lib.types.listOf lib.types.str);
        default = null;
        description = "Environment variable names the sensor process receives besides the minimal base environment (TOML `env_allow`); null passes the base environment only.";
      };
    };
  };

  renderLevelQuery =
    name: q:
    {
      inherit name;
      type = "command";
      level_source = name;
      trigger = {
        kind = "period";
        inherit (q) every;
      };
      command = {
        inherit (q) argv;
        format = "jsonl";
      };
    }
    // lib.optionalAttrs (q.deadline != null) { inherit (q) deadline; }
    // lib.optionalAttrs (q.envAllow != null) { env_allow = q.envAllow; };

  renderedResources = lib.mapAttrsToList renderResource cfg.resources;
  renderedLevelQueries = lib.mapAttrsToList renderLevelQuery cfg.levelQueries;

  # Shared PG_ROUTER_* Environment-list builder for both systemd units below
  # (periodicDrain's oneshot run-until-idle pass, daemon's long-running
  # `run` core): each spawns a pg-router process needing the same
  # REPO_ROOT/BEADS_PREFIX/CONFIG trio, plus daemon-only INV-LIFE-2
  # gate-path overrides. Kept as one `let` so the two units cannot drift on
  # how they assemble PG_ROUTER_CONFIG's writeText call or the optional-var
  # handling (Task 1.7).
  mkEnvironment =
    {
      repoRoot,
      beadsPrefix,
      configText,
      configFileName,
      handlerConfig ? null,
      handlerCcpoolPool ? null,
      metricsAddr ? null,
      loadBackoffThreshold ? null,
    }:
    [
      "PG_ROUTER_REPO_ROOT=${repoRoot}"
    ]
    ++ lib.optional (beadsPrefix != null) "PG_ROUTER_BEADS_PREFIX=${beadsPrefix}"
    ++ [
      "PG_ROUTER_CONFIG=${checkedConfigFile configFileName configText}"
    ]
    # (The gate-file path variables that used to lead this list are gone: resource
    # levels are generic records in the event log, set with `pg-router level set|clear`,
    # pg2-h63eu. The shared handler command variables are gone too: every role
    # names its own handler in `[[role]]`, pg2-12gr4.10.18.)
    # handlerConfig: threads PG_ROUTER_CCPOOL_HANDLER_CONFIG, the handler
    # participant's OWN launch/isolation config (RepoRoot/
    # BeadsPrefix, --config/PG_ROUTER_CCPOOL_HANDLER_CONFIG in
    # pg-router-ccpool-handler's own internal/config), into this systemd
    # unit's Environment, like the other optional variables. Without this, the handler process falls back to its own
    # Default() (RepoRoot: ""), and every dispatch fails before any real work
    # starts.
    ++ lib.optional (handlerConfig != null) "PG_ROUTER_CCPOOL_HANDLER_CONFIG=${handlerConfig}"
    # handlerCcpoolPool (pg2-1p4yp): sets CCPOOL_POOL directly in pg-router
    # core's OWN process environment -- NOT a PG_ROUTER_* var, but ccpool's
    # own pool-selection env var (`packages/ccpool/internal/config/pool.go`),
    # read verbatim by every `ccpool` CLI invocation downstream of this core
    # process. It has to be set HERE (not in `pg-router-ccpool-handler`'s own
    # module) because that handler is spawned as THIS core's subprocess
    # (`internal/wireclient.OSRunner.Run`, no `cmd.Env` override -> inherits
    # this process's env), and the handler's own `ccpool` calls
    # (`internal/ccpool/cli.go`) inherit the handler's env the same way --
    # so the var has to originate at the top of that inheritance chain.
    # `null` (the default) leaves every dispatch on ccpool's shared default
    # (XDG) pool, unchanged from before this option existed. Typically set to
    # `phillipgreenii.programs.pg-router-ccpool-handler.pool.dir`'s own value
    # (see that module's `pool` option group for the paired opt-in and its
    # own bootstrap/registration step).
    ++ lib.optional (handlerCcpoolPool != null) "CCPOOL_POOL=${handlerCcpoolPool}"
    # metricsAddr (pg2-ui2i3): threads PG_ROUTER_METRICS_ADDR, which
    # internal/config/config.go only reads for the `run` core (this
    # systemd unit's daemon service, not periodicDrain's `run-until-idle`),
    # into the OTel Prometheus /metrics direct-scrape endpoint — same
    # optional-var pattern as the other daemon-only fields above.
    ++ lib.optional (metricsAddr != null) "PG_ROUTER_METRICS_ADDR=${metricsAddr}"
    # loadBackoffThreshold: threads PG_ROUTER_LOAD_BACKOFF_THRESHOLD, the host
    # 1-minute load average above which the daemon's producer tick skips
    # polling sources. Always rendered (default 50 equals the binary's own
    # default) so the deployed value is visible in the unit.
    ++ lib.optional (
      loadBackoffThreshold != null
    ) "PG_ROUTER_LOAD_BACKOFF_THRESHOLD=${toString loadBackoffThreshold}";
in
{
  options.phillipgreenii.programs.pg-router = {
    enable = lib.mkEnableOption ''
      pg-router (PR-feedback orchestrator: a `pg-router run-until-idle` pass discovers
      ready beads and dispatches feedback-processor / worker sessions via ccpool).
      See `periodicDrain` (timer-driven run-until-idle) and `daemon` (long-running
      `run`) below for
      turnkey systemd deployment — the two are mutually exclusive.
      Runtime-depends on `ccpool` and `bd` being on PATH.
    '';
    package = lib.mkPackageOption pkgs "pg-router" { };

    roles = lib.mkOption {
      type = lib.types.attrsOf (lib.types.submodule roleModule);
      default = { };
      description = ''
        Role declarations, one entry per role, joined by name through module
        merging (so another module, for example the handler module, can set
        `roles.<name>.handler` for a role a consumer declared here). A role
        with a `handler` renders one `[[role]]` table carrying `name`,
        `enabled`, `binds` and, only when set, `handler`, `[role.config]`,
        `survives_shutdown` and the pass-through `extra` keys. A role with
        `handler = null` is skipped. There is no `wrap`.

        MERGE SURFACE (what a consumer uses): this module does NOT edit
        `periodicDrain.configText` / `daemon.configText` (the darwin module
        reads `daemon.configText` itself, and a consumer that sets no `roles`
        gets exactly the output it got before this option existed). A consumer
        merges the two read-only outputs into the config it builds:
        `renderedRoles` (a list of ready `[[role]]` attrs, for example
        `role = existingRoles ++ config.phillipgreenii.programs.pg-router.renderedRoles`
        before generating TOML with `pkgs.formats.toml`) and `rolesFile` (a
        store file holding just those `[[role]]` tables, for inspection and
        tests). Pass `existingRoleNames` to have a duplicate name between
        `roles` and the consumer's own `[[role]]` list fail evaluation.
      '';
    };

    existingRoleNames = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      default = [ ];
      description = ''
        Names of the `[[role]]` tables the consumer writes itself. When set,
        an assertion fails if any of them is also declared (with a handler)
        in `roles`, so one role is never declared twice. When empty no check
        runs and `pg-router config check` is the backstop.
      '';
    };

    renderedRoles = lib.mkOption {
      type = lib.types.listOf lib.types.attrs;
      readOnly = true;
      default = renderedRoles;
      description = ''
        Read-only: the `[[role]]` attrs rendered from `roles` (roles with a
        handler only, sorted by name), under their TOML key spelling, ready to
        append to a consumer's own `role` list.
      '';
    };

    resources = lib.mkOption {
      type = lib.types.attrsOf (lib.types.submodule resourceModule);
      default = { };
      description = ''
        The resource registry, one entry per resource (attribute name = the
        resource name), rendered as `[[resource]]` tables in `renderedResources`.
        A consumer merges the read-only `renderedResources` and
        `renderedLevelQueries` into the config it builds, like `renderedRoles`.
        This module names no resource itself.
      '';
    };

    levelQueries = lib.mkOption {
      type = lib.types.attrsOf (lib.types.submodule levelQueryModule);
      default = { };
      description = ''
        Level-source queries, one per sensor (attribute name = the sensor name
        a `resources.<name>.sensor` refers to), rendered as `[[query]]` tables
        marked `level_source` in `renderedLevelQueries`.
      '';
    };

    renderedResources = lib.mkOption {
      type = lib.types.listOf lib.types.attrs;
      readOnly = true;
      default = renderedResources;
      description = "Read-only: the `[[resource]]` attrs rendered from `resources`, sorted by name.";
    };

    renderedLevelQueries = lib.mkOption {
      type = lib.types.listOf lib.types.attrs;
      readOnly = true;
      default = renderedLevelQueries;
      description = "Read-only: the level-source `[[query]]` attrs rendered from `levelQueries`, sorted by name.";
    };

    levelsFile = lib.mkOption {
      type = lib.types.path;
      readOnly = true;
      default = tomlFormat.generate "pg-router-levels.toml" {
        resource = renderedResources;
        query = renderedLevelQueries;
      };
      description = "Read-only: a TOML file holding only the `[[resource]]` and level-source `[[query]]` tables.";
    };

    rolesFile = lib.mkOption {
      type = lib.types.path;
      readOnly = true;
      default = tomlFormat.generate "pg-router-roles.toml" { role = renderedRoles; };
      description = "Read-only: a TOML file holding only the `[[role]]` tables rendered from `roles`.";
    };

    periodicDrain = {
      enable = lib.mkEnableOption ''
        a systemd --user timer that runs `pg-router run-until-idle` periodically,
        rather than a one-off manual invocation or the `daemon` submodule's
        long-running core (see `daemon.enable`). Mutually exclusive with
        `daemon.enable`: both are independent pg-router cores and cannot share
        the same LogDir/socket/WAL. Each fire is one drain-and-exit pass:
        discover ready work, dispatch roles, wait for completion, exit.
      '';
      interval = lib.mkOption {
        type = lib.types.str;
        default = "5m";
        description = "Systemd time-span between drain passes (OnUnitActiveSec/OnBootSec).";
      };
      repoRoot = lib.mkOption {
        type = lib.types.str;
        description = ''
          PG_ROUTER_REPO_ROOT: a real git repository pg-router anchors to (it runs
          `git worktree add` there for any role using the default "worktree"
          isolation strategy, and always reads bd's connection config from
          `<repoRoot>/.beads`). No default — deployment-specific.
        '';
      };
      beadsPrefix = lib.mkOption {
        type = lib.types.nullOr lib.types.str;
        default = null;
        description = ''
          PG_ROUTER_BEADS_PREFIX override. `null` leaves pg-router's own default
          (unset: the precheck skips the prefix assertion) or any externally-set env var in effect; set explicitly for a
          deployment using a different bd issue prefix.
        '';
      };
      configText = lib.mkOption {
        type = lib.types.lines;
        description = ''
          The pg-router `config.toml` content (`[[query]]`/`[[role]]` etc.),
          rendered into the Nix store and pointed at via `PG_ROUTER_CONFIG` —
          fully declarative, so no machine-local `.pg-router/config.toml`
          bootstrap step is needed.
        '';
      };
      handlerConfig = lib.mkOption {
        type = lib.types.nullOr lib.types.str;
        default = null;
        description = ''
          PG_ROUTER_CCPOOL_HANDLER_CONFIG override: a path to the handler
          participant's own launch/isolation config (RepoRoot/
          BeadsPrefix/etc — `pg-router-ccpool-handler`'s own
          `--config`/`PG_ROUTER_CCPOOL_HANDLER_CONFIG`), typically
          `phillipgreenii.programs.pg-router-ccpool-handler.launchConfigFile`
          (interpolated to a string, since this option is a plain string, not a package). `null`
          leaves it unset — the handler process falls back to its own
          Default() (an empty RepoRoot), so every dispatch needing
          isolation fails.
        '';
      };
      handlerCcpoolPool = lib.mkOption {
        type = lib.types.nullOr lib.types.str;
        default = null;
        description = ''
          CCPOOL_POOL override for this core's own process environment (NOT
          a PG_ROUTER_* var — ccpool's own pool-selection env var), so every
          ccpool dispatch this core's handler subprocess chain launches uses
          a dedicated pool instead of ccpool's shared default pool. `null`
          (the default) leaves it unset, unchanged from before this option
          existed. Typically set to
          `phillipgreenii.programs.pg-router-ccpool-handler.pool.dir`'s own
          value — see that module's `pool` option group (`pg2-1p4yp`) for
          the paired opt-in and its own bootstrap/registration step, and
          that option group's doc comment for why this var can only be set
          HERE, not in that module.
        '';
      };
    };

    daemon = {
      enable = lib.mkEnableOption ''
        a systemd --user service that runs `pg-router run` — the long-running
        core, producing + dispatching on a fixed poll interval until
        SIGINT/SIGTERM — rather than the timer-driven one-shot
        `periodicDrain`. Mutually exclusive with `periodicDrain.enable`: both
        are independent pg-router cores over the same LogDir/socket/WAL
        (events.jsonl, the discovery record, the push-ingest socket), and
        running both would race on that shared state. On darwin,
        `darwin/modules/pg-router/default.nix` mirrors this into a LaunchAgent
        (this HM systemd unit alone is a darwin no-op).
      '';
      repoRoot = lib.mkOption {
        type = lib.types.str;
        description = ''
          PG_ROUTER_REPO_ROOT for the daemon core — see `periodicDrain.repoRoot`
          for the full contract. No default — deployment-specific.
        '';
      };
      beadsPrefix = lib.mkOption {
        type = lib.types.nullOr lib.types.str;
        default = null;
        description = "PG_ROUTER_BEADS_PREFIX override — see `periodicDrain.beadsPrefix`.";
      };
      configText = lib.mkOption {
        type = lib.types.lines;
        description = "The pg-router `config.toml` content — see `periodicDrain.configText`.";
      };
      handlerConfig = lib.mkOption {
        type = lib.types.nullOr lib.types.str;
        default = null;
        description = "PG_ROUTER_CCPOOL_HANDLER_CONFIG override for the daemon core — see `periodicDrain.handlerConfig`.";
      };
      handlerCcpoolPool = lib.mkOption {
        type = lib.types.nullOr lib.types.str;
        default = null;
        description = "CCPOOL_POOL override for the daemon core — see `periodicDrain.handlerCcpoolPool`.";
      };
      metricsAddr = lib.mkOption {
        type = lib.types.nullOr lib.types.str;
        default = null;
        description = ''
          PG_ROUTER_METRICS_ADDR: listen address (`host:port`) for the daemon
          core's OTel Prometheus `/metrics` direct-scrape HTTP endpoint
          (`internal/config/config.go`, `internal/metrics`). `null` leaves it
          unset, disabling the endpoint (`Config.Load()`'s own default).
          Daemon-only — `internal/config/config.go` only reads
          `PG_ROUTER_METRICS_ADDR` for the `run` core; `periodicDrain`'s
          `run-until-idle` has no equivalent option since a drain-and-exit
          pass has nothing to keep scraping.
        '';
      };
      loadBackoffThreshold = lib.mkOption {
        type = lib.types.number;
        default = 50;
        description = ''
          PG_ROUTER_LOAD_BACKOFF_THRESHOLD for the daemon core: the host
          1-minute load average above which the producer tick skips polling
          sources (it still dispatches, expires and publishes; skipped sources
          stay due). 0 or less disables the gate; an unreadable load never
          backs off. Applies to the daemon only: a hand-run `pg-router run`
          and the `periodicDrain` oneshot do not read this option and keep the
          binary's own default of 50.
        '';
      };
      pprof.enable = lib.mkOption {
        type = lib.types.bool;
        default = true;
        description = ''
          Expose the daemon's Go profiling endpoint (net/http/pprof) on a unix
          socket at `$XDG_STATE_HOME/pg-router/pprof.sock` (mode 0600, owner
          only; never a TCP port). Applies to the darwin launchd agent only
          (`darwin/modules/pg-router/default.nix` sets `PG_ROUTER_PPROF_ADDR`
          to that path); the Linux systemd daemon unit is not wired. With the
          variable unset the daemon opens no listener. The listener comes from
          the shared `github.com/phillipgreenii/x/pprofserver` package. How to
          capture a CPU profile or a goroutine dump from that socket is in the
          runbook `docs/go-daemon-profiling-runbook.md` in `nix-repo-base`.
        '';
      };
    };
  };

  config = lib.mkIf cfg.enable {
    home.packages = [ cfg.package ];

    assertions =
      (lib.mapAttrsToList (name: r: {
        assertion = r.handler == null || lib.hasPrefix "/" r.handler;
        message = ''
          phillipgreenii.programs.pg-router.roles.${name}.handler must be an
          absolute path (got "${toString r.handler}"); the core resolves it
          verbatim, so a relative or bare name cannot be invoked reliably.
        '';
      }) cfg.roles)
      ++ [
        {
          assertion = lib.intersectLists cfg.existingRoleNames (map (r: r.name) renderedRoles) == [ ];
          message = ''
            phillipgreenii.programs.pg-router: role(s)
            ${lib.concatStringsSep ", " (
              lib.intersectLists cfg.existingRoleNames (map (r: r.name) renderedRoles)
            )}
            are declared both in `roles` and in the consumer's own [[role]]
            list (`existingRoleNames`). Declare each role once.
          '';
        }
      ]
      ++ [
        {
          assertion = !(cfg.periodicDrain.enable && cfg.daemon.enable);
          message = ''
            phillipgreenii.programs.pg-router: periodicDrain.enable and
            daemon.enable cannot both be true — they are two independent
            pg-router cores (`run-until-idle` vs `run`) over the same
            LogDir/socket/WAL (events.jsonl, the discovery record, the
            push-ingest socket), and running both would race on that shared
            state. Enable exactly one.
          '';
        }
        {
          # tc-24qs: pg-router's own enable doc says "Runtime-depends on `ccpool`
          # ... being on PATH", but that dependency was never enforced, so a
          # consumer enabling only `programs.pg-router` evaluates cleanly and then
          # fails at RUNTIME on every single dispatch — not loudly, either: the
          # tmux session and `claude` process start and stay alive
          # (`state=starting live=true`), so it presents as a silent 10-minute
          # hang per attempt ("did not reach ready before timeout"), not an
          # error. Root cause: `programs.ccpool`'s module is the only thing that
          # renders `claude.plugin_dir` into ccpool's config.toml; without it
          # ccpool falls back to its own empty-string default, the
          # ccpool-plugin's SessionStart hook (`ccpool hook start`) never
          # registers, and no session can ever reach `ready` (see
          # packages/ccpool's session.ErrNoPluginDir, which now fails the
          # underlying `ccpool new`/`reply` call immediately instead of hanging
          # — this assertion catches the same misconfiguration earlier, at
          # eval/build time, before any dispatch is even attempted).
          assertion = config.phillipgreenii.programs.ccpool.enable;
          message = ''
            phillipgreenii.programs.pg-router.enable requires
            phillipgreenii.programs.ccpool.enable = true (or the "claude-fleet"
            capability, which enables both together) — pg-router dispatches every
            role via a launched `ccpool` session, and only the ccpool module
            renders claude.plugin_dir into ccpool's config.toml. Without it,
            the ccpool-plugin's SessionStart hook never registers and every
            dispatch would silently hang for the full Wait timeout before
            failing with "did not reach ready before timeout" (tc-24qs).
          '';
        }
      ];

    systemd = {
      user = {
        services = {
          pg-router-drain = lib.mkIf cfg.periodicDrain.enable {
            Unit = {
              Description = "pg-router run-until-idle: one discover -> dispatch -> wait pass";
              # A pass is a oneshot that dispatches whole agent sessions and runs for
              # many minutes. Restarting it on a home-manager switch makes activation
              # wait for the whole pass, which outlasts the home-manager unit's start
              # timeout and fails the apply. Keep the running pass; the timer starts
              # the next one with the new definition.
              X-SwitchMethod = "keep-old";
            };
            Service = {
              Type = "oneshot";
              ExecStart = "${cfg.package}/bin/pg-router run-until-idle";
              Environment = mkEnvironment {
                repoRoot = cfg.periodicDrain.repoRoot;
                beadsPrefix = cfg.periodicDrain.beadsPrefix;
                configText = cfg.periodicDrain.configText;
                configFileName = "pg-router-drain-config.toml";
                handlerConfig = cfg.periodicDrain.handlerConfig;
                handlerCcpoolPool = cfg.periodicDrain.handlerCcpoolPool;
              };
            };
          };

          pg-router-daemon = lib.mkIf cfg.daemon.enable {
            Unit.Description = "pg-router run: long-running core (discover/dispatch on a fixed poll interval)";
            Install.WantedBy = [ "default.target" ];
            Service = {
              ExecStart = "${cfg.package}/bin/pg-router run";
              Restart = "on-failure";
              Environment = mkEnvironment {
                repoRoot = cfg.daemon.repoRoot;
                beadsPrefix = cfg.daemon.beadsPrefix;
                configText = cfg.daemon.configText;
                configFileName = "pg-router-daemon-config.toml";
                handlerConfig = cfg.daemon.handlerConfig;
                handlerCcpoolPool = cfg.daemon.handlerCcpoolPool;
                metricsAddr = cfg.daemon.metricsAddr;
                loadBackoffThreshold = cfg.daemon.loadBackoffThreshold;
              };
            };
          };
        };

        timers.pg-router-drain = lib.mkIf cfg.periodicDrain.enable {
          Unit.Description = "Run pg-router run-until-idle periodically";
          Install.WantedBy = [ "timers.target" ];
          Timer = {
            OnUnitActiveSec = cfg.periodicDrain.interval;
            OnBootSec = cfg.periodicDrain.interval;
            Persistent = true;
          };
        };
      };
    };
  };
}
