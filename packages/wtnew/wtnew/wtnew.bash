# shellcheck shell=bash
# Core logic (canonical-root resolution, default-branch naming, pre-commit
# link-for-legacy-repos, base-ref resolution) as testable functions, split out
# of wtnew.sh. No top-level code -- mkBashScript sources this file before
# the .sh body.

# canonical_root: print the absolute path to the MAIN working tree, i.e. the
# canonical clone, resolved even when wtnew is invoked from inside an
# existing linked worktree. Duplicated verbatim from
# integrate-branch-support.bash's function of the same name -- this repo has
# no shared git-helpers library yet to depend on instead; keep the two in
# sync if one is ever extracted. See that file's doc comment for the full
# rationale, including the --separate-git-dir caveat.
canonical_root() {
  local common_dir
  common_dir="$(git rev-parse --git-common-dir)"
  git -C "$(dirname "$common_dir")" rev-parse --show-toplevel
}

# wtnew_default_branch: print the default branch name for a new worktree
# named NAME ($1), used whenever --branch is not given.
#
# Deliberately the PLAIN name, not "drain/<name>": drain/<id> is the
# managed-worktree convention owned by `pb drain isolate`
# (packages/pb/internal/drain/isolate.go) for the automated /drain-beads
# flow. wtnew exists to fill the gap for MANUAL (non-drain) worktree
# creation -- defaulting to the same prefix would make a manually created
# worktree indistinguishable from one the drain queue is actively managing.
# Pass `--branch drain/<name>` explicitly to opt into that convention
# anyway (e.g. to hand a manually started worktree off to the drain flow).
wtnew_default_branch() {
  printf '%s' "$1"
}

# wtnew_resolve_base: print the default --base ref, used whenever --base is
# not given. Resolved by asking integrate-branch-support (run from ROOT,
# $1) for its `primary_branch` field, reusing ITS primary-branch resolution
# (pgii-integrate-branch.primaryBranch git config -> origin/HEAD -> "main")
# rather than re-implementing the same three-step fallback a second time --
# the two tools can then never drift apart on what a repo's primary branch
# is.
wtnew_resolve_base() {
  local root="$1"
  (cd "$root" && integrate-branch-support) | jq -r '.primary_branch'
}

# wtnew_hooks_status: print the recognized `state=` and `hooks=` lines of
# `pg-hooks status --porcelain` run inside DIR ($1), each as `key=value`:
# state is present|stale|missing|broken|unreachable|relocated|not-enrolled and
# hooks is runs|skipped|failing|n/a. A key is omitted when pg-hooks is not on
# PATH, prints no such line, or prints a value this tool does not recognize
# (an older pg-hooks prints no hooks= line at all). EVERY line is scanned:
# hooks= follows state=. The exit code is ignored on purpose: status encodes
# the state in its exit code too (14 stale, 13 missing, ...), so non-zero is
# expected; callers parse the porcelain, never prose (spec 5.3).
wtnew_hooks_status() {
  local dir="$1" out line v
  command -v pg-hooks >/dev/null 2>&1 || return 0
  out="$(cd "$dir" && pg-hooks status --porcelain 2>/dev/null)" || true
  while IFS= read -r line; do
    case "$line" in
    state=*)
      v="${line#state=}"
      case "$v" in
      present | stale | missing | broken | unreachable | relocated | not-enrolled) printf 'state=%s\n' "$v" ;;
      esac
      ;;
    hooks=*)
      v="${line#hooks=}"
      case "$v" in
      runs | skipped | failing | n/a) printf 'hooks=%s\n' "$v" ;;
      esac
      ;;
    esac
  done <<<"$out"
}

# wtnew_status_value STATUS KEY: print the value of KEY (state or hooks) from
# STATUS ($1, wtnew_hooks_status's output), or nothing when absent.
wtnew_status_value() {
  local line
  while IFS= read -r line; do
    case "$line" in
    "$2="*) printf '%s' "${line#"$2="}" ;;
    esac
  done <<<"$1"
}

# wtnew_hooks_state: print just the state= value of wtnew_hooks_status for
# DIR ($1), or nothing.
wtnew_hooks_state() {
  wtnew_status_value "$(wtnew_hooks_status "$1")" state
}

# wtnew_precommit_fact STATE [HOOKS]: print the PRECOMMIT fact -- the
# bundle|stale|missing|broken|n/a vocabulary `integrate-branch-support --facts`
# defines (its precommit_state) -- from STATE ($1) and HOOKS ($2), the values
# wtnew_hooks_status reports. HOOKS wins when given:
#   runs -> bundle (stale unless STATE is present)   skipped -> missing
#   failing -> broken   n/a -> n/a (pg-hooks does not apply: no reinstall hint)
# With no HOOKS (an older pg-hooks) the state-name mapping applies:
#   present -> bundle   stale|relocated -> stale   broken -> broken
#   missing|unreachable -> missing   not-enrolled -> n/a
# Anything else (no STATE because pg-hooks is absent, an unrecognized state, or
# a retired one such as an old pg-hooks's `legacy`) is missing. The mapping is
# duplicated rather than read back from integrate-branch-support because wtnew
# already holds the status (no second pg-hooks call, no dependence on which
# integrate-branch-support build is on PATH); keep the two in sync.
wtnew_precommit_fact() {
  case "${2:-}" in
  runs)
    if [ "${1:-}" = present ]; then printf 'bundle'; else printf 'stale'; fi
    return
    ;;
  skipped)
    printf 'missing'
    return
    ;;
  failing)
    printf 'broken'
    return
    ;;
  n/a)
    printf 'n/a'
    return
    ;;
  esac
  case "${1:-}" in
  present) printf 'bundle' ;;
  stale | relocated) printf 'stale' ;;
  broken) printf 'broken' ;;
  not-enrolled) printf 'n/a' ;;
  *) printf 'missing' ;;
  esac
}

# wtnew_gwm_config_path: print pg-gwm's configuration file path, resolved the
# way `pb drain isolate` does (gwmConfigPath): $XDG_CONFIG_HOME/pg-gwm/config.toml,
# else ~/.config/pg-gwm/config.toml.
wtnew_gwm_config_path() {
  if [ -n "${XDG_CONFIG_HOME:-}" ]; then
    printf '%s/pg-gwm/config.toml' "$XDG_CONFIG_HOME"
  else
    printf '%s/.config/pg-gwm/config.toml' "${HOME:-}"
  fi
}

# wtnew_gwm_writable_ancestor DIR: succeed when a file can be created in the
# nearest EXISTING ancestor of DIR (pg-gwm creates the root on demand); the
# same temp-file probe as `pb drain isolate` (writableAncestor).
wtnew_gwm_writable_ancestor() {
  local d="$1" probe
  while :; do
    if [ -d "$d" ]; then
      probe="$(mktemp "$d/.wtnew-gwm-probe-XXXXXX" 2>/dev/null)" || return 1
      rm -f "$probe"
      return 0
    fi
    [ "$d" = "$(dirname "$d")" ] && return 1
    d="$(dirname "$d")"
  done
}

# wtnew_gwm_worktree_root ROOT: when pg-gwm manages the repository at ROOT,
# print the worktree-root its lease would use and succeed; otherwise print
# nothing and fail. This is option (a): a bash re-implementation of the rule
# `pb drain isolate` applies (packages/pb/internal/drain/gwm.go useGwm):
#   1. pg-gwm is on PATH and `pg-gwm config check` succeeds;
#   2. the config file has a [repos."<path>"] (or [repos.'<path>']) table whose
#      symlink-resolved key equals ROOT (a trailing comment on the header is
#      tolerated, as in gwmRepoHeader); worktree-root defaults to <ROOT>.worktrees;
#   3. the nearest existing ancestor of that worktree-root is writable.
# A pre-check is mandatory: pg-gwm refuses nothing for an unconfigured
# repository, so attempting a lease and falling back would create a worktree
# under the default sibling root.
wtnew_gwm_worktree_root() {
  local root="$1" cfg line key resolved in=0 found=0 wtroot=""
  local header_re='^[[:space:]]*\[repos\.("([^"]*)"|'"'"'([^'"'"']*)'"'"')\][[:space:]]*(#.*)?$'
  local any_re='^[[:space:]]*\['
  local root_re='^[[:space:]]*worktree-root[[:space:]]*=[[:space:]]*("([^"]*)"|'"'"'([^'"'"']*)'"'"')'
  command -v pg-gwm >/dev/null 2>&1 || return 1
  pg-gwm config check >/dev/null 2>&1 || return 1
  cfg="$(wtnew_gwm_config_path)"
  [ -r "$cfg" ] || return 1
  root="$(cd -P "$root" 2>/dev/null && pwd -P)" || return 1
  while IFS= read -r line || [ -n "$line" ]; do
    if [[ $line =~ $header_re ]]; then
      key="${BASH_REMATCH[2]}${BASH_REMATCH[3]}"
      resolved="$(cd -P "$key" 2>/dev/null && pwd -P)" || resolved="$key"
      if [ "$resolved" = "$root" ]; then
        in=1
        found=1
        wtroot="$root.worktrees"
      else
        in=0
      fi
      continue
    fi
    if [[ $line =~ $any_re ]]; then
      in=0
      continue
    fi
    if [ "$in" = 1 ] && [[ $line =~ $root_re ]]; then
      wtroot="${BASH_REMATCH[2]}${BASH_REMATCH[3]}"
    fi
  done <"$cfg"
  [ "$found" = 1 ] || return 1
  wtnew_gwm_writable_ancestor "$wtroot" || return 1
  printf '%s' "$wtroot"
}
