{
  config,
  lib,
  pkgs,
  ...
}:

# Reaching the operator (design 7.7): the `hermes-notify` command that posts through
# `pg-osx-notify` with dedupe, an owner skip, a rate cap and a record of every post and
# suppression. There is no digest job: the end-of-day mark of the watch job replaces it.
let
  cfg = config.phillipgreenii.programs.hermes;
  n = cfg.notify;
  obs = cfg.observability;
  obsData = import ./observability.nix { inherit lib; };
  stateDir = "${config.xdg.stateHome}/hermes";

  logPath = name: ''"''${${obsData.logDirEnv}:-${obs.logDir}}/${obsData.relFile name}"'';
  # `${VAR-baked}`: HERMES_NOTIFY_<VAR> overrides the baked option value (the checks use this; the
  # gateway never sets one).
  baked = name: value: ''
    export ${name}="''${HERMES_NOTIFY_${name}-${value}}"
  '';

  command = pkgs.writeShellScriptBin "hermes-notify" ''
    export PATH=${
      lib.makeBinPath [
        pkgs.jq
        pkgs.coreutils
        pkgs.gawk
        pkgs.bash
      ]
    }:$PATH
    ${baked "NOTIFY_BIN" (lib.escapeShellArg n.command)}
    ${baked "OWNERS" (lib.escapeShellArg (lib.concatStringsSep " " n.owners))}
    ${baked "DEDUPE_SECONDS" (toString n.dedupeSeconds)}
    ${baked "RATE_MAX" (toString n.rateCap.max)}
    ${baked "RATE_WINDOW_SECONDS" (toString n.rateCap.windowSeconds)}
    ${baked "RATE_EXEMPT_ACTIVE" (if n.rateCap.exemptActive then "1" else "0")}
    ${baked "DASHBOARD_URL" (
      lib.escapeShellArg (if n.dashboardUrl == null then "" else n.dashboardUrl)
    )}
    ${baked "BEAD_URL_TEMPLATE" (
      lib.escapeShellArg (if n.beadUrlTemplate == null then "" else n.beadUrlTemplate)
    )}
    ${baked "STATE_DIR" (lib.escapeShellArg "${stateDir}/notify")}
    export NOTIFY_LOG=${logPath "notifications"}
    export DECISIONS_LOG=${logPath "decisions"}
    exec bash ${./notify.sh} "$@"
  '';
in
{
  options.phillipgreenii.programs.hermes.notify = {
    command = lib.mkOption {
      type = lib.types.str;
      default = "pg-osx-notify";
      description = "The notifier CLI (`pg-osx-notify`); looked up on the gateway's PATH unless absolute.";
    };

    package = lib.mkOption {
      type = lib.types.package;
      readOnly = true;
      description = "The `hermes-notify` command the agent runs; exposed for checks.";
    };

    dashboardUrl = lib.mkOption {
      type = lib.types.nullOr lib.types.str;
      default = null;
      description = "URL a notification without a bead links to, normally the dashboard's public URL. Null links nothing.";
    };

    beadUrlTemplate = lib.mkOption {
      type = lib.types.nullOr lib.types.str;
      default = null;
      example = "https://beads.example.test/issue/{id}";
      description = "URL a notification about a bead links to; `{id}` is replaced by the bead id. Null falls back to `dashboardUrl`.";
    };

    owners = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      default = [ ];
      example = [ "pg-router-*" ];
      description = ''
        Shell-glob patterns of finding keys whose owning tool already notifies for them
        (a key matching any of them is never posted; the suppression is recorded).
      '';
    };

    dedupeSeconds = lib.mkOption {
      type = lib.types.ints.unsigned;
      default = 21600;
      description = "Window in which repeating a finding key with unchanged content posts nothing new (default 6 hours); a changed finding always replaces its banner.";
    };

    rateCap = {
      max = lib.mkOption {
        type = lib.types.ints.unsigned;
        default = 6;
        description = "Most notifications posted per window; later ones are suppressed and recorded. 0 turns the cap off.";
      };
      windowSeconds = lib.mkOption {
        type = lib.types.ints.positive;
        default = 3600;
        description = "The rate-cap window (default one hour).";
      };
      exemptActive = lib.mkOption {
        type = lib.types.bool;
        default = true;
        description = "Active notifications (a person-blocker or something time-sensitive) are neither capped nor counted toward the cap.";
      };
    };
  };

  config = lib.mkMerge [
    { phillipgreenii.programs.hermes.notify.package = command; }
    (lib.mkIf cfg.enable {
      home.packages = [ command ];
      assertions = [
        {
          assertion = n.beadUrlTemplate == null || lib.hasInfix "{id}" n.beadUrlTemplate;
          message = "phillipgreenii.programs.hermes.notify.beadUrlTemplate must contain {id}.";
        }
      ];
    })
  ];
}
