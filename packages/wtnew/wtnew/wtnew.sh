# shellcheck shell=bash
# wtnew - create a fresh git worktree for MANUAL (non-drain) work: adds the
# worktree on a new branch (leased from pg-gwm in a repository it manages,
# else a raw .worktrees/<name> git worktree), reports the clone's hook-bundle state on stderr
# (git runs a bundle's hooks from the shared common dir, so nothing is written
# into the worktree), and prints the same integration-facts JSON
# block `integrate-branch-support` prints, computed from inside the new
# worktree.
#
# nix build already sources wtnew.bash ahead of this body (mkBashScript's
# hasSupportBash injection); this guard only fires for a raw `bash
# wtnew.sh` run (e.g. local bats), where nothing has sourced it yet.
if ! declare -F canonical_root >/dev/null 2>&1; then
  source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/wtnew.bash"
fi

die() {
  echo "wtnew: $1" >&2
  exit 1
}

show_help() {
  cat <<'HELP'
wtnew: Create a fresh git worktree for manual (non-drain) work

Usage: wtnew <bead-or-name> [OPTIONS]

Creates .worktrees/<bead-or-name> off a base ref on a new branch (writing no
hook config into it: git runs the clone's hook bundle from the shared common
dir). When pg-gwm manages the repository (pg-gwm config check passes, the
config has a [repos."<root>"] table and its worktree-root is writable) the
worktree is instead leased from pg-gwm (4h, owner $USER, role=manual) and
lives under the configured worktree-root; stderr then prints the exact
`pg-gwm renew` and `pg-gwm release` commands, and a lease refusal fails the
run with no raw fallback. Reports the hook-bundle state from `pg-hooks status --porcelain`, and
prints the same integration-facts JSON block `integrate-branch-support` prints (computed from
inside the new worktree). On stderr it also reports `PRECOMMIT=<value>`, the
facts-block vocabulary: bundle|stale|missing|broken|n/a (n/a: pg-hooks does
not apply to this clone).

Arguments:
  <bead-or-name>    Directory name under .worktrees/, and (unless --branch
                     is given) the new branch name too. A bead id or any
                     short name; must not contain '/'.

Options:
  --base <ref>      Base ref to branch from. Default: this repo's resolved
                     primary branch (pgii-integrate-branch.primaryBranch git
                     config, else origin/HEAD, else "main") -- the same
                     resolution integrate-branch-support itself uses.
  --branch <name>   Branch name. Default: <bead-or-name>, PLAIN -- NOT
                     drain/<bead-or-name>. The drain/ prefix is reserved for
                     the automated /drain-beads flow (`pb drain isolate`);
                     pass --branch drain/<name> to opt into that naming
                     manually.
  -h, --help        Show this help message
  -v, --version     Show version information

Report bugs to: <https://github.com/phillipgreenii/phillipgreenii-nix-agent-support/issues>
HELP
}

NAME=""
BASE=""
BRANCH=""

while [[ $# -gt 0 ]]; do
  case "$1" in
  -h | --help)
    show_help
    exit 0
    ;;
  --base)
    [[ -n ${2:-} ]] || die "--base requires a value"
    BASE="$2"
    shift 2
    ;;
  --branch)
    [[ -n ${2:-} ]] || die "--branch requires a value"
    BRANCH="$2"
    shift 2
    ;;
  --)
    shift
    break
    ;;
  -*)
    die "unknown option: $1"
    ;;
  *)
    [[ -z $NAME ]] || die "unexpected extra argument: $1"
    NAME="$1"
    shift
    ;;
  esac
done

if [[ $# -gt 0 ]]; then
  [[ -z $NAME ]] || die "unexpected extra argument: $1"
  NAME="$1"
  shift
fi
[[ $# -eq 0 ]] || die "unexpected extra argument: $1"

[[ -n $NAME ]] || die "usage: wtnew <bead-or-name> [--base <ref>] [--branch <name>]"
[[ $NAME != */* ]] || die "<bead-or-name> must not contain '/': $NAME"

if ! git rev-parse --is-inside-work-tree >/dev/null 2>&1; then
  die "not inside a git repository"
fi

root="$(canonical_root)"
branch="${BRANCH:-$(wtnew_default_branch "$NAME")}"

if [[ -n $BASE ]]; then
  base="$BASE"
else
  base="$(wtnew_resolve_base "$root")"
fi

# A repository pg-gwm manages (config check passes, a [repos."<root>"] table,
# a writable worktree-root: the rule `pb drain isolate` applies) gets its
# worktree leased from pg-gwm, so slot accounting, the disk floor and the
# reaper see it. Anything else keeps the raw .worktrees/<name> worktree. A
# lease refusal (max reached, name collision, ...) is reported and is NEVER
# followed by a raw fallback. Manual-use decisions: TTL 4h (the reaper never
# reclaims a `none` lease, so a person renews instead), owner $USER (else
# wtnew), lease name = <bead-or-name>, metadata role=manual, no --or-renew (a
# repeated name is reported as a collision), max-reached (code 20) passed
# through with pg-gwm's own message and a non-zero exit, no --wait.
if wtnew_gwm_worktree_root "$root" >/dev/null; then
  if ! wt="$(pg-gwm lease --repo "$root" --name "$NAME" --owner "${USER:-wtnew}" \
    -b "$branch" --ttl 4h --metadata role=manual --print=path "$base")"; then
    die "pg-gwm lease failed (no raw .worktrees fallback)"
  fi
  [[ -n $wt && -d $wt ]] || die "pg-gwm lease printed no usable worktree path: '$wt'"
  {
    echo "wtnew: leased $wt from pg-gwm for 4h; keep it with:"
    echo "  pg-gwm renew --name $NAME"
    echo "release it when done (never with wtdone) with:"
    echo "  pg-gwm release --name $NAME"
  } >&2
else
  wt="$root/.worktrees/$NAME"

  # git worktree add's own progress chatter is informational, not part of
  # this tool's data output -- routed to stderr so stdout stays exactly the
  # facts-block JSON printed at the end (matching integrate-branch-support's
  # own discipline: stdout carries only that one JSON object). Checked
  # explicitly rather than relying on the nix-build-injected `set -e` (a raw
  # local `bash wtnew.sh` run, e.g. under bats, has no strict mode).
  if ! git -C "$root" worktree add "$wt" -b "$branch" "$base" >&2; then
    die "git worktree add failed"
  fi
fi

hooks_status="$(wtnew_hooks_status "$wt")"
hooks_state="$(wtnew_status_value "$hooks_status" state)"
hooks_key="$(wtnew_status_value "$hooks_status" hooks)"
echo "wtnew: PRECOMMIT=$(wtnew_precommit_fact "$hooks_state" "$hooks_key")" >&2

(cd "$wt" && integrate-branch-support)
