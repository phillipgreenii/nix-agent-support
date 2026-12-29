# Hook helpers shared by hooks.nix (the pre-commit hook definitions) and the
# hook bats checks in flake.nix, so a production hook and its regression test
# cannot diverge. This file is a staleness-stamp input of the hook bundle (it is
# listed in `stampPaths` in hooks.nix): an edit here changes the hooks.
{ phillipgreenii-nix-base }:
let
  # The files whose change makes the commit-time `run-unit-tests` hook run the
  # repo-root bats suite (all of tests/). pg-test-runner's `projectInputs` is an
  # allow-list: a changed root-level file outside it (flake.nix, hooks.nix,
  # README.md, docs/ ...) selects no root suite, so a flake.nix-only change no
  # longer runs hundreds of unrelated bats tests under the 300s per-project
  # cap. flake.nix evaluation is covered by the hermetic checks.* tier and the
  # pre-land eval. The list names every tree the root suite reads: tests/ itself,
  # the scripts/ it drives, the marketplace plugins, home/ and packages/ files
  # and the lock/updater files its fixtures copy. Add a path here when a new
  # root test starts reading it. Pinned by tests/run-unit-tests-root-inputs.bats.
  rootSuiteInputs = [
    "tests"
    "scripts"
    "claude-marketplace"
    "behavior-docs"
    "home"
    "packages"
    "nix"
    "lib"
    "darwin"
    "nixos"
    "alerting"
    ".update-locks"
    "update-locks.sh"
    "flake.lock"
    ".pg-git-lander.toml"
    "go.work"
    "go.work.sum"
  ];

  rootSuiteInputsCsv = builtins.concatStringsSep "," rootSuiteInputs;

  # The shared registry plus this repo's `projectInputs`. A key is a project
  # path suffix (no leading slash), and the clone directory name differs per
  # worktree, so the key is the placeholder below and the hook wrapper rewrites
  # it to the toplevel's basename at run time.
  rootPlaceholder = "@REPO_ROOT@";
  pgTestRunnerRepoConfig =
    pkgs:
    (pkgs.formats.json { }).generate "pg-test-runner-repo-config.json" (
      (import "${phillipgreenii-nix-base}/modules/pg-test-runner/config.nix")
      // {
        projectInputs = {
          ${rootPlaceholder} = rootSuiteInputs;
        };
      }
    );
in
{
  inherit pgTestRunnerRepoConfig;

  # The `run-unit-tests` pre-commit hook wrapper, hoisted to ONE shared `let`
  # binding so the production hook entry (extraHooks below) and its bats
  # regression test (tests/run-unit-tests-pinned-go.bats, built as
  # `checks.<system>.run-unit-tests-pinned-go`) cannot diverge. It runs the
  # tests under this flake's pinned nixpkgs `go` (the compiler that builds the
  # deployed binaries) and forbids GOTOOLCHAIN auto-download; pg-test-runner
  # itself stays resolved from the ambient PATH by design.
  run-unit-tests-hook-pkg =
    pkgs:
    pkgs.writeShellApplication {
      name = "run-unit-tests-hook";
      runtimeInputs = [
        pkgs.go
        pkgs.git
        pkgs.coreutils
        pkgs.diffutils
        pkgs.jq
        pkgs.gnused
        # scripts/select-root-bats.sh scans bats files with grep.
        pkgs.gnugrep
        # tests/go-work.bats and tests/refresh-go-work-sum.bats build a
        # fixture module proxy with `zip`; without it they fail, not skip.
        pkgs.zip
      ];
      text = ''
        # Inside the nix sandbox that builds checks.pre-commit the
        # hermetic checks.* tier already covers everything -- skip
        # rather than double-run (and nested `nix build`/network
        # would fail outright in that no-network sandbox anyway).
        if [ -n "''${IN_NIX_BUILD:-}" ] || [ -n "''${NIX_BUILD_TOP:-}" ]; then
          echo "run-unit-tests: inside the nix build sandbox; skipping (hermetic checks.* tier already covers this)" >&2
          exit 0
        fi

        if ! command -v pg-test-runner >/dev/null 2>&1; then
          echo "run-unit-tests: pg-test-runner not found on PATH -- install it (phillipgreenii.programs.pg-test-runner home-manager module) before committing. Do NOT bypass with --no-verify." >&2
          exit 1
        fi

        # Cross-repo test dependency (tc-4ehow): tests read the
        # git-fixture-harness ONLY from GFH_LIB. Default to the LOCKED nix
        # copy; a caller (or the workspace .envrc) MAY override it.
        export GFH_LIB="''${GFH_LIB:-${pkgs.git-fixture-harness}/lib/scripts/git-fixture-harness.bash}"

        # Ambient-repo guard (core.worktree incident class): the tests run
        # with every inherited GIT_* variable removed, and the run FAILS if
        # it changed the ambient repo's shared .git/config. Regression
        # guard: tests/run-unit-tests-guard.bats.
        #
        # Run under the flake's pinned go (runtimeInputs puts pkgs.go
        # first on PATH) and forbid GOTOOLCHAIN auto-download.
        # Regression guard: tests/run-unit-tests-pinned-go.bats.
        export GOTOOLCHAIN=local
        # go.work is for the editor and go-work-vet; hook runs resolve through go.mod.
        export GOWORK=off
        # No hook stage (commit-time or pre-land) runs the Go race detector: a
        # -race run is several times slower and drove pre-land timeouts. A
        # caller-set PG_TEST_RUNNER_RACE wins; a direct pg-test-runner run
        # with the variable unset keeps -race (agents run that in development).
        export PG_TEST_RUNNER_RACE="''${PG_TEST_RUNNER_RACE:-0}"

        # Repo-specific registry: the shared one plus `projectInputs` for the
        # repo root, so a config-only root change (flake.nix) skips the root
        # bats suite. The key is this clone's directory name.
        root_name="$(basename "$(git rev-parse --show-toplevel)")"
        runner_config="$(mktemp "''${TMPDIR:-/tmp}/pg-test-runner-config.XXXXXX")"
        trap 'rm -f "$runner_config"' EXIT
        #
        # The root bats tier is also narrowed to the bats files the change
        # affects (scripts/select-root-bats.sh), because the whole tier
        # overran the 300s cap at ordinary host load. pg-test-runner has one
        # unit command per LANGUAGE (no per-project override), and nested bats
        # projects (packages/<name>/tests) share it, so the command itself is
        # left alone and prefixed with scripts/root-bats-unit.sh: in the repo
        # root it replaces the command's last argument (the `tests/`
        # directory) with the selected files, or runs nothing when none is
        # affected; in every other bats project it runs the command unchanged,
        # whatever the root selection is.
        # Regression guard: tests/select-root-bats.bats and
        # tests/run-unit-tests-root-inputs.bats.
        top="$(git rev-parse --show-toplevel)"
        selected="$(bash ${../scripts/select-root-bats.sh} "$top" ${rootSuiteInputsCsv} "$@")"
        # pg-test-runner splits each argv token of the unit command on
        # newlines (mapfile over jq output), so a multi-line selection would
        # arrive as several tokens and fail root-bats-unit.sh's usage parse.
        # Pass it as ONE comma-separated token instead.
        selected="''${selected//$'\n'/,}"
        jq --arg root "$root_name" --arg selected "$selected" --arg top "$top" \
          --arg bash "${pkgs.bash}/bin/bash" --arg dispatch "${../scripts/root-bats-unit.sh}" \
          '.projectInputs |= with_entries(.key = $root)
           | (.languages[] | select(.name == "bats") | .run.unit) |=
             [$bash, $dispatch, $top, $selected, "--"] + .' \
          ${pgTestRunnerRepoConfig pkgs} >"$runner_config"
        bash ${../scripts/run-unit-tests-guard.sh} pg-test-runner --config "$runner_config" --labels unit --files "$@"
      '';
    };

  # The `pg-connector-filesets` hook wrapper, hoisted to ONE shared `let`
  # binding so the production hook entry (extraHooks below), the
  # `pg-hooks fix` fixer and its bats test (tests/pg-connector-filesets-hook.bats,
  # `checks.<system>.pg-connector-filesets-hook`) cannot diverge. It runs
  # packages/pg-connector/gen-filesets.sh (in --check mode for the hook) with
  # this flake's pinned `go` and GOTOOLCHAIN=local; it never calls nix and
  # skips inside the nix build sandbox (no module cache or network there; the
  # derivations' fileset eval still fails loudly on a missing file).
  pg-connector-filesets-hook-pkg =
    pkgs:
    pkgs.writeShellApplication {
      name = "pg-connector-filesets-hook";
      runtimeInputs = [
        pkgs.go
        pkgs.git
        pkgs.coreutils
        pkgs.diffutils
      ];
      text = ''
        mode=--check
        if [ "''${1:-}" = "--fix" ]; then
          mode=""
          shift
        fi
        if [ -n "''${IN_NIX_BUILD:-}" ] || [ -n "''${NIX_BUILD_TOP:-}" ]; then
          echo "pg-connector-filesets: inside the nix build sandbox; skipping" >&2
          exit 0
        fi
        export GOTOOLCHAIN=local
        export GOWORK=off
        top="$(git rev-parse --show-toplevel)"
        module="''${PG_CONNECTOR_FILESETS_MODULE:-$top/packages/pg-connector}"
        # shellcheck disable=SC2086 # $mode is empty or one flag
        exec bash ${../packages/pg-connector/gen-filesets.sh} $mode "$module"
      '';
    };

  # The offline-safe golangci hook from nix-repo-base (mkGolangciHook),
  # narrowed to the `packages/*` Go modules. The base hook finds the module
  # of each staged file (nearest go.mod), lints only the touched modules and
  # blocks only on NEW findings (--new-from-rev); it skips in the nix build
  # sandbox. Hoisted to one shared binding so the production extraHooks entry
  # and its bats test (tests/golangci-hook-scoping.bats) use the same hook.
  golangci-hook-entry =
    pkgs:
    (
      let
        base = phillipgreenii-nix-base.lib.mkGolangciHook { inherit pkgs; };
      in
      base
      // {
        # go.work is for the editor and go-work-vet; hook runs resolve through go.mod.
        entry = "env GOWORK=off ${base.entry}";
      }
    )
    // {
      files = "^packages/.*(\\.go$|(^|/)go\\.(mod|sum)$)";
    };

  # The pg-go-vet hook from nix-repo-base (mkPgGoVetHook), narrowed to the
  # `packages/*` Go modules like golangci-hook-entry. Shared with
  # tests/golangci-hook-scoping.bats so the hook and its test cannot diverge.
  pg-go-vet-hook-entry =
    pkgs:
    (phillipgreenii-nix-base.lib.mkPgGoVetHook { inherit pkgs; })
    // {
      files = "^packages/.*(\\.go$|(^|/)go\\.(mod|sum)$)";
    };

  # pg2-i5t0k: the `prevent-main-rebase` pre-rebase hook's shell text
  # (used below as the `phillipgreenii.pre-commit.extraHooks` entry, and
  # again -- unchanged -- as `checks.<system>.test-prevent-main-rebase-hook`'s
  # own package in `perSystem`) is hoisted to this ONE shared `let`
  # binding so the production hook and its bats regression test
  # (tests/prevent-main-rebase.bats) can never silently diverge into two
  # different implementations.
  prevent-main-rebase-hook-script = ''
    # The branch actually being REWRITTEN: the explicit two-arg
    # form's branch (PRE_COMMIT_PRE_REBASE_BRANCH) if given,
    # else whatever is currently checked out. Empty on a
    # detached HEAD with no explicit branch -- can't be the
    # primary branch, so it is allowed through untouched
    # (matches git's own pre-rebase.sample: "we do not
    # interrupt rebasing detached HEAD").
    branch="''${PRE_COMMIT_PRE_REBASE_BRANCH:-}"
    if [ -z "$branch" ]; then
      branch="$(git symbolic-ref --short -q HEAD || true)"
    fi

    primary="$(git config --get pgii-integrate-branch.primaryBranch 2>/dev/null || true)"
    if [ -z "$primary" ]; then
      origin_head="$(git symbolic-ref --short refs/remotes/origin/HEAD 2>/dev/null || true)"
      primary="''${origin_head#origin/}"
    fi
    [ -z "$primary" ] && primary="main"

    if [ -n "$branch" ] && [ "$branch" = "$primary" ]; then
      # pg2-i5t0k: auto-allow the SAFE case instead of refusing every
      # rebase of the primary branch unconditionally. Operator-approved
      # design (pg2-i5t0k, 2026-09-14 via /pb:unblock-human-beads):
      # auto-allow ONLY when rebasing directly onto a freshly-fetched
      # origin/"$primary" AND every commit that would actually be
      # rewritten (the range origin/"$primary"..."$branch") is, by
      # construction of `git rev-list`, structurally unpublished --
      # i.e. not yet an ancestor of origin/"$primary" -- and none of
      # them is a merge commit (this repo's ff-merge-to-main discipline
      # means main should never legitimately contain one, so seeing one
      # here is itself a red flag worth a human look). Anything else --
      # a different/stale upstream, nothing unpublished, or a merge
      # commit in the range -- falls through to today's blanket
      # refusal below, unchanged.
      upstream="''${PRE_COMMIT_PRE_REBASE_UPSTREAM:-}"
      if [ -n "$upstream" ] && git fetch -q origin "$primary" 2>/dev/null; then
        upstream_sha="$(git rev-parse --verify "''${upstream}^{commit}" 2>/dev/null || true)"
        origin_sha="$(git rev-parse --verify "refs/remotes/origin/$primary^{commit}" 2>/dev/null || true)"
        if [ -n "$upstream_sha" ] && [ -n "$origin_sha" ] && [ "$upstream_sha" = "$origin_sha" ]; then
          range="$(git rev-list "origin/$primary..$branch" 2>/dev/null || true)"
          if [ -n "$range" ] && [ -z "$(git rev-list --merges "origin/$primary..$branch" 2>/dev/null || true)" ]; then
            exit 0
          fi
        fi
      fi

      echo "prevent-main-rebase: refusing to rebase '$primary' directly (upstream: ''${PRE_COMMIT_PRE_REBASE_UPSTREAM:-<unknown>})." >&2
      echo "This repo lands via ff-merge-to-main (CLAUDE.md R-1..R-9 / the integrate-branch skill), never a direct rebase of '$primary'. Bypass ONLY with explicit operator authorization -- never silently (pg2-m146l)." >&2
      exit 1
    fi
    exit 0
  '';
}
