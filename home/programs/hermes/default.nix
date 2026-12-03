{
  config,
  lib,
  pkgs,
  options,
  ...
}:

# Hermes Agent: the package (with the OTLP exporter extra) and its managed-scope policy.
#
# Hermes reads policy from a "managed scope" directory (HERMES_MANAGED_DIR) that the user
# config cannot override and that Hermes's own file tool cannot rewrite once it is a store
# path. This module renders that directory (`config.yaml` plus `.env`) from ./policy.nix and
# exposes it as the read-only `managedDir` option; a launchd wrapper (a sibling module) exports
# it. Everything deployment-specific arrives through an option: this repository is public.
#
# The checks (flake.nix, tests/hermes/) load the rendered directory through Hermes's OWN config
# loader, toolset resolution and deny matcher, so a Hermes upgrade that changes any of them
# fails a build rather than a policy.
let
  cfg = config.phillipgreenii.programs.hermes;
  policy = import ./policy.nix { inherit lib; };
  obsData = import ./observability.nix { inherit lib; };
  obs = cfg.observability;

  # hermes-official-plugins at a pinned commit (a fixed-output fetch: no import from derivation).
  officialPlugins = pkgs.fetchFromGitHub {
    owner = "NousResearch";
    repo = "hermes-official-plugins";
    rev = "3324bf63c7ac534128c842f2bfbe1d24f73fa8db";
    hash = "sha256-xvhR5uEcZK+qyshlFrYg59YLFLYli+zkB3FdGGzjrV0=";
  };

  isDarwin = pkgs.stdenv.hostPlatform.isDarwin;
  # The registry option is declared by phillipgreenii-nix-personal's home module; its DECLARATION
  # gates the attribute (see home/programs/pg-assistants).
  hasLaunchdRegistry = options.phillipgreenii.programs ? launchdServices;

  # The three commands that write the observability logs. Each takes its file from the one
  # `observability.logDir` option through observability.nix (the same data the system-scope
  # module registers as log sources); the environment variable only moves the directory for the
  # checks, whose sandbox has no state directory.
  obsPath = lib.makeBinPath [
    pkgs.jq
    pkgs.coreutils
    pkgs.bash
  ];
  obsFile = name: ''"''${${obsData.logDirEnv}:-${obs.logDir}}/${obsData.relFile name}"'';
  toolCallHook = pkgs.writeShellScriptBin "hermes-tool-call-log" ''
    export PATH=${obsPath}:$PATH
    exec bash ${./tool-call-log.sh} --log-file ${obsFile "tool-calls"} "$@"
  '';
  decisionRecord = pkgs.writeShellScriptBin "hermes-decision-record" ''
    export PATH=${obsPath}:$PATH
    export ACTIONS=${lib.escapeShellArg (lib.concatStringsSep " " obsData.decisionActions)}
    exec bash ${./decision-record.sh} --log-file ${obsFile "decisions"} "$@"
  '';
  usageExport = pkgs.writeShellScriptBin "hermes-usage-export" ''
    exec ${pkgs.python3}/bin/python3 -I ${./usage_export.py} \
      --db ${lib.escapeShellArg "${cfg.hermesHome}/state.db"} \
      --log-file ${obsFile "usage"} "$@"
  '';

  externalSkillDirStrings = map toString cfg.externalSkillDirs;

  managedConfig = policy.mkManagedConfig {
    inherit (cfg) installId hooksAutoAccept;
    inherit (obs) otlpEndpoint;
    toolCallHookCommand = "${toolCallHook}/bin/hermes-tool-call-log";
    externalSkillDirs = externalSkillDirStrings;
    extraDeny = cfg.extraDenyEntries;
    terminalCwd = cfg.hermesHome;
    dashboard = if cfg.dashboard.enable then { inherit (cfg.dashboard) publicUrl username; } else null;
  };

  # JSON is YAML; Hermes parses it with its own YAML loader. Written with writeText (not passed as an
  # attribute of the directory's derivation) because the hook's store path is part of the text.
  managedConfigFile = pkgs.writeText "hermes-managed-config.yaml" (builtins.toJSON managedConfig);
  managedEnvFile = pkgs.writeText "hermes-managed.env" (
    policy.mkManagedEnv { inherit (cfg) searxngUrl; }
  );

  # The user config seeded once when missing; Hermes owns the file afterwards.
  seedConfig = pkgs.writeText "hermes-seed-config.yaml" (
    builtins.toJSON (
      {
        terminal.cwd = cfg.hermesHome;
      }
      // lib.optionalAttrs (externalSkillDirStrings != [ ]) {
        skills.external_dirs = externalSkillDirStrings;
      }
    )
    + "\n"
  );

  enabledPlugins = lib.filterAttrs (_: p: p.src != null) cfg.plugins;
  pluginLines = lib.concatStringsSep "\n" (
    lib.mapAttrsToList (
      name: p: "${name}=${p.src}${lib.optionalString (p.subdir != "") "/${p.subdir}"}"
    ) enabledPlugins
  );

  stateDir = "${config.xdg.stateHome}/hermes";
  logDir = "${config.xdg.stateHome}/hermes-launchd";

  # Runs at activation: creates HERMES_HOME, seeds config.yaml when missing, places the plugins,
  # and takes `hermes backup --quick` before a changed package path (see activate.sh). The
  # script is exposed so a check runs the very same file.
  activate = pkgs.writeShellScript "hermes-activate" ''
    export PATH=${
      lib.makeBinPath [
        pkgs.coreutils
        pkgs.bash
      ]
    }:$PATH
    exec bash ${./activate.sh} "$@"
  '';

  # The one-time command that creates the dashboard's login files. It runs the plugin's own
  # hashing with the hermes package's Python (`pythonEnv` and `unwrapped` are what
  # `withPythonPackages` exposes); the paths are baked in, the password is asked for (or read from
  # stdin) and never appears in an argument list.
  hermesSite =
    let
      u = cfg.package.unwrapped or cfg.package;
    in
    "${u}/${u.python.sitePackages or "lib/python"}";
  initCommand = pkgs.writeShellScriptBin "hermes-dashboard-init-auth" ''
    export HERMES_SITE=${hermesSite}
    exec ${cfg.package.pythonEnv or cfg.package}/bin/python3 -I ${./dashboard_auth_init.py} \
      --hash-file ${lib.escapeShellArg cfg.dashboard.passwordHashFile} \
      --secret-file ${lib.escapeShellArg cfg.dashboard.sessionSecretFile} "$@"
  '';

  agentEnvironment = {
    HOME = config.home.homeDirectory;
    HERMES_HOME = cfg.hermesHome;
    HERMES_MANAGED_DIR = toString cfg.managedDir;
    CLAUDE_SUBSCRIPTION_DIRECTSDK_COMMAND = cfg.claudePath;
    # A path-separated list of roots outside which the file tools may not write.
    HERMES_WRITE_SAFE_ROOT = cfg.hermesHome;
    # Second layer beside the managed kanban.* keys: the gateway never runs the kanban dispatcher.
    HERMES_KANBAN_DISPATCH_IN_GATEWAY = "0";
    PATH = lib.concatStringsSep ":" (
      [ "/etc/profiles/per-user/${config.home.username}/bin" ] ++ cfg.extraPath
    );
  }
  // cfg.extraEnvironment;
in
{
  imports = [
    ./cron.nix
    ./notify.nix
  ];

  options.phillipgreenii.programs.hermes = {
    enable = lib.mkEnableOption "Hermes Agent with its managed-scope policy";

    package = lib.mkOption {
      type = lib.types.package;
      default = pkgs.llm-agentsPkgs.hermes-agent.withPythonPackages (ps: [
        ps.opentelemetry-sdk
        ps.opentelemetry-exporter-otlp-proto-http
      ]);
      defaultText = lib.literalExpression ''
        pkgs.llm-agentsPkgs.hermes-agent.withPythonPackages (ps: [
          ps.opentelemetry-sdk
          ps.opentelemetry-exporter-otlp-proto-http
        ])
      '';
      description = ''
        The hermes-agent package from llm-agents.nix. Its closure carries only
        `opentelemetry-api`; the `otlp` extra (SDK and HTTP exporter) is added here, because
        runtime pip installs are off (`security.allow_lazy_installs = false`).
      '';
    };

    searxngUrl = lib.mkOption {
      type = lib.types.str;
      default = "http://127.0.0.1:8889";
      description = ''
        URL of the SearXNG instance behind `web_search` (the only web tool). Rendered into
        the managed `.env` as `SEARXNG_URL`, because Hermes reads it as an environment value.
      '';
    };

    installId = lib.mkOption {
      type = lib.types.nullOr lib.types.str;
      default = null;
      description = ''
        Fixed `monitoring.install_id`, so the instance id on exported OTLP signals is stable.
        Required while the module is enabled (Hermes would otherwise mint and persist a
        random one into the user config).
      '';
    };

    hooksAutoAccept = lib.mkOption {
      type = lib.types.bool;
      default = true;
      description = ''
        `hooks_auto_accept`: Hermes runs the hooks declared in the nix-owned configuration
        without asking, which an unattended gateway has nobody to answer.
      '';
    };

    extraDenyEntries = lib.mkOption {
      type = lib.types.attrsOf (lib.types.listOf lib.types.str);
      default = { };
      example = {
        some-tool = [ "danger-verb" ];
      };
      description = ''
        Deployment-specific entries appended to the generic baseline deny list. The name is
        the command, each element a verb (an empty string denies the bare command). Every
        entry is expanded to both `<cmd> <verb>*` and `<cmd> * <verb>*`, because a flag before
        the verb defeats the first form.
      '';
    };

    externalSkillDirs = lib.mkOption {
      type = lib.types.listOf lib.types.path;
      default = [ ];
      example = lib.literalExpression "[ \"\${someSkillsPackage}/share/skills\" ]";
      description = ''
        Directories of external skills (each holding `<name>/SKILL.md`) Hermes loads in addition
        to `HERMES_HOME/skills`. Rendered into the managed scope as `skills.external_dirs` (and
        into the seeded user config, see the README: Hermes's skill search reads the USER config
        only). Every entry MUST be a nix store path, so the skills are read-only to Hermes: it
        refuses to edit, delete or curate a skill that lives in an external directory, and writes
        its own skills only under `HERMES_HOME/skills`. Empty by default; the deployment supplies
        the curated set.
      '';
    };

    hermesHome = lib.mkOption {
      type = lib.types.str;
      default = "${config.home.homeDirectory}/.hermes";
      defaultText = lib.literalExpression ''"''${config.home.homeDirectory}/.hermes"'';
      description = ''
        HERMES_HOME, an absolute path: Hermes's own directory, the agent's working directory
        and `terminal.cwd`. Created at activation when missing; the files a git repository
        tracks there (SOUL.md, memories, skills, ...) are never created or overwritten.
      '';
    };

    claudePath = lib.mkOption {
      type = lib.types.str;
      default = "${pkgs.llm-agentsPkgs.claude-code}/bin/claude";
      defaultText = lib.literalExpression ''"''${pkgs.llm-agentsPkgs.claude-code}/bin/claude"'';
      description = ''
        Absolute path of the `claude` the DirectSDK plugin drives
        (`CLAUDE_SUBSCRIPTION_DIRECTSDK_COMMAND`); launchd supplies no useful PATH.
      '';
    };

    extraPath = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      default = [
        "/usr/bin"
        "/bin"
        "/usr/sbin"
        "/sbin"
      ];
      description = ''
        PATH entries after the per-user profile's `bin` (which is always first, so the pg-*
        tools resolve).
      '';
    };

    extraEnvironment = lib.mkOption {
      type = lib.types.attrsOf lib.types.str;
      default = { };
      example = {
        CLAUDE_CONFIG_DIR = "/example/claude-login";
      };
      description = ''
        Extra environment for the gateway agent, for example the variable that selects the
        Claude login it runs under. Empty by default; values override the module's own.
      '';
    };

    plugins = lib.mkOption {
      default = {
        claude-subscription-directsdk = {
          src = officialPlugins;
          subdir = "claude-subscription-directsdk";
        };
        memory-wiki = {
          src = officialPlugins;
          subdir = "memory-wiki";
        };
      };
      description = ''
        Plugins placed in `HERMES_HOME/plugins/<name>` at activation (copied, writable, replaced
        only when the source changes). `src` MUST be a fetched, pinned source (a derivation or
        flake input; evaluation never builds it). The two defaults are the DirectSDK model
        provider and memory-wiki from hermes-official-plugins at a pinned commit.
      '';
      type = lib.types.attrsOf (
        lib.types.submodule {
          options = {
            src = lib.mkOption {
              type = lib.types.nullOr lib.types.path;
              default = null;
              description = "Pinned plugin source tree (a store path).";
            };
            subdir = lib.mkOption {
              type = lib.types.str;
              default = "";
              description = "Directory inside `src` holding the plugin (its plugin.yaml).";
            };
          };
        }
      );
    };

    dashboard = {
      enable = lib.mkEnableOption "the Hermes dashboard as a second launchd agent, behind the bundled password login";

      port = lib.mkOption {
        type = lib.types.port;
        default = 9119;
        description = "Loopback port `hermes dashboard` binds (host 127.0.0.1).";
      };

      publicUrl = lib.mkOption {
        type = lib.types.nullOr lib.types.str;
        default = null;
        example = "https://hermes.example.test";
        description = ''
          `dashboard.public_url` (managed scope): the address the dashboard is reached at through
          a reverse proxy. The dashboard rejects every other host name. A non-loopback URL engages
          its login gate, which is why the password login below is required. Supplied by the
          deployment (required while the dashboard is enabled).
        '';
      };

      username = lib.mkOption {
        type = lib.types.str;
        default = "hermes";
        description = "`dashboard.basic_auth.username`.";
      };

      passwordHashFile = lib.mkOption {
        type = lib.types.str;
        default = "${config.home.homeDirectory}/.config/hermes-dashboard/password-hash";
        defaultText = lib.literalExpression ''"''${config.home.homeDirectory}/.config/hermes-dashboard/password-hash"'';
        description = ''
          Absolute path of the 0600 file holding the scrypt password hash. Read at agent start and
          exported as HERMES_DASHBOARD_BASIC_AUTH_PASSWORD_HASH; never in the store or a repository.
          Create it with `hermes-dashboard-init-auth`.
        '';
      };

      sessionSecretFile = lib.mkOption {
        type = lib.types.str;
        default = "${config.home.homeDirectory}/.config/hermes-dashboard/session-secret";
        defaultText = lib.literalExpression ''"''${config.home.homeDirectory}/.config/hermes-dashboard/session-secret"'';
        description = ''
          Absolute path of the 0600 file holding the session signing secret (exported as
          HERMES_DASHBOARD_BASIC_AUTH_SECRET). Create it with `hermes-dashboard-init-auth`.
        '';
      };

      initCommand = lib.mkOption {
        type = lib.types.package;
        readOnly = true;
        description = "The one-time `hermes-dashboard-init-auth` command; exposed for checks.";
      };
    };

    observability = {
      logDir = lib.mkOption {
        type = lib.types.str;
        default = "${config.xdg.stateHome}/hermes-observability";
        defaultText = lib.literalExpression ''"''${config.xdg.stateHome}/hermes-observability"'';
        description = ''
          Absolute directory of the JSONL logs Hermes's own tooling writes: the tool-call log (the
          post_tool_call hook), the decision records (`hermes-decision-record`) and the token and
          cache figures (`hermes-usage-export`), one subdirectory per log source. The system-scope
          companion module registers exactly these as log sources.
        '';
      };

      otlpEndpoint = lib.mkOption {
        type = lib.types.nullOr lib.types.str;
        default = "http://127.0.0.1:4318";
        description = ''
          Base URL of the OTLP/HTTP endpoint Hermes exports its traces and gateway-health gauges to
          (`monitoring.export.otlp` and `monitoring.gateway_health_export` in the managed scope);
          The managed scope renders `monitoring.export.otlp.endpoint` as this URL (trailing slash
          dropped) plus `/v1/traces`, because Hermes passes the endpoint to the OTel exporter
          unchanged and the exporter adds no signal path to an explicit endpoint (a bare base URL
          would 404 on every signal); Hermes derives `/v1/metrics` and `/v1/logs` from it. The default is the local collector's loopback address.
          Null turns the export off.
        '';
      };

      logSources = lib.mkOption {
        type = lib.types.attrsOf lib.types.anything;
        readOnly = true;
        description = ''
          The log sources the system-scope module registers (`path`, `format`, `serviceName`),
          derived from `logDir` and `hermesHome`; exposed for that module and the checks.
        '';
      };

      commands = lib.mkOption {
        type = lib.types.attrsOf lib.types.package;
        readOnly = true;
        description = "The tool-call hook, `hermes-decision-record` and `hermes-usage-export`; exposed for checks.";
      };
    };

    activateScript = lib.mkOption {
      type = lib.types.path;
      readOnly = true;
      description = "The activation script (see activate.sh for its environment); exposed for checks.";
    };

    seedConfig = lib.mkOption {
      type = lib.types.path;
      readOnly = true;
      description = "The config.yaml seeded when the user config is missing; exposed for checks.";
    };

    managedConfig = lib.mkOption {
      type = lib.types.attrsOf lib.types.anything;
      readOnly = true;
      description = ''
        The managed-scope config as an attribute set (what `managedDir/config.yaml` holds). The
        eval-level checks read this rather than the rendered file: the file's text names store paths
        (the tool-call hook), and reading a built file at evaluation would be import from derivation.
      '';
    };

    managedDir = lib.mkOption {
      type = lib.types.package;
      readOnly = true;
      description = "The store directory to export as HERMES_MANAGED_DIR.";
    };
  };

  config = lib.mkMerge [
    {
      phillipgreenii.programs.hermes = {
        activateScript = activate;
        observability = {
          logSources = obsData.mkLogSources {
            inherit (obs) logDir;
            inherit (cfg) hermesHome;
          };
          commands = {
            inherit toolCallHook decisionRecord usageExport;
          };
        };
        dashboard.initCommand = initCommand;
        inherit seedConfig managedConfig;
        managedDir = pkgs.runCommand "hermes-managed-scope" { } ''
          mkdir -p $out
          cp ${managedConfigFile} $out/config.yaml
          cp ${managedEnvFile} $out/.env
        '';
      };
    }
    (lib.mkIf cfg.enable {
      home.packages = [
        cfg.package
        decisionRecord
        usageExport
      ]
      ++ lib.optional cfg.dashboard.enable initCommand;
      assertions = [
        {
          assertion = cfg.installId != null && cfg.installId != "";
          message = "phillipgreenii.programs.hermes.installId must be set to a fixed, non-empty id while hermes is enabled.";
        }
        {
          assertion = lib.hasPrefix "/" cfg.hermesHome && lib.hasPrefix "/" cfg.claudePath;
          message = "phillipgreenii.programs.hermes.hermesHome and claudePath must be absolute paths.";
        }
        {
          assertion = lib.all (p: p.src != null) (lib.attrValues cfg.plugins);
          message = "phillipgreenii.programs.hermes.plugins.<name>.src must be set (a pinned source) for every plugin.";
        }
        {
          assertion =
            !cfg.dashboard.enable
            || (
              cfg.dashboard.publicUrl != null
              && lib.hasPrefix "/" cfg.dashboard.passwordHashFile
              && lib.hasPrefix "/" cfg.dashboard.sessionSecretFile
            );
          message = "phillipgreenii.programs.hermes.dashboard needs publicUrl set and absolute passwordHashFile and sessionSecretFile while enabled.";
        }
        {
          assertion = lib.all (d: lib.hasPrefix "${builtins.storeDir}/" d) externalSkillDirStrings;
          message = "phillipgreenii.programs.hermes.externalSkillDirs: every entry must be a nix store path, so the skills stay read-only to Hermes.";
        }
        {
          assertion = lib.hasPrefix "/" obs.logDir;
          message = "phillipgreenii.programs.hermes.observability.logDir must be an absolute path.";
        }
        {
          assertion = !isDarwin || hasLaunchdRegistry;
          message = "phillipgreenii.programs.hermes.enable on darwin needs phillipgreenii.programs.launchdServices, which phillipgreenii-nix-personal's home module declares; import it alongside this module.";
        }
      ];

      # The activation shell has neither the agents' environment nor `claude` on its PATH, and
      # every hermes call here (backup, plugin listing) imports the DirectSDK plugin, which
      # warns "Claude Code is not installed" unless it is handed the binary.
      home.activation.hermesHome = lib.hm.dag.entryAfter [ "writeBoundary" ] ''
        HERMES_HOME=${lib.escapeShellArg cfg.hermesHome} \
        CLAUDE_SUBSCRIPTION_DIRECTSDK_COMMAND=${lib.escapeShellArg cfg.claudePath} \
        HERMES_BIN=${cfg.package}/bin/hermes \
        HERMES_PACKAGE=${cfg.package} \
        HERMES_ACTIVATE_STATE=${lib.escapeShellArg "${stateDir}/package-path"} \
        HERMES_SEED_CONFIG=${seedConfig} \
        HERMES_PLUGINS=${lib.escapeShellArg pluginLines} \
          run ${activate}
      '';
    })

    # The gateway as an HM-scoped launchd user agent. Never `hermes gateway install`, which
    # writes its own plist. Attribute gated on the registry's declaration, entry on enable and
    # platform (this repo's CLAUDE.md, "HM-scoped launchd agents").
    (lib.optionalAttrs hasLaunchdRegistry {
      phillipgreenii.programs.launchdServices.userAgents.hermes-gateway =
        lib.mkIf (cfg.enable && isDarwin)
          {
            label = "com.phillipg.hermes-gateway";
            # With the dashboard enabled the managed scope carries its public_url, which engages
            # the login gate inside the gateway process too: the wrapper gives the gateway a login
            # provider (see gateway-start.sh). Without it the command is the bare one.
            script =
              if cfg.dashboard.enable then
                ''
                  HERMES_GATEWAY_BIN=${cfg.package}/bin/hermes HERMES_GATEWAY_COREUTILS=${pkgs.coreutils}/bin exec ${pkgs.bash}/bin/bash ${./gateway-start.sh}
                ''
              else
                ''
                  exec ${cfg.package}/bin/hermes gateway run
                '';
            runAtLoad = true;
            keepAlive = true;
            serviceConfig = {
              WorkingDirectory = cfg.hermesHome;
              StandardOutPath = "${logDir}/launchd-stdout.log";
              StandardErrorPath = "${logDir}/launchd-stderr.log";
              EnvironmentVariables =
                agentEnvironment
                // lib.optionalAttrs cfg.dashboard.enable {
                  HERMES_DASHBOARD_PASSWORD_FILE = cfg.dashboard.passwordHashFile;
                  HERMES_DASHBOARD_SECRET_FILE = cfg.dashboard.sessionSecretFile;
                  HERMES_DASHBOARD_INIT_COMMAND = "${initCommand}/bin/hermes-dashboard-init-auth";
                };
            };
          };

      # The dashboard: loopback only, the gateway agent's environment, the login files read at
      # start. KeepAlive restarts only an unsuccessful exit, so the wrapper's "credential file
      # missing" exit (0) is not a restart loop (see dashboard-start.sh).
      phillipgreenii.programs.launchdServices.userAgents.hermes-dashboard =
        lib.mkIf (cfg.enable && cfg.dashboard.enable && isDarwin)
          {
            label = "com.phillipg.hermes-dashboard";
            script = ''
              exec ${pkgs.bash}/bin/bash ${./dashboard-start.sh}
            '';
            runAtLoad = true;
            keepAlive = {
              SuccessfulExit = false;
            };
            serviceConfig = {
              WorkingDirectory = cfg.hermesHome;
              StandardOutPath = "${logDir}/dashboard-stdout.log";
              StandardErrorPath = "${logDir}/dashboard-stderr.log";
              EnvironmentVariables = agentEnvironment // {
                HERMES_DASHBOARD_BIN = "${cfg.package}/bin/hermes";
                HERMES_DASHBOARD_PORT = toString cfg.dashboard.port;
                HERMES_DASHBOARD_PASSWORD_FILE = cfg.dashboard.passwordHashFile;
                HERMES_DASHBOARD_SECRET_FILE = cfg.dashboard.sessionSecretFile;
                HERMES_DASHBOARD_INIT_COMMAND = "${initCommand}/bin/hermes-dashboard-init-auth";
              };
            };
          };
    })
  ];
}
