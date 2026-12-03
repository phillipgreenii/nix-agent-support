# Checks for the Hermes notifications (home/programs/hermes/notify.nix, design 7.7), imported by
# tests/hermes-checks.nix and consumed as checks.<system>.test-hermes-notify.
#
# The eval cases pin the options, the digest job and the log source; the script check runs the
# installed `hermes-notify` against a pg-osx-notify stub that records its argv.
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
  hm = c: c.phillipgreenii.programs.hermes;
  digest = hermes.cron.jobs.daily-digest;

  cases = [
    {
      name = "the digest is declared through the generic cron job option, never waking the model";
      ok =
        digest.wakesPerDay == 0
        && digest.tokenFloorPerDay == 0
        && digest.schedule == "0 17 * * *"
        && digest.scriptName == "daily-digest.sh";
    }
    {
      name = "the digest schedule is an option and builtin.enable = false drops the job";
      ok =
        (hm (evalNotify {
          digest.schedule = "30 8 * * *";
        })).cron.jobs.daily-digest.schedule == "30 8 * * *"
        && !(hm (evalNotify {
          digest.enable = false;
        })).cron.jobs
          ? daily-digest;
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
        grep -qF "${hermes.notify.package}/bin/hermes-notify digest" ${digest.script} || { echo "FAIL: the digest script does not run the installed command" >&2; exit 1; }
        grep -qF '{"wakeAgent": false}' ${digest.script} || { echo "FAIL: the digest script can wake the model" >&2; exit 1; }
        bash ${./hermes/notify_test.sh} ${hermes.notify.package}/bin/hermes-notify ${digest.script}
        touch $out
      '';
}
