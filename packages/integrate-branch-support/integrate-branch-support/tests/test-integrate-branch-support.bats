#!/usr/bin/env bats
# bats file_tags=type:unit

setup() {
  # SCRIPTS_DIR: injected by nix check (raw src dir), or computed relative to
  # this test file for a local `bats tests/` run. MUST honor an already-set
  # env var — the nix check harness copies tests/* flat into a bare $TMPDIR,
  # so recomputing unconditionally from BATS_TEST_FILENAME would resolve to
  # the wrong directory there. Captured into a plain local BEFORE gfh_setup
  # runs, since it scrubs every exported var not on its allowlist — SCRIPTS_DIR
  # is exported by the nix check, so it would otherwise be wiped (pg2-31f13).
  local scripts_dir_saved="${SCRIPTS_DIR:-}"
  local test_support_saved="${TEST_SUPPORT:-}"
  # The opt-in switch of the FF-1b pass-reuse tier (see rl_require_tier below),
  # also scrubbed by gfh_setup, so captured here and re-exported after it.
  local reuse_tier_saved="${INTEGRATE_BRANCH_SUPPORT_REUSE_TESTS:-}"

  # GFH_LIB is the one required file (tc-4ehow); nix package checks
  # export it.
  local gfh_lib="${GFH_LIB:-}"
  if [[ -z $gfh_lib ]]; then
    echo "GFH_LIB is not set: commit via the run-unit-tests hook, run under the workspace .envrc (direnv, or direnv exec <workspace-root> ...), or export GFH_LIB=<path to git-fixture-harness.bash>." >&2
    return 1
  fi
  # shellcheck disable=SC1090,SC1091
  source "$gfh_lib"

  # Fast path: skip an opt-in-tier test before paying for the fixture (after
  # the source, so teardown's gfh_teardown exists). rl_require_tier inside the
  # fixtures stays the guarantee for a test whose name lacks the prefix.
  if [[ $BATS_TEST_DESCRIPTION == "pre-land reuse"* && $reuse_tier_saved != 1 ]]; then
    skip "needs INTEGRATE_BRANCH_SUPPORT_REUSE_TESTS=1 (integration-checks.test-integrate-branch-support-pre-land-reuse)"
  fi

  # Hermetic-by-construction git fixture (GIT_CEILING_DIRECTORIES + env
  # allowlist reset + fresh HOME + hooks disabled): see pg2-31f13/pg2-gucfd.
  # This suite's own `add_worktree` helper creates a REAL linked worktree —
  # exactly the operation pg2-67h4y's write-up shows targeting the CANONICAL
  # clone when GIT_DIR leaks from a commit-hook environment.
  gfh_setup "integrate-branch-support"

  if [[ -z $scripts_dir_saved ]]; then
    scripts_dir_saved="$(cd "$(dirname "${BATS_TEST_FILENAME}")/.." && pwd)"
  fi
  export SCRIPTS_DIR="$scripts_dir_saved"

  # Re-export TEST_SUPPORT too (also scrubbed by gfh_setup above) -- the
  # regression-guard test below needs it to resolve the harness path again.
  if [[ -n $test_support_saved ]]; then
    export TEST_SUPPORT="$test_support_saved"
  fi
  export GFH_LIB="$gfh_lib"
  if [[ -n $reuse_tier_saved ]]; then
    export INTEGRATE_BRANCH_SUPPORT_REUSE_TESTS="$reuse_tier_saved"
  fi

  BIN="${SCRIPTS_DIR}/integrate-branch-support.sh"
  TEST_DIR="$GFH_REPO"
  # STUB_BIN: dir for fake gh/bd executables placed on PATH. Deliberately
  # OUTSIDE the fixture repo ($TEST_DIR) — creating it inside would leave the
  # bin dir as untracked content and falsely dirty the repo under test.
  STUB_BIN="$(mktemp -d)"
  cd "$TEST_DIR" || return 1
}

teardown() {
  # gfh_teardown removes GFH_ROOT, which contains TEST_DIR ($GFH_REPO) — no
  # separate rm -rf "$TEST_DIR" needed.
  gfh_teardown
  [ -n "${STUB_BIN:-}" ] && rm -rf "$STUB_BIN"
  # WT_DIR: set only by tests that create a linked worktree (see add_worktree
  # below); cleaned up here so it doesn't leak into the shared temp area.
  if [ -n "${WT_DIR:-}" ]; then
    rm -rf "$WT_DIR"
  fi
}

# add_worktree <branch>: create a linked worktree on <branch>, checked out
# from the main tree ($TEST_DIR) into a *separate* temp dir, then cd into it.
# Deliberately NOT nested under $TEST_DIR: git has no special-case for a
# linked worktree living inside its own main tree's working directory, so
# nesting would leave the freshly created worktree dir itself as untracked
# content — falsely dirtying the canonical clone before the test even runs.
add_worktree() {
  WT_DIR="$(mktemp -d)"
  git -C "$TEST_DIR" worktree add -q "$WT_DIR/wt" -b "$1" >/dev/null
  cd "$WT_DIR/wt" || return 1
}

# link_real_tools: symlink into $STUB_BIN the real tools the tool and this
# harness need at runtime (bash/git/jq/coreutils), so an "optional source
# absent" test can set PATH="$STUB_BIN" alone and thereby run with gh/bd
# genuinely ABSENT (they are never linked here) while real tools still resolve.
# This replaces a literal `PATH="$STUB_BIN:/usr/bin:/bin"`, which carries NO
# bash/coreutils in the nix build sandbox (and none on NixOS, where /usr/bin
# holds only `env` and /bin only `sh`) -- there `run bash "$BIN"` and
# teardown's `rm` exited 127 and the tests failed. gh/bd absence is the POINT
# of those tests: they exercise the tool's `command -v gh`/`command -v bd`
# graceful-degradation branch. Resolving each tool's real path (rather than
# adding a fixed dir to PATH) is layout-independent: on NixOS gh/bd live in the
# same profile bin dir as git/jq/bash, so dropping a dir cannot scrub them --
# only linking a curated allow-list can. MUST be called while PATH is still the
# default (so `command -v`/`ln` resolve), i.e. BEFORE setting PATH="$STUB_BIN".
link_real_tools() {
  local t p
  for t in bash git jq dirname rm mktemp cat; do
    p="$(command -v "$t" 2>/dev/null)" && ln -s "$p" "$STUB_BIN/$t"
  done
}

# --- merge-request bead (mr_bead) helpers -----------------------------------
# stub_bd <json> [exit]: fake `bd` that prints <json> verbatim and exits <exit>.
stub_bd() {
  local json="$1" code="${2:-0}"
  printf '%s' "$json" >"$STUB_BIN/bd.out"
  cat >"$STUB_BIN/bd" <<EOS
#!$BASH
cat "$STUB_BIN/bd.out"
exit $code
EOS
  chmod +x "$STUB_BIN/bd"
}

# bd_shape <bare|envelope> <array-json>: render the same bead list in either
# of bd's two --json output shapes (bare array when BD_JSON_ENVELOPE is
# unset, e.g. unattended sessions; envelope otherwise).
bd_shape() {
  if [ "$1" = bare ]; then
    printf '%s' "$2"
  else
    printf '{"schema_version":1,"data":%s}' "$2"
  fi
}

# mr_bead_json <id> <repo> <branch> [state]: one pg-desk anchor bead.
mr_bead_json() {
  printf '{"id":"%s","issue_type":"merge-request","metadata":{"repo":"%s","branch":"%s","state":"%s"}}' \
    "$1" "$2" "$3" "${4:-open}"
}

# run_with_bd_only: put the stub bd plus the real tools (no gh) on PATH, run.
# PATH is overridden for the one `run` only, so it can be called in a loop.
run_with_bd_only() {
  [ -e "$STUB_BIN/jq" ] || link_real_tools
  PATH="$STUB_BIN" run bash "$BIN"
}

@test "prints valid JSON with a strategy field" {
  run bash "$BIN"
  [ "$status" -eq 0 ]
  echo "$output" | jq -e 'has("strategy")'
}

@test "primary branch: honors pgii-integrate-branch.primaryBranch" {
  git config pgii-integrate-branch.primaryBranch trunk
  run bash "$BIN"; echo "$output" | jq -e '.primary_branch == "trunk"'
}

@test "primary branch: defaults to main when unset and no origin" {
  run bash "$BIN"; echo "$output" | jq -e '.primary_branch == "main"'
}

@test "primary branch: falls back to origin/HEAD when config is unset" {
  git symbolic-ref refs/remotes/origin/HEAD refs/remotes/origin/develop
  run bash "$BIN"; echo "$output" | jq -e '.primary_branch == "develop"'
}

@test "canonical: reports the main worktree's branch/dirty from inside a worktree" {
  git -c user.email=t@t -c user.name=t commit -q --allow-empty -m base
  add_worktree feat
  run bash "$BIN"
  [ "$status" -eq 0 ]
  echo "$output" | jq -e '.canonical.branch=="main" and .canonical.dirty==false'
}

@test "canonical: dirty becomes true when the main worktree (not the linked one) has uncommitted changes" {
  git -c user.email=t@t -c user.name=t commit -q --allow-empty -m base
  echo x >"$TEST_DIR/f"
  add_worktree feat
  run bash "$BIN"
  [ "$status" -eq 0 ]
  echo "$output" | jq -e '.canonical.dirty==true'
}

@test "canonical: branch reflects the main worktree's actual checked-out branch, not the linked one's" {
  git -c user.email=t@t -c user.name=t commit -q --allow-empty -m base
  git checkout -q -b develop
  add_worktree feat
  run bash "$BIN"
  [ "$status" -eq 0 ]
  echo "$output" | jq -e '.canonical.branch=="develop"'
}

@test "remote: reports null when the repo has no remote" {
  run bash "$BIN"
  [ "$status" -eq 0 ]
  echo "$output" | jq -e '.remote == null'
}

@test "remote: uses the sole remote when no upstream is configured" {
  git remote add origin https://example.invalid/o/r.git
  run bash "$BIN"
  [ "$status" -eq 0 ]
  echo "$output" | jq -e '.remote == "origin"'
}

@test "remote: prefers the branch's upstream remote even when another remote also exists" {
  git remote add origin https://example.invalid/o/r.git
  git remote add fork https://example.invalid/o2/r2.git
  git update-ref refs/remotes/fork/main HEAD
  git branch --set-upstream-to=fork/main main
  run bash "$BIN"
  [ "$status" -eq 0 ]
  echo "$output" | jq -e '.remote == "fork"'
}

@test "remote: two remotes with no upstream set is ambiguous" {
  git remote add origin https://example.invalid/o/r.git
  git remote add fork https://example.invalid/o2/r2.git
  run bash "$BIN"
  [ "$status" -eq 0 ]
  echo "$output" | jq -e '.remote == null and (.reason | test("ambig"; "i"))'
}

# Regression (bead tc-md1e0): from inside a LINKED WORKTREE whose feature
# branch has no upstream, remote resolution MUST anchor to the canonical
# clone (whose branch tracks a real remote), not the worktree's current
# branch. Before the fix, the worktree's branch had no '@{upstream}', so the
# fallback counted the repo's TWO remotes and reported "ambiguous" ->
# remote:null, even though the canonical branch tracks origin/main. This is
# exactly the homelab case (origin+bitbucket, main tracks origin/main), which
# also runs from a flake SUBDIRECTORY (nix/) inside the workforest worktree.
@test "remote: resolves the canonical branch's upstream from inside a linked worktree" {
  git remote add origin https://example.invalid/o/r.git
  git remote add bitbucket https://example.invalid/o2/r2.git
  git update-ref refs/remotes/origin/main HEAD
  git branch --set-upstream-to=origin/main main
  add_worktree feat
  run bash "$BIN"
  [ "$status" -eq 0 ]
  echo "$output" | jq -e '.remote == "origin"'
}

@test "remote: resolves from a flake SUBDIRECTORY inside a linked worktree (homelab repro)" {
  git remote add origin https://example.invalid/o/r.git
  git remote add bitbucket https://example.invalid/o2/r2.git
  git update-ref refs/remotes/origin/main HEAD
  git branch --set-upstream-to=origin/main main
  mkdir -p nix
  echo "{}" >nix/flake.nix
  git add -A
  git -c user.email=t@t -c user.name=t commit -q -m "add nix/ flake subdir"
  add_worktree feat
  cd nix || return 1
  run bash "$BIN"
  [ "$status" -eq 0 ]
  echo "$output" | jq -e '.remote == "origin"'
}

@test "remote: sole remote still resolves from inside a linked worktree with no upstream" {
  git remote add origin https://example.invalid/o/r.git
  add_worktree feat
  run bash "$BIN"
  [ "$status" -eq 0 ]
  echo "$output" | jq -e '.remote == "origin"'
}

@test "remote: genuinely ambiguous (two remotes, no upstream anywhere) stays ambiguous from a worktree" {
  git remote add origin https://example.invalid/o/r.git
  git remote add bitbucket https://example.invalid/o2/r2.git
  add_worktree feat
  run bash "$BIN"
  [ "$status" -eq 0 ]
  echo "$output" | jq -e '.remote == null and (.reason | test("ambig"; "i"))'
}

@test "remote: zero remotes stays null from inside a linked worktree" {
  add_worktree feat
  run bash "$BIN"
  [ "$status" -eq 0 ]
  echo "$output" | jq -e '.remote == null'
}

@test "open_pr: an open PR surfaces as open_pr.number" {
  mkdir -p "$STUB_BIN"
  cat >"$STUB_BIN/gh" <<EOF
#!$BASH
echo '{"number":42,"state":"OPEN","url":"https://example.invalid/o/r/pull/42"}'
EOF
  chmod +x "$STUB_BIN/gh"
  PATH="$STUB_BIN:$PATH"
  run bash "$BIN"
  [ "$status" -eq 0 ]
  echo "$output" | jq -e '.open_pr.number == 42'
}

@test "open_pr: a merged PR is treated as no open PR" {
  mkdir -p "$STUB_BIN"
  cat >"$STUB_BIN/gh" <<EOF
#!$BASH
echo '{"number":42,"state":"MERGED","url":"https://example.invalid/o/r/pull/42"}'
EOF
  chmod +x "$STUB_BIN/gh"
  PATH="$STUB_BIN:$PATH"
  run bash "$BIN"
  [ "$status" -eq 0 ]
  echo "$output" | jq -e '.open_pr == null'
}

@test "gh/bd absent: open_pr and mr_bead are null and the tool still exits 0" {
  mkdir -p "$STUB_BIN"
  link_real_tools
  PATH="$STUB_BIN"
  run bash "$BIN"
  [ "$status" -eq 0 ]
  echo "$output" | jq -e '.open_pr == null and .mr_bead == null'
}

@test "strategy: declared ff-merge-to-main wins outright" {
  git config pgii-integrate-branch.strategy ff-merge-to-main
  run bash "$BIN"
  [ "$status" -eq 0 ]
  echo "$output" | jq -e '.strategy == "ff-merge-to-main" and (.reason | test("declared"))'
}

@test "strategy: no remote and undeclared infers ff-merge-to-main" {
  run bash "$BIN"
  [ "$status" -eq 0 ]
  echo "$output" | jq -e '.strategy == "ff-merge-to-main" and (.reason | test("no remote"; "i"))'
}

@test "strategy: an open PR (undeclared, remote present) infers pull-request" {
  git remote add origin https://example.invalid/o/r.git
  mkdir -p "$STUB_BIN"
  cat >"$STUB_BIN/gh" <<EOF
#!$BASH
echo '{"number":42,"state":"OPEN","url":"https://example.invalid/o/r/pull/42"}'
EOF
  chmod +x "$STUB_BIN/gh"
  PATH="$STUB_BIN:$PATH"
  run bash "$BIN"
  [ "$status" -eq 0 ]
  echo "$output" | jq -e '.strategy == "pull-request"'
}

@test "strategy: remote present, no PR/bead, undeclared cannot be inferred" {
  git remote add origin https://example.invalid/o/r.git
  mkdir -p "$STUB_BIN"
  link_real_tools
  PATH="$STUB_BIN"
  run bash "$BIN"
  [ "$status" -eq 0 ]
  echo "$output" | jq -e '.strategy == null'
}

@test "strategy: declared pull-request with no remote is flagged infeasible, not overridden" {
  git config pgii-integrate-branch.strategy pull-request
  run bash "$BIN"
  [ "$status" -eq 0 ]
  echo "$output" | jq -e '.strategy == "pull-request" and (.reason | test("infeasible"; "i"))'
}

# ---------------------------------------------------------------------------
# Use cases 1-10 (bead pg2-5nsdtf): strategy resolution and the merge-request
# bead signal. Each bd-dependent case runs against BOTH bd output shapes.
# ---------------------------------------------------------------------------

@test "use case 1: declared ff-merge-to-main wins outright even with a remote and an open PR" {
  git remote add origin https://example.invalid/o/r.git
  git config pgii-integrate-branch.strategy ff-merge-to-main
  mkdir -p "$STUB_BIN"
  cat >"$STUB_BIN/gh" <<EOF2
#!$BASH
echo '{"number":42,"state":"OPEN","url":"https://example.invalid/o/r/pull/42"}'
EOF2
  chmod +x "$STUB_BIN/gh"
  PATH="$STUB_BIN:$PATH"
  run bash "$BIN"
  [ "$status" -eq 0 ]
  echo "$output" | jq -e '.strategy == "ff-merge-to-main" and (.reason | test("declared"))'
}

@test "use case 1: declared pull-request wins outright when a remote resolves" {
  git remote add origin https://example.invalid/o/r.git
  git config pgii-integrate-branch.strategy pull-request
  run bash "$BIN"
  [ "$status" -eq 0 ]
  echo "$output" | jq -e '.strategy == "pull-request" and (.reason | test("declared")) and (.reason | test("infeasible"; "i") | not)'
}

@test "use case 3: ambiguous remote (several remotes, no upstream) cannot infer and says why" {
  git remote add origin https://example.invalid/o/r.git
  git remote add bitbucket https://example.invalid/o2/r2.git
  run bash "$BIN"
  [ "$status" -eq 0 ]
  echo "$output" | jq -e '.strategy == null and .remote == null and (.reason | test("ambiguous"; "i"))'
}

@test "use case 5: a closed PR counts as no open PR and does not infer pull-request" {
  git remote add origin https://example.invalid/o/r.git
  mkdir -p "$STUB_BIN"
  cat >"$STUB_BIN/gh" <<EOF2
#!$BASH
echo '{"number":42,"state":"CLOSED","url":"https://example.invalid/o/r/pull/42"}'
EOF2
  chmod +x "$STUB_BIN/gh"
  link_real_tools
  PATH="$STUB_BIN"
  run bash "$BIN"
  [ "$status" -eq 0 ]
  echo "$output" | jq -e '.open_pr == null and .strategy == null'
}

@test "use case 6: an own merge-request bead (this repo and branch) infers pull-request, bare array and envelope" {
  git remote add origin https://example.invalid/o/r.git
  for shape in bare envelope; do
    stub_bd "$(bd_shape "$shape" "[$(mr_bead_json pg2-abcd o/r main)]")"
    run_with_bd_only
    [ "$status" -eq 0 ] || { echo "$shape: status $status" >&2; return 1; }
    echo "$output" | jq -e '.mr_bead == "pg2-abcd" and .strategy == "pull-request" and (.reason | test("merge-request bead"))' || {
      echo "$shape: $output" >&2
      return 1
    }
  done
}

@test "use case 6: no merge-request bead (empty list) is not inferred, bare array and envelope" {
  git remote add origin https://example.invalid/o/r.git
  for shape in bare envelope; do
    stub_bd "$(bd_shape "$shape" "[]")"
    run_with_bd_only
    [ "$status" -eq 0 ]
    echo "$output" | jq -e '.mr_bead == null and .strategy == null' || {
      echo "$shape: $output" >&2
      return 1
    }
  done
}

@test "use case 6: mr_bead surfaces by itself (no remote -> ff-merge-to-main still wins)" {
  # No remote: detect_mr_bead is not consulted, PR is impossible.
  stub_bd "$(bd_shape bare "[$(mr_bead_json pg2-abcd o/r main)]")"
  run_with_bd_only
  [ "$status" -eq 0 ]
  echo "$output" | jq -e '.mr_bead == null and .strategy == "ff-merge-to-main"'
}

@test "use case 7: remote present and nothing found cannot infer a strategy" {
  git remote add origin https://example.invalid/o/r.git
  link_real_tools
  PATH="$STUB_BIN"
  run bash "$BIN"
  [ "$status" -eq 0 ]
  echo "$output" | jq -e '.strategy == null and (.reason | test("cannot infer"))'
}

@test "use case 8: bd erroring exits 0 with null mr_bead" {
  git remote add origin https://example.invalid/o/r.git
  stub_bd "boom" 3
  run_with_bd_only
  [ "$status" -eq 0 ]
  echo "$output" | jq -e '.mr_bead == null and .strategy == null'
}

@test "use case 8: bd unreachable (non-zero exit with JSON error body) exits 0 with null mr_bead" {
  git remote add origin https://example.invalid/o/r.git
  stub_bd '{"error":"no beads database found"}' 1
  run_with_bd_only
  [ "$status" -eq 0 ]
  echo "$output" | jq -e '.mr_bead == null and .strategy == null'
}

@test "use case 8: gh absent and bd absent with a remote degrade to null and exit 0" {
  git remote add origin https://example.invalid/o/r.git
  link_real_tools
  PATH="$STUB_BIN"
  run bash "$BIN"
  [ "$status" -eq 0 ]
  echo "$output" | jq -e '.open_pr == null and .mr_bead == null and .strategy == null'
}

@test "use case 9: non-JSON bd output yields null mr_bead and exit 0" {
  git remote add origin https://example.invalid/o/r.git
  stub_bd "Error: not a beads repository"
  run_with_bd_only
  [ "$status" -eq 0 ]
  echo "$output" | jq -e '.mr_bead == null and .strategy == null'
}

@test "use case 9: bd output of an unexpected JSON type (object without data, scalar) yields null" {
  git remote add origin https://example.invalid/o/r.git
  for body in '{"schema_version":1}' '"x"' 'null' '42'; do
    stub_bd "$body"
    run_with_bd_only
    [ "$status" -eq 0 ]
    echo "$output" | jq -e '.mr_bead == null' || {
      echo "body $body: $output" >&2
      return 1
    }
  done
}

@test "use case 9: bare-array and envelope bd output give the same mr_bead" {
  git remote add origin https://example.invalid/o/r.git
  local list got_bare got_env
  list="[$(mr_bead_json pg2-abcd o/r main)]"
  stub_bd "$(bd_shape bare "$list")"
  run_with_bd_only
  got_bare="$(echo "$output" | jq -r '.mr_bead')"
  stub_bd "$(bd_shape envelope "$list")"
  run_with_bd_only
  got_env="$(echo "$output" | jq -r '.mr_bead')"
  [ "$got_bare" = pg2-abcd ]
  [ "$got_bare" = "$got_env" ]
}

@test "use case 10: a foreign repo's merge-request bead does not flip this repo, bare array and envelope" {
  git remote add origin https://example.invalid/o/r.git
  for shape in bare envelope; do
    stub_bd "$(bd_shape "$shape" "[$(mr_bead_json pg2-foreign other/repo main)]")"
    run_with_bd_only
    [ "$status" -eq 0 ]
    echo "$output" | jq -e '.mr_bead == null and .strategy == null' || {
      echo "$shape: $output" >&2
      return 1
    }
  done
}

@test "use case 10: this repo's bead for ANOTHER branch does not flip this branch, bare array and envelope" {
  git remote add origin https://example.invalid/o/r.git
  for shape in bare envelope; do
    stub_bd "$(bd_shape "$shape" "[$(mr_bead_json pg2-otherbranch o/r some-other-branch)]")"
    run_with_bd_only
    [ "$status" -eq 0 ]
    echo "$output" | jq -e '.mr_bead == null and .strategy == null' || {
      echo "$shape: $output" >&2
      return 1
    }
  done
}

@test "use case 10: a merged or closed anchor for this repo and branch does not count" {
  git remote add origin https://example.invalid/o/r.git
  for st in merged closed MERGED; do
    stub_bd "$(bd_shape bare "[$(mr_bead_json pg2-old o/r main "$st")]")"
    run_with_bd_only
    [ "$status" -eq 0 ]
    echo "$output" | jq -e '.mr_bead == null' || {
      echo "state $st: $output" >&2
      return 1
    }
  done
}

@test "use case 10: a bead with no metadata (unscopable) is ignored" {
  git remote add origin https://example.invalid/o/r.git
  stub_bd "$(bd_shape bare '[{"id":"pg2-nometa","issue_type":"merge-request"}]')"
  run_with_bd_only
  [ "$status" -eq 0 ]
  echo "$output" | jq -e '.mr_bead == null and .strategy == null'
}

@test "use case 10: scoped lookup picks the own bead out of a mixed list, bare array and envelope" {
  git remote add origin git@example.invalid:o/r.git
  local list
  list="[$(mr_bead_json pg2-foreign other/repo main),$(mr_bead_json pg2-otherbranch o/r feat),$(mr_bead_json pg2-own o/r main)]"
  for shape in bare envelope; do
    stub_bd "$(bd_shape "$shape" "$list")"
    run_with_bd_only
    [ "$status" -eq 0 ]
    echo "$output" | jq -e '.mr_bead == "pg2-own" and .strategy == "pull-request"' || {
      echo "$shape: $output" >&2
      return 1
    }
  done
}

@test "use case 10: metadata.repo may be the bare repo name (https URL with .git suffix)" {
  git remote add origin https://example.invalid/o/r.git
  stub_bd "$(bd_shape bare "[$(mr_bead_json pg2-short r main)]")"
  run_with_bd_only
  [ "$status" -eq 0 ]
  echo "$output" | jq -e '.mr_bead == "pg2-short"'
}

@test "use case 10: the bead is matched against the CURRENT branch from a linked worktree" {
  git -c user.email=t@t -c user.name=t commit -q --allow-empty -m base
  git remote add origin https://example.invalid/o/r.git
  add_worktree feat
  stub_bd "$(bd_shape bare "[$(mr_bead_json pg2-main o/r main),$(mr_bead_json pg2-feat o/r feat)]")"
  run_with_bd_only
  [ "$status" -eq 0 ]
  echo "$output" | jq -e '.mr_bead == "pg2-feat"'
}

@test "facts: unrecognized argument is a usage error" {
  run bash "$BIN" --bogus
  [ "$status" -ne 0 ]
}

@test "facts: --facts prints the documented KEY=value block" {
  run bash "$BIN" --facts
  [ "$status" -eq 0 ]
  for key in WT FB CC PRIMARY DIRTY AHEAD BEHIND PRECOMMIT CC_CORE_WORKTREE; do
    echo "$output" | grep -qE "^${key}=" || {
      echo "missing key: $key" >&2
      return 1
    }
  done
}

@test "facts: WT/CC both resolve to the real (symlink-free) repo path from the main worktree" {
  local real_test_dir
  real_test_dir="$(cd "$TEST_DIR" && pwd -P)"
  run bash "$BIN" --facts
  [ "$status" -eq 0 ]
  echo "$output" | grep -qF "WT=$real_test_dir"
  echo "$output" | grep -qF "CC=$real_test_dir"
}

@test "facts: WT is the linked worktree and CC is the main worktree, from inside a linked worktree" {
  git -c user.email=t@t -c user.name=t commit -q --allow-empty -m base
  local real_test_dir
  real_test_dir="$(cd "$TEST_DIR" && pwd -P)"
  add_worktree feat
  local real_wt_dir
  real_wt_dir="$(pwd -P)"
  run bash "$BIN" --facts
  [ "$status" -eq 0 ]
  echo "$output" | grep -qF "WT=$real_wt_dir"
  echo "$output" | grep -qF "CC=$real_test_dir"
}

@test "facts: FB reports the current branch, distinct from the canonical clone's branch" {
  git -c user.email=t@t -c user.name=t commit -q --allow-empty -m base
  add_worktree feat
  run bash "$BIN" --facts
  [ "$status" -eq 0 ]
  echo "$output" | grep -q "^FB=feat$"
}

@test "facts: FB reports (detached) on a detached HEAD" {
  git -c user.email=t@t -c user.name=t commit -q --allow-empty -m base
  git checkout -q --detach HEAD
  run bash "$BIN" --facts
  [ "$status" -eq 0 ]
  echo "$output" | grep -q "^FB=(detached)$"
}

@test "facts: DIRTY reflects the CURRENT worktree, not the canonical clone" {
  git -c user.email=t@t -c user.name=t commit -q --allow-empty -m base
  add_worktree feat
  run bash "$BIN" --facts
  [ "$status" -eq 0 ]
  echo "$output" | grep -q "^DIRTY=no$"
  echo x >f
  run bash "$BIN" --facts
  [ "$status" -eq 0 ]
  echo "$output" | grep -q "^DIRTY=yes$"
}

@test "facts: AHEAD/BEHIND count commits relative to the primary branch" {
  git -c user.email=t@t -c user.name=t commit -q --allow-empty -m base
  add_worktree feat
  run bash "$BIN" --facts
  [ "$status" -eq 0 ]
  echo "$output" | grep -q "^AHEAD=0$"
  echo "$output" | grep -q "^BEHIND=0$"

  git -c user.email=t@t -c user.name=t commit -q --allow-empty -m "feat commit"
  git -C "$TEST_DIR" -c user.email=t@t -c user.name=t commit -q --allow-empty -m "main commit"
  run bash "$BIN" --facts
  [ "$status" -eq 0 ]
  echo "$output" | grep -q "^AHEAD=1$"
  echo "$output" | grep -q "^BEHIND=1$"
}

@test "facts: AHEAD/BEHIND degrade to 0/0 when the primary branch cannot be resolved" {
  git config pgii-integrate-branch.primaryBranch does-not-exist
  run bash "$BIN" --facts
  [ "$status" -eq 0 ]
  echo "$output" | grep -q "^PRIMARY=does-not-exist$"
  echo "$output" | grep -q "^AHEAD=0$"
  echo "$output" | grep -q "^BEHIND=0$"
}

# stub_pg_hooks [exit-code] [stderr-text]: put a fake `pg-hooks` on PATH. Every
# call records its cwd and argv to $STUB_BIN/pg-hooks-calls (outside the
# fixture repo, so recording never dirties the tree under test); the ABSENCE
# of that file proves pg-hooks was NOT called. `pg-hooks status` prints
# state=$STUB_PGH_STATE (when set), then hooks=$STUB_PGH_HOOKS as the LAST line
# (when set; unset is an older pg-hooks with no hooks=), and exits $STUB_PGH_STATUS_RC (default 0);
# any other subcommand writes [stderr-text] to stderr and exits [exit-code].
stub_pg_hooks() {
  local rc="${1:-0}" msg="${2:-}"
  printf '%s' "$msg" >"$STUB_BIN/pg-hooks-stderr"
  cat >"$STUB_BIN/pg-hooks" <<STUB
#!$BASH
printf 'cwd=%s\n' "\$(pwd -P)" >>"$STUB_BIN/pg-hooks-calls"
printf 'args=%s\n' "\$*" >>"$STUB_BIN/pg-hooks-calls"
if [ "\$1" = status ]; then
  if [ -n "\${STUB_PGH_STATE:-}" ]; then
    bundle="\${STUB_PGH_BUNDLE:-}"
    if [ -n "\${STUB_PGH_BUNDLE_FILE:-}" ] && [ -f "\$STUB_PGH_BUNDLE_FILE" ]; then bundle="\$(cat "\$STUB_PGH_BUNDLE_FILE")"; fi
    printf 'state=%s\nbundle=%s\ngeneration=\nstages=\nreinstall=\n' "\$STUB_PGH_STATE" "\$bundle"
    if [ -n "\${STUB_PGH_HOOKS:-}" ]; then printf 'hooks=%s\n' "\$STUB_PGH_HOOKS"; fi
  fi
  exit "\${STUB_PGH_STATUS_RC:-0}"
fi
eval "\${STUB_PGH_RUN_HOOK:-:}"
if [ -s "$STUB_BIN/pg-hooks-stderr" ]; then
  cat "$STUB_BIN/pg-hooks-stderr" >&2
  echo >&2
fi
exit $rc
STUB
  chmod +x "$STUB_BIN/pg-hooks"
  PATH="$STUB_BIN:$PATH"
}

# run_pg_hooks_absent <args...>: run the tool with PATH reduced to the linked
# real tools only, so pg-hooks and bgrun are genuinely absent, then restore PATH
# (the suite's teardown needs the real rm).
run_pg_hooks_absent() {
  local saved_path="$PATH"
  link_real_tools
  ln -s "$(command -v basename)" "$STUB_BIN/basename"
  PATH="$STUB_BIN"
  run bash "$BIN" "$@"
  PATH="$saved_path"
}

# facts_precommit <pg-hooks porcelain state> <expected PRECOMMIT> [status rc]
facts_precommit() {
  STUB_PGH_STATE="$1"
  STUB_PGH_STATUS_RC="${3:-0}"
  export STUB_PGH_STATE STUB_PGH_STATUS_RC
  stub_pg_hooks
  run bash "$BIN" --facts
  [ "$status" -eq 0 ]
  echo "$output" | grep -qx "PRECOMMIT=$2"
  grep -qxF "args=status --porcelain" "$STUB_BIN/pg-hooks-calls"
}

@test "facts: PRECOMMIT is bundle when pg-hooks status reports present" {
  facts_precommit present bundle
}

@test "facts: PRECOMMIT is stale when pg-hooks status reports stale (non-zero exit ignored)" {
  facts_precommit stale stale 14
}

@test "facts: PRECOMMIT is stale when pg-hooks status reports relocated" {
  facts_precommit relocated stale 16
}

@test "facts: PRECOMMIT is missing when pg-hooks status reports the retired legacy state" {
  facts_precommit legacy missing
}

@test "facts: PRECOMMIT is missing when pg-hooks status reports missing" {
  facts_precommit missing missing 13
}

@test "facts: PRECOMMIT is broken when pg-hooks status reports broken" {
  facts_precommit broken broken 12
}

@test "facts: PRECOMMIT is missing when pg-hooks status reports unreachable" {
  facts_precommit unreachable missing 15
}

# facts_precommit_hooks <state> <hooks> <expected PRECOMMIT> [status rc]
facts_precommit_hooks() {
  STUB_PGH_HOOKS="$2"
  export STUB_PGH_HOOKS
  facts_precommit "$1" "$3" "${4:-0}"
}

@test "facts: PRECOMMIT follows hooks= when it comes after state=" {
  facts_precommit_hooks present runs bundle
  facts_precommit_hooks stale runs stale 14
  facts_precommit_hooks relocated runs stale 16
  facts_precommit_hooks missing skipped missing 13
  facts_precommit_hooks unreachable skipped missing 15
  facts_precommit_hooks broken skipped missing 12
  facts_precommit_hooks broken failing broken 12
}

@test "facts: hooks=n/a reports the distinct n/a value, not missing" {
  facts_precommit_hooks not-enrolled 'n/a' 'n/a'
}

@test "facts: hooks= outranks the state name for a state this tool does not know" {
  facts_precommit_hooks futurestate runs stale
  facts_precommit_hooks futurestate skipped missing
  facts_precommit_hooks futurestate 'n/a' 'n/a'
}

@test "facts: an old pg-hooks printing only state= falls back to the state mapping" {
  unset STUB_PGH_HOOKS
  facts_precommit present bundle
  facts_precommit relocated stale 16
  facts_precommit unreachable missing 15
  facts_precommit not-enrolled 'n/a'
}

@test "facts: an unrecognized hooks= value falls back to the state mapping" {
  facts_precommit_hooks present weird bundle
}

@test "facts: pg-hooks status runs from the worktree root of a linked worktree" {
  git -c user.email=t@t -c user.name=t commit -q --allow-empty -m base
  add_worktree feat
  local wt
  wt="$(pwd -P)"
  mkdir -p sub
  cd sub || return 1
  STUB_PGH_STATE=present
  export STUB_PGH_STATE
  stub_pg_hooks
  run bash "$BIN" --facts
  [ "$status" -eq 0 ]
  grep -qxF "cwd=$wt" "$STUB_BIN/pg-hooks-calls"
}

@test "facts: PRECOMMIT falls back to missing when pg-hooks is absent" {
  run_pg_hooks_absent --facts
  [ "$status" -eq 0 ]
  echo "$output" | grep -q "^PRECOMMIT=missing$"
}

@test "facts: PRECOMMIT is missing when pg-hooks prints no recognizable state, even with an on-disk config" {
  echo "repos: []" >.pre-commit-config.yaml
  STUB_PGH_STATE=""
  export STUB_PGH_STATE
  stub_pg_hooks
  run bash "$BIN" --facts
  [ "$status" -eq 0 ]
  echo "$output" | grep -q "^PRECOMMIT=missing$"
}

@test "facts: PRIMARY resolution matches the JSON mode's (config -> origin/HEAD -> main)" {
  git symbolic-ref refs/remotes/origin/HEAD refs/remotes/origin/develop
  run bash "$BIN" --facts
  [ "$status" -eq 0 ]
  echo "$output" | grep -q "^PRIMARY=develop$"
}

@test "facts: CC_CORE_WORKTREE is empty on a healthy canonical clone" {
  git -c user.email=t@t -c user.name=t commit -q --allow-empty -m base
  add_worktree feat
  run bash "$BIN" --facts
  [ "$status" -eq 0 ]
  echo "$output" | grep -qx "CC_CORE_WORKTREE="
}

# pg2-lcxpf / pg2-4c4nv: a stray core.worktree in the canonical .git/config
# makes git report ANOTHER path as the canonical toplevel (CC lies) and shows a
# phantom dirty tree. --facts must name the cause, read-only.
@test "facts: CC_CORE_WORKTREE reports a core.worktree set in the canonical config, from a linked worktree, without clearing it" {
  git -c user.email=t@t -c user.name=t commit -q --allow-empty -m base
  local real_test_dir decoy
  real_test_dir="$(cd "$TEST_DIR" && pwd -P)"
  decoy="$(mktemp -d)"
  decoy="$(cd "$decoy" && pwd -P)"
  add_worktree feat
  git -C "$TEST_DIR" config core.worktree "$decoy"
  run bash "$BIN" --facts
  [ "$status" -eq 0 ]
  echo "$output" | grep -qxF "CC_CORE_WORKTREE=$decoy"
  # Read-only (R-3): the key is still set in the canonical config afterwards.
  [ "$(git config --file "$real_test_dir/.git/config" --get core.worktree)" = "$decoy" ]
  rm -rf "$decoy"
}

# PG_HOOKS_NOTICE: the exact line spec 5.3 prescribes when pg-hooks is absent.
PG_HOOKS_NOTICE='pg-hooks not installed on this machine; ask the operator to run pn workspace apply'

# assert_no_hook_config_created <worktree>: FF-1b MUST NOT link, copy, or
# regenerate a hook config -- nothing at all may exist at the old config
# path, and the worktree MUST be exactly as clean as before.
assert_no_hook_config_created() {
  [ ! -e "$1/.pre-commit-config.yaml" ]
  [ ! -L "$1/.pre-commit-config.yaml" ]
  [ -z "$(git -C "$1" status --porcelain)" ]
}

@test "prek-branch-diff: runs pg-hooks run pre-land <FB> from the WT root" {
  git -c user.email=t@t -c user.name=t commit -q --allow-empty -m base
  add_worktree feat
  local wt
  wt="$(pwd -P)"
  mkdir -p sub
  cd sub || return 1
  stub_pg_hooks 0
  run bash "$BIN" --prek-branch-diff
  [ "$status" -eq 0 ]
  [ -f "$STUB_BIN/pg-hooks-calls" ]
  grep -qxF "cwd=$wt" "$STUB_BIN/pg-hooks-calls"
  grep -qxF "args=run pre-land feat" "$STUB_BIN/pg-hooks-calls"
  [ "$(grep -c '^args=run ' "$STUB_BIN/pg-hooks-calls")" -eq 1 ]
}

@test "prek-branch-diff: exit 10 (a hook failed) is passed through as 10" {
  git -c user.email=t@t -c user.name=t commit -q --allow-empty -m base
  add_worktree feat
  stub_pg_hooks 10 "pg-hooks: pre-land hooks failed in repo"
  run bash "$BIN" --prek-branch-diff
  [ "$status" -eq 10 ]
  [[ "$output" == *"pg-hooks: pre-land hooks failed in repo"* ]]
}

@test "prek-branch-diff: exit 13 (no bundle) relays pg-hooks's notice verbatim and exits 0" {
  git -c user.email=t@t -c user.name=t commit -q --allow-empty -m base
  add_worktree feat
  local wt notice
  wt="$(pwd -P)"
  notice="pg-hooks: no hook bundle for repo (shared bundle lives in /cc); pre-land hooks not run. Fix: (cd /cc && nix run .#install-pre-commit-hooks)"
  stub_pg_hooks 13 "$notice"
  run bash "$BIN" --prek-branch-diff
  [ "$status" -eq 0 ]
  [ "${#lines[@]}" -eq 1 ]
  [ "$output" = "$notice" ]
  assert_no_hook_config_created "$wt"
}

@test "prek-branch-diff: exit 127 from pg-hooks records the not-installed line and exits 0" {
  git -c user.email=t@t -c user.name=t commit -q --allow-empty -m base
  add_worktree feat
  stub_pg_hooks 127
  run bash "$BIN" --prek-branch-diff
  [ "$status" -eq 0 ]
  [ "${#lines[@]}" -eq 1 ]
  [ "$output" = "$PG_HOOKS_NOTICE" ]
}

@test "prek-branch-diff: pg-hooks absent from PATH records the not-installed line, exits 0, creates nothing" {
  git -c user.email=t@t -c user.name=t commit -q --allow-empty -m base
  add_worktree feat
  local wt
  wt="$(pwd -P)"
  run_pg_hooks_absent --prek-branch-diff
  [ "$status" -eq 0 ]
  [ "${#lines[@]}" -eq 1 ]
  [ "$output" = "$PG_HOOKS_NOTICE" ]
  assert_no_hook_config_created "$wt"
}

@test "prek-branch-diff: other failures (12 broken bundle, 2 usage) pass through unchanged" {
  git -c user.email=t@t -c user.name=t commit -q --allow-empty -m base
  add_worktree feat
  stub_pg_hooks 12 "pg-hooks: hook bundle for repo is broken (bin/prek is not executable). Rebuild: x"
  run bash "$BIN" --prek-branch-diff
  [ "$status" -eq 12 ]
  [[ "$output" == *"is broken"* ]]
  stub_pg_hooks 2 "pg-hooks: run pre-land: cannot resolve the primary branch: main"
  run bash "$BIN" --prek-branch-diff
  [ "$status" -eq 2 ]
}

@test "prek-branch-diff: never calls prek directly" {
  git -c user.email=t@t -c user.name=t commit -q --allow-empty -m base
  add_worktree feat
  cat >"$STUB_BIN/prek" <<STUB
#!$BASH
echo called >>"$STUB_BIN/prek-calls"
STUB
  chmod +x "$STUB_BIN/prek"
  stub_pg_hooks 0
  run bash "$BIN" --prek-branch-diff
  [ "$status" -eq 0 ]
  [ ! -e "$STUB_BIN/prek-calls" ]
  grep -qxF "args=run pre-land feat" "$STUB_BIN/pg-hooks-calls"
}

@test "prek-branch-diff: detached HEAD is a usage-style failure and pg-hooks is not called" {
  git -c user.email=t@t -c user.name=t commit -q --allow-empty -m base
  git checkout -q --detach
  stub_pg_hooks 0
  run bash "$BIN" --prek-branch-diff
  [ "$status" -eq 1 ]
  [[ "$output" == *"detached HEAD"* ]]
  [ ! -e "$STUB_BIN/pg-hooks-calls" ]
}

# --- --bundle-refresh (FF-4) -------------------------------------------------

# stub_bgrun [exit-code] [stdout]: fake `bgrun` recording argv (one arg per
# line, after a "call" marker) to $STUB_BIN/bgrun-calls.
stub_bgrun() {
  local rc="${1:-0}" out="${2:-pg-hooks-refresh 4242 /tmp/bg.log}"
  cat >"$STUB_BIN/bgrun" <<STUB
#!$BASH
echo call >>"$STUB_BIN/bgrun-calls"
for a in "\$@"; do printf 'arg=%s\n' "\$a" >>"$STUB_BIN/bgrun-calls"; done
printf '%s\n' '$out'
exit $rc
STUB
  chmod +x "$STUB_BIN/bgrun"
  PATH="$STUB_BIN:$PATH"
}

# make_bundle_state [stampPath]: give the canonical clone ($TEST_DIR) the
# pg-hooks layout `pg-hooks-install` writes: a regular-file `current`, a
# one-line `reinstall` command (a marker-touching one, so a test can prove the
# tool never runs it itself), and a bundle dir whose meta.json lists stampPaths.
make_bundle_state() {
  local common
  common="$(git rev-parse --path-format=absolute --git-common-dir)"
  mkdir -p "$common/pg-hooks/gen-1/bundle"
  printf 'gen-1\n' >"$common/pg-hooks/current"
  printf 'touch %s/reinstall-ran\n' "$STUB_BIN" >"$common/pg-hooks/reinstall"
  jq -n --arg p "${1:-}" --arg h "${2:-}" '{repo: "r", stampPaths: (if $p == "" then [] else [$p] end), stampInputs: (if $h == "" then [] else ["flake.lock", $h] end), stages: ["pre-commit"]}' \
    >"$common/pg-hooks/gen-1/bundle/meta.json"
}

# land_commit <path>: commit a change to <path> and print the pre-change sha
# (what the handler captures before FF-2b).
land_commit() {
  local old
  old="$(git rev-parse HEAD)"
  mkdir -p "$(dirname "$1")"
  echo "$RANDOM" >>"$1"
  git add "$1"
  git -c user.email=t@t -c user.name=t commit -q -m "touch $1"
  printf '%s' "$old"
}

@test "bundle-refresh: a landed flake.lock change starts the reinstall command via bgrun" {
  git -c user.email=t@t -c user.name=t commit -q --allow-empty -m base
  make_bundle_state
  stub_bgrun
  local old
  old="$(land_commit flake.lock)"
  run bash "$BIN" --bundle-refresh "$old"
  [ "$status" -eq 0 ]
  [ "${#lines[@]}" -eq 1 ]
  [[ "$output" == "FF-4: bundle refresh started in the background"* ]]
  [[ "$output" == *"bgcheck pg-hooks-refresh-"* ]]
  [ "$(grep -c '^call$' "$STUB_BIN/bgrun-calls")" -eq 1 ]
  sed -n '2p' "$STUB_BIN/bgrun-calls" | grep -q '^arg=pg-hooks-refresh-'
  grep -qxF 'arg=--' "$STUB_BIN/bgrun-calls"
  grep -qxF 'arg=bash' "$STUB_BIN/bgrun-calls"
  grep -qxF 'arg=-c' "$STUB_BIN/bgrun-calls"
  grep -qxF "arg=touch $STUB_BIN/reinstall-ran" "$STUB_BIN/bgrun-calls"
  # The tool never runs the reinstall command itself.
  [ ! -e "$STUB_BIN/reinstall-ran" ]
}

@test "bundle-refresh: a flake.nix change starts the refresh" {
  git -c user.email=t@t -c user.name=t commit -q --allow-empty -m base
  make_bundle_state
  stub_bgrun
  local old
  old="$(land_commit flake.nix)"
  run bash "$BIN" --bundle-refresh "$old"
  [ "$status" -eq 0 ]
  [[ "$output" == "FF-4: bundle refresh started"* ]]
}

@test "bundle-refresh: a non-root nix/flake.nix change starts the refresh" {
  git -c user.email=t@t -c user.name=t commit -q --allow-empty -m base
  make_bundle_state
  stub_bgrun
  local old
  old="$(land_commit nix/flake.nix)"
  run bash "$BIN" --bundle-refresh "$old"
  [ "$status" -eq 0 ]
  [[ "$output" == "FF-4: bundle refresh started"* ]]
}

@test "bundle-refresh: a non-root nix/flake.lock change starts the refresh" {
  git -c user.email=t@t -c user.name=t commit -q --allow-empty -m base
  make_bundle_state
  stub_bgrun
  local old
  old="$(land_commit nix/flake.lock)"
  run bash "$BIN" --bundle-refresh "$old"
  [ "$status" -eq 0 ]
  [[ "$output" == "FF-4: bundle refresh started"* ]]
}

@test "bundle-refresh: a change under a meta.json stampPaths entry starts the refresh" {
  git -c user.email=t@t -c user.name=t commit -q --allow-empty -m base
  make_bundle_state modules/hooks
  stub_bgrun
  local old
  old="$(land_commit modules/hooks/check.sh)"
  run bash "$BIN" --bundle-refresh "$old"
  [ "$status" -eq 0 ]
  [[ "$output" == "FF-4: bundle refresh started"* ]]
}

@test "bundle-refresh: with meta.json stampInputs, a change to the hooks file starts the refresh" {
  git -c user.email=t@t -c user.name=t commit -q --allow-empty -m base
  make_bundle_state "" hooks.nix
  stub_bgrun
  local old
  old="$(land_commit hooks.nix)"
  run bash "$BIN" --bundle-refresh "$old"
  [ "$status" -eq 0 ]
  [[ "$output" == "FF-4: bundle refresh started"* ]]
}

@test "bundle-refresh: with meta.json stampInputs, a flake.nix change does not start the refresh" {
  git -c user.email=t@t -c user.name=t commit -q --allow-empty -m base
  make_bundle_state "" hooks.nix
  stub_bgrun
  local old
  old="$(land_commit flake.nix)"
  run bash "$BIN" --bundle-refresh "$old"
  [ "$status" -eq 0 ]
  [[ "$output" == "FF-4: bundle refresh not needed"* ]]
  [ ! -e "$STUB_BIN/bgrun-calls" ]
}

@test "bundle-refresh: with meta.json stampInputs, a flake.lock change starts the refresh" {
  git -c user.email=t@t -c user.name=t commit -q --allow-empty -m base
  make_bundle_state "" hooks.nix
  stub_bgrun
  local old
  old="$(land_commit flake.lock)"
  run bash "$BIN" --bundle-refresh "$old"
  [ "$status" -eq 0 ]
  [[ "$output" == "FF-4: bundle refresh started"* ]]
}

@test "bundle-refresh: a landed diff touching no stamp input does not start anything" {
  git -c user.email=t@t -c user.name=t commit -q --allow-empty -m base
  make_bundle_state modules/hooks
  stub_bgrun
  local old
  old="$(land_commit docs/readme.md)"
  run bash "$BIN" --bundle-refresh "$old"
  [ "$status" -eq 0 ]
  [ "${#lines[@]}" -eq 1 ]
  [[ "$output" == "FF-4: bundle refresh not needed"* ]]
  [ ! -e "$STUB_BIN/bgrun-calls" ]
}

@test "bundle-refresh: a clone with no reinstall file (no bundle) is skipped" {
  git -c user.email=t@t -c user.name=t commit -q --allow-empty -m base
  stub_bgrun
  local old
  old="$(land_commit flake.lock)"
  run bash "$BIN" --bundle-refresh "$old"
  [ "$status" -eq 0 ]
  [ "${#lines[@]}" -eq 1 ]
  [[ "$output" == "FF-4: bundle refresh skipped (no "* ]]
  [ ! -e "$STUB_BIN/bgrun-calls" ]
}

@test "bundle-refresh: a bgrun failure is reported with the manual command and still exits 0" {
  git -c user.email=t@t -c user.name=t commit -q --allow-empty -m base
  make_bundle_state
  stub_bgrun 2 "bgrun: a job named x is still running"
  local old
  old="$(land_commit flake.lock)"
  run bash "$BIN" --bundle-refresh "$old"
  [ "$status" -eq 0 ]
  [[ "$output" == "FF-4: bundle refresh NOT started (bgrun "* ]]
  [[ "$output" == *"still running"* ]]
  [[ "$output" == *"touch $STUB_BIN/reinstall-ran"* ]]
}

@test "bundle-refresh: bgrun absent from PATH is reported with the manual command and exits 0" {
  git -c user.email=t@t -c user.name=t commit -q --allow-empty -m base
  make_bundle_state
  local old
  old="$(land_commit flake.lock)"
  run_pg_hooks_absent --bundle-refresh "$old"
  [ "$status" -eq 0 ]
  [[ "$output" == "FF-4: bundle refresh NOT started (bgrun is not on PATH)"* ]]
  [[ "$output" == *"touch $STUB_BIN/reinstall-ran"* ]]
}

# --- --bundle-refresh nix resolution (pg2-hrw24) ----------------------------
# A pg-router pool worker's PATH lacks /run/current-system/sw/bin, so the
# recorded `nix run ...` reinstall command died with exit 127 in the bgrun log
# while the land reported "started". The tool now resolves nix itself.

# make_nix_bundle_state: like make_bundle_state, but the recorded reinstall
# command invokes `nix` (a marker-touching `nix`, never actually run by the
# tool).
make_nix_bundle_state() {
  local common
  make_bundle_state
  common="$(git rev-parse --path-format=absolute --git-common-dir)"
  printf '(cd %s && nix run .#install-pre-commit-hooks)\n' "$TEST_DIR" \
    >"$common/pg-hooks/reinstall"
}

# run_scrubbed_nix <fallback dirs> <args...>: run the tool with PATH reduced to
# STUB_BIN (real tools linked + the bgrun stub) so nix is genuinely absent from
# PATH, with INTEGRATE_BRANCH_NIX_FALLBACK_DIRS pointing at <fallback dirs>.
run_scrubbed_nix() {
  local fallback="$1" saved_path="$PATH"
  shift
  link_real_tools
  ln -s "$(command -v basename)" "$STUB_BIN/basename"
  PATH="$STUB_BIN"
  INTEGRATE_BRANCH_NIX_FALLBACK_DIRS="$fallback" run bash "$BIN" "$@"
  PATH="$saved_path"
}

@test "bundle-refresh: nix on PATH leaves the recorded command untouched" {
  git -c user.email=t@t -c user.name=t commit -q --allow-empty -m base
  make_nix_bundle_state
  printf '#!/bin/sh\nexit 0\n' >"$STUB_BIN/nix"
  chmod +x "$STUB_BIN/nix"
  stub_bgrun
  local old
  old="$(land_commit flake.nix)"
  run bash "$BIN" --bundle-refresh "$old"
  [ "$status" -eq 0 ]
  [[ "$output" == "FF-4: bundle refresh started"* ]]
  grep -qxF "arg=(cd $TEST_DIR && nix run .#install-pre-commit-hooks)" "$STUB_BIN/bgrun-calls"
}

@test "bundle-refresh: nix missing from PATH but at a fallback dir is put on the job's PATH" {
  git -c user.email=t@t -c user.name=t commit -q --allow-empty -m base
  make_nix_bundle_state
  local fb
  fb="$(mktemp -d)"
  printf '#!/bin/sh\nexit 0\n' >"$fb/nix"
  chmod +x "$fb/nix"
  stub_bgrun
  local old
  old="$(land_commit flake.nix)"
  run_scrubbed_nix "/nonexistent-dir:$fb" --bundle-refresh "$old"
  rm -rf "$fb"
  [ "$status" -eq 0 ]
  [[ "$output" == "FF-4: bundle refresh started"* ]]
  [ "$(grep -c '^call$' "$STUB_BIN/bgrun-calls")" -eq 1 ]
  # The job command prepends the fallback dir to PATH, then runs the recorded command.
  grep -qF "arg=export PATH=" "$STUB_BIN/bgrun-calls"
  grep -F "arg=export PATH=" "$STUB_BIN/bgrun-calls" | grep -qF "$fb"
  grep -F "arg=export PATH=" "$STUB_BIN/bgrun-calls" | grep -qF "nix run .#install-pre-commit-hooks"
}

@test "bundle-refresh: nix found nowhere is a loud immediate message naming nix, exit 0, nothing started" {
  git -c user.email=t@t -c user.name=t commit -q --allow-empty -m base
  make_nix_bundle_state
  stub_bgrun
  local old
  old="$(land_commit flake.nix)"
  run_scrubbed_nix "/nonexistent-dir" --bundle-refresh "$old"
  [ "$status" -eq 0 ]
  [ "${#lines[@]}" -eq 1 ]
  [[ "$output" == "FF-4: bundle refresh NOT started (nix is not on PATH"* ]]
  [[ "$output" == *"/nonexistent-dir"* ]]
  [[ "$output" == *"nix run .#install-pre-commit-hooks"* ]]
  [ ! -e "$STUB_BIN/bgrun-calls" ]
}

@test "bundle-refresh: a reinstall command that does not use nix is not gated on nix" {
  git -c user.email=t@t -c user.name=t commit -q --allow-empty -m base
  make_bundle_state
  stub_bgrun
  local old
  old="$(land_commit flake.lock)"
  run_scrubbed_nix "/nonexistent-dir" --bundle-refresh "$old"
  [ "$status" -eq 0 ]
  [[ "$output" == "FF-4: bundle refresh started"* ]]
  grep -qxF "arg=touch $STUB_BIN/reinstall-ran" "$STUB_BIN/bgrun-calls"
}

@test "bundle-refresh: a repo name containing -nix- does not trigger the nix gate" {
  git -c user.email=t@t -c user.name=t commit -q --allow-empty -m base
  make_bundle_state
  local common
  common="$(git rev-parse --path-format=absolute --git-common-dir)"
  printf '(cd /w/phillipgreenii-nix-agent-support && ./reinstall.sh)\n' >"$common/pg-hooks/reinstall"
  stub_bgrun
  local old
  old="$(land_commit flake.lock)"
  run_scrubbed_nix "/nonexistent-dir" --bundle-refresh "$old"
  [ "$status" -eq 0 ]
  [[ "$output" == "FF-4: bundle refresh started"* ]]
}

@test "bundle-refresh: a /nix/ path component or an absolute nix path does not trigger the nix gate" {
  git -c user.email=t@t -c user.name=t commit -q --allow-empty -m base
  make_bundle_state
  local common
  common="$(git rev-parse --path-format=absolute --git-common-dir)"
  printf '(cd /nix/var/nix/builds/x && /nix/store/abc-nix-2/bin/nix run .#install-pre-commit-hooks)\n' \
    >"$common/pg-hooks/reinstall"
  stub_bgrun
  local old
  old="$(land_commit flake.lock)"
  run_scrubbed_nix "/nonexistent-dir" --bundle-refresh "$old"
  [ "$status" -eq 0 ]
  [[ "$output" == "FF-4: bundle refresh started"* ]]
}

@test "bundle-refresh: an unresolvable old sha is skipped, never a failure" {
  git -c user.email=t@t -c user.name=t commit -q --allow-empty -m base
  make_bundle_state
  stub_bgrun
  run bash "$BIN" --bundle-refresh deadbeefdeadbeefdeadbeefdeadbeefdeadbeef
  [ "$status" -eq 0 ]
  [[ "$output" == "FF-4: bundle refresh skipped (cannot diff "* ]]
  [ ! -e "$STUB_BIN/bgrun-calls" ]
}

@test "bundle-refresh: a symlink current pointer is ignored (stampPaths not read)" {
  git -c user.email=t@t -c user.name=t commit -q --allow-empty -m base
  make_bundle_state modules/hooks
  local common
  common="$(git rev-parse --path-format=absolute --git-common-dir)"
  rm "$common/pg-hooks/current"
  ln -s gen-1 "$common/pg-hooks/current"
  stub_bgrun
  local old
  old="$(land_commit modules/hooks/check.sh)"
  run bash "$BIN" --bundle-refresh "$old"
  [ "$status" -eq 0 ]
  [[ "$output" == "FF-4: bundle refresh not needed"* ]]
}

@test "bundle-refresh: requires an old sha" {
  run bash "$BIN" --bundle-refresh
  [ "$status" -ne 0 ]
}

@test "bundle-refresh: combined with --facts is a usage error" {
  run bash "$BIN" --facts --bundle-refresh abc
  [ "$status" -ne 0 ]
}

@test "prek-branch-diff: combined with --facts is a usage error" {
  run bash "$BIN" --facts --prek-branch-diff
  [ "$status" -ne 0 ]
}

@test "help: --help exits 0 and documents --prek-branch-diff" {
  run bash "$BIN" --help
  [ "$status" -eq 0 ]
  [[ "$output" == *"--prek-branch-diff"* ]]
}

@test "fail-safe: --facts exits nonzero when run outside a git repository" {
  local nogit_dir
  nogit_dir="$(mktemp -d)"
  cd "$nogit_dir" || return 1
  run bash "$BIN" --facts
  cd "$TEST_DIR" || true
  rm -rf "$nogit_dir"
  [ "$status" -ne 0 ]
}

@test "fail-safe: exits nonzero when run outside a git repository" {
  local nogit_dir
  nogit_dir="$(mktemp -d)"
  cd "$nogit_dir" || return 1
  run bash "$BIN"
  cd "$TEST_DIR" || true
  rm -rf "$nogit_dir"
  [ "$status" -ne 0 ]
}

@test "regression: a GIT_DIR/GIT_INDEX_FILE leaked into the parent shell before setup is scrubbed, not honored" {
  # Simulates the pg2-67h4y hook-environment leak: GIT_DIR/GIT_INDEX_FILE
  # pointed at a bogus path BEFORE the harness's own setup runs. If the
  # scrub (gfh_reset_env, called by gfh_setup) did not take effect, the
  # add_worktree helper's `git worktree add` -- the exact operation pg2-67h4y
  # documents targeting a real canonical clone -- would operate against the
  # bogus path instead of this test's own fixture repo.
  local bogus_parent bogus harness_path
  bogus_parent="$(mktemp -d)"
  bogus="$bogus_parent/leaked-gitdir"
  harness_path="${GFH_LIB:-}"

  run env GIT_DIR="$bogus" GIT_INDEX_FILE="$bogus/index" HARNESS_PATH="$harness_path" bash -c '
    source "$HARNESS_PATH"
    gfh_setup "integrate-branch-support-regression"
    command git -C "$GFH_REPO" rev-parse --git-dir
  '
  [ "$status" -eq 0 ]
  [[ "$output" != *"leaked-gitdir"* ]]

  # The bogus path must never have been created -- proves the scrub took
  # effect rather than the leaked vars silently being honored.
  [ ! -e "$bogus" ]

  rm -rf "$bogus_parent"
}

# --- FF-1b pass reuse (bead pg2-wclb73) --------------------------------------
# Real git throughout (real branch, real rebase, real patch-id, real merge-base);
# only pg-hooks is stubbed, because what is under test is the DECISION whether to
# call it again. A "run" is one `pg-hooks run pre-land` call in the stub log.
#
# Opt-in tier (INTEGRATE_BRANCH_SUPPORT_REUSE_TESTS=1): each of these tests builds
# a multi-commit fixture with a linked worktree, rebases it and runs the tool
# twice, so one test costs seconds, not milliseconds, and the ~57 of them kept the
# package's suite from finishing inside the run-unit-tests hook cap. They are NOT
# unit tests (global rule V-4): every test that uses rl_fixture or
# rl_real_fixture skips unless the switch is set. Their gate is
# `nix build --no-link .#integration-checks.test-integrate-branch-support-pre-land-reuse`
# (ADR 0024 in nix-repo-base: outside `checks`, in no hook or land gate). Run it
# when the FF-1b reuse decision (`--prek-branch-diff` reuse) changes.

# rl_require_tier: skip the calling test unless the opt-in tier is switched on.
rl_require_tier() {
  [[ ${INTEGRATE_BRANCH_SUPPORT_REUSE_TESTS:-} == 1 ]] ||
    skip "needs INTEGRATE_BRANCH_SUPPORT_REUSE_TESTS=1 (integration-checks.test-integrate-branch-support-pre-land-reuse)"
}

rl_git() { git -c user.email=t@t -c user.name=t "$@"; }

# rl_commit <repo> <message> <path>...: write each path (content = message) and commit.
rl_commit() {
  local repo="$1" msg="$2" p
  shift 2
  for p in "$@"; do
    mkdir -p "$repo/$(dirname "$p")"
    printf '%s\n' "$msg" >>"$repo/$p"
  done
  rl_git -C "$repo" add -A
  rl_git -C "$repo" commit -q -m "$msg"
}

# rl_fixture: main holds modules a (replaces ../c), b, c, d, a root flake.nix and
# docs; worktree `feat` is checked out and one commit on feat edits module a.
# Leaves the cwd in the worktree with pg-hooks stubbed as a present bundle.
rl_fixture() {
  rl_require_tier
  rl_commit "$TEST_DIR" base flake.nix docs/x.md packages/a/go.mod packages/a/a.go \
    packages/b/go.mod packages/b/b.go packages/c/go.mod packages/c/c.go packages/d/go.mod packages/d/d.go
  printf 'module a\n\nrequire c v0.0.0\n\nreplace c => ../c\n' >"$TEST_DIR/packages/a/go.mod"
  printf 'module b\n\nreplace (\n\tc v1.0.0 => ../c\n)\n' >"$TEST_DIR/packages/b/go.mod"
  rl_git -C "$TEST_DIR" commit -q -a -m replaces
  add_worktree feat
  RL_WT="$(pwd -P)"
  rl_commit "$RL_WT" "edit a" packages/a/a.go
  stub_pg_hooks 0
  export STUB_PGH_STATE=present STUB_PGH_BUNDLE=/bundles/gen-1/bundle
  git -C "$TEST_DIR" config pgii-integrate-branch.preLandReuse true
}

rl_runs() { grep -c '^args=run pre-land' "$STUB_BIN/pg-hooks-calls" || true; }

# rl_land_race <path>...: main gains a commit touching the paths, feat is rebased.
rl_advance_and_rebase() {
  rl_commit "$TEST_DIR" "main moves" "$@"
  rl_git -C "$RL_WT" rebase -q main
}

@test "pre-land reuse: the first pass runs the hooks and records a marker" {
  rl_fixture
  run bash "$BIN" --prek-branch-diff
  [ "$status" -eq 0 ]
  [ "$(rl_runs)" -eq 1 ]
  [ -f "$(git rev-parse --path-format=absolute --git-common-dir)/integrate-branch/pre-land-pass/feat" ]
}

@test "pre-land reuse: an opted-out run (hooks=n/a, exit 0) records no marker" {
  rl_fixture
  export STUB_PGH_STATE=not-enrolled STUB_PGH_HOOKS='n/a' STUB_PGH_BUNDLE=
  run bash "$BIN" --prek-branch-diff
  [ "$status" -eq 0 ]
  [ "$(rl_runs)" -eq 1 ]
  [ ! -e "$(git rev-parse --path-format=absolute --git-common-dir)/integrate-branch/pre-land-pass/feat" ]
  # and a second run does not reuse anything: the hooks command runs again
  run bash "$BIN" --prek-branch-diff
  [ "$(rl_runs)" -eq 2 ]
}

@test "pre-land reuse: a present bundle with hooks=runs after state= still records a marker" {
  rl_fixture
  export STUB_PGH_HOOKS=runs
  run bash "$BIN" --prek-branch-diff
  [ "$status" -eq 0 ]
  [ -f "$(git rev-parse --path-format=absolute --git-common-dir)/integrate-branch/pre-land-pass/feat" ]
}

@test "pre-land reuse: unchanged patch and main gaining only an unrelated module reuses the pass" {
  rl_fixture
  run bash "$BIN" --prek-branch-diff
  rl_advance_and_rebase packages/d/d.go
  run bash "$BIN" --prek-branch-diff
  [ "$status" -eq 0 ]
  [[ "$output" == *"FF-1b: reused the pre-land pass"* ]]
  [ "$(rl_runs)" -eq 1 ]
}

@test "pre-land reuse: main gaining nothing (same base) reuses the pass" {
  rl_fixture
  run bash "$BIN" --prek-branch-diff
  run bash "$BIN" --prek-branch-diff
  [[ "$output" == *"main gained no files"* ]]
  [ "$(rl_runs)" -eq 1 ]
}

@test "pre-land reuse: main changing a file of the diff's own module re-runs" {
  rl_fixture
  run bash "$BIN" --prek-branch-diff
  rl_advance_and_rebase packages/a/other.go
  run bash "$BIN" --prek-branch-diff
  [[ "$output" == *"inside packages/a"* ]]
  [ "$(rl_runs)" -eq 2 ]
}

@test "pre-land reuse: main changing a module the diff replaces (a => ../c) re-runs" {
  rl_fixture
  run bash "$BIN" --prek-branch-diff
  rl_advance_and_rebase packages/c/c.go
  run bash "$BIN" --prek-branch-diff
  [[ "$output" == *"inside packages/c"* ]]
  [ "$(rl_runs)" -eq 2 ]
}

@test "pre-land reuse: main changing a consumer of a library the diff touches re-runs (edges count both ways)" {
  rl_fixture
  # The branch edits module c instead; a replaces c, so a is a neighbour of the diff.
  rl_git -C "$RL_WT" reset -q --hard main
  rl_commit "$RL_WT" "edit c" packages/c/c.go
  run bash "$BIN" --prek-branch-diff
  rl_advance_and_rebase packages/a/a.go
  run bash "$BIN" --prek-branch-diff
  [[ "$output" == *"inside packages/a"* ]]
  [ "$(rl_runs)" -eq 2 ]
}

@test "pre-land reuse: main changing a sibling consumer of a shared library the diff reaches re-runs (component is transitive)" {
  rl_fixture
  # Branch edits a (a -> c); b also replaces c, so b is in a's component via c.
  run bash "$BIN" --prek-branch-diff
  rl_advance_and_rebase packages/b/b.go
  run bash "$BIN" --prek-branch-diff
  [[ "$output" == *"inside packages/b"* ]]
  [ "$(rl_runs)" -eq 2 ]
}

@test "pre-land reuse: main changing a shared root file (flake.nix) re-runs" {
  rl_fixture
  run bash "$BIN" --prek-branch-diff
  rl_advance_and_rebase flake.nix
  run bash "$BIN" --prek-branch-diff
  [[ "$output" == *"shared path"* ]]
  [ "$(rl_runs)" -eq 2 ]
}

@test "pre-land reuse: main changing docs (outside every project) re-runs" {
  rl_fixture
  run bash "$BIN" --prek-branch-diff
  rl_advance_and_rebase docs/y.md
  run bash "$BIN" --prek-branch-diff
  [ "$(rl_runs)" -eq 2 ]
}

@test "pre-land reuse: a branch diff outside every Go module re-runs even when main is unrelated" {
  rl_fixture
  rl_commit "$RL_WT" "edit docs" docs/x.md
  run bash "$BIN" --prek-branch-diff
  rl_advance_and_rebase packages/d/d.go
  run bash "$BIN" --prek-branch-diff
  [[ "$output" == *"not inside a Go module"* ]]
  [ "$(rl_runs)" -eq 2 ]
}

@test "pre-land reuse: a changed branch diff re-runs" {
  rl_fixture
  run bash "$BIN" --prek-branch-diff
  rl_commit "$RL_WT" "more a" packages/a/a.go
  rl_advance_and_rebase packages/d/d.go
  run bash "$BIN" --prek-branch-diff
  [[ "$output" == *"differ from the recorded pass"* ]]
  [ "$(rl_runs)" -eq 2 ]
}

@test "pre-land reuse: an amended branch (same name, new patch) re-runs" {
  rl_fixture
  run bash "$BIN" --prek-branch-diff
  # Same branch name, brand new content of the same size: amend rewrites the patch.
  printf 'different\n' >"$RL_WT/packages/a/a.go"
  rl_git -C "$RL_WT" commit -q -a --amend -m "edit a again"
  rl_advance_and_rebase packages/d/d.go
  run bash "$BIN" --prek-branch-diff
  [ "$(rl_runs)" -eq 2 ]
}

@test "pre-land reuse: a different hook bundle re-runs" {
  rl_fixture
  run bash "$BIN" --prek-branch-diff
  rl_advance_and_rebase packages/d/d.go
  export STUB_PGH_BUNDLE=/bundles/gen-2/bundle
  run bash "$BIN" --prek-branch-diff
  [[ "$output" == *"hook bundle changed"* ]]
  [ "$(rl_runs)" -eq 2 ]
}

@test "pre-land reuse: a stale bundle state re-runs" {
  rl_fixture
  run bash "$BIN" --prek-branch-diff
  rl_advance_and_rebase packages/d/d.go
  export STUB_PGH_STATE=stale
  run bash "$BIN" --prek-branch-diff
  [ "$(rl_runs)" -eq 2 ]
}

@test "pre-land reuse: a marker older than the max age re-runs" {
  rl_fixture
  run bash "$BIN" --prek-branch-diff
  rl_advance_and_rebase packages/d/d.go
  sed -i.bak 's/^epoch=.*/epoch=1/' "$(git rev-parse --path-format=absolute --git-common-dir)/integrate-branch/pre-land-pass/feat"
  run bash "$BIN" --prek-branch-diff
  [[ "$output" == *"older than"* ]]
  [ "$(rl_runs)" -eq 2 ]
}

@test "pre-land reuse: a recorded base that is not an ancestor of the new base re-runs" {
  rl_fixture
  run bash "$BIN" --prek-branch-diff
  rl_advance_and_rebase packages/d/d.go
  sed -i.bak "s/^base=.*/base=$(git rev-parse HEAD)/" "$(git rev-parse --path-format=absolute --git-common-dir)/integrate-branch/pre-land-pass/feat"
  run bash "$BIN" --prek-branch-diff
  [[ "$output" == *"not an ancestor"* ]]
  [ "$(rl_runs)" -eq 2 ]
}

@test "pre-land reuse: a go.work anywhere in the tree re-runs" {
  rl_fixture
  run bash "$BIN" --prek-branch-diff
  rl_advance_and_rebase go.work
  run bash "$BIN" --prek-branch-diff
  [[ "$output" == *"go.work"* ]]
  [ "$(rl_runs)" -eq 2 ]
}

@test "pre-land reuse: a failed run records nothing, so the next call runs again" {
  rl_fixture
  stub_pg_hooks 10 "pg-hooks: pre-land hooks failed"
  run bash "$BIN" --prek-branch-diff
  [ "$status" -eq 10 ]
  [ ! -e "$(git rev-parse --path-format=absolute --git-common-dir)/integrate-branch/pre-land-pass/feat" ]
  stub_pg_hooks 0
  run bash "$BIN" --prek-branch-diff
  [ "$status" -eq 0 ]
  [ "$(rl_runs)" -eq 2 ]
}

@test "pre-land reuse: a dirty worktree records nothing" {
  rl_fixture
  printf 'dirty\n' >>"$RL_WT/packages/a/a.go"
  run bash "$BIN" --prek-branch-diff
  [ "$status" -eq 0 ]
  [ ! -e "$(git rev-parse --path-format=absolute --git-common-dir)/integrate-branch/pre-land-pass/feat" ]
}

@test "pre-land reuse: no bundle (exit 13) records nothing" {
  rl_fixture
  stub_pg_hooks 13 "pg-hooks: no hook bundle for repo; pre-land hooks not run."
  run bash "$BIN" --prek-branch-diff
  [ "$status" -eq 0 ]
  [ ! -e "$(git rev-parse --path-format=absolute --git-common-dir)/integrate-branch/pre-land-pass/feat" ]
}

@test "pre-land reuse: the default is OFF: nothing is recorded or reused without the opt-in" {
  rl_fixture
  git config --unset pgii-integrate-branch.preLandReuse
  run bash "$BIN" --prek-branch-diff
  [ ! -e "$(git rev-parse --path-format=absolute --git-common-dir)/integrate-branch/pre-land-pass/feat" ]
  run bash "$BIN" --prek-branch-diff
  [ "$(rl_runs)" -eq 2 ]
}

# rl_value_off <git config value>: with the opt-in key set to this value, nothing is reused.
rl_value_off() {
  rl_fixture
  git config pgii-integrate-branch.preLandReuse "$1"
  run bash "$BIN" --prek-branch-diff
  run bash "$BIN" --prek-branch-diff
  [ "$(rl_runs)" -eq 2 ]
}

@test "pre-land reuse: a typo in the opt-in value (flase) fails closed" { rl_value_off flase; }
@test "pre-land reuse: false fails closed" { rl_value_off false; }
@test "pre-land reuse: an arbitrary word fails closed" { rl_value_off maybe; }
@test "pre-land reuse: an empty value fails closed" { rl_value_off ""; }

@test "pre-land reuse: --no-reuse is a one-shot off switch (no record, no reuse) and needs --prek-branch-diff" {
  rl_fixture
  run bash "$BIN" --prek-branch-diff --no-reuse
  [ ! -e "$(git rev-parse --path-format=absolute --git-common-dir)/integrate-branch/pre-land-pass/feat" ]
  run bash "$BIN" --prek-branch-diff
  run bash "$BIN" --prek-branch-diff --no-reuse
  [ "$(rl_runs)" -eq 3 ]
  run bash "$BIN" --facts --no-reuse
  [ "$status" -eq 1 ]
}

@test "pre-land reuse: inside a nix build (NIX_BUILD_TOP or IN_NIX_BUILD) nothing is recorded or reused" {
  rl_fixture
  NIX_BUILD_TOP=/tmp run bash "$BIN" --prek-branch-diff
  [ ! -e "$(git rev-parse --path-format=absolute --git-common-dir)/integrate-branch/pre-land-pass/feat" ]
  run bash "$BIN" --prek-branch-diff
  [ -e "$(git rev-parse --path-format=absolute --git-common-dir)/integrate-branch/pre-land-pass/feat" ]
  IN_NIX_BUILD=1 run bash "$BIN" --prek-branch-diff
  NIX_BUILD_TOP=/tmp run bash "$BIN" --prek-branch-diff
  [ "$(rl_runs)" -eq 4 ]
}

@test "pre-land reuse: a whitespace-only amend keeps the same git patch-id but re-runs (post-image identity)" {
  rl_fixture
  run bash "$BIN" --prek-branch-diff
  local before after
  before="$(git diff main HEAD | git patch-id --stable | cut -d' ' -f1)"
  printf 'base\nedit a \n' >"$RL_WT/packages/a/a.go"
  rl_git -C "$RL_WT" commit -q -a --amend -m "edit a"
  after="$(git diff main HEAD | git patch-id --stable | cut -d' ' -f1)"
  # The premise (the reviewer's finding): patch-id --stable cannot tell the two apart.
  [ "$before" = "$after" ]
  rl_commit "$TEST_DIR" "main moves" packages/d/d.go
  rl_git -C "$RL_WT" rebase -q main
  run bash "$BIN" --prek-branch-diff
  [[ "$output" != *"reused"* ]]
  [ "$(rl_runs)" -eq 2 ]
}

@test "pre-land reuse: a hunk-position or identical-context shift in the branch's file re-runs" {
  rl_fixture
  run bash "$BIN" --prek-branch-diff
  # Same added line, now at a different position of the file: patch-id --stable ignores positions.
  printf 'x\nedit a\n' >"$RL_WT/packages/a/a.go"
  rl_git -C "$RL_WT" commit -q -a --amend -m "edit a"
  rl_advance_and_rebase packages/d/d.go
  run bash "$BIN" --prek-branch-diff
  [ "$(rl_runs)" -eq 2 ]
}

@test "pre-land reuse: HEAD moving during the hook run records nothing" {
  rl_fixture
  STUB_PGH_RUN_HOOK="git -c user.email=t@t -c user.name=t commit -q --allow-empty -m moved" run bash "$BIN" --prek-branch-diff
  [ "$status" -eq 0 ]
  [ ! -e "$(git rev-parse --path-format=absolute --git-common-dir)/integrate-branch/pre-land-pass/feat" ]
}

@test "pre-land reuse: a file written during the hook run (dirty after) records nothing" {
  rl_fixture
  STUB_PGH_RUN_HOOK="printf x >stray.txt" run bash "$BIN" --prek-branch-diff
  [ "$status" -eq 0 ]
  [ ! -e "$(git rev-parse --path-format=absolute --git-common-dir)/integrate-branch/pre-land-pass/feat" ]
}

@test "pre-land reuse: the bundle identity is captured BEFORE the run (a bundle swapped mid-run records nothing)" {
  rl_fixture
  printf '/bundles/gen-1/bundle' >"$STUB_BIN/bundle-id"
  export STUB_PGH_BUNDLE_FILE="$STUB_BIN/bundle-id"
  STUB_PGH_RUN_HOOK="printf /bundles/gen-2/bundle >'$STUB_BIN/bundle-id'" run bash "$BIN" --prek-branch-diff
  [ ! -e "$(git rev-parse --path-format=absolute --git-common-dir)/integrate-branch/pre-land-pass/feat" ]
}

@test "pre-land reuse: the bundle identity is the resolved real path (a symlinked bundle dir swapped to another target re-runs)" {
  rl_fixture
  mkdir -p "$STUB_BIN/real1" "$STUB_BIN/real2"
  ln -s "$STUB_BIN/real1" "$STUB_BIN/bundle"
  export STUB_PGH_BUNDLE="$STUB_BIN/bundle"
  run bash "$BIN" --prek-branch-diff
  rl_advance_and_rebase packages/d/d.go
  run bash "$BIN" --prek-branch-diff
  [[ "$output" == *"reused"* ]]
  ln -sfn "$STUB_BIN/real2" "$STUB_BIN/bundle"
  run bash "$BIN" --prek-branch-diff
  [[ "$output" == *"hook bundle changed"* ]]
  [ "$(rl_runs)" -eq 2 ]
}

@test "pre-land reuse: main deleting or renaming files inside an unrelated module still reuses" {
  rl_fixture
  run bash "$BIN" --prek-branch-diff
  rl_git -C "$TEST_DIR" rm -q packages/d/d.go
  rl_git -C "$TEST_DIR" commit -q -m "delete d.go"
  rl_commit "$TEST_DIR" "add e" packages/d/e.go
  rl_git -C "$TEST_DIR" mv packages/d/e.go packages/d/f.go
  rl_git -C "$TEST_DIR" commit -q -m "rename e to f"
  rl_git -C "$RL_WT" rebase -q main
  run bash "$BIN" --prek-branch-diff
  [[ "$output" == *"reused"* ]]
  [ "$(rl_runs)" -eq 1 ]
}

@test "pre-land reuse: main renaming a file from an unrelated module INTO the diff's module re-runs (both sides listed)" {
  rl_fixture
  run bash "$BIN" --prek-branch-diff
  rl_git -C "$TEST_DIR" mv packages/d/d.go packages/a/moved.go
  rl_git -C "$TEST_DIR" commit -q -m "move into a"
  rl_git -C "$RL_WT" rebase -q main
  run bash "$BIN" --prek-branch-diff
  [[ "$output" == *"inside packages/a"* ]]
  [ "$(rl_runs)" -eq 2 ]
}

@test "pre-land reuse: a non-ASCII path main gained fails safe and re-runs" {
  rl_fixture
  run bash "$BIN" --prek-branch-diff
  rl_advance_and_rebase $'packages/d/caf\xc3\xa9.go'
  run bash "$BIN" --prek-branch-diff
  [ "$(rl_runs)" -eq 2 ]
}

@test "pre-land reuse: a symlink inside the component re-runs" {
  rl_fixture
  ln -s ../d "$TEST_DIR/packages/a/link"
  rl_git -C "$TEST_DIR" add -A
  rl_git -C "$TEST_DIR" commit -q -m "symlink in a"
  rl_git -C "$RL_WT" rebase -q main
  run bash "$BIN" --prek-branch-diff
  rl_advance_and_rebase packages/d/d.go
  run bash "$BIN" --prek-branch-diff
  [[ "$output" == *"symlink"* ]]
  [ "$(rl_runs)" -eq 2 ]
}

# go.mod replace forms: each variant of module a's replace of c must still make c a neighbour.
rl_replace_form() {
  rl_fixture
  printf '%b' "$1" >"$TEST_DIR/packages/a/go.mod"
  rl_git -C "$TEST_DIR" commit -q -a -m "replace form"
  rl_git -C "$RL_WT" rebase -q main
  run bash "$BIN" --prek-branch-diff
  rl_advance_and_rebase packages/c/c.go
  run bash "$BIN" --prek-branch-diff
}

rl_expect_linked() {
  rl_replace_form "$1"
  [[ "$output" == *"inside packages/c"* ]]
  [ "$(rl_runs)" -eq 2 ]
}

@test "pre-land reuse: go.mod replace with a quoted target links the module" {
  rl_expect_linked 'module a\n\nreplace c => "../c"\n'
}

@test "pre-land reuse: go.mod replace with a backtick target links the module" {
  rl_expect_linked 'module a\n\nreplace c => `../c`\n'
}

@test "pre-land reuse: go.mod replace with a versioned old side and a trailing slash links the module" {
  rl_expect_linked 'module a\n\nreplace c v1.2.3 => ../c/\n'
}

@test "pre-land reuse: go.mod block replace with a quoted target and a comment links the module" {
  rl_expect_linked 'module a\n\nreplace (\n\tc v1.2.3 => "../c" // note\n)\n'
}

@test "pre-land reuse: a go.mod replace target that is neither local nor a versioned module fails closed" {
  rl_replace_form 'module a\n\nreplace c => /abs/elsewhere/c\n'
  [[ "$output" == *"neither local nor a versioned module"* ]]
  [ "$(rl_runs)" -eq 2 ]
}

@test "pre-land reuse: a versioned module replace (not a local path) is ignored, so an unrelated change still reuses" {
  rl_fixture
  printf 'module a\n\nreplace example.com/x => example.com/y v1.0.0\n' >"$TEST_DIR/packages/a/go.mod"
  rl_git -C "$TEST_DIR" commit -q -a -m "versioned replace"
  rl_git -C "$RL_WT" rebase -q main
  run bash "$BIN" --prek-branch-diff
  rl_advance_and_rebase packages/d/d.go
  run bash "$BIN" --prek-branch-diff
  [[ "$output" == *"reused"* ]]
}

# --- real undeclared couplings (no go.mod replace edge), named by the reviewer --------------------
# Each pair is lifted from this repo: the first path is edited on the branch, the second on main.
rl_real_fixture() {
  rl_require_tier
  local f
  mkdir -p "$TEST_DIR/packages/pg-desk/internal/focus" "$TEST_DIR/packages/pg-decider/internal/prchange" \
    "$TEST_DIR/packages/pg-decider/internal/rules/testdata/focus" "$TEST_DIR/packages/pa-monitor/internal/core/caffeinate/keepertest" \
    "$TEST_DIR/packages/pg-keep-awake/cmd/pg-keep-awake" "$TEST_DIR/packages/pg-desk-shadow/internal/prepare" \
    "$TEST_DIR/packages/pg-connector/pkg" "$TEST_DIR/packages/pg-router/internal"
  for f in pg-desk pg-decider pa-monitor pg-keep-awake pg-desk-shadow pg-connector pg-router; do
    printf 'module %s\n' "$f" >"$TEST_DIR/packages/$f/go.mod"
  done
  printf 'replace x/pg-connector => ../pg-connector\n' >>"$TEST_DIR/packages/pg-desk/go.mod"
  cat >"$TEST_DIR/packages/pg-desk/internal/focus/scenarios_test.go" <<'GO'
package focus

const (
	scenariosFile = "testdata/state-scenarios.json"
	// deciderScenariosRel is the decider's copy, relative to this module's root.
	deciderScenariosRel = "../pg-decider/internal/rules/testdata/focus/state-scenarios.json"
)
GO
  cat >"$TEST_DIR/packages/pg-decider/internal/prchange/realbd_contract_test.go" <<'GO'
package prchange

func build() {
		goBuild(t, goBin, moduleDir(t, filepath.Join("..", "pg-desk")), filepath.Join(bins, "pg-desk"), "./cmd/pg-desk")
		for _, n := range []string{"pg-connector", "pg-connector-issue-beads"} {
			goBuild(t, goBin, moduleDir(t, filepath.Join("..", "pg-connector")), filepath.Join(conn, n), "./cmd/"+n)
		}
}
GO
  cat >"$TEST_DIR/packages/pa-monitor/internal/core/caffeinate/keepertest/keepertest.go" <<'GO'
package keepertest

func sourceDir() string {
	_, file, _, ok := runtime.Caller(0)
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", "..", "..", "..", "pg-keep-awake", "cmd", "pg-keep-awake"))
}
GO
  cat >"$TEST_DIR/packages/pg-desk-shadow/internal/prepare/seed_integration_test.go" <<'GO'
package prepare

func src() { src, _ := filepath.Abs("../../../pg-desk") }
GO
  printf '{}\n' >"$TEST_DIR/packages/pg-decider/internal/rules/testdata/focus/state-scenarios.json"
  printf 'package main\n' >"$TEST_DIR/packages/pg-keep-awake/cmd/pg-keep-awake/main.go"
  printf 'package pkg\n' >"$TEST_DIR/packages/pg-connector/pkg/c.go"
  printf 'package internal\n' >"$TEST_DIR/packages/pg-router/internal/r.go"
  printf 'x\n' >"$TEST_DIR/flake.nix"
  rl_git -C "$TEST_DIR" add -A
  rl_git -C "$TEST_DIR" commit -q -m "real fixture"
  add_worktree feat
  RL_WT="$(pwd -P)"
  stub_pg_hooks 0
  export STUB_PGH_STATE=present STUB_PGH_BUNDLE=/bundles/gen-1/bundle
  git -C "$TEST_DIR" config pgii-integrate-branch.preLandReuse true
}

# rl_pair <path edited on the branch> <path edited on main> <reused|rerun>
rl_pair() {
  rl_real_fixture
  rl_commit "$RL_WT" "branch edit" "$1"
  run bash "$BIN" --prek-branch-diff
  rl_advance_and_rebase "$2"
  run bash "$BIN" --prek-branch-diff
  if [ "$3" = reused ]; then
    [[ "$output" == *"reused"* ]]
    [ "$(rl_runs)" -eq 1 ]
  else
    [[ "$output" != *"reused"* ]]
    [ "$(rl_runs)" -eq 2 ]
  fi
}

@test "pre-land reuse, real pair A: pg-desk reads ../pg-decider testdata; branch in pg-desk + main in pg-decider re-runs" {
  rl_pair packages/pg-desk/internal/focus/x.go packages/pg-decider/internal/rules/testdata/focus/state-scenarios.json rerun
}

@test "pre-land reuse, real pair A reversed: branch in pg-decider + main in pg-desk re-runs" {
  rl_pair packages/pg-decider/internal/rules/x.go packages/pg-desk/internal/focus/y.go rerun
}

@test "pre-land reuse, real pair B: the PR-change contract test builds pg-desk and pg-connector from source" {
  rl_pair packages/pg-decider/internal/prchange/x.go packages/pg-connector/pkg/c.go rerun
}

@test "pre-land reuse, real pair B: branch in pg-connector + main in pg-decider re-runs" {
  rl_pair packages/pg-connector/pkg/d.go packages/pg-decider/internal/prchange/y.go rerun
}

@test "pre-land reuse, real pair C: pa-monitor's keeper test builds ../pg-keep-awake" {
  rl_pair packages/pg-keep-awake/cmd/pg-keep-awake/x.go packages/pa-monitor/internal/core/caffeinate/keepertest/y.go rerun
}

@test "pre-land reuse, real pair D: pg-desk-shadow tests build ../pg-desk" {
  rl_pair packages/pg-desk/internal/focus/z.go packages/pg-desk-shadow/internal/prepare/w.go rerun
}

@test "pre-land reuse, control: a branch in pg-keep-awake and main in pg-router (no coupling) reuses" {
  rl_pair packages/pg-keep-awake/cmd/pg-keep-awake/x.go packages/pg-router/internal/r.go reused
}

# --- claude-marketplace plugins count as projects (FF-1b reuse) --------------

# rl_add_plugin <name>: main gains a plugin directory (plugin.json plus a hook
# file, no go.mod/package.json/pyproject.toml) and the feature branch rebases onto it.
rl_add_plugin() {
  rl_commit "$TEST_DIR" "add plugin $1" "claude-marketplace/$1/.claude-plugin/plugin.json" "claude-marketplace/$1/hooks/h.ts"
  rl_git -C "$RL_WT" rebase -q main
}

@test "pre-land reuse: main gaining only claude-marketplace plugin files reuses the pass" {
  rl_fixture
  rl_add_plugin plug
  run bash "$BIN" --prek-branch-diff
  [ "$(rl_runs)" -eq 1 ]
  rl_advance_and_rebase claude-marketplace/plug/hooks/h.ts claude-marketplace/plug/README.md
  run bash "$BIN" --prek-branch-diff
  [ "$status" -eq 0 ]
  [[ "$output" == *"FF-1b: reused the pre-land pass"* ]]
  [ "$(rl_runs)" -eq 1 ]
}

@test "pre-land reuse: plugin files plus a shared root file in the same main move re-runs" {
  rl_fixture
  rl_add_plugin plug
  run bash "$BIN" --prek-branch-diff
  rl_advance_and_rebase claude-marketplace/plug/hooks/h.ts flake.nix
  run bash "$BIN" --prek-branch-diff
  [[ "$output" == *"shared path"* ]]
  [ "$(rl_runs)" -eq 2 ]
}

@test "pre-land reuse: the marketplace-level manifest (not inside a plugin) is shared and re-runs" {
  rl_fixture
  rl_add_plugin plug
  run bash "$BIN" --prek-branch-diff
  rl_advance_and_rebase claude-marketplace/.claude-plugin/marketplace.json
  run bash "$BIN" --prek-branch-diff
  [[ "$output" == *"shared path"* ]]
  [ "$(rl_runs)" -eq 2 ]
}

@test "pre-land reuse: a directory under claude-marketplace without plugin.json is not a project and re-runs" {
  rl_fixture
  rl_add_plugin plug
  run bash "$BIN" --prek-branch-diff
  rl_advance_and_rebase claude-marketplace/loose/notes.md
  run bash "$BIN" --prek-branch-diff
  [[ "$output" == *"shared path"* ]]
  [ "$(rl_runs)" -eq 2 ]
}

@test "pre-land reuse: a module naming a plugin near a .. token still joins it, so a plugin change re-runs" {
  rl_fixture
  rl_add_plugin plug
  printf 'package a\n\nconst queues = "../../claude-marketplace/plug/queues.json"\n' >"$RL_WT/packages/a/a_test.go"
  rl_git -C "$RL_WT" add -A
  rl_git -C "$RL_WT" commit -q -m "a reads the plugin"
  run bash "$BIN" --prek-branch-diff
  rl_advance_and_rebase claude-marketplace/plug/queues.json
  run bash "$BIN" --prek-branch-diff
  [[ "$output" == *"inside claude-marketplace/plug"* ]]
  [ "$(rl_runs)" -eq 2 ]
}
