# Eval-level test of the beads home module's custom-type list and activation step:
# the module is evaluated against stubs of the home-manager options it writes
# (home.packages, home.activation with a stubbed lib.hm.dag, home.sessionVariables,
# programs.*, assertions). Consumed by checks.<system>.test-beads-custom-types-hm.
#
# All values are EXAMPLE values.
{ lib, pkgs }:
let
  stubPkg = name: pkgs.writeShellScriptBin name "exit 0";
  fakeBd = stubPkg "bd";
  fakeDolt = stubPkg "dolt";
  fakeReconcile = stubPkg "bd-reconcile-types";

  # home-manager's extended lib: only lib.hm.dag.entryAfter is used.
  hmLib = lib // {
    hm = (lib.hm or { }) // {
      dag = (lib.hm.dag or { }) // {
        entryAfter = deps: text: { inherit deps text; };
      };
    };
  };

  pkgs' = pkgs // {
    unstable = {
      dolt = fakeDolt;
    };
  };

  stubs = _: {
    options = {
      assertions = lib.mkOption {
        type = lib.types.listOf lib.types.anything;
        default = [ ];
      };
      home = {
        packages = lib.mkOption {
          type = lib.types.listOf lib.types.package;
          default = [ ];
        };
        activation = lib.mkOption {
          type = lib.types.attrsOf lib.types.anything;
          default = { };
        };
        sessionVariables = lib.mkOption {
          type = lib.types.attrsOf lib.types.anything;
          default = { };
        };
      };
      programs = {
        bash.initExtra = lib.mkOption {
          type = lib.types.lines;
          default = "";
        };
        zsh.initContent = lib.mkOption {
          type = lib.types.lines;
          default = "";
        };
        tldr = {
          enable = lib.mkOption {
            type = lib.types.bool;
            default = true;
          };
          customPages = lib.mkOption {
            type = lib.types.attrsOf lib.types.anything;
            default = { };
          };
        };
      };
      phillipgreenii.programs.bash.enable = lib.mkOption {
        type = lib.types.bool;
        default = false;
      };
      phillipgreenii.programs.zsh.enable = lib.mkOption {
        type = lib.types.bool;
        default = false;
      };
    };
  };

  evaluate =
    {
      withHandoff ? false,
      beadsCfg ? { },
      extra ? [ ],
    }:
    lib.evalModules {
      specialArgs = {
        pkgs = pkgs';
        lib = hmLib;
      };
      modules = [
        stubs
        ../home/programs/beads/default.nix
        {
          phillipgreenii.programs.beads = {
            enable = true;
            package = fakeBd;
            reconcilePackage = fakeReconcile;
          }
          // beadsCfg;
        }
      ]
      ++ lib.optionals withHandoff [
        ../home/programs/handoff-create/default.nix
        {
          options.phillipgreenii.programs.claude-code.enable = lib.mkOption {
            type = lib.types.bool;
            default = false;
          };
          config.phillipgreenii.programs.handoff-create = {
            enable = true;
            package = stubPkg "handoff-create";
          };
        }
      ]
      ++ extra;
    };

  # String context is dropped so the substring checks (builtins.match) accept store paths.
  scriptOf =
    c:
    builtins.unsafeDiscardStringContext (c.config.home.activation.beadsReconcileCustomTypes.text or "");
  plain = p: builtins.unsafeDiscardStringContext (toString p);
  hasEntry = c: c.config.home.activation ? beadsReconcileCustomTypes;
  failed = c: lib.filter (a: !a.assertion) c.config.assertions;
  count = needle: hay: builtins.length (lib.splitString needle hay) - 1;

  noTypes = evaluate { beadsCfg.trackerRoots = [ "/t/one" ]; };
  noRoots = evaluate { beadsCfg.customTypes = [ "alpha" ]; };
  twoTypes = evaluate {
    beadsCfg.trackerRoots = [ "/t/one" ];
    extra = [
      { phillipgreenii.programs.beads.customTypes = [ "zeta" ]; }
      { phillipgreenii.programs.beads.customTypes = [ "alpha" ]; }
      { phillipgreenii.programs.beads.customTypes = [ "zeta" ]; }
    ];
  };
  twoRoots = evaluate {
    beadsCfg = {
      customTypes = [ "alpha" ];
      trackerRoots = [
        "/t/one"
        "/t/two"
      ];
    };
  };
  withHandoff = evaluate {
    withHandoff = true;
    beadsCfg.trackerRoots = [ "/t/one" ];
  };
  # negative control: the handoff module is not loaded, so nothing appends handoff
  withoutAppend = evaluate {
    beadsCfg = {
      trackerRoots = [ "/t/one" ];
      customTypes = [ "alpha" ];
    };
  };
  relative = evaluate {
    beadsCfg = {
      customTypes = [ "alpha" ];
      trackerRoots = [ "rel/root" ];
    };
  };
  disabled = evaluate {
    beadsCfg = {
      enable = lib.mkForce false;
      customTypes = [ "alpha" ];
      trackerRoots = [ "/t/one" ];
    };
  };

  cases = {
    noTypeNoEntry = !(hasEntry noTypes);
    noRootNoEntry = !(hasEntry noRoots);
    disabledNoEntry = !(hasEntry disabled);
    typesSortedOnce =
      lib.hasInfix "--type alpha --type zeta ||" (scriptOf twoTypes)
      && count "--type zeta" (scriptOf twoTypes) == 1
      && count "--type alpha" (scriptOf twoTypes) == 1;
    onePerRootForOneRoot = count "bd-reconcile-types --bd-dir" (scriptOf twoTypes) == 1;
    twoRootsTwoInvocations =
      count "bd-reconcile-types --bd-dir" (scriptOf twoRoots) == 2
      && lib.hasInfix "--bd-dir /t/one" (scriptOf twoRoots)
      && lib.hasInfix "--bd-dir /t/two" (scriptOf twoRoots);
    runsAfterWriteBoundary =
      twoRoots.config.home.activation.beadsReconcileCustomTypes.deps == [ "writeBoundary" ];
    namesStoreBd = lib.hasInfix "--bd ${plain fakeBd}/bin/bd" (scriptOf twoRoots);
    usesReconcilePackage = lib.hasInfix "${plain fakeReconcile}/bin/bd-reconcile-types" (
      scriptOf twoRoots
    );
    dryRunAndTolerant =
      lib.hasPrefix "$DRY_RUN_CMD " (scriptOf twoRoots) && lib.hasSuffix "|| true" (scriptOf twoRoots);
    handoffContributes = lib.hasInfix "--type handoff" (scriptOf withHandoff);
    negativeControlLacksHandoff = !(lib.hasInfix "--type handoff" (scriptOf withoutAppend));
    relativeRootAsserts =
      builtins.length (failed relative) == 1
      && lib.hasInfix "rel/root" (builtins.head (failed relative)).message;
    absoluteRootsPass = failed twoRoots == [ ];
    installsPackages = lib.all (p: builtins.elem p twoRoots.config.home.packages) [
      fakeBd
      fakeReconcile
    ];
    tldrRegistered =
      twoRoots.config.programs.tldr.customPages.bd-reconcile-types.source
      == "${fakeReconcile}/share/tldr/pages.common/bd-reconcile-types.md";
  };
in
{
  failures = lib.attrNames (lib.filterAttrs (_: ok: !ok) cases);
  inherit cases;
}
