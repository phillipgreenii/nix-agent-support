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

  managedConfig = policy.mkManagedConfig {
    inherit (cfg) installId hooksAutoAccept;
    extraDeny = cfg.extraDenyEntries;
    terminalCwd = cfg.hermesHome;
  };

  # The user config seeded once when missing; Hermes owns the file afterwards.
  seedConfig = pkgs.writeText "hermes-seed-config.yaml" (
    builtins.toJSON { terminal.cwd = cfg.hermesHome; } + "\n"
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

  agentEnvironment = {
    HOME = config.home.homeDirectory;
    HERMES_HOME = cfg.hermesHome;
    HERMES_MANAGED_DIR = toString cfg.managedDir;
    CLAUDE_SUBSCRIPTION_DIRECTSDK_COMMAND = cfg.claudePath;
    # A path-separated list of roots outside which the file tools may not write.
    HERMES_WRITE_SAFE_ROOT = cfg.hermesHome;
    PATH = lib.concatStringsSep ":" (
      [ "/etc/profiles/per-user/${config.home.username}/bin" ] ++ cfg.extraPath
    );
  }
  // cfg.extraEnvironment;
in
{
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
        inherit seedConfig;
        managedDir =
          pkgs.runCommand "hermes-managed-scope"
            {
              # JSON is YAML; Hermes parses it with its own YAML loader.
              configYaml = builtins.toJSON managedConfig;
              envFile = policy.mkManagedEnv { inherit (cfg) searxngUrl; };
              passAsFile = [
                "configYaml"
                "envFile"
              ];
            }
            ''
              mkdir -p $out
              cp "$configYamlPath" $out/config.yaml
              cp "$envFilePath" $out/.env
            '';
      };
    }
    (lib.mkIf cfg.enable {
      home.packages = [ cfg.package ];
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
          assertion = !isDarwin || hasLaunchdRegistry;
          message = "phillipgreenii.programs.hermes.enable on darwin needs phillipgreenii.programs.launchdServices, which phillipgreenii-nix-personal's home module declares; import it alongside this module.";
        }
      ];

      home.activation.hermesHome = lib.hm.dag.entryAfter [ "writeBoundary" ] ''
        HERMES_HOME=${lib.escapeShellArg cfg.hermesHome} \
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
            script = ''
              exec ${cfg.package}/bin/hermes gateway run
            '';
            runAtLoad = true;
            keepAlive = true;
            serviceConfig = {
              WorkingDirectory = cfg.hermesHome;
              StandardOutPath = "${logDir}/launchd-stdout.log";
              StandardErrorPath = "${logDir}/launchd-stderr.log";
              EnvironmentVariables = agentEnvironment;
            };
          };
    })
  ];
}
