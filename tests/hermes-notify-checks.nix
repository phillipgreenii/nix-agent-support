# Checks for the Hermes notifications (home/programs/hermes/notify.nix, design 7.7), imported by
# tests/hermes-checks.nix and consumed as checks.<system>.test-hermes-notify.
#
# The eval cases pin the options, the absence of a digest job and the log source; the script
# check runs the installed `hermes-notify` against a pg-osx-notify stub that records its argv.
#
# All values are EXAMPLE values.
{
  lib,
  pkgs,
  hermes, # the evaluated phillipgreenii.programs.hermes of a default enabled user
  evalHermes,
}:
let
  readme = builtins.readFile ../home/programs/hermes/README.md;
  evalNotify =
    notifyCfg:
    (evalHermes {
      phillipgreenii.programs.hermes = {
        enable = true;
        installId = "example-install-id";
        notify = notifyCfg;
      };
    });

  cases = [
    {
      name = "there is no daily digest job and no digest option (the end-of-day mark replaces it)";
      ok = !(hermes.cron.jobs ? daily-digest) && !(hermes.notify ? digest);
    }
    {
      name = "the rate cap defaults are 6 per hour with active notifications exempt, and the README says so";
      ok =
        hermes.notify.rateCap.max == 6
        && hermes.notify.rateCap.windowSeconds == 3600
        && hermes.notify.rateCap.exemptActive
        && lib.hasInfix "6 notifications per 3600 seconds" readme
        && lib.hasInfix "Active notifications are exempt" readme;
    }
    {
      name = "the notification log is a registered log source";
      ok =
        hermes.observability.logSources.hermes-notifications.format == "jsonl"
        && lib.hasSuffix "hermes-notifications/*.jsonl" hermes.observability.logSources.hermes-notifications.path;
    }
    {
      name = "a bead URL template without {id} fails an assertion";
      ok =
        lib.any (a: !a.assertion)
          (evalNotify { beadUrlTemplate = "https://beads.example.test/"; }).assertions;
    }
    {
      name = "the defaults pass every assertion";
      ok = lib.all (a: a.assertion) (evalNotify { }).assertions;
    }
  ];
  failures = map (c: c.name) (lib.filter (c: !c.ok) cases);
in
{
  inherit cases failures;

  eval = pkgs.runCommand "test-hermes-notify-eval" { } (
    if failures == [ ] then
      "touch $out"
    else
      ''
        echo "hermes notify eval cases failed: ${lib.concatStringsSep "; " failures}" >&2
        exit 1
      ''
  );

  script =
    pkgs.runCommand "test-hermes-notify"
      {
        nativeBuildInputs = [
          pkgs.bash
          pkgs.jq
          pkgs.coreutils
          pkgs.gawk
          pkgs.gnugrep
        ];
      }
      ''
        export HOME="$TMPDIR/home"
        mkdir -p "$HOME"
        bash ${./hermes/notify_test.sh} ${hermes.notify.package}/bin/hermes-notify
        touch $out
      '';
}
