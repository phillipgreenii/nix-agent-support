# Eval-level test of the Background-band rule inside tests/launchd-registry-stub.nix
# (the shared base rule, personal ADR 0063, evaluated through the stub's `assertions`).
# A fixture module defines registry entries; the cases check which of the stub's
# assertions fail. Consumed by checks.<system>.test-launchd-registry-stub-band.
{
  lib,
  launchdBackgroundBand,
}:
let
  assertionsStub =
    { lib, ... }:
    {
      options.assertions = lib.mkOption {
        type = lib.types.listOf lib.types.anything;
        default = [ ];
      };
    };

  evalWith =
    {
      declareAssertions ? true,
      agents,
    }:
    (lib.evalModules {
      modules = [
        (import ./launchd-registry-stub.nix { inherit lib launchdBackgroundBand; })
        { phillipgreenii.programs.launchdServices.userAgents = agents; }
      ]
      ++ lib.optional declareAssertions assertionsStub;
    }).config;

  failed = c: map (a: a.message) (lib.filter (a: !a.assertion) c.assertions);
  mentions = needle: msgs: lib.any (m: lib.hasInfix needle m) msgs;

  background = {
    script = "true";
    serviceConfig.ProcessType = "Background";
  };
  bandOk = {
    serves = false;
    reason = "A timer-driven batch that nothing waits on.";
  };

  cases = [
    {
      name = "an unannotated Background entry fails LB1";
      ok =
        let
          f = failed (evalWith {
            agents.batch = background;
          });
        in
        lib.length f == 1
        && mentions "LB1" f
        && mentions "userAgents.batch" f
        && mentions "(nix-personal ADR 0063)" f;
    }
    {
      name = "an annotated non-serving Background entry passes";
      ok =
        failed (evalWith {
          agents.batch = background // {
            backgroundBand = bandOk;
          };
        }) == [ ];
    }
    {
      name = "a serving Background entry without a decision fails LB2";
      ok = mentions "LB2" (
        failed (evalWith {
          agents.api = background // {
            backgroundBand = {
              serves = true;
              reason = "Answers scrapes.";
            };
          };
        })
      );
    }
    {
      name = "a serving Background entry with a recorded decision passes";
      ok =
        failed (evalWith {
          agents.api = background // {
            backgroundBand = {
              serves = true;
              reason = "Answers scrapes.";
              decision = "Phillip, 2026-12-02: \"example ruling\"";
            };
          };
        }) == [ ];
    }
    {
      name = "a band on a Standard entry fails LB4";
      ok = mentions "LB4" (
        failed (evalWith {
          agents.svc = {
            script = "true";
            backgroundBand = bandOk;
          };
        })
      );
    }
    {
      name = "an unbanded Standard entry (ProcessType set or unset) passes";
      ok =
        failed (evalWith {
          agents = {
            plain.script = "true";
            std = {
              script = "true";
              serviceConfig.ProcessType = "Standard";
            };
          };
        }) == [ ];
    }
    {
      name = "a disabled Background entry is not checked";
      ok =
        failed (evalWith {
          agents.batch = background // {
            enable = false;
          };
        }) == [ ];
    }
    {
      name = "a module set that declares no assertions option still evaluates";
      ok =
        (evalWith {
          declareAssertions = false;
          agents.batch = background;
        }).phillipgreenii.programs.launchdServices.userAgents
          ? batch;
    }
  ];
in
{
  failures = map (c: c.name) (lib.filter (c: !c.ok) cases);
  caseCount = lib.length cases;
}
