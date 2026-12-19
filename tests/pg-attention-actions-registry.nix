# Eval-level test of the pg-attention-actions registry module
# (home/programs/pg-attention-actions): the negative fixtures that prove its
# nix-evaluation-time validation, plus the rendered artifacts the shell half of
# checks.<system>.test-pg-attention-actions-registry inspects.
#
# A fixture is "rejected" when evaluation throws (type conflict, enum, empty list)
# or a module assertion fails; "warns" when config.warnings is non-empty.
#
# Returns { failures; caseCount; artifacts; }.
{ lib, pkgs }:
let
  stubs =
    { lib, ... }:
    {
      options = {
        home.packages = lib.mkOption {
          type = lib.types.listOf lib.types.package;
          default = [ ];
        };
        xdg.configFile = lib.mkOption {
          type = lib.types.attrsOf (
            lib.types.submodule { options.source = lib.mkOption { type = lib.types.path; }; }
          );
          default = { };
        };
        assertions = lib.mkOption {
          type = lib.types.listOf lib.types.unspecified;
          default = [ ];
        };
        warnings = lib.mkOption {
          type = lib.types.listOf lib.types.str;
          default = [ ];
        };
      };
    };

  # Declares phillipgreenii.programs so a contributing fixture can probe it without
  # this module being imported (the reclaimer test shape).
  programsStub =
    { lib, ... }:
    {
      options.phillipgreenii.programs.unrelated = lib.mkOption {
        type = lib.types.bool;
        default = false;
      };
    };

  modulePath = ../home/programs/pg-attention-actions/default.nix;

  evalWith =
    mods:
    (lib.evalModules {
      specialArgs = { inherit pkgs; };
      modules = [
        stubs
        programsStub
        modulePath
        { phillipgreenii.programs.pg-attention-actions.enable = true; }
      ]
      ++ mods;
    }).config;

  tool = "${pkgs.hello}/bin/hello";

  base = {
    label = "Example";
    argv = [
      tool
      "--greeting=hi"
    ];
    agent = "allowed";
  };
  act = id: a: { phillipgreenii.programs.pg-attention-actions.actions.${id} = a; };
  rules = r: { phillipgreenii.programs.pg-attention-actions.rules = r; };
  withBase = extra: [ (act "example" (base // extra)) ];
  oneRule = r: withBase { } ++ [ (rules [ r ]) ];

  failedAssertions = c: lib.filter (a: !a.assertion) c.assertions;
  # Forcing the rendered attrs forces every option value, so a type error throws here.
  probeIn =
    ev: mods:
    builtins.tryEval (
      let
        c = ev mods;
      in
      builtins.deepSeq c.phillipgreenii.programs.pg-attention-actions.rendered {
        failed = failedAssertions c;
        inherit (c) warnings;
      }
    );
  acceptedIn =
    ev: mods:
    let
      p = probeIn ev mods;
    in
    p.success && p.value.failed == [ ];
  probe = probeIn evalWith;
  accepted = acceptedIn evalWith;
  rejected = mods: !(accepted mods);
  warns =
    mods:
    let
      p = probe mods;
    in
    p.success && p.value.failed == [ ] && p.value.warnings != [ ];
  quiet =
    mods:
    let
      p = probe mods;
    in
    p.success && p.value.failed == [ ] && p.value.warnings == [ ];

  withForbidden = extraArgs: argv: [
    (act "example" (base // { inherit argv; }))
    { phillipgreenii.programs.pg-attention-actions.extraForbiddenArgs = extraArgs; }
  ];

  # The reclaimer module evaluated together with the registry module, the way a
  # home configuration holds both (its own stubs: tldr and the home directory).
  reclaimerStubs =
    { lib, ... }:
    {
      options = {
        programs.tldr = {
          enable = lib.mkOption {
            type = lib.types.bool;
            default = false;
          };
          customPages = lib.mkOption {
            type = lib.types.attrsOf lib.types.anything;
            default = { };
          };
        };
        home.homeDirectory = lib.mkOption {
          type = lib.types.str;
          default = "/example/home";
        };
      };
    };
  reclaimerPath = ../home/programs/pg-disk-reclaimer/default.nix;
  evalRec =
    mods:
    (lib.evalModules {
      specialArgs = {
        inherit pkgs;
        osConfig = null;
      };
      modules = [
        stubs
        reclaimerStubs
        modulePath
        reclaimerPath
        {
          phillipgreenii.programs.pg-attention-actions.enable = true;
          phillipgreenii.programs.pg-disk-reclaimer.enable = true;
        }
      ]
      ++ mods;
    }).config;
  recAccepted = acceptedIn evalRec;
  recRejected = mods: !(recAccepted mods);
  recQuiet =
    mods:
    let
      p = probeIn evalRec mods;
    in
    p.success && p.value.failed == [ ] && p.value.warnings == [ ];
  recAct = id: a: { phillipgreenii.programs.pg-attention-actions.actions.${id} = a; };
  force = lib.mkForce;
  reclaimerBin = "${pkgs.pg-disk-reclaimer}/bin/pg-disk-reclaimer";
  recBase = evalRec [ ];
  recActions = recBase.phillipgreenii.programs.pg-attention-actions.actions;
  # An item with a level 4 variant, to reach the interactive branch.
  deepItem = {
    phillipgreenii.programs.pg-disk-reclaimer.registryEntries = [
      {
        id = "deep-item";
        description = "d";
        path = "~/d";
        displayCommand = "true";
        variants = [
          {
            aggressiveness = 4;
            variantDescription = "d";
            dryRunCommand = "true";
            removeCommand = "true";
          }
        ];
      }
    ];
  };
  deepSelect = [
    deepItem
    {
      phillipgreenii.programs.pg-disk-reclaimer.attentionActions = {
        itemIds = [ "deep-item" ];
        aggressiveness = 4;
      };
    }
  ];
  # Level 2 selection of an item that exists but whose variants stop at 2.
  pinOf = recActions.disk-reclaim-dry-run.env.XDG_CONFIG_HOME;

  cases = [
    {
      name = "a valid allowed action is accepted without warnings";
      ok = quiet (withBase { });
    }
    {
      name = "a rule naming an id absent from the registry fails";
      ok = rejected (oneRule {
        match_keys = [ "k" ];
        action_ids = [ "missing" ];
      });
    }
    {
      name = "a rule naming a registered id is accepted";
      ok = accepted (oneRule {
        match_keys = [ "k" ];
        action_ids = [ "example" ];
        min_severity = "high";
        source = "s";
        type = "alert";
      });
    }
    {
      name = "two modules giving one id a different argv fail (types.uniq)";
      ok = rejected (
        withBase { }
        ++ [
          (act "example" {
            argv = [
              tool
              "--other"
            ];
          })
        ]
      );
    }
    {
      name = "two modules giving one id a different label fail";
      ok = rejected (withBase { } ++ [ (act "example" { label = "Other"; }) ]);
    }
    {
      name = "an id with an uppercase letter fails the id regex";
      ok = rejected [ (act "Bad" base) ];
    }
    {
      name = "an id starting with a dash fails the id regex";
      ok = rejected [ (act "-bad" base) ];
    }
    {
      name = "an id with an underscore fails the id regex";
      ok = rejected [ (act "bad_id" base) ];
    }
    {
      name = "digits and dashes in an id pass the id regex";
      ok = accepted [ (act "0-ok-1" base) ];
    }
    {
      name = "a relative argv[0] fails";
      ok = rejected (withBase {
        argv = [
          "bin/hello"
          "x"
        ];
      });
    }
    {
      name = "a bare-name argv[0] fails";
      ok = rejected (withBase {
        argv = [ "hello" ];
      });
    }
    {
      name = "a store path without /bin/ fails";
      ok = rejected (withBase {
        argv = [ "${pkgs.hello}" ];
      });
    }
    {
      name = "a store path argv[0] passes";
      ok = accepted (withBase {
        argv = [ tool ];
      });
    }
    {
      name = "an empty argv fails";
      ok = rejected (withBase {
        argv = [ ];
      });
    }
    {
      name = "agent outside the two values fails";
      ok = rejected (withBase {
        agent = "robot";
      });
    }
    {
      name = "human_only is accepted";
      ok = accepted (withBase {
        agent = "human_only";
      });
    }
    {
      name = "requires_interactive with agent = allowed fails";
      ok = rejected (withBase {
        requires_interactive = true;
      });
    }
    {
      name = "requires_interactive with agent = human_only is accepted";
      ok = accepted (withBase {
        agent = "human_only";
        requires_interactive = true;
      });
    }
    {
      name = "confirm with agent = allowed warns";
      ok = warns (withBase {
        confirm = true;
      });
    }
    {
      name = "confirm with agent = human_only does not warn";
      ok = quiet (withBase {
        agent = "human_only";
        confirm = true;
      });
    }
    {
      name = "timeout_seconds on an interactive action fails";
      ok = rejected (withBase {
        agent = "human_only";
        requires_interactive = true;
        timeout_seconds = 60;
      });
    }
    {
      name = "timeout_seconds above 540 on an allowed entry fails";
      ok = rejected (withBase {
        timeout_seconds = 541;
      });
    }
    {
      name = "timeout_seconds of exactly 540 on an allowed entry passes";
      ok = accepted (withBase {
        timeout_seconds = 540;
      });
    }
    {
      name = "timeout_seconds above 540 on a human_only entry passes";
      ok = accepted (withBase {
        agent = "human_only";
        timeout_seconds = 900;
      });
    }
    {
      name = "a zero timeout_seconds fails";
      ok = rejected (withBase {
        timeout_seconds = 0;
      });
    }
    {
      name = "passEnv on an allowed entry fails";
      ok = rejected (withBase {
        passEnv = [ "DISPLAY" ];
      });
    }
    {
      name = "passEnv on a human_only entry passes";
      ok = accepted (withBase {
        agent = "human_only";
        passEnv = [ "DISPLAY" ];
      });
    }
    {
      name = "--yes in argv is forbidden";
      ok = rejected (
        withForbidden
          [ ]
          [
            tool
            "--yes"
          ]
      );
    }
    {
      name = "--yes stays forbidden when another module adds an extraForbiddenArgs entry";
      ok = rejected (
        withForbidden
          [ "--force" ]
          [
            tool
            "--yes"
          ]
      );
    }
    {
      name = "an extraForbiddenArgs entry is itself forbidden";
      ok = rejected (
        withForbidden
          [ "--force" ]
          [
            tool
            "--force"
          ]
      );
    }
    {
      name = "an argv element not in the forbidden set passes";
      ok = accepted (
        withForbidden
          [ "--force" ]
          [
            tool
            "--dry-run"
          ]
      );
    }
    {
      name = "min_severity outside the enum fails";
      ok = rejected (oneRule {
        match_keys = [ "k" ];
        action_ids = [ "example" ];
        min_severity = "urgent";
      });
    }
    {
      name = "an empty match_keys list fails";
      ok = rejected (oneRule {
        match_keys = [ ];
        action_ids = [ "example" ];
      });
    }
    {
      name = "an empty action_ids list fails";
      ok = rejected (oneRule {
        match_keys = [ "k" ];
        action_ids = [ ];
      });
    }
    {
      name = "destructive with no confirmation warns";
      ok = warns (withBase {
        destructive = true;
      });
    }
    {
      name = "destructive with confirm on a human_only entry does not warn";
      ok = quiet (withBase {
        agent = "human_only";
        destructive = true;
        confirm = true;
      });
    }
    {
      name = "destructive and requires_interactive does not warn";
      ok = quiet (withBase {
        agent = "human_only";
        destructive = true;
        requires_interactive = true;
      });
    }
    {
      name = "a contributor gated on the option declaration evaluates without this module";
      ok =
        let
          gated =
            { lib, options, ... }:
            {
              config = lib.optionalAttrs (options.phillipgreenii.programs ? pg-attention-actions) {
                phillipgreenii.programs.pg-attention-actions.actions.gated = base;
              };
            };
          without =
            (lib.evalModules {
              specialArgs = { inherit pkgs; };
              modules = [
                stubs
                programsStub
                gated
              ];
            }).config;
          withIt = evalWith [ gated ];
        in
        without.phillipgreenii.programs.unrelated == false
        && withIt.phillipgreenii.programs.pg-attention-actions.actions ? gated;
    }
    {
      name = "the module defines nothing when disabled";
      ok =
        let
          c =
            (lib.evalModules {
              specialArgs = { inherit pkgs; };
              modules = [
                stubs
                programsStub
                modulePath
              ];
            }).config;
        in
        c.home.packages == [ ] && c.xdg.configFile == { };
    }
    # ---- the reclaimer's contribution (low-disk example) ----
    {
      name = "the reclaimer contributes both reclaim entries and the host disk rule, quietly";
      ok =
        recQuiet [ ]
        &&
          lib.attrNames recActions == [
            "disk-reclaim-apply"
            "disk-reclaim-dry-run"
          ]
        && recActions.disk-reclaim-dry-run.agent == "allowed"
        && recActions.disk-reclaim-apply.agent == "human_only"
        && builtins.length recBase.phillipgreenii.programs.pg-attention-actions.rules == 1;
    }
    {
      name = "the shipped rule lists exactly the two host disk uids with no severity floor";
      ok =
        let
          r = builtins.head recBase.phillipgreenii.programs.pg-attention-actions.rendered.rules;
        in
        r == {
          source = "pg-connector-alert-alertmanager";
          type = "alert";
          match_keys = [
            "host-disk-low"
            "host-disk-early-warning"
          ];
          action_ids = [
            "disk-reclaim-dry-run"
            "disk-reclaim-apply"
          ];
        };
    }
    {
      name = "the dry run is a bare reclaim with explicit ids and the apply adds only --apply";
      ok =
        let
          dry = recActions.disk-reclaim-dry-run.argv;
          apply = recActions.disk-reclaim-apply.argv;
        in
        builtins.elemAt dry 1 == "reclaim"
        && !(lib.elem "--apply" dry)
        && lib.elem "--apply" apply
        && lib.remove "--apply" apply == dry;
    }
    {
      name = "a level 2 apply entry confirms and is not interactive";
      ok =
        recActions.disk-reclaim-apply.confirm
        && !recActions.disk-reclaim-apply.requires_interactive
        && recActions.disk-reclaim-apply.timeout_seconds == 1800;
    }
    {
      name = "a level 4 selection makes the apply entry interactive without confirm";
      ok =
        let
          a = (evalRec deepSelect).phillipgreenii.programs.pg-attention-actions.actions.disk-reclaim-apply;
        in
        recAccepted deepSelect && a.requires_interactive && !a.confirm;
    }
    {
      name = "an apply entry at level 4 reaching a level 4 variant without requires_interactive fails";
      ok = recRejected (
        deepSelect
        ++ [
          (recAct "disk-reclaim-apply" {
            requires_interactive = force false;
            confirm = force true;
          })
        ]
      );
    }
    {
      name = "a level 2 apply entry without confirm fails";
      ok = recRejected [ (recAct "disk-reclaim-apply" { confirm = force false; }) ];
    }
    {
      name = "an apply entry marked allowed fails";
      ok = recRejected [ (recAct "disk-reclaim-apply" { agent = force "allowed"; }) ];
    }
    {
      name = "an item id absent from the reclaimer registry fails";
      ok = recRejected [
        { phillipgreenii.programs.pg-disk-reclaimer.attentionActions.itemIds = [ "no-such-item" ]; }
      ];
    }
    {
      name = "a reclaim entry without the config pin fails";
      ok = recRejected [
        (recAct "disk-reclaim-dry-run" { env = force { }; })
      ];
    }
    {
      name = "a reclaim entry pinned to a user-writable directory fails";
      ok = recRejected [
        (recAct "disk-reclaim-apply" { env.XDG_CONFIG_HOME = force "/home/x/.config"; })
      ];
    }
    {
      name = "a third-party reclaim entry without the pin fails";
      ok = recRejected [
        (recAct "my-reclaim" {
          label = "Mine";
          argv = [
            reclaimerBin
            "reclaim"
            "--aggressiveness"
            "1"
            "library-caches"
          ];
          agent = "allowed";
        })
      ];
    }
    {
      name = "a third-party reclaim entry carrying the pin is accepted";
      ok = recAccepted [
        (recAct "my-reclaim" {
          label = "Mine";
          argv = [
            reclaimerBin
            "reclaim"
            "--aggressiveness"
            "1"
            "library-caches"
          ];
          agent = "allowed";
          env.XDG_CONFIG_HOME = pinOf;
        })
      ];
    }
    {
      name = "the pin is a store directory holding pg-disk-reclaimer/registry.json";
      ok = lib.hasPrefix "${builtins.storeDir}/" pinOf;
    }
    {
      name = "the reclaimer defines no actions when attentionActions is disabled";
      ok =
        (evalRec [
          { phillipgreenii.programs.pg-disk-reclaimer.attentionActions.enable = false; }
        ]).phillipgreenii.programs.pg-attention-actions.actions == { };
    }
    {
      name = "the reclaimer module evaluates without the registry module";
      ok =
        let
          c =
            (lib.evalModules {
              specialArgs = {
                inherit pkgs;
                osConfig = null;
              };
              modules = [
                stubs
                reclaimerStubs
                programsStub
                reclaimerPath
                { phillipgreenii.programs.pg-disk-reclaimer.enable = true; }
              ];
            }).config;
        in
        failedAssertions c == [ ];
    }
  ];

  # The artifacts the shell half inspects: a rich enabled configuration.
  rich = evalWith [
    (act "dry-run" (
      base
      // {
        description = "Dry run";
        env.XDG_CONFIG_HOME = "${pkgs.hello}";
      }
    ))
    (act "apply" {
      label = "Apply";
      argv = [
        tool
        "--apply"
      ];
      agent = "human_only";
      destructive = true;
      requires_interactive = true;
    })
    (rules [
      {
        source = "backend";
        type = "alert";
        match_keys = [ "k1" ];
        min_severity = "high";
        action_ids = [
          "dry-run"
          "apply"
        ];
      }
    ])
  ];
  richCfg = rich.phillipgreenii.programs.pg-attention-actions;

  failures = map (c: c.name) (lib.filter (c: !c.ok) cases);
in
{
  inherit failures;
  caseCount = builtins.length cases;
  artifacts = {
    inherit (richCfg) package;
    xdgFile = rich.xdg.configFile."pg-attention-actions/actions.json".source;
  };
  # The reclaimer's evaluated argv, for the CETA grant check in the shell half.
  reclaimArgv = {
    dryRun = recActions.disk-reclaim-dry-run.argv;
    apply = recActions.disk-reclaim-apply.argv;
    applyAgent = recActions.disk-reclaim-apply.agent;
  };
}
