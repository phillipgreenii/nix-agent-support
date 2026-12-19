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
  probe =
    mods:
    builtins.tryEval (
      let
        c = evalWith mods;
      in
      builtins.deepSeq c.phillipgreenii.programs.pg-attention-actions.rendered {
        failed = failedAssertions c;
        inherit (c) warnings;
      }
    );
  accepted =
    mods:
    let
      p = probe mods;
    in
    p.success && p.value.failed == [ ];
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
}
