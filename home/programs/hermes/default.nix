{
  config,
  lib,
  pkgs,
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

  managedConfig = policy.mkManagedConfig {
    inherit (cfg) installId hooksAutoAccept;
    extraDeny = cfg.extraDenyEntries;
  };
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

    managedDir = lib.mkOption {
      type = lib.types.package;
      readOnly = true;
      description = "The store directory to export as HERMES_MANAGED_DIR.";
    };
  };

  config = lib.mkMerge [
    {
      phillipgreenii.programs.hermes.managedDir =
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
    }
    (lib.mkIf cfg.enable {
      assertions = [
        {
          assertion = cfg.installId != null && cfg.installId != "";
          message = "phillipgreenii.programs.hermes.installId must be set to a fixed, non-empty id while hermes is enabled.";
        }
      ];
      home.packages = [ cfg.package ];
    })
  ];
}
