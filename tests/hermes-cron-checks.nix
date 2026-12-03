# Checks for the Hermes gateway cron jobs (home/programs/hermes/cron.nix, design 7.8, 7.4, 7.6),
# imported by tests/hermes-checks.nix and consumed as checks.<system>.test-hermes-cron-*.
#
# The reconcile check runs the REAL `hermes cron` CLI and the scheduler's own script containment
# check against a throwaway HERMES_HOME; the script checks run each built wake-gate script against
# fixture command outputs.
#
# All values are EXAMPLE values.
{
  lib,
  pkgs,
  hermesPackage,
  hermes, # the evaluated phillipgreenii.programs.hermes of a default enabled user
  baseConfig, # the whole evaluated configuration of that user
  evalHermes,
  site,
  python,
}:
let
  inherit (hermes) cron;
  noCtx = builtins.unsafeDiscardStringContext;

  exampleScript = pkgs.writeText "example-job.sh" ''
    echo "example finding"
    echo '{"wakeAgent": false}'
  '';

  alpha = {
    schedule = "every 15m";
    script = exampleScript;
    prompt = "first prompt";
    wakesPerDay = 96;
  };
  beta = {
    schedule = "0 9 * * 1";
    prompt = "weekly";
    enabled = false;
  };
  alpha2 = alpha // {
    schedule = "every 30m";
    prompt = "second prompt";
  };

  evalCron =
    cronCfg:
    evalHermes {
      phillipgreenii.programs.hermes = {
        enable = true;
        installId = "example-install-id";
        cron = cronCfg;
      };
    };
  customOnly =
    jobs:
    evalCron {
      builtin.enable = false;
      inherit jobs;
    };
  specOf = c: c.phillipgreenii.programs.hermes.cron.spec;

  failsAssertion = c: lib.any (a: !a.assertion) c.assertions;

  expectedJobs = [
    "check-backlog"
    "check-egress"
    "check-fleet"
    "check-operator"
    "check-system"
    "check-watchers"
    "daily-digest"
    "self-review"
    "usage-export"
  ];

  readme = builtins.readFile ../home/programs/hermes/README.md;

  cases = [
    {
      name = "the built-in jobs are the six checks, the daily digest, the weekly self-review and the token export";
      ok = lib.sort lib.lessThan (lib.attrNames cron.jobs) == expectedJobs;
    }
    {
      name = "a 15 minute check's token floor is 96 x 9,694 = 930,624";
      ok = cron.jobs.check-fleet.wakesPerDay == 96 && cron.jobs.check-fleet.tokenFloorPerDay == 930624;
    }
    {
      name = "every check job has a script, a schedule, a prompt and a floor";
      ok = lib.all (
        n:
        let
          j = cron.jobs.${n};
        in
        j.script != null
        && j.scriptName == "${n}.sh"
        && j.schedule != ""
        && j.prompt != ""
        && j.tokenFloorPerDay != null
      ) expectedJobs;
    }
    {
      name = "the token export is declared, never wakes the model and costs no floor";
      ok =
        cron.jobs.usage-export.script != null
        && cron.jobs.usage-export.wakesPerDay == 0
        && cron.jobs.usage-export.tokenFloorPerDay == 0;
    }
    {
      name = "the weekly self-review runs weekly and its prompt confines writes to the skills directory";
      ok =
        cron.jobs.self-review.schedule == "0 9 * * 1"
        && lib.hasInfix "${hermes.hermesHome}/skills" cron.jobs.self-review.prompt
        && lib.hasInfix "hermes insights" cron.jobs.self-review.prompt
        && cron.jobs.self-review.tokenFloorPerDay > 1384
        && cron.jobs.self-review.tokenFloorPerDay < 1385;
    }
    {
      name = "the intervals are options: a deployment's interval changes the schedule and the floor";
      ok =
        let
          j =
            (evalCron { checks.intervalMinutes.check-fleet = 5; })
            .phillipgreenii.programs.hermes.cron.jobs.check-fleet;
        in
        j.schedule == "every 5m" && j.wakesPerDay == 288 && j.tokenFloorPerDay == 288 * 9694;
    }
    {
      name = "a deployment overrides one built-in job without losing it";
      ok =
        let
          j =
            (evalCron { jobs.check-fleet.enabled = false; })
            .phillipgreenii.programs.hermes.cron.jobs.check-fleet;
        in
        !j.enabled && j.script != null && j.schedule == "every 15m";
    }
    {
      name = "a deployment declares its own job (the weekly-note pattern) next to the built-in ones";
      ok =
        let
          c = (evalCron { jobs.weekly-note = beta; }).phillipgreenii.programs.hermes.cron;
        in
        lib.elem "weekly-note" (lib.attrNames c.jobs) && lib.elem "check-fleet" (lib.attrNames c.jobs);
    }
    {
      name = "builtin.enable = false leaves only the declared jobs";
      ok =
        lib.attrNames (customOnly { inherit alpha beta; }).phillipgreenii.programs.hermes.cron.jobs == [
          "alpha"
          "beta"
        ];
    }
    {
      name = "the defaults pass every assertion";
      ok = lib.all (a: a.assertion) baseConfig.assertions;
    }
    {
      name = "a job name with a path separator fails an assertion";
      ok = failsAssertion (customOnly {
        "bad/name" = beta;
      });
    }
    {
      name = "an empty prompt fails an assertion (Hermes requires one)";
      ok = failsAssertion (customOnly {
        empty = beta // {
          prompt = "";
        };
      });
    }
    {
      name = "a scriptName with a directory part fails an assertion";
      ok = failsAssertion (customOnly {
        a = alpha // {
          scriptName = "../a.sh";
        };
      });
    }
    {
      name = "two jobs sharing a script name fail an assertion";
      ok = failsAssertion (customOnly {
        a = alpha // {
          scriptName = "same.sh";
        };
        b = alpha // {
          scriptName = "same.sh";
        };
      });
    }
    {
      name = "a relative tracker root or host-activity path fails an assertion";
      ok =
        failsAssertion (evalCron {
          checks.trackerRoot = "relative/tracker";
        })
        && failsAssertion (evalCron {
          checks.hostActivityPath = "host-activity";
        });
    }
    {
      name = "activation runs the reconcile step after the home directory exists, with the rendered spec";
      ok =
        let
          a = baseConfig.home.activation.hermesCron;
        in
        a.deps == [ "hermesHome" ]
        && lib.hasInfix (noCtx (toString cron.reconcileScript)) (noCtx a.text)
        && lib.hasInfix "HERMES_CRON_SPEC=${noCtx (toString cron.spec)}" (noCtx a.text)
        && lib.hasInfix "${noCtx (toString hermes.package)}/bin/hermes" (noCtx a.text);
    }
    {
      name = "the README records every job's cadence with the token floor formula";
      ok =
        lib.all (n: lib.hasInfix "`${n}`" readme) expectedJobs
        && lib.hasInfix "96 x 9,694 = 930,624" readme
        && lib.hasInfix "wakes per day x 9,694" readme;
    }
  ];
  failures = map (c: c.name) (lib.filter (c: !c.ok) cases);

  # The decision-record step of the prompts. A prompt that only NAMED hermes-decision-record got a
  # prose "Decision record:" paragraph and no record, so every prompt of a job that wakes the model
  # MUST tell Hermes to run the command with each flag the writer requires, define --bead as the
  # owner found before acting (or none), list the writer's actions, and show one example invocation
  # whose action is in that list.
  obsData = import ../home/programs/hermes/observability.nix { inherit lib; };
  writerSrc = builtins.readFile ../home/programs/hermes/decision-record.sh;
  decisionFlags = [
    "--finding"
    "--bead"
    "--action"
    "--reason"
  ];
  wokenJobs = lib.attrNames (lib.filterAttrs (_: j: j.wakesPerDay != 0) cron.jobs);
  exampleLine =
    l:
    builtins.match " *hermes-decision-record --finding [^ ]+ --bead [^ ]+ --action ([^ ]+) --reason '[^']+'" l;
  # The action of each example line (a line that does not match gives none).
  exampleActions =
    p:
    lib.concatMap (
      l:
      let
        m = exampleLine l;
      in
      if m == null then [ ] else m
    ) (lib.splitString "\n" p);
  promptProblems =
    p:
    lib.optional (!lib.hasInfix "RUNNING this terminal command" p) "does not say to run the command"
    ++ lib.optional (
      !lib.hasInfix "hermes-decision-record --finding KEY --bead ID --action ACTION --reason TEXT" p
    ) "does not give the command with its flags"
    ++ map (f: "does not name ${f}") (lib.filter (f: !lib.hasInfix f p) decisionFlags)
    ++ lib.optional (
      !(lib.hasInfix "BEFORE you acted, or none" p)
    ) "does not define --bead as the owner found before acting, or none"
    ++ lib.optional (
      !lib.hasInfix "--action is one of: ${lib.concatStringsSep ", " obsData.decisionActions}." p
    ) "does not list the writer's actions"
    ++ lib.optional (
      let
        acts = exampleActions p;
      in
      acts == [ ] || !lib.all (a: lib.elem a obsData.decisionActions) acts
    ) "has no example invocation with a valid action";
  # Today's prompts fail the predicate without these lines (the negative control is the old text
  # itself, kept here so the predicate cannot drift into accepting it again).
  oldPromptTail = "a command that changes state outside beads and your own memory and skills. End with a decision\nrecord (hermes-decision-record). Keep the answer short.\n";
  decisionCases = [
    {
      name = "at least the six checks and the self-review wake the model";
      ok =
        lib.length wokenJobs >= 7 && lib.elem "self-review" wokenJobs && lib.elem "check-fleet" wokenJobs;
    }
    {
      name = "every flag the prompt names is one the writer requires";
      ok = lib.all (f: lib.hasInfix "reject \"${f} is required" writerSrc) decisionFlags;
    }
    {
      name = "the old prompt text (named the command, gave no flags) is rejected";
      ok = promptProblems oldPromptTail != [ ];
    }
  ]
  ++ map (n: {
    name = "the ${n} prompt runs hermes-decision-record: ${
      lib.concatStringsSep "; " (promptProblems cron.jobs.${n}.prompt)
    }";
    ok = promptProblems cron.jobs.${n}.prompt == [ ];
  }) wokenJobs;
  decisionFailures = map (c: c.name) (lib.filter (c: !c.ok) decisionCases);

  scriptsDir = pkgs.runCommand "hermes-cron-scripts" { } ''
    mkdir -p $out
    ${lib.concatStringsSep "\n" (lib.mapAttrsToList (n: j: "cp ${j.script} $out/${n}.sh") cron.jobs)}
  '';

  reconcileSrc = ../home/programs/hermes/cron-reconcile.sh;
  cronSrc = ../home/programs/hermes/cron;
  testDir = ./hermes;

  tools = [
    pkgs.bash
    pkgs.jq
    pkgs.coreutils
    pkgs.gnugrep
    pkgs.gnused
    pkgs.gawk
    pkgs.diffutils
  ];
in
{
  inherit cases failures;

  # Eval cases: options, assertions, activation wiring, the cadence record.
  eval = pkgs.runCommand "test-hermes-cron-eval" { } (
    if failures == [ ] then
      "touch $out"
    else
      ''
        echo "hermes cron eval cases failed: ${lib.concatStringsSep "; " failures}" >&2
        exit 1
      ''
  );

  # The prompts of the jobs that wake the model tell Hermes to RUN hermes-decision-record with its
  # flags (see decisionCases).
  decisionRecordPrompts = pkgs.runCommand "test-hermes-cron-decision-record-prompts" { } (
    if decisionFailures == [ ] then
      "touch $out"
    else
      ''
        echo ${
          lib.escapeShellArg (
            "hermes cron decision-record prompt cases failed: " + lib.concatStringsSep " | " decisionFailures
          )
        } >&2
        exit 1
      ''
  );

  # The static rules over what is deployed (each rule has a fixture that breaks it), the wake-gate
  # scripts against fixture command outputs, and the egress classifier.
  scripts =
    pkgs.runCommand "test-hermes-cron-scripts"
      {
        nativeBuildInputs = tools ++ [ pkgs.python3 ];
      }
      ''
        fail() { echo "FAIL: $*" >&2; exit 1; }
        static=${testDir}/cron_static_check.sh

        echo "--- static rules over the built scripts, the reconcile step and the sources"
        bash $static ${scriptsDir}/*.sh ${reconcileSrc} ${cronSrc}/*.sh || fail "the deployed scripts break a static rule"

        echo "--- each rule's negative fixture is caught, and the allowed forms pass"
        mkdir neg
        i=0
        bad() { i=$((i + 1)); printf '%s\n' "$1" > "neg/$i.sh"; if bash $static "neg/$i.sh" 2>/dev/null; then fail "accepted: $1"; fi; }
        good() { i=$((i + 1)); printf '%s\n' "$1" > "neg/$i.sh"; bash $static "neg/$i.sh" || fail "rejected: $1"; }
        bad 'bd ready'
        bad 'bd -C "$ROOT" ready --json'
        bad '  try "x" bd --readonly ready'
        bad 'pg-desk open'
        bad 'try "x" pg-desk attention list'
        bad 'hermes cron create --no-agent --script a.sh "every 1m"'
        bad 'hermes -z "do it"'
        bad 'host-activity status --json'
        bad 'try "x" host-activity status --json'
        bad 'echo "{}" > "$HERMES_HOME/cron/jobs.json"'
        bad 'jq . a.json > "$jobs_json"'
        bad 'mv tmp.json jobs.json'
        good '# bd ready, pg-desk open and host-activity status are only mentioned in a comment'
        good 'bd -C "$ROOT" list --label escalated --json'
        good 'pg-desk open --json'
        good 'try "x" pg-desk focus show --no-store --json'
        good '"$HOST_ACTIVITY" status --json'
        good 'jq -r ".jobs[]" "$jobs_json" 2>/dev/null'

        echo "--- the egress classifier"
        python3 -I ${testDir}/egress_classify_test.py ${cronSrc}/egress_classify.py

        echo "--- the wake-gate scripts against fixture command outputs"
        bash ${testDir}/cron_scripts_test.sh ${scriptsDir}

        touch $out
      '';

  # The reconcile step against the real `hermes cron` CLI, then the scheduler's own containment
  # check against the scripts it placed.
  reconcile =
    pkgs.runCommand "test-hermes-cron-reconcile"
      {
        nativeBuildInputs = tools;
      }
      ''
        export HOME="$TMPDIR/home"
        export HERMES_SITE=${site}
        export PYTHONDONTWRITEBYTECODE=1
        mkdir -p "$HOME"
        export CONTAINMENT_PY=${python} CONTAINMENT_TEST=${testDir}/cron_containment_test.py
        bash ${testDir}/cron_reconcile_test.sh ${hermesPackage}/bin/hermes ${cron.reconcileScript} \
          ${
            specOf (customOnly {
              inherit alpha beta;
            })
          } \
          ${
            specOf (customOnly {
              inherit beta;
              alpha = alpha2;
            })
          } \
          ${
            specOf (customOnly {
              alpha = alpha2;
            })
          } \
          ${cron.spec}
        touch $out
      '';
}
