# Pre-commit hook definitions for this repo, as a flake-parts module imported by
# flake.nix.
#
# Why a separate file: the hook bundle's staleness stamp hashes `flake.lock` plus
# this file (`hooksFile` below) instead of `flake.nix`, so the many unrelated
# `flake.nix` edits do not mark the bundle stale. The consequence is a rule: EVERY
# setting that changes what the hooks do MUST live here, or in a path listed in
# `stampPaths` below. That covers the hook entries, `hookKinds`, `fixers`, the
# drift-guard allowlist, the shared hook helpers, and the treefmt settings that
# the bundle's treefmt fixer reads. A hook-affecting setting left in `flake.nix`
# would change the hooks without changing the stamp, and the bundle would read
# current while running old hooks.
{ inputs, ... }:
let
  inherit (inputs) phillipgreenii-nix-base;
  helpers = import ./nix/hook-helpers.nix { inherit phillipgreenii-nix-base; };
  inherit (helpers)
    run-unit-tests-hook-pkg
    pg-connector-filesets-hook-pkg
    golangci-hook-entry
    pg-go-vet-hook-entry
    prevent-main-rebase-hook-script
    ;
in
{
  # nine `<module>-push-golangci` hooks (bead pg2-767br) and the two
  # `behavior-docs-*` hooks (beads pg2-wr6lm.4/.6.3, pg2-2oupw). Their
  # equivalents (`checks.<module>-golangci`, `checks.test-behavior-docs-*`
  # below) are untouched and still build under `nix flake check` or a
  # targeted `nix build .#checks.<system>.<name>`. Operator ruling
  # 2026-10-01 (bead pg2-pla9d.1): that thorough tier is NOT a land-time
  # gate any more -- the integrate-branch landing handler no longer runs
  # a full flake check -- so in this CI-less repo it runs only when an
  # agent builds the checks relevant to its change. Accepted interim
  # risk: the automatic gates are this commit-time hook plus the
  # handler's prek run over the branch diff; if that lets problems
  # through, that is the signal to bring CI back.
  #
  # In their place: ONE hook, `run-unit-tests`, that runs the unit tier of
  # every touched project's tests directly against the working tree --
  # no `nix build`, no flake evaluation, seconds rather than tens of
  # seconds. It defers entirely to an externally-provisioned test runner
  # resolved from PATH (installed via the home-manager
  # `phillipgreenii.pg-test-runner` module, which this repo's locked
  # `phillipgreenii-nix-base` input already provides): a missing runner
  # is a LOUD hook failure, never a silent skip -- an absence-keyed skip
  # would let any PATH breakage no-op the only commit-time test gate.
  # Inside the nix sandbox that builds `checks.pre-commit` itself the
  # hook skips instead (detected via a positive `IN_NIX_BUILD` or
  # `NIX_BUILD_TOP` indicator), because the hermetic `checks.*` tier
  # already covers everything there.
  #
  # `pass_filenames = true`: prek's staged-file list drives which
  # projects the runner discovers and runs -- the runner itself never
  # reads git state, only the file paths it is handed plus the repo
  # toplevel (found via the `.git` entry). `require_serial = true`:
  # prek may otherwise chunk a large staged-file list into multiple
  # concurrent invocations of the entry, which would race one project's
  # suite against itself.
  phillipgreenii.pre-commit.extraHooks = pkgs: {
    # Lint (golangci-lint, new findings only) the packages/* Go modules a
    # commit touches, at commit time and in `pg-hooks run pre-land`. Only
    # touched modules are linted; the full per-module lint stays in the
    # checks.<system>.<module>-golangci derivations.
    golangci-lint = golangci-hook-entry pkgs;

    # The whole-module scrapepath checker (pg-go-vet ./...) from nix-repo-base,
    # run in each packages/* Go module a commit touches; blocks on any finding.
    # Agent-support has no CI, so this hook is how it gets the checker.
    pg-go-vet = pg-go-vet-hook-entry pkgs;

    # Each pg-connector binary's nix fileset is generated from its Go import
    # graph (packages/pg-connector/gen-filesets.sh -> filesets/<binary>.nix).
    # This hook fails with a diff when a committed fileset is stale (a new
    # in-module import not yet listed); `pg-hooks fix` regenerates it.
    pg-connector-filesets = {
      enable = true;
      name = "pg-connector-filesets";
      description = "pg-connector per-binary nix filesets are current (gen-filesets.sh --check)";
      entry = "${pg-connector-filesets-hook-pkg pkgs}/bin/pg-connector-filesets-hook";
      language = "system";
      files = "^packages/pg-connector/(.*\\.go|go\\.mod|go\\.sum|gen-filesets\\.sh|filesets/.*\\.nix)$";
      pass_filenames = false;
      require_serial = true;
    };

    run-unit-tests = {
      enable = true;
      name = "run-unit-tests";
      description = "unit tests (changed projects) -- pg-test-runner --labels unit, no nix, seconds";
      entry = "${run-unit-tests-hook-pkg pkgs}/bin/run-unit-tests-hook";
      language = "system";
      pass_filenames = true;
      require_serial = true;
    };

    # pg2-u57g1: guard against landing with the claude-extended-tool-approver
    # `integration`-tagged agreement test red. Commit 4fa66d12 (pg2-dbrsg)
    # changed internal/effectpolicy and reached main with
    # `TestAgreement` failing, because neither `run-unit-tests` (labels
    # unit only) nor any default check runs the `integration` tag; it
    # stayed red until pg2-rrdwz. TestAgreement drives BOTH the spike
    # (effectpolicy over cmddesc's registry/policies) and the live engine
    # against testdata/agreement.txt, so a change under effectpolicy or
    # cmddesc (including that testdata) can move it.
    #
    # Cheapest fit for this repo's conventions: a path-scoped hook beside
    # `run-unit-tests`, which `pg-hooks run pre-land` also runs over the
    # branch diff. It runs ONLY `TestAgreement` (about 1s of test time,
    # versus the ~46 binary-exec tests the full integration-tests check
    # adds), so the cost is paid only on diffs touching these paths.
    # The thorough tier stays
    # `integration-checks.claude-extended-tool-approver-integration-tests`.
    # `go` resolves from PATH exactly as pg-test-runner's does for
    # `run-unit-tests`; a missing `go` is a LOUD failure, never a skip.
    ceta-agreement-test = {
      enable = true;
      name = "ceta-agreement-test";
      description = "claude-extended-tool-approver effectpolicy/cmddesc: run the integration-tagged TestAgreement (pg2-u57g1)";
      entry = "${
        pkgs.writeShellApplication {
          name = "ceta-agreement-test-hook";
          runtimeInputs = [ pkgs.git ];
          text = ''
            # Hermetic checks.* tier covers this inside the nix sandbox
            # (claude-extended-tool-approver-integration-tests); no
            # network/module cache there anyway.
            if [ -n "''${IN_NIX_BUILD:-}" ] || [ -n "''${NIX_BUILD_TOP:-}" ]; then
              echo "ceta-agreement-test: inside the nix build sandbox; skipping (checks.*-integration-tests covers this)" >&2
              exit 0
            fi

            if ! command -v go >/dev/null 2>&1; then
              echo "ceta-agreement-test: go not found on PATH -- enter the devShell or install go before committing. Do NOT bypass with --no-verify." >&2
              exit 1
            fi

            top="$(git rev-parse --show-toplevel)"
            export GOWORK=off
            cd "$top/packages/claude-extended-tool-approver"
            exec go test -count=1 -tags integration -run '^TestAgreement$' ./internal/effectpolicy/
          '';
        }
      }/bin/ceta-agreement-test-hook";
      language = "system";
      files = "^packages/claude-extended-tool-approver/internal/(effectpolicy|cmddesc)/";
      pass_filenames = false;
      require_serial = true;
    };

    # pg2-g5hvao: the claude-extended-tool-approver import-boundary guards
    # (the effect-graph spike packages MUST NOT import internal/hookio;
    # internal/hooktypes MUST stay a zero-internal-import leaf) are depguard
    # rules in the root .golangci.yml. They used to be a Go test
    # (internal/effectpolicy/imports_guard_test.go) that `run-unit-tests`
    # ran at commit and at `pg-hooks run pre-land`; deleting that test would
    # have left NO commit-time or pre-land check of the rule, because
    # golangci-lint is deliberately not a generic pre-commit hook (it
    # cannot load the package graph in the no-network `checks.pre-commit`
    # sandbox) and the `<module>-golangci` nix checks are not a land-time
    # gate (operator ruling 2026-10-01, pg2-pla9d.1). This path-scoped hook
    # keeps the rule enforced: it runs golangci-lint, with the repo config,
    # over exactly the five packages the rules cover, and only when one of
    # their Go files, the module's go.mod/go.sum or .golangci.yml is part of
    # the diff. It runs ONLY depguard (`--enable-only depguard`, still with
    # the repo config's rule settings), so an unrelated lint finding cannot
    # block an unrelated commit; the full standard linter set stays in
    # `checks.<system>.claude-extended-tool-approver-golangci` (and
    # `-golangci-tagged`, which adds the registered non-unit build tags).
    # `--allow-serial-runners` makes concurrent golangci-lint runs (other
    # worktrees, agents) queue on its lock instead of failing the commit.
    # The hook only runs after the shared hook bundle is rebuilt in the
    # canonical clone (`nix run .#install-pre-commit-hooks`); the bundle
    # state is `stale` until then.
    # Like `ceta-agreement-test` it skips inside the nix sandbox (those
    # hermetic checks cover it there), needs `go` on PATH (golangci-lint
    # shells out to it to load packages) and fails LOUDLY, never skips,
    # when `go` is missing. It never invokes nix (HK-2): golangci-lint is a
    # store path from runtimeInputs.
    ceta-depguard = {
      enable = true;
      name = "ceta-depguard";
      description = "claude-extended-tool-approver import-boundary guards: golangci-lint (depguard rules in .golangci.yml) over the effect-graph spike packages and internal/hooktypes (pg2-g5hvao)";
      entry = "${
        pkgs.writeShellApplication {
          name = "ceta-depguard-hook";
          runtimeInputs = [
            pkgs.git
            pkgs.golangci-lint
          ];
          text = ''
            if [ -n "''${IN_NIX_BUILD:-}" ] || [ -n "''${NIX_BUILD_TOP:-}" ]; then
              echo "ceta-depguard: inside the nix build sandbox; skipping (checks.*-golangci covers this)" >&2
              exit 0
            fi

            if ! command -v go >/dev/null 2>&1; then
              echo "ceta-depguard: go not found on PATH -- enter the devShell or install go before committing. Do NOT bypass with --no-verify." >&2
              exit 1
            fi

            # Resolve through the module's own go.mod, like the repo's other Go
            # hooks. In workspace mode (the go.work at the repo root) golangci-lint
            # rewrites go.work.sum when it is stale, which turns this read-only
            # check into a hook that modifies the tree and stops the land at
            # pre-merge-verify. The depguard rules read import paths only, so the
            # module-mode graph is the right one.
            export GOWORK=off
            top="$(git rev-parse --show-toplevel)"
            cd "$top/packages/claude-extended-tool-approver"
            exec nice -n 10 golangci-lint run --config "$top/.golangci.yml" \
              --enable-only depguard --allow-serial-runners --concurrency 2 \
              ./internal/cmddesc/... \
              ./internal/effectgraph/... \
              ./internal/effectpolicy/... \
              ./internal/evalcontract/... \
              ./internal/hooktypes/...
          '';
        }
      }/bin/ceta-depguard-hook";
      language = "system";
      files = "^(\\.golangci\\.yml|packages/claude-extended-tool-approver/(go\\.(mod|sum)|internal/(cmddesc|effectgraph|effectpolicy|evalcontract|hooktypes)/.*\\.go))$";
      pass_filenames = false;
      require_serial = true;
    };

    # The contract-tagged real-bd suites (pg-pr-change and pg-pr-backfill,
    # the pg-router-ccpool-handler hard-stop/park/triage/split tests and the
    # work-report degraded reconcile tests) are NOT hooks: they are
    # `checks.<system>.*-bd-contract-tests` (HK-2 in phillipg-nix-repo-base's
    # flake-modules/pre-commit.nix: a git hook MUST NOT run any non-unit test
    # kind). tests/no-contract-tag-in-hooks.bats keeps `-tags contract` out of
    # every hook entry.

    # pg2-ty6mjm: guard against new re-exec test doubles (shared command
    # runner ADR in repo x, decision 5; ADR 0111 here). A Go test file the
    # default build compiles MUST NOT name GO_WANT_*HELPER_PROCESS: a stand-in
    # tool uses the x runner fake, and a real-process test sits behind
    # `//go:build integration` (V-4). Pre-existing uses are excused BY PATH,
    # each with a reason, in scripts/reexec-test-double-allowlist.txt. The logic
    # lives in scripts/check-no-reexec-test-doubles.sh (a whole-tree run, with no
    # file arguments, also fails on a stale allowlist entry); its regression
    # guard is tests/check-no-reexec-test-doubles.bats. Pure text scan: no tool
    # beyond bash, grep, awk and find, so it also runs inside the nix sandbox.
    no-reexec-test-doubles = {
      enable = true;
      name = "no-reexec-test-doubles";
      description = "flag GO_WANT_*HELPER_PROCESS (a re-exec test double) in an untagged Go test file (pg2-ty6mjm)";
      entry = "${
        pkgs.writeShellApplication {
          name = "no-reexec-test-doubles-hook";
          runtimeInputs = [
            pkgs.coreutils
            pkgs.findutils
            pkgs.gawk
            pkgs.gnugrep
          ];
          text = ''
            exec bash ${./scripts/check-no-reexec-test-doubles.sh} --allowlist ${./scripts/reexec-test-double-allowlist.txt} "$@"
          '';
        }
      }/bin/no-reexec-test-doubles-hook";
      language = "system";
      files = "_test\\.go$";
      pass_filenames = true;
    };

    # Keep Go code working under -trimpath, which rewrites recorded source
    # paths to <import path>/<file>.go and leaves the compiled-in GOROOT
    # empty: a Go file MUST NOT derive a path from runtime.Caller,
    # runtime.Callers, CallersFrames or a frame's File, nor call
    # importer.Default (it finds go under GOROOT), unless the line ends with
    # `// trimpath-ok: <reason>`. Helpers resolve files from the working
    # directory, go:embed them or build by import path instead. Every Go
    # file counts, whatever its build tags, because the integration and
    # smoke tiers that would expose a break do not run at commit. The logic
    # lives in scripts/check-trimpath-safe-go.sh (a whole-tree run with no
    # file arguments); its regression guard is
    # tests/check-trimpath-safe-go.bats. Pure text scan: no tool beyond
    # bash, grep, find and xargs, so it also runs inside the nix sandbox.
    trimpath-safe-go = {
      enable = true;
      name = "trimpath-safe-go";
      description = "flag a Go path or GOROOT lookup from compiled-in data (runtime.Caller, CallersFrames, importer.Default) that breaks under -trimpath";
      entry = "${
        pkgs.writeShellApplication {
          name = "trimpath-safe-go-hook";
          runtimeInputs = [
            pkgs.coreutils
            pkgs.findutils
            pkgs.gnugrep
            pkgs.gnused
          ];
          text = ''
            exec bash ${./scripts/check-trimpath-safe-go.sh} "$@"
          '';
        }
      }/bin/trimpath-safe-go-hook";
      language = "system";
      files = "\\.go$";
      pass_filenames = true;
    };

    # PR lane refactor, P8a-1: the pg-desk outcome alert rules (grafana/alerting/alerts.yaml)
    # have a promtool rule-test harness (checks.<system>.test-pg-desk-alert-rules) and a
    # structure check (test-pg-desk-alert-structure). This path-scoped hook puts both, with
    # their negative self-tests, under the commit-time and `pg-hooks run pre-land` runs, so a
    # rule edit that breaks a case or drops a guard fails before it lands. The scripts are the
    # ones in the working tree (never a store copy), run with promtool, yq and jq from the
    # nix store. Inside the nix build sandbox the flake checks above cover it, so the hook
    # skips there.
    pg-desk-alert-rules-test = {
      enable = true;
      name = "pg-desk-alert-rules-test";
      description = "pg-desk alert rules: promtool rule tests and the structure check, with their negative self-tests (PR lane refactor, P8a-1)";
      entry = "${
        pkgs.writeShellApplication {
          name = "pg-desk-alert-rules-test-hook";
          runtimeInputs = [
            pkgs.bash
            pkgs.git
            pkgs.jq
            pkgs.yq-go
            pkgs.prometheus.cli
            pkgs.coreutils
            pkgs.diffutils
            pkgs.gnugrep
            pkgs.gnused
          ];
          text = ''
            if [ -n "''${IN_NIX_BUILD:-}" ] || [ -n "''${NIX_BUILD_TOP:-}" ]; then
              echo "pg-desk-alert-rules-test: inside the nix build sandbox; skipping (checks.*.test-pg-desk-alert-rules covers this)" >&2
              exit 0
            fi
            top="$(git rev-parse --show-toplevel)"
            g="$top/packages/pg-desk/grafana"
            bash "$g/check-alert-structure.sh" "$g/alerting/alerts.yaml" "$g/alerting/alerts-delete.yaml"
            bash "$g/check-alert-structure.sh" --self-test "$g/alerting/alerts.yaml" "$g/alerting/alerts-delete.yaml"
            bash "$g/check-alert-rules.sh" "$g/alerting/alerts.yaml" "$g/alerting/rule-tests"
            bash "$g/check-alert-rules.sh" --self-test "$g/alerting/alerts.yaml" "$g/alerting/rule-tests"
          '';
        }
      }/bin/pg-desk-alert-rules-test-hook";
      language = "system";
      files = "^packages/pg-desk/grafana/";
      pass_filenames = false;
      require_serial = true;
    };

    # pg2-cahkj: a dependency bump synced into ONE Go module breaks every
    # module that consumes it through a local `replace => ../<module>`
    # (pg2-z5fax.2.3's pg-connector sqlite bump broke `go build ./...` in
    # pg-desk and work-report; found only when the next pg-desk branch hit
    # FF-1b, fixed by pg2-wyttf). The existing `go-deps-wired` check proves
    # wiring, not cross-module consistency, and the other hooks only see the
    # module that changed. DECISION: a path-scoped hook, not a nix check,
    # following the precedent of `ceta-agreement-test` and the `*-contract-test`
    # hooks above. A nix check would not run at land (operator ruling
    # 2026-10-01: no full flake check at land), while this runs at commit
    # and under `pg-hooks run pre-land` over the branch diff, the only
    # automatic gates in this CI-less repo. It needs no nix build: it only
    # runs `go build ./...` (about 50 s for the dependents of
    # pg-connector/claude-transcript, measured when there were seven, from
    # a warm cache) and only when a
    # module's go.mod or go.sum is in the diff (`pass_filenames` hands the
    # script the changed paths; any other diff starts no go process).
    # The logic lives in scripts/check-go-local-replace-build.sh and its
    # regression guard is tests/go-local-replace-build.bats (real go, hermetic
    # fixture, global rule V-3), which `run-unit-tests` runs on a diff that
    # touches either. A missing `go` is a LOUD failure, never a skip.
    go-local-replace-build = {
      enable = true;
      name = "go-local-replace-build";
      description = "go.mod/go.sum changed: go build ./... every module joined to it by a local replace => ../<module> (pg2-cahkj)";
      entry = "${
        pkgs.writeShellApplication {
          name = "go-local-replace-build-hook";
          runtimeInputs = [
            pkgs.git
            pkgs.coreutils
            pkgs.gnugrep
            pkgs.gnused
          ];
          text = ''
            # No network/module cache in the nix build sandbox; the hermetic
            # checks.*-go-tests tier builds each module there.
            if [ -n "''${IN_NIX_BUILD:-}" ] || [ -n "''${NIX_BUILD_TOP:-}" ]; then
              echo "go-local-replace-build: inside the nix build sandbox; skipping (checks.*-go-tests covers this)" >&2
              exit 0
            fi

            exec bash ${./scripts/check-go-local-replace-build.sh} "$@"
          '';
        }
      }/bin/go-local-replace-build-hook";
      language = "system";
      files = "^packages/[^/]+/go\\.(mod|sum)$";
      pass_filenames = true;
      require_serial = true;
    };

    # go.work: the repository-root workspace file for the editor and the
    # go-work-vet gate. It is GENERATED (scripts/gen-go-work.sh) from the
    # packages/*/go.mod modules; this hook fails when the tracked file
    # drifts from the generated one. Nix builds and hook runs set GOWORK=off,
    # so go.work never changes what a build resolves. Regression guard:
    # tests/go-work.bats (real go, hermetic fixture).
    go-work-drift = {
      enable = true;
      name = "go-work-drift";
      description = "go.work must equal the file scripts/gen-go-work.sh generates from packages/*/go.mod";
      entry = "${
        pkgs.writeShellApplication {
          name = "go-work-drift-hook";
          runtimeInputs = [
            pkgs.git
            pkgs.coreutils
            pkgs.diffutils
            pkgs.gnused
          ];
          text = ''
            if [ -n "''${IN_NIX_BUILD:-}" ] || [ -n "''${NIX_BUILD_TOP:-}" ]; then
              echo "go-work-drift: inside the nix build sandbox; skipping (checks.go-work-drift covers this)" >&2
              exit 0
            fi
            exec bash ${./scripts/gen-go-work.sh} --root "$(git rev-parse --show-toplevel)" --check
          '';
        }
      }/bin/go-work-drift-hook";
      language = "system";
      files = "^(go\\.work|packages/[^/]+/go\\.mod|scripts/gen-go-work\\.sh)$";
      pass_filenames = false;
      require_serial = true;
    };

    # go-work-vet: `go vet ./...` with go.work active over every module that
    # has a changed non-test Go file plus every module consuming it by
    # `replace`, so a type break across a module seam is caught before a land
    # (each module builds with GOWORK=off and never sees the other side). It
    # type-checks across modules, so it is not a unit test and MUST NOT run at
    # commit: it runs only under `pg-hooks run pre-land`, which sets
    # PG_TEST_RUNNER_TRANSIENT_FILE (and nothing at commit time does); the
    # hook skips when that variable is unset. GO_WORK_VET=1 forces a run by
    # hand. pre-land hands the hook the branch's changed files.
    go-work-vet = {
      enable = true;
      name = "go-work-vet";
      description = "pre-land only: go vet across the modules a branch changed and the modules that consume them, with go.work active";
      entry = "${
        pkgs.writeShellApplication {
          name = "go-work-vet-hook";
          runtimeInputs = [
            pkgs.git
            pkgs.coreutils
            pkgs.gnugrep
            pkgs.gnused
          ];
          text = ''
            if [ -n "''${IN_NIX_BUILD:-}" ] || [ -n "''${NIX_BUILD_TOP:-}" ]; then
              echo "go-work-vet: inside the nix build sandbox; skipping" >&2
              exit 0
            fi
            if [ -z "''${PG_TEST_RUNNER_TRANSIENT_FILE:-}" ] && [ "''${GO_WORK_VET:-}" != "1" ]; then
              # A commit-time run: this gate belongs to pg-hooks run pre-land.
              exit 0
            fi
            exec bash ${./scripts/go-work-vet.sh} --root "$(git rev-parse --show-toplevel)" "$@"
          '';
        }
      }/bin/go-work-vet-hook";
      language = "system";
      files = "^packages/[^/]+/.*\\.go$";
      pass_filenames = true;
      require_serial = true;
    };

    # public-repo-denylist: pre-land only, WARN mode. Runs the public-repo
    # check (scripts/check-public-repo-denylist.sh, regression guard
    # tests/check-gate-names-gone.bats) so a person sees the hit count at land
    # time without anything blocking; switch it to enforce once the tree is
    # clean. Like go-work-vet it skips at commit time
    # (PG_TEST_RUNNER_TRANSIENT_FILE is set only by `pg-hooks run pre-land`;
    # PUBLIC_REPO_DENYLIST_RUN=1 forces a run by hand). The script itself skips
    # cleanly where the machine-local denylist file is absent. Invokes no nix.
    public-repo-denylist = {
      enable = true;
      name = "public-repo-denylist";
      description = "pre-land only: warn (non-blocking) about denylisted tokens in the tree";
      entry = "${
        pkgs.writeShellApplication {
          name = "public-repo-denylist-hook";
          runtimeInputs = [
            pkgs.git
            pkgs.coreutils
            pkgs.findutils
            pkgs.ripgrep
          ];
          text = ''
            if [ -n "''${IN_NIX_BUILD:-}" ] || [ -n "''${NIX_BUILD_TOP:-}" ]; then
              echo "public-repo-denylist: inside the nix build sandbox; skipping" >&2
              exit 0
            fi
            if [ -z "''${PG_TEST_RUNNER_TRANSIENT_FILE:-}" ] && [ "''${PUBLIC_REPO_DENYLIST_RUN:-}" != "1" ]; then
              # A commit-time run: this gate belongs to pg-hooks run pre-land.
              exit 0
            fi
            exec bash ${./scripts/check-public-repo-denylist.sh} --warn --root "$(git rev-parse --show-toplevel)"
          '';
        }
      }/bin/public-repo-denylist-hook";
      language = "system";
      pass_filenames = false;
      always_run = true;
      require_serial = true;
    };

    # pg2-sbvin: the 46 cases in pg-disk-reclaimer's
    # tests/test-pg-disk-reclaimer-tmp-sweep.bats drive the REAL sweep library
    # (pgdr-tmp-sweep.bash) with real find/rm/mv/ps/lsof against mktemp
    # fixtures (global rule V-3). The darwin nix sandbox denies ps, so inside
    # `checks.<system>.test-pg-disk-reclaimer` and `test-tmp-root-registry`
    # those cases skip while the check passes: nothing automated failed when a
    # sweep guard regressed. DECISION: a path-scoped hook outside the sandbox,
    # following `ceta-agreement-test` and the `*-contract-test` hooks above
    # (no full flake check at land, operator ruling 2026-10-01; this runs at
    # commit and under `pg-hooks run pre-land` over the branch diff). It sets
    # PGDR_REQUIRE_SWEEP_TOOLS=1 so an unusable ps or lsof FAILS the cases
    # instead of skipping them, and the script refuses any skip other than "no
    # BSD userland" and "root". The Linux nix checks set the same variable
    # (their sandbox has a working ps), so there a skip is a failure too. The
    # logic lives in scripts/run-tmp-sweep-bats.sh; its regression guard is
    # tests/run-tmp-sweep-bats.bats and the package's
    # test-pg-disk-reclaimer-sweep-tools.bats (real bats, global rule V-3).
    # Cost is about 75 s, paid only on diffs touching the sweep library or its
    # suite. A missing tool is a LOUD failure, never a skip.
    pg-disk-reclaimer-tmp-sweep-test = {
      enable = true;
      name = "pg-disk-reclaimer-tmp-sweep-test";
      description = "pg-disk-reclaimer tmp-sweep: run the 46 sweep bats cases outside the nix sandbox, failing (not skipping) when ps/lsof are unusable (pg2-sbvin)";
      entry = "${
        pkgs.writeShellApplication {
          name = "pg-disk-reclaimer-tmp-sweep-test-hook";
          runtimeInputs = [
            pkgs.git
            pkgs.bats
            pkgs.coreutils
            pkgs.findutils
            pkgs.gnugrep
            pkgs.gnused
            pkgs.jq
            pkgs.lsof
            pkgs.python3
            pkgs.shellcheck
          ]
          ++ pkgs.lib.optional pkgs.stdenv.hostPlatform.isLinux pkgs.procps;
          text = ''
            # The nix sandbox is the very place the cases cannot run (darwin
            # denies ps): the Linux checks.* tier covers them there.
            if [ -n "''${IN_NIX_BUILD:-}" ] || [ -n "''${NIX_BUILD_TOP:-}" ]; then
              echo "pg-disk-reclaimer-tmp-sweep-test: inside the nix build sandbox; skipping (the hermetic checks.* tier covers this)" >&2
              exit 0
            fi

            exec bash ${./scripts/run-unit-tests-guard.sh} bash ${./scripts/run-tmp-sweep-bats.sh} "$@"
          '';
        }
      }/bin/pg-disk-reclaimer-tmp-sweep-test-hook";
      language = "system";
      files = "^(packages/pg-disk-reclaimer/pg-disk-reclaimer/(pgdr-tmp-sweep\\.bash|tests/(test-pg-disk-reclaimer-tmp-sweep\\.bats|sweep-tools\\.bash))|scripts/run-tmp-sweep-bats\\.sh)$";
      pass_filenames = false;
      require_serial = true;
    };

    # pg2-kb5dby: the confirmation prompt of pg-disk-reclaimer needs a real pty
    # (tests/test-pg-disk-reclaimer-confirm-pty.bats). A nix sandbox may not have
    # one, in which case those cases skip and the check stays green, so nothing
    # enforced that the prompt ever ran. This hook runs the suite OUTSIDE any
    # sandbox, with PGDR_REQUIRE_PTY=1 so a missing pty or /dev/tty FAILS instead
    # of skipping; it reuses the tmp-sweep gate script (scripts/run-tmp-sweep-bats.sh,
    # which also refuses a green run holding an unexpected skip). Path-scoped to
    # the CLI, its prompt driver and the suite; about 25 s.
    pg-disk-reclaimer-pty-test = {
      enable = true;
      name = "pg-disk-reclaimer-pty-test";
      description = "pg-disk-reclaimer prompt: run the pty confirmation suite outside the nix sandbox, failing (not skipping) when no pty is available (pg2-kb5dby)";
      entry = "${
        pkgs.writeShellApplication {
          name = "pg-disk-reclaimer-pty-test-hook";
          runtimeInputs = [
            pkgs.git
            pkgs.bats
            pkgs.coreutils
            pkgs.findutils
            pkgs.gnugrep
            pkgs.gnused
            pkgs.jq
            pkgs.lsof
            pkgs.python3
          ]
          ++ pkgs.lib.optional pkgs.stdenv.hostPlatform.isLinux pkgs.procps;
          text = ''
            if [ -n "''${IN_NIX_BUILD:-}" ] || [ -n "''${NIX_BUILD_TOP:-}" ]; then
              echo "pg-disk-reclaimer-pty-test: inside the nix build sandbox; skipping (no pty guarantee there)" >&2
              exit 0
            fi

            root="$(git rev-parse --show-toplevel)"
            exec bash ${./scripts/run-unit-tests-guard.sh} bash ${./scripts/run-tmp-sweep-bats.sh} --root "$root" \
              --suite "$root/packages/pg-disk-reclaimer/pg-disk-reclaimer/tests/test-pg-disk-reclaimer-confirm-pty.bats"
          '';
        }
      }/bin/pg-disk-reclaimer-pty-test-hook";
      language = "system";
      files = "^packages/pg-disk-reclaimer/pg-disk-reclaimer/(pg-disk-reclaimer\\.(bash|sh)|tests/(test-pg-disk-reclaimer-confirm-pty\\.bats|pty_drive\\.py|hermetic\\.bash))$";
      pass_filenames = false;
      require_serial = true;
    };

    # pg2-m146l: prevent main's own history from being rewritten via a
    # direct `git rebase` again. Operator decision 2026-09-07 (bead
    # pg2-m146l comments): main's local reflog showed
    # "rebase (finish): refs/heads/main onto <sha>" -- main was rebased
    # directly instead of landed via this workspace's ff-merge-to-main
    # discipline (CLAUDE.md R-1..R-9), rewriting commit hashes and
    # breaking a plain `git rebase main` from every branch based on
    # pre-rewrite main (spurious conflicts replaying an old-hash commit
    # against its new-hash equivalent). Operator ruled: leave the
    # rewritten history as-is (already ~20 commits deep), do not
    # restore it, but add a preventive guard so it cannot happen again.
    #
    # git's native `pre-rebase` hook (githooks(5)) is invoked just
    # before `git rebase` starts and can abort it by exiting non-zero --
    # exactly the mechanism for "reject the rebase before it rewrites
    # anything", and it is a first-class stage in this repo's existing
    # hook-delivery mechanism: `pre-commit.nix`'s `install_stages` is
    # the union of every enabled hook's `stages`, git-hooks.nix's own
    # `supportedHooksLib.supportedHooks` already lists "pre-rebase", and
    # `prek install -t pre-rebase` (confirmed against this repo's pinned
    # prek, 0.3.11-class) installs a real shim for it -- no new
    # delivery mechanism needed, just a new hook in this same
    # `extraHooks` attrset alongside `run-unit-tests`, which the
    # existing `nix run .#install-pre-commit-hooks` / devShell-entry
    # flow (and the worktree-safe hook delivery in
    # phillipg-nix-repo-base's pre-commit.nix, which scans
    # every stage's shim generically) already installs and keeps
    # worktree-safe.
    #
    # ARGUMENT PLUMBING (confirmed empirically, since prek's hook-impl
    # does NOT forward git's raw pre-rebase positional args to the
    # underlying hook `entry` -- it passes zero args): pre-commit/prek
    # instead exposes them as env vars, `PRE_COMMIT_PRE_REBASE_UPSTREAM`
    # ($1, the upstream being rebased onto) and
    # `PRE_COMMIT_PRE_REBASE_BRANCH` ($2, the branch being rebased --
    # set ONLY for the explicit two-arg `git rebase <upstream>
    # <branch>` form; unset for the far more common "rebase whatever is
    # currently checked out" form). Per githooks(5), the branch actually
    # being REWRITTEN is $2 when given, else the current branch -- so
    # `git rebase main` from a FEATURE branch (rewriting the feature
    # branch by replaying it onto main) is a normal, allowed operation
    # and must NOT be blocked; only rebasing the PRIMARY branch itself
    # (checked out and rebased directly, or explicitly named as the
    # two-arg `<branch>`) rewrites main's own history and must be
    # refused. Verified live for both single-arg and explicit two-arg
    # invocations, blocking exactly the main-rewriting case and
    # allowing every other combination.
    #
    # Primary-branch resolution mirrors `resolve_primary_branch` in
    # packages/integrate-branch-support/integrate-branch-support/integrate-branch-support.bash
    # (git config `pgii-integrate-branch.primaryBranch` -> `origin/HEAD`
    # -> "main") but is INLINED rather than shelling out to that
    # package's own binary, for the same self-containment reason
    # `check-git-identity` above is built standalone: a git hook's
    # `entry` must not depend on another package's binary being
    # resolvable on PATH at hook-fire time.
    prevent-main-rebase = {
      enable = true;
      name = "prevent-main-rebase";
      description = "refuse a direct `git rebase` of the primary branch (main) -- landing is ff-merge-to-main only (pg2-m146l)";
      entry = "${
        pkgs.writeShellApplication {
          name = "prevent-main-rebase-hook";
          runtimeInputs = [ pkgs.git ];
          text = prevent-main-rebase-hook-script;
        }
      }/bin/prevent-main-rebase-hook";
      language = "system";
      pass_filenames = false;
      always_run = true;
      stages = [ "pre-rebase" ];
    };

    # pg2-2yayms: ONE enforcement point for the section-sign citation ban
    # (CLAUDE.md "Citation conventions", rule 3). It replaced four copies:
    # the ccpool and pg-connector spec_citations_test.go Go tests, the nix
    # check test-ccpool-surface-spec-citations, and prose that only described
    # them. The guarded scope (ccpool module and surface, pg-connector
    # module), its liveness canaries and the .db/.out/.test skips all live in
    # scripts/check-section-sign-citations.sh (a table, so a new surface is one
    # edit); its regression guard is tests/section-sign-citations.bats (real
    # git, hermetic fixture, global rule V-3), which `run-unit-tests` runs on a
    # diff that touches either. The hook is handed every changed path
    # (`files` is unset on purpose, so the scope is NOT repeated here) and the
    # script returns at once when none lies in scope; otherwise it scans the
    # whole scope (about 0.2 s). It needs git, so it skips inside the nix
    # build sandbox (a no-git store copy); commit and `pg-hooks run pre-land`
    # are the gates. NOTE: this hook only runs once the shared hook bundle is
    # rebuilt in the canonical clone (`nix run .#install-pre-commit-hooks`).
    section-sign-citations = {
      enable = true;
      name = "section-sign-citations";
      description = "ban the section sign in the ccpool and pg-connector surfaces (CLAUDE.md Citation conventions, pg2-2yayms)";
      entry = "${
        pkgs.writeShellApplication {
          name = "section-sign-citations-hook";
          runtimeInputs = [
            pkgs.git
            pkgs.coreutils
            pkgs.gnugrep
            pkgs.gnused
          ];
          text = ''
            if [ -n "''${IN_NIX_BUILD:-}" ] || [ -n "''${NIX_BUILD_TOP:-}" ]; then
              echo "section-sign-citations: inside the nix build sandbox; skipping (no git checkout there; commit and pre-land run it)" >&2
              exit 0
            fi

            exec bash ${./scripts/check-section-sign-citations.sh} "$@"
          '';
        }
      }/bin/section-sign-citations-hook";
      language = "system";
      pass_filenames = true;
      require_serial = true;
    };

    # Drain context budget: the byte ceilings of the files a drain session loads
    # (scripts/drain-context-budget.table; guard tests/drain-context-budget.bats).
    # A ceiling is a ratchet, so growth of a budgeted file MUST carry an edit of
    # its table row with a reason; a pre-commit hook rather than a `checks`
    # attribute because a check is not a land-time gate in this repo. Scoped by
    # `files` to the budgeted paths and the table. It reads the working tree, so
    # it needs a checkout and skips inside the nix build sandbox (the bats check
    # runs there). NOTE: this hook only runs once the shared hook bundle is
    # rebuilt in the canonical clone (`nix run .#install-pre-commit-hooks`).
    drain-context-budget = {
      enable = true;
      name = "drain-context-budget";
      description = "byte budget of the drain context files (scripts/drain-context-budget.table; a raise is a row edit with a reason)";
      entry = "${
        pkgs.writeShellApplication {
          name = "drain-context-budget-hook";
          runtimeInputs = [
            pkgs.git
            pkgs.coreutils
            pkgs.gnugrep
            pkgs.gnused
          ];
          text = ''
            if [ -n "''${IN_NIX_BUILD:-}" ] || [ -n "''${NIX_BUILD_TOP:-}" ]; then
              echo "drain-context-budget: inside the nix build sandbox; skipping (commit and pre-land run it)" >&2
              exit 0
            fi
            root="$(git rev-parse --show-toplevel)"
            export DCB_ROOT="$root"
            export DCB_TABLE="$root/scripts/drain-context-budget.table"
            exec bash ${./scripts/check-drain-context-budget.sh}
          '';
        }
      }/bin/drain-context-budget-hook";
      language = "system";
      files = "^(claude-marketplace/pb/commands/drain-beads\\.md|claude-marketplace/beads-lifecycle/skills/beads-lifecycle/SKILL\\.md|claude-marketplace/pb/skills/drain-one/(SKILL\\.md|references/(rules|delegate|land)\\.md)|home/programs/agent-rules/pgii-agent-rules\\.md|scripts/drain-context-budget\\.table|scripts/check-drain-context-budget\\.sh)$";
      pass_filenames = false;
      require_serial = true;
    };

    # No new bead id in the trees the drain context diet writes: judges only
    # ADDED lines (`git diff --cached --no-renames -U0` at commit, the branch
    # diff `<primary>...HEAD` under `pg-hooks run pre-land`, which sets
    # PG_TEST_RUNNER_TRANSIENT_FILE). The authoritative scope list lives in
    # scripts/check-no-bead-ids-in-added-lines.sh; `files` below is a prefilter
    # that repeats it. Never testdata/ or the golden corpus. Regression guard:
    # tests/no-bead-ids-in-added-lines.bats. Needs git, so it skips inside the
    # nix build sandbox. Only runs once the hook bundle is rebuilt.
    no-bead-ids-in-added-lines = {
      enable = true;
      name = "no-bead-ids-in-added-lines";
      description = "no new bead id in the added lines of the drain plugin text, docs, scripts and bats";
      entry = "${
        pkgs.writeShellApplication {
          name = "no-bead-ids-in-added-lines-hook";
          runtimeInputs = [
            pkgs.git
            pkgs.coreutils
            pkgs.gnugrep
            pkgs.gnused
          ];
          text = ''
            if [ -n "''${IN_NIX_BUILD:-}" ] || [ -n "''${NIX_BUILD_TOP:-}" ]; then
              echo "no-bead-ids-in-added-lines: inside the nix build sandbox; skipping (commit and pre-land run it)" >&2
              exit 0
            fi
            cd "$(git rev-parse --show-toplevel)"
            if [ -n "''${PG_TEST_RUNNER_TRANSIENT_FILE:-}" ]; then
              exec bash ${./scripts/check-no-bead-ids-in-added-lines.sh} --land
            fi
            exec bash ${./scripts/check-no-bead-ids-in-added-lines.sh} --cached
          '';
        }
      }/bin/no-bead-ids-in-added-lines-hook";
      language = "system";
      files = "^(claude-marketplace/(pb|beads-lifecycle|session-wrapup)/(skills|commands|agents)/.*\\.md|docs/guides/drain-beads-operations\\.md|docs/drain-context-measurements\\.md|docs/adr/[0-9]+-drain-context-.*\\.md|scripts/(measure-drain-context|check-drain-context-budget|check-no-bead-ids-in-added-lines|check-plugin-self-contained|check-drain-release-paths)\\.sh|scripts/drain-context-budget\\.table|tests/(measure-drain-context|drain-context-budget|drain-context-pins|drain-pointers|no-bead-ids-in-added-lines|plugin-self-contained|downstream-invariants|drain-verbs-registered|drain-release-paths)\\.bats)$";
      pass_filenames = false;
      require_serial = true;
    };

    # pg2-34s486: ONE enforcement point for the identifier allowlist guard
    # (CLAUDE.md "Public Repository - No ZipRecruiter Disclosure", "Mechanical
    # guard"). It replaced six drifting per-module Go copies
    # (identifier_allowlist_test.go in pg-connector, pg-decider, pg-desk
    # and pg-router-source-pg-desk; identifier_guard_test.go in
    # work-report). The per-module config (root, scope, liveness canaries) is
    # the MODULES table in scripts/check-identifier-allowlist.sh and each
    # module's allowlist is scripts/identifier-allowlists/<module>.txt; its
    # regression guard is tests/identifier-allowlist.bats (real script, real
    # rg -P, real git, hermetic fixture, global rule V-3), which
    # `run-unit-tests` runs on a diff that touches either. The hook is handed
    # every changed path (`files` is unset on purpose, so the scope is NOT
    # repeated here); the script returns at once when none lies in a module
    # root and otherwise scans only the touched modules (about 0.7 s for all
    # six). It needs git, so it skips inside the nix build sandbox (a no-git
    # store copy); commit and `pg-hooks run pre-land` are the gates. NOTE: this
    # hook only runs once the shared hook bundle is rebuilt in the canonical
    # clone (`nix run .#install-pre-commit-hooks`).
    identifier-allowlist = {
      enable = true;
      name = "identifier-allowlist";
      description = "allowlist guard: no user identifier but the operator's in the guarded modules' fixtures (CLAUDE.md Mechanical guard, pg2-34s486)";
      entry = "${
        pkgs.writeShellApplication {
          name = "identifier-allowlist-hook";
          runtimeInputs = [
            pkgs.git
            pkgs.coreutils
            pkgs.gnugrep
            pkgs.gnused
            pkgs.ripgrep
          ];
          text = ''
            if [ -n "''${IN_NIX_BUILD:-}" ] || [ -n "''${NIX_BUILD_TOP:-}" ]; then
              echo "identifier-allowlist: inside the nix build sandbox; skipping (no git checkout there; commit and pre-land run it)" >&2
              exit 0
            fi

            exec bash ${./scripts/check-identifier-allowlist.sh} "$@"
          '';
        }
      }/bin/identifier-allowlist-hook";
      language = "system";
      pass_filenames = true;
      require_serial = true;
    };
  };

  # Per-clone hook bundle (pg2-pla9d, T20 wave 2, bead pg2-uq1km): the
  # commit hook runs a GC-rooted bundle instead of pinning one generated
  # config store path that a later reinstall can orphan ("config file not
  # found"). The bundle writes a stub for every configured stage, so the
  # pre-rebase `prevent-main-rebase` hook above needs no special handling.
  # Staleness stamp: `flake.lock` plus this file (`hooksFile`) plus the
  # files below, NOT `flake.nix`, so unrelated flake.nix edits leave the
  # bundle current. `stampPaths` names the other files whose edits change
  # the hooks: the shared hook helpers and the drift-guard allowlist.
  phillipgreenii.pre-commit = {
    hooksFile = "hooks.nix";
    stampPaths = [
      "nix/hook-helpers.nix"
      "nix/hook-drift-allowlist.nix"
    ];
    # Every extraHooks entry above only verifies (none rewrites the tree), so
    # all are `check`. pg-connector-filesets is check-only too: its
    # regeneration is the `fixers` entry below, which is not a prek hook.
    hookKinds = {
      ceta-agreement-test = "check";
      ceta-depguard = "check";
      drain-context-budget = "check";
      no-bead-ids-in-added-lines = "check";
      go-local-replace-build = "check";
      go-work-drift = "check";
      go-work-vet = "check";
      # Runs `golangci-lint run` without --fix: verifies only.
      golangci-lint = "check";
      identifier-allowlist = "check";
      no-reexec-test-doubles = "check";
      pg-connector-filesets = "check";
      pg-desk-alert-rules-test = "check";
      # Runs `pg-go-vet ./...` (no fixes): verifies only.
      pg-go-vet = "check";
      pg-disk-reclaimer-pty-test = "check";
      pg-disk-reclaimer-tmp-sweep-test = "check";
      prevent-main-rebase = "check";
      public-repo-denylist = "check";
      run-unit-tests = "check";
      section-sign-citations = "check";
      trimpath-safe-go = "check";
    };
    # `pg-hooks fix` regenerates the pg-connector filesets after `git add`
    # (the hook above only checks). Uses the `go` on PATH, GOTOOLCHAIN=local.
    fixers = [
      {
        name = "pg-connector-filesets";
        command = "env GOTOOLCHAIN=local bash ${./packages/pg-connector/gen-filesets.sh} --fixer";
        includes = [
          "packages/pg-connector/*.go"
          "packages/pg-connector/go.mod"
          "packages/pg-connector/go.sum"
        ];
      }
    ];
    driftGuard = {
      enable = true;
      allowlist = import ./nix/hook-drift-allowlist.nix;
    };
  };

  perSystem = _: {
    # Exclude generated protobuf Go from treefmt. pa-monitor's *.pb.go are
    # tool-owned (`// Code generated by protoc-gen-go. DO NOT EDIT.`) and
    # gofumpt is non-idempotent on them (adds a blank line on every re-run),
    # so treefmt's --fail-on-change gate — hit by `nix flake check` and by
    # update-locks' commit — fails on every run. gofumpt's own directory
    # walk already skips generated files; treefmt invokes it per-path, which
    # bypasses that skip, so exclude the files here instead. Concatenates
    # with repo-base's shared `_sources/*` exclude (definitions extend) and
    # mirrors gofumpt's built-in vendor/* skip.
    treefmt.settings.global.excludes = [ "*.pb.go" ];
  };
}
