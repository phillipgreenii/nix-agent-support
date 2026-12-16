# Eval test: every claude-extended-tool-approver assertion MESSAGE must evaluate
# for a configuration whose assertions all pass. A message that interpolates a
# validator result which is null on success (tempRootProblem and friends) throws
# "cannot coerce null to a string" as soon as the message is forced, and would hide
# the real failure the first time an assertion ever fails.
# builtins.tryEval cannot catch that error, so the negative control is a source
# guard: the same check run over the module text with the toString wrappers
# stripped must report offenders.
# Consumed by checks.<system>.test-ceta-assertion-messages in flake.nix.
{
  lib,
  pkgs,
  llm-agents,
}:
let
  inherit (import ./pg-router-ccpool-handler-eval-hm.nix { inherit lib pkgs llm-agents; })
    evalHMWith
    ;
  modulePath = ../home/programs/claude-extended-tool-approver/default.nix;
  cfg = evalHMWith {
    extraModules = [
      modulePath
      (
        { lib, ... }:
        {
          options.phillipgreenii.programs.claude-code = {
            enable = lib.mkEnableOption "claude (stub)";
            knownAbsentRoots = lib.mkOption {
              type = lib.types.listOf lib.types.str;
              default = [ ];
            };
          };
        }
      )
      {
        phillipgreenii.programs.claude-code.enable = true;
        phillipgreenii.programs.claude-extended-tool-approver = {
          enable = true;
          package = pkgs.hello;
          extraTempRoots = [ "/tmp-root-a" ];
          extraReadOnlyPrefixRoots = [ "/home/tester/.cache/pd-*" ];
          unattendedExtraReadOnlyRoots = [ "/var/log" ];
          sweptRoots = [
            {
              path = "/swept-root";
              marker = ".swept-marker";
              depth = 2;
            }
          ];
        };
      }
    ];
  };
  cetaAssertions = lib.filter (
    a: lib.hasInfix "claude-extended-tool-approver." a.message
  ) cfg.assertions;
  prefixes = [
    "extraTempRoots"
    "extraReadOnlyPrefixRoots"
    "unattendedExtraReadOnlyRoots"
    "sweptRoots"
  ];
  hasPrefixed =
    p: lib.any (a: lib.hasInfix "claude-extended-tool-approver.${p}:" a.message) cetaAssertions;

  skillTools = [
    "sqlite"
    "jq"
  ];

  # Source guard: an interpolated "...Problem <arg>" not wrapped in toString.
  src = builtins.readFile modulePath;
  bare = lib.filter (l: builtins.match ".*[$][{][a-zA-Z]+Problem [a-z]+[}].*" l != null) (
    lib.splitString "\n" src
  );
  stripped = builtins.replaceStrings [ "toString (" ] [ "(" ] src;
  strippedBare = lib.filter (
    l: builtins.match ".*[$][{]\\([a-zA-Z]+Problem [a-z]+\\)[}].*" l != null
  ) (lib.splitString "\n" stripped);
in
{
  failures =
    lib.optional (!(lib.all hasPrefixed prefixes)) "one of the four assertion groups did not render"
    ++ lib.optional (lib.any (
      a: !a.assertion
    ) cetaAssertions) "a passing configuration failed an assertion"
    ++ lib.optional (
      bare != [ ]
    ) "an assertion message interpolates a validator result without toString"
    ++ lib.optional (strippedBare == [ ]) "negative control: stripping toString was not detected"
    # The plugin's identify-hook-misses skill shells out to sqlite3 and jq, so the
    # module that ships the plugin must install them. The stubbed ceta package is
    # pkgs.hello, so neither name can come from anywhere but the module's own list.
    ++ lib.concatMap (
      n:
      lib.optional (
        !(lib.any (p: (p.pname or p.name or "") == n) cfg.home.packages)
      ) "home.packages lacks ${n}"
    ) skillTools;
  # Forcing every message is the check itself: a null interpolation throws here.
  forced = builtins.deepSeq (map (a: a.message) cetaAssertions) true;
}
