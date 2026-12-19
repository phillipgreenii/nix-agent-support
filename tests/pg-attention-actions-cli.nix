# Fixtures for checks.<system>.test-pg-attention-actions-cli: the pg-attention-actions
# CLI as the home-manager module configures it (the real Go binary with the rendered
# actions.json beside it in the nix store), driven by tests/pg-attention-actions/cli.bats.
#
# Fixture actions are entries of the module's `actions` option whose argv[0] is a store
# path to a fake tool, and the recording fake notifier is the module's `notifier` option,
# so the baked registry and the fakes sit in one configured package. Degraded variants
# copy the configured package with a damaged (or absent) registry file; they must be
# store paths because the CLI only trusts a registry inside the store beside its binary.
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

  # A tool that prints its environment variable names (sorted), its working
  # directory and a marker line proving it ran.
  dumpTool = pkgs.writeShellScriptBin "dump-env" ''
    echo FAKE-RAN
    ${pkgs.coreutils}/bin/env | ${pkgs.coreutils}/bin/cut -d= -f1 | ${pkgs.coreutils}/bin/sort | ${pkgs.gnused}/bin/sed 's/^/ENVNAME /'
    echo "HOME=$HOME"
    echo "XDG_CONFIG_HOME=$XDG_CONFIG_HOME"
    echo "PATH=$PATH"
    echo "TMPDIR=$TMPDIR"
    echo "CWD=$(${pkgs.coreutils}/bin/pwd -P)"
    echo "HOMEPHYS=$(cd "$HOME" && ${pkgs.coreutils}/bin/pwd -P)"
  '';

  # A tool whose output is longer than a notification body may be.
  chattyTool = pkgs.writeShellScriptBin "chatty" ''
    for i in 1 2 3 4 5 6 7 8; do
      printf 'line %s %s\n' "$i" "$(${pkgs.coreutils}/bin/head -c 100 /dev/zero | ${pkgs.coreutils}/bin/tr '\0' x)"
    done
  '';

  quietTool = pkgs.writeShellScriptBin "quiet" "echo FAKE-RAN";

  # The recording notifier: one file per call under $NOTIFY_LOG_DIR holding each
  # argument followed by a NUL.
  notifier = pkgs.writeShellScript "fake-notifier" ''
    n=$(${pkgs.coreutils}/bin/ls "$NOTIFY_LOG_DIR" | ${pkgs.coreutils}/bin/wc -l)
    printf '%s\0' "$@" > "$NOTIFY_LOG_DIR/call.$n"
  '';

  evalWith =
    mods:
    (lib.evalModules {
      specialArgs = { inherit pkgs; };
      modules = [
        stubs
        ../home/programs/pg-attention-actions/default.nix
        {
          phillipgreenii.programs.pg-attention-actions = {
            enable = true;
            notifier = "${notifier}";
            actions = {
              "dump-env" = {
                label = "Dump env";
                argv = [ "${dumpTool}/bin/dump-env" ];
                agent = "allowed";
                env.FIXED_VAR = "fixed";
              };
              "dump-env-human" = {
                label = "Dump env human";
                argv = [ "${dumpTool}/bin/dump-env" ];
                agent = "human_only";
                passEnv = [ "PASSED_VAR" ];
                env.FIXED_VAR = "fixed";
              };
              chatty = {
                label = "Chatty";
                argv = [ "${chattyTool}/bin/chatty" ];
                agent = "allowed";
              };
              quiet = {
                label = "Quiet";
                argv = [ "${quietTool}/bin/quiet" ];
                agent = "allowed";
              };
            };
          };
        }
      ]
      ++ mods;
    }).config;

  cfg = evalWith [ ];
  configured = cfg.phillipgreenii.programs.pg-attention-actions.package;

  variant =
    name: script:
    pkgs.runCommand "pg-attention-actions-${name}" { } ''
      mkdir -p $out/bin $out/share/pg-attention-actions
      cp ${configured}/bin/pg-attention-actions $out/bin/pg-attention-actions
      ${script}
    '';
in
{
  failedAssertions = lib.filter (a: !a.assertion) cfg.assertions;
  inherit configured;
  # Registry variants beside a copy of the same binary.
  badJson = variant "bad-json" "echo '{not json' > $out/share/pg-attention-actions/actions.json";
  newerSchema = variant "newer-schema" ''
    echo '{"schema_version": 999, "actions": [], "rules": []}' > $out/share/pg-attention-actions/actions.json
  '';
  noRegistry = variant "no-registry" "true";
  # The base binary as the overlay builds it, with no registry beside it.
  base = pkgs.pg-attention-actions;
}
