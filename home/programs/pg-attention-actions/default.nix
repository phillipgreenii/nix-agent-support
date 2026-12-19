# pg-attention-actions registry module: operator-defined, named actions (a fixed argv
# plus an agent flag) that a consumer MAY offer next to an Attention Item, and the
# match rules that attach them. Any home-manager module contributes entries through
# the module-system merge; this module validates them at evaluation time, renders ONE
# actions.json, bakes it beside the CLI binary (the CLI reads only that copy) and
# also writes it to the XDG config path (read only by the aggregator).
#
# A contributing module MUST define its entries only when the option is declared:
#   config = lib.optionalAttrs (options.phillipgreenii.programs ? pg-attention-actions) { ... };
# (defining an undeclared option fails evaluation even under mkIf false).
#
# No import from derivation: the argv[0] check reads only the string.
{
  config,
  options,
  lib,
  pkgs,
  ...
}:

let
  cfg = config.phillipgreenii.programs.pg-attention-actions;
  inherit (lib) types;

  idRegex = "[a-z0-9][a-z0-9-]*";
  severities = [
    "low"
    "medium"
    "high"
    "critical"
  ];
  # Confirmation-bypass flags no argv element may equal. Not an option default: any
  # definition of an option replaces its default, so extraForbiddenArgs only adds.
  builtinForbiddenArgs = [ "--yes" ];
  forbiddenArgs = builtinForbiddenArgs ++ cfg.extraForbiddenArgs;

  actionModule = _: {
    options = {
      label = lib.mkOption {
        type = types.str;
        description = "Human-readable row text.";
      };
      argv = lib.mkOption {
        # uniq: a plain listOf str would concatenate two modules' definitions.
        type = types.uniq (types.nonEmptyListOf types.str);
        description = ''
          The whole command, every argument fixed. argv[0] is an absolute store path
          ("''${pkgs.<tool>}/bin/<tool>"); never a shell string.
        '';
      };
      agent = lib.mkOption {
        type = types.enum [
          "allowed"
          "human_only"
        ];
        description = "Whether `run` without --human may run it.";
      };
      confirm = lib.mkOption {
        type = types.bool;
        default = false;
        description = "run --human asks on the terminal before running.";
      };
      destructive = lib.mkOption {
        type = types.bool;
        default = false;
        description = "Consumers style it as destructive and order it last.";
      };
      requires_interactive = lib.mkOption {
        type = types.bool;
        default = false;
        description = "The action needs a terminal and a person; implies agent = human_only.";
      };
      timeout_seconds = lib.mkOption {
        type = types.nullOr types.ints.positive;
        default = null;
        description = ''
          Kill the process after this long. Null renders 300 for a non-interactive
          action; an interactive action has none and MUST leave it null. At most 540
          when agent = allowed.
        '';
      };
      env = lib.mkOption {
        type = types.attrsOf types.str;
        default = { };
        description = "Fixed environment variables added to the child's environment.";
      };
      passEnv = lib.mkOption {
        type = types.listOf types.str;
        default = [ ];
        description = "Variable names `run --human` copies from the caller; human_only entries only.";
      };
      description = lib.mkOption {
        type = types.nullOr types.str;
        default = null;
        description = "Tooltip or help text; omitted from the file when null.";
      };
    };
  };

  ruleModule = _: {
    options = {
      source = lib.mkOption {
        type = types.nullOr types.str;
        default = null;
        description = "Exact backend name; null matches any source.";
      };
      type = lib.mkOption {
        type = types.nullOr types.str;
        default = null;
        description = "Exact item type; null matches any type.";
      };
      match_keys = lib.mkOption {
        type = types.nonEmptyListOf types.str;
        description = "The item's match_key MUST equal one of these.";
      };
      min_severity = lib.mkOption {
        type = types.nullOr (types.enum severities);
        default = null;
        description = "Severity floor; null means no floor.";
      };
      action_ids = lib.mkOption {
        type = types.nonEmptyListOf types.str;
        description = "Registry ids offered when the rule matches.";
      };
    };
  };

  renderAction =
    id: a:
    {
      inherit id;
      inherit (a)
        label
        argv
        agent
        confirm
        destructive
        env
        passEnv
        ;
      inherit (a) requires_interactive;
    }
    // lib.optionalAttrs (!a.requires_interactive) {
      timeout_seconds = if a.timeout_seconds == null then 300 else a.timeout_seconds;
    }
    // lib.optionalAttrs (a.description != null) { inherit (a) description; };

  renderRule =
    r:
    {
      inherit (r) match_keys action_ids;
    }
    // lib.optionalAttrs (r.source != null) { inherit (r) source; }
    // lib.optionalAttrs (r.type != null) { inherit (r) type; }
    // lib.optionalAttrs (r.min_severity != null) { inherit (r) min_severity; };

  rendered = {
    schema_version = 1;
    actions = lib.mapAttrsToList renderAction cfg.actions;
    inherit (cfg) notifier;
    rules = map renderRule cfg.rules;
  };

  actionsFile = pkgs.writeText "pg-attention-actions-actions.json" (builtins.toJSON rendered);

  configuredPackage = pkgs.runCommand "pg-attention-actions-configured" { } ''
    mkdir -p $out/bin $out/share/pg-attention-actions
    cp ${pkgs.pg-attention-actions}/bin/pg-attention-actions $out/bin/pg-attention-actions
    cp ${actionsFile} $out/share/pg-attention-actions/actions.json
    mkdir -p $out/share/tldr/pages.common
    cp ${./share/tldr/pages.common/pg-attention-actions.md} $out/share/tldr/pages.common/pg-attention-actions.md
  '';

  # Assertions per action. Only strings are inspected; nothing is built.
  actionAssertions = lib.concatLists (
    lib.mapAttrsToList (
      id: a:
      let
        where = "pg-attention-actions action '${id}'";
      in
      [
        {
          assertion = builtins.match idRegex id != null;
          message = "${where}: the id MUST match ^${idRegex}$";
        }
        {
          assertion =
            lib.hasPrefix "${builtins.storeDir}/" (builtins.head a.argv)
            && lib.hasInfix "/bin/" (builtins.head a.argv);
          message = "${where}: argv[0] MUST be an absolute store path containing /bin/ (a relative path or bare name fails)";
        }
        {
          assertion = !(a.requires_interactive && a.agent != "human_only");
          message = "${where}: requires_interactive = true MUST have agent = human_only";
        }
        {
          assertion = !(a.requires_interactive && a.timeout_seconds != null);
          message = "${where}: timeout_seconds MUST be absent on an interactive action";
        }
        {
          assertion = !(a.agent == "allowed" && a.timeout_seconds != null && a.timeout_seconds > 540);
          message = "${where}: timeout_seconds MUST be at most 540 when agent = allowed";
        }
        {
          assertion = !(a.agent == "allowed" && a.passEnv != [ ]);
          message = "${where}: passEnv is only allowed on human_only entries";
        }
        {
          assertion = lib.all (arg: !(lib.elem arg forbiddenArgs)) a.argv;
          message = "${where}: argv MUST NOT contain a forbidden confirmation-bypass flag (${lib.concatStringsSep " " forbiddenArgs})";
        }
      ]
    ) cfg.actions
  );

  ruleAssertions = lib.imap0 (i: r: {
    assertion = lib.all (id: cfg.actions ? ${id}) r.action_ids;
    message = "pg-attention-actions rule ${toString i}: action_ids names an id absent from the registry: ${
      lib.concatStringsSep ", " (lib.filter (id: !(cfg.actions ? ${id})) r.action_ids)
    }";
  }) cfg.rules;

  actionWarnings = lib.concatLists (
    lib.mapAttrsToList (
      id: a:
      lib.optional (a.confirm && a.agent == "allowed")
        "pg-attention-actions action '${id}': confirm = true with agent = allowed can never be run by an agent (run without --human never prompts and refuses a confirm action)"
      ++ lib.optional (
        a.destructive && !a.confirm && !a.requires_interactive
      ) "pg-attention-actions action '${id}': destructive with no confirmation of any kind"
    ) cfg.actions
  );
in
{
  options.phillipgreenii.programs.pg-attention-actions = {
    enable = lib.mkEnableOption "the pg-attention-actions registry, configured CLI and rendered actions.json";

    actions = lib.mkOption {
      type = types.attrsOf (types.submodule actionModule);
      default = { };
      description = "Registry of actions: attribute name is the action id, the value holds the registry fields.";
    };

    rules = lib.mkOption {
      type = types.listOf (types.submodule ruleModule);
      default = [ ];
      description = "Match rules attaching registry ids to Attention Items.";
    };

    extraForbiddenArgs = lib.mkOption {
      type = types.listOf types.str;
      default = [ ];
      description = "Additional argv elements no action may contain (concatenates across modules); --yes is always forbidden.";
    };

    notifier = lib.mkOption {
      type = types.str;
      default = "pg-osx-notify";
      description = "Notification command for run --notify; looked up on the child's fixed PATH unless absolute.";
    };

    package = lib.mkOption {
      type = types.package;
      readOnly = true;
      default = configuredPackage;
      description = "The configured CLI: the base binary with the rendered actions.json at share/pg-attention-actions/actions.json beside it.";
    };

    rendered = lib.mkOption {
      type = types.attrs;
      readOnly = true;
      internal = true;
      default = rendered;
      description = "The attribute set serialized into actions.json (exposed for evaluation checks).";
    };
  };

  config = lib.mkIf cfg.enable (
    {
      assertions = actionAssertions ++ ruleAssertions;
      warnings = actionWarnings;
      home.packages = [ cfg.package ];
      xdg.configFile."pg-attention-actions/actions.json".source = actionsFile;
    }
    // lib.optionalAttrs (options ? programs && options.programs ? tldr) {
      programs.tldr.customPages.pg-attention-actions = lib.mkIf config.programs.tldr.enable {
        platform = "common";
        source = "${cfg.package}/share/tldr/pages.common/pg-attention-actions.md";
      };
    }
  );
}
