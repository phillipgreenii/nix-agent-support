{
  lib,
  config,
  pkgs,
  ...
}:
let
  cfg = config.phillipgreenii.programs.beads;

  # Sorted and de-duplicated, so the rendered command line does not depend on
  # module order.
  types = lib.unique (lib.sort lib.lessThan cfg.customTypes);

  reconcileFor =
    root:
    lib.concatStringsSep " " (
      [
        "$DRY_RUN_CMD"
        "${cfg.reconcilePackage}/bin/bd-reconcile-types"
        "--bd-dir"
        (lib.escapeShellArg root)
        "--bd"
        "${cfg.package}/bin/bd"
      ]
      ++ map (t: "--type ${lib.escapeShellArg t}") types
      ++ [ "|| true" ]
    );
in
{
  options.phillipgreenii.programs.beads = {
    enable = lib.mkEnableOption "beads issue tracker and dolt";

    package = lib.mkOption {
      type = lib.types.package;
      default = pkgs.llm-agentsPkgs.beads;
      defaultText = lib.literalExpression "pkgs.llm-agentsPkgs.beads";
      description = ''
        The bd package the module installs. The activation step names this
        package's bd by store path, because on a machine that installs user
        packages through the system profile the profile is not updated by
        home-manager activation. A deployment that wraps bd overlays this
        package, so this is the machine's bd.
      '';
    };

    doltCli.enable = lib.mkOption {
      type = lib.types.bool;
      default = true;
      example = false;
      description = ''
        Install the `dolt` command next to bd, for working on a dolt database
        by hand. bd does not need it: its package brings its own dolt. Turn it
        off on a machine with a small disk (about 130 MiB).
      '';
    };

    customTypes = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      default = [ ];
      example = [ "handoff" ];
      description = ''
        Custom bead types to register in every tracker listed in
        `trackerRoots`. Each module that needs a type appends its own; the
        lists merge by concatenation. Registration runs `bd-reconcile-types`
        once per root at activation.
      '';
    };

    trackerRoots = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      default = [ ];
      example = [ "/path/to/tracker-root" ];
      description = ''
        Absolute paths of the tracker roots (directories whose `.beads`
        names the database) that receive `customTypes` at activation. Empty
        by default; a deployment fills it in.
      '';
    };

    reconcilePackage = lib.mkOption {
      type = lib.types.package;
      default = pkgs.bd-reconcile-types;
      defaultText = lib.literalExpression "pkgs.bd-reconcile-types";
      description = "The package providing `bd-reconcile-types`.";
    };
  };

  config = lib.mkIf cfg.enable {
    assertions = [
      {
        assertion = lib.all (lib.hasPrefix "/") cfg.trackerRoots;
        message = "phillipgreenii.programs.beads.trackerRoots must be absolute paths; got: ${
          lib.concatStringsSep ", " (
            map (r: "\"${r}\"") (lib.filter (r: !(lib.hasPrefix "/" r)) cfg.trackerRoots)
          )
        }";
      }
    ];

    home = {
      packages = [
        cfg.package
        cfg.reconcilePackage
      ]
      ++ lib.optional cfg.doltCli.enable pkgs.unstable.dolt;

      activation = lib.mkIf (types != [ ] && cfg.trackerRoots != [ ]) {
        beadsReconcileCustomTypes = lib.hm.dag.entryAfter [ "writeBoundary" ] (
          lib.concatMapStringsSep "\n" reconcileFor cfg.trackerRoots
        );
      };

      # Stopgap until BD_JSON_ENVELOPE becomes the bd default: opt every bd
      # invocation into the JSON envelope without callers passing --json. Remove
      # once upstream bd defaults the envelope on.
      sessionVariables = {
        BD_JSON_ENVELOPE = "1";
        # Turn bd's automatic backup off on machines that lack a wrapper which already
        # bakes BD_BACKUP_ENABLED=0 in (the same value, so a wrapper machine is unchanged).
        BD_BACKUP_ENABLED = "0";
      };
    };

    programs = {
      tldr.customPages = lib.mkIf config.programs.tldr.enable {
        bd-reconcile-types = {
          platform = "common";
          source = "${cfg.reconcilePackage}/share/tldr/pages.common/bd-reconcile-types.md";
        };
      };

      bash.initExtra = lib.mkIf config.phillipgreenii.programs.bash.enable ''
        source <(bd completion bash)
      '';

      zsh.initContent = lib.mkIf config.phillipgreenii.programs.zsh.enable ''
        source <(bd completion zsh)
      '';
    };
  };
}
