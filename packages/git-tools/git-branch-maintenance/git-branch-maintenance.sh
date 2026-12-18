# shellcheck shell=bash

# ============================================================================
# Help Text (defined early, before any external commands)
# ============================================================================

show_help() {
  cat <<EOF
Usage: git-branch-maintenance [OPTIONS] [BRANCH...]

Maintain git branches with fast-forward, rebase, and cleanup operations.

Operations (all optional):
  --ff                      Fast-forward all branches to origin/main
  --rebase                  Rebase all branches onto origin/main
  --delete-merged           Delete branches that are merged into main
  --delete-merged-worktrees Allow deletion of worktrees during --delete-merged

Protection Options:
  --protect-branch <branch> Add a protected branch for this run
  --protect-worktree <path> Add a protected worktree for this run

Options:
  --dry-run                 Show what would happen without making changes
  --remove-orphans-only     Only remove leftover temporary worktree directories
                            (see below), then exit: no fetch, no branch work
  --force                   Skip working directory validation
  -h, --help                Show this help message and exit
  -v, --version             Show version information

If no operations are specified, displays the current status of each branch.
If specific branches are provided, only those branches will be processed.
The script processes each branch in order: ff → rebase → delete-merged
Protected branches cannot be deleted but can be ff/rebased.
The repository's own primary worktree (its main working tree) is always
implicitly protected from deletion, in addition to any worktrees protected
via configuration or --protect-worktree.

At start, leftover git-branch-maintenance-<pid> directories from killed runs
are removed from GBM_TMP_ROOT (default /tmp) when they are not registered
worktrees and are older than GBM_ORPHAN_MIN_AGE_MIN minutes (default 1440).

Configuration (per-repository):
  # Protect branches from deletion
  git config --local --add git-branch-maintenance.protectedBranch "staging"
  git config --local --add git-branch-maintenance.protectedBranch "production"

  # Protect worktrees from deletion
  git config --local --add git-branch-maintenance.protectedWorktree "/path/to/worktree"

  # View current configuration
  git config --get-all git-branch-maintenance.protectedBranch
  git config --get-all git-branch-maintenance.protectedWorktree

  # Remove a protected branch
  git config --unset git-branch-maintenance.protectedBranch "staging"

Examples:
  # Show status of all branches
  git-branch-maintenance

  # Show status of specific branches
  git-branch-maintenance feature-branch another-branch

  # Fast-forward all branches
  git-branch-maintenance --ff

  # Fast-forward specific branches
  git-branch-maintenance --ff feature-branch

  # Fast-forward then rebase
  git-branch-maintenance --ff --rebase

  # Delete merged branches (preserves worktrees)
  git-branch-maintenance --delete-merged

  # Delete merged branches AND their worktrees
  git-branch-maintenance --delete-merged --delete-merged-worktrees

  # Protect a worktree for this run only
  git-branch-maintenance --delete-merged --protect-worktree /tmp/special

  # Do everything with dry-run
  git-branch-maintenance --ff --rebase --delete-merged --dry-run

Report bugs to: <https://github.com/phillipgreenii/phillipgreenii-nix-support-apps/issues>
EOF
}

# ============================================================================
# Variable Declarations (initialized before argument parsing)
# ============================================================================

# Flags
DO_FF=false
DO_REBASE=false
DO_DELETE_MERGED=false
DELETE_MERGED_WORKTREES=false
DRY_RUN=false
REMOVE_ORPHANS_ONLY=false
FORCE=false
SPECIFIC_BRANCHES=()
PROTECTED_BRANCHES=()
PROTECTED_WORKTREES=()

# ============================================================================
# Utility Functions
# ============================================================================

load_worktree_list() {
  # One `git worktree list --porcelain` per run, cached in WORKTREE_LIST:
  # every later lookup (per-branch worktree path, primary worktree, leftover
  # temporary worktree) reads the cache instead of spawning git again.
  WORKTREE_LIST=$(git worktree list --porcelain)
}

get_branch_worktree() {
  local branch="$1"
  # Get worktree path for branch, or empty if not in worktree
  awk -v branch="$branch" '
    /^worktree / { path=$2 }
    /^branch / && $2 == "refs/heads/"branch { print path; exit }
  ' <<<"$WORKTREE_LIST"
}

get_primary_worktree() {
  # git worktree list --porcelain always lists the main working tree first,
  # followed by any linked worktrees.
  awk '/^worktree / { print $2; exit }' <<<"$WORKTREE_LIST"
}

load_merged_set() {
  # One merged-set computation per run (the expensive call in a big clone),
  # instead of one `git branch --merged` per branch. Keys are short branch
  # names under refs/heads that are ancestors of BASE_BRANCH. Branches this
  # run moves (fast-forward, rebase) are re-checked individually, see
  # mark_branch_moved.
  MERGED_SET=()
  MOVED_BRANCHES=()
  local b
  while IFS= read -r b; do
    [[ -n $b ]] && MERGED_SET["$b"]=1
  done < <(git for-each-ref --merged "$BASE_BRANCH" --format='%(refname:short)' refs/heads)
}

mark_branch_moved() {
  MOVED_BRANCHES["$1"]=1
}

is_branch_merged() {
  local branch="$1"
  if [[ -n ${MOVED_BRANCHES[$branch]:-} ]]; then
    # The branch tip changed after the set was computed: ancestry of this one
    # branch is exactly what `git branch --merged` would report for it.
    git merge-base --is-ancestor "refs/heads/$branch" "$BASE_BRANCH" 2>/dev/null
    return
  fi
  [[ -n ${MERGED_SET[$branch]:-} ]]
}

canonicalize_path() {
  # Resolve a path to its canonical (symlink-free) form, the same form git
  # itself reports in `git worktree list --porcelain` (e.g. macOS resolving
  # /tmp to /private/tmp, or a symlinked mktemp prefix). Falls back to the
  # original string unchanged when the path can't be entered (doesn't exist,
  # or is empty - `cd ""` would otherwise `cd` to $HOME).
  local path="$1"
  local resolved
  if [[ -z $path ]]; then
    printf '%s' "$path"
    return
  fi
  if resolved=$(cd "$path" 2>/dev/null && pwd -P); then
    printf '%s' "$resolved"
  else
    printf '%s' "$path"
  fi
}

is_protected_branch() {
  local branch="$1"
  local b
  for b in "${PROTECTED_BRANCHES[@]}"; do
    [[ $b == "$branch" ]] && return 0
  done
  return 1
}

is_protected_worktree() {
  local path="$1"
  local canonical_path
  canonical_path=$(canonicalize_path "$path")
  local p
  for p in "${PROTECTED_WORKTREES[@]}"; do
    [[ $(canonicalize_path "$p") == "$canonical_path" ]] && return 0
  done
  # The repository's own primary worktree (the main working tree) is always
  # implicitly protected, in addition to whatever is configured via
  # git-branch-maintenance.protectedWorktree. It is never itself listed as a
  # configured protectedWorktree, and git's own refusal to remove it is not a
  # sufficient safety net on its own (see try_delete_merged's error handling).
  # PROTECTED_WORKTREES and PRIMARY_WORKTREE are each canonicalized here
  # (rather than once at population time) so both the configured path(s) -
  # from --protect-worktree or git-branch-maintenance.protectedWorktree,
  # which populate the same array - and the worktree path being compared
  # against are resolved before the string comparison, however they arrived.
  if [[ -n ${PRIMARY_WORKTREE:-} && $canonical_path == "$(canonicalize_path "$PRIMARY_WORKTREE")" ]]; then
    return 0
  fi
  return 1
}

validate_clean_working_dir() {
  if [[ $FORCE == "true" ]]; then
    return
  fi

  if git status --porcelain | grep -q .; then
    echo "Error: Uncommitted changes detected. Please commit or stash your changes." >&2
    echo "       Or use --force to skip this check." >&2
    exit 1
  fi
}

validate_worktree_clean() {
  local worktree_path="$1"

  if [[ $FORCE == "true" ]]; then
    return 0
  fi

  # No worktree means no validation needed
  if [[ -z $worktree_path ]]; then
    return 0
  fi

  # Worktree path doesn't exist, treat as no worktree
  if [[ ! -d $worktree_path ]]; then
    return 0
  fi

  # Check if worktree has uncommitted changes
  if (cd "$worktree_path" && git status --porcelain | grep -q .); then
    return 1
  fi

  return 0
}

# ============================================================================
# Temporary Worktree Management
# ============================================================================

create_tmp_worktree() {
  # Always create, even for dry-run (needed for branch switching)

  # Clean up any existing temporary worktree/branch from previous runs
  # This handles cases where the script was interrupted
  # Look for any worktree with the tmp-gbm branch (from any previous PID)
  local existing_worktree
  existing_worktree=$(awk '/^worktree / { path=$2 } /^branch / && $2 == "refs/heads/'"$TMP_BRANCH"'" { print path }' <<<"$WORKTREE_LIST")
  if [[ -n $existing_worktree ]]; then
    git worktree remove "$existing_worktree" --force 2>/dev/null || true
  fi

  # Delete the branch if it exists
  if git branch --list "$TMP_BRANCH" | grep -q "$TMP_BRANCH"; then
    git branch -D "$TMP_BRANCH" 2>/dev/null || true
  fi

  # Create branch and worktree. stderr is kept (not discarded) so a failure
  # such as a full disk or a ref lock reaches the log with git's own words.
  local err
  if ! err=$(git branch -f "$TMP_BRANCH" "$BASE_BRANCH" 2>&1); then
    echo "Error: git branch -f $TMP_BRANCH $BASE_BRANCH failed: $err" >&2
    exit 1
  fi
  if ! err=$(git worktree add --no-checkout "$TMP_WORKTREE" "$TMP_BRANCH" 2>&1); then
    echo "Error: git worktree add $TMP_WORKTREE $TMP_BRANCH failed: $err" >&2
    exit 1
  fi
}

ensure_tmp_checkout() {
  # The temporary worktree is created with --no-checkout (a big repository
  # would otherwise write every tracked file to disk for every run). Only
  # rebase needs file content (git checkout + git rebase there), so populate
  # the index and files on first need. Delete, fast-forward and status steps
  # use the worktree only as a place to run git from.
  [[ ${TMP_CHECKED_OUT:-false} == "true" ]] && return 0
  git -C "$TMP_WORKTREE" reset --hard -q "$TMP_BRANCH" || return 1
  TMP_CHECKED_OUT=true
}

remove_orphaned_tmp_worktrees() {
  # A killed run leaves its temporary checkout behind (the EXIT trap never
  # ran). Remove directories directly under GBM_TMP_ROOT that are all of:
  #   - a real directory (never a symlink) named git-branch-maintenance-<digits>,
  #   - owned by the current user (another user's leftover, for example a nix
  #     build user's, can never be removed here and is skipped with a notice),
  #   - not a registered worktree of this repository,
  #   - not a linked worktree of any repository (a .git file whose gitdir still
  #     exists), so another repository's live run is never touched,
  #   - last modified more than GBM_ORPHAN_MIN_AGE_MIN minutes ago (default
  #     1440, one day: far longer than any run, short enough to bound the leak).
  local dir base canonical gitdir listed
  listed=$(awk '/^worktree / { sub(/^worktree /, ""); print }' <<<"$WORKTREE_LIST")
  [[ -d $GBM_TMP_ROOT ]] || return 0
  while IFS= read -r -d '' dir; do
    base=${dir##*/}
    [[ $base =~ ^git-branch-maintenance-[0-9]+$ ]] || continue
    [[ -L $dir ]] && continue
    if [[ -z $(find "$dir" -maxdepth 0 -user "$(id -u)" 2>/dev/null) ]]; then
      echo "Skipping orphaned temporary worktree directory not owned by the current user: $dir" >&2
      continue
    fi
    canonical=$(canonicalize_path "$dir")
    if grep -qxF -e "$dir" -e "$canonical" <<<"$listed"; then
      continue
    fi
    if [[ -f $dir/.git ]]; then
      gitdir=$(sed -n 's/^gitdir: //p' "$dir/.git" 2>/dev/null)
      [[ -n $gitdir && -e $gitdir ]] && continue
    fi
    if [[ $DRY_RUN == "true" ]]; then
      echo "[DRY-RUN] Would remove orphaned temporary worktree directory: $dir"
    else
      echo "Removing orphaned temporary worktree directory: $dir"
      # A scratch clone's .git objects are read-only, so rm -rf alone fails on them:
      # give the owner write access first (chmod -R does not follow symlinks).
      # A removal that still fails must not fail the run.
      chmod -R u+w -- "$dir" 2>/dev/null || true
      rm -rf "$dir" || echo "Warning: could not remove orphaned temporary worktree directory: $dir" >&2
    fi
  done < <(find -H "$GBM_TMP_ROOT" -mindepth 1 -maxdepth 1 -type d -name 'git-branch-maintenance-*' -mmin "+$GBM_ORPHAN_MIN_AGE_MIN" ! -name "git-branch-maintenance-$$" -print0 2>/dev/null)
}

cleanup_tmp_worktree() {
  # Remove worktree and branch (guard against unset variables for early exit)
  if [[ -n ${TMP_WORKTREE:-} ]]; then
    git worktree remove "$TMP_WORKTREE" --force 2>/dev/null || true
  fi
  if [[ -n ${TMP_BRANCH:-} ]]; then
    git branch -D "$TMP_BRANCH" 2>/dev/null || true
  fi
}

# Set trap for cleanup
trap cleanup_tmp_worktree EXIT

# ============================================================================
# Status Functions
# ============================================================================

get_branch_status() {
  local branch="$1"

  local branch_hash
  local base_hash
  branch_hash=$(git rev-parse "$branch" 2>/dev/null)
  base_hash=$(git rev-parse "$BASE_BRANCH" 2>/dev/null)

  if [[ $branch_hash == "$base_hash" ]]; then
    echo "up-to-date"
  elif git merge-base --is-ancestor "$branch_hash" "$base_hash" 2>/dev/null; then
    echo "can-fast-forward"
  elif is_branch_merged "$branch"; then
    echo "merged"
  else
    echo "diverged"
  fi
}

print_branch_status() {
  local branch="$1"
  local status="$2"

  case "$status" in
  fast-forwarded)
    echo "  ✅ Fast-forwarded"
    ;;
  rebased)
    echo "  ✅ Rebased"
    ;;
  deleted)
    echo "  ✅ Deleted"
    ;;
  deleted-with-worktree)
    echo "  ✅ Deleted (with worktree)"
    ;;
  would-deleted)
    echo "  ℹ️  Would delete"
    ;;
  would-deleted-with-worktree)
    echo "  ℹ️  Would delete (with worktree)"
    ;;
  up-to-date)
    echo "  ✅ Up-to-date"
    ;;
  diverged)
    echo "  ⚠️  Diverged from $BASE_BRANCH"
    ;;
  rebase-failed)
    echo "  ⚠️  Rebase failed (conflicts)"
    ;;
  protected-from-deletion)
    echo "  ⚠️  Protected from deletion"
    ;;
  has-worktree)
    echo "  ⚠️  Has worktree, use --delete-merged-worktrees to remove"
    ;;
  delete-failed)
    echo "  ❌ Failed to delete branch/worktree"
    ;;
  skipped-dirty-worktree)
    echo "  ⚠️  Skipped: worktree has uncommitted changes"
    ;;
  not-merged)
    echo "  ⚠️  Not merged into $BASE_BRANCH"
    ;;
  can-fast-forward)
    echo "  ℹ️  Can fast-forward"
    ;;
  merged)
    echo "  ℹ️  Merged into $BASE_BRANCH"
    ;;
  *)
    echo "  ℹ️  Status: $status"
    ;;
  esac
}

# ============================================================================
# Operation Functions
# ============================================================================

try_ff() {
  local branch="$1"
  local worktree_path="$2"

  local branch_hash
  local base_hash
  branch_hash=$(git rev-parse "$branch" 2>/dev/null)
  base_hash=$(git rev-parse "$BASE_BRANCH" 2>/dev/null)

  # Already up-to-date
  if [[ $branch_hash == "$base_hash" ]]; then
    return 0 # up-to-date
  fi

  # Check if can fast-forward
  if ! git merge-base --is-ancestor "$branch_hash" "$base_hash" 2>/dev/null; then
    return 1 # diverged
  fi

  if [[ $DRY_RUN == "true" ]]; then
    echo "  [DRY-RUN] Would fast-forward"
    return 0
  fi

  if [[ -n $worktree_path ]]; then
    # Branch already checked out in worktree - just cd and merge
    if [[ -d $worktree_path ]]; then
      (cd "$worktree_path" && git merge --ff-only "$BASE_BRANCH" 2>/dev/null)
    else
      # Worktree path doesn't exist, treat as not in worktree
      git update-ref "refs/heads/$branch" "$base_hash"
    fi
  else
    # Not in worktree - use update-ref
    git update-ref "refs/heads/$branch" "$base_hash"
  fi

  return 0
}

try_rebase() {
  local branch="$1"
  local worktree_path="$2"

  if [[ $DRY_RUN == "true" ]]; then
    echo "  [DRY-RUN] Would attempt rebase"
    return 0
  fi

  if [[ -n $worktree_path ]]; then
    # Branch already checked out in worktree - cd and rebase
    if [[ -d $worktree_path ]]; then
      (
        cd "$worktree_path"
        set +e
        git rebase --autostash --autosquash "$BASE_BRANCH" 2>/dev/null
        rebase_status=$?
        set -e

        if [[ $rebase_status -ne 0 ]]; then
          git rebase --abort 2>/dev/null || true
          return 1
        fi
        return 0
      )
    else
      # Worktree path doesn't exist, treat as not in worktree
      ensure_tmp_checkout || return 1
      (
        cd "$TMP_WORKTREE"
        git checkout "$branch" 2>/dev/null
        set +e
        git rebase --autostash --autosquash "$BASE_BRANCH" 2>/dev/null
        rebase_status=$?
        set -e

        if [[ $rebase_status -ne 0 ]]; then
          git rebase --abort 2>/dev/null || true
          git checkout "$TMP_BRANCH" 2>/dev/null
          return 1
        fi
        git checkout "$TMP_BRANCH" 2>/dev/null
        return 0
      )
    fi
  else
    # Not in worktree - checkout in tmp-gbm, rebase, return
    ensure_tmp_checkout || return 1
    (
      cd "$TMP_WORKTREE"
      git checkout "$branch" 2>/dev/null
      set +e
      git rebase --autostash --autosquash "$BASE_BRANCH" 2>/dev/null
      rebase_status=$?
      set -e

      if [[ $rebase_status -ne 0 ]]; then
        git rebase --abort 2>/dev/null || true
        git checkout "$TMP_BRANCH" 2>/dev/null
        return 1
      fi
      git checkout "$TMP_BRANCH" 2>/dev/null
      return 0
    )
  fi
}

try_delete_merged() {
  local branch="$1"
  local worktree_path="$2"
  local worktree_remove_status
  local branch_delete_status

  # Check if protected (can ff/rebase but not delete)
  if is_protected_branch "$branch"; then
    return 2 # protected
  fi

  # Check if merged (from the once-per-run merged set).
  if ! is_branch_merged "$branch"; then
    return 3 # not merged
  fi

  if [[ $DRY_RUN == "true" ]]; then
    if [[ -n $worktree_path ]]; then
      if [[ $DELETE_MERGED_WORKTREES == "true" ]] && ! is_protected_worktree "$worktree_path"; then
        echo "  [DRY-RUN] Would delete branch and worktree"
        return 0
      else
        echo "  [DRY-RUN] Would skip (has worktree)"
        return 4 # has worktree, skip (same code as the real path)
      fi
    else
      echo "  [DRY-RUN] Would delete branch"
      return 0
    fi
  fi

  if [[ -n $worktree_path ]]; then
    if [[ $DELETE_MERGED_WORKTREES == "true" ]] && ! is_protected_worktree "$worktree_path"; then
      # Delete worktree and branch. Exit codes are captured explicitly (rather
      # than swallowed) so a real refusal (e.g. git declining to remove a
      # worktree) is reported instead of misreported as success. This
      # function's sole caller always wraps the call in `set +e`, so errexit
      # is already off for this whole function - deliberately not restoring
      # it here before a non-zero `return`: doing so would re-arm -e and the
      # shell would exit immediately on that `return` instead of unwinding
      # back to the caller.
      (cd "$TMP_WORKTREE" && git worktree remove "$worktree_path" --force 2>/dev/null)
      worktree_remove_status=$?
      if [[ $worktree_remove_status -ne 0 ]]; then
        return 5 # worktree removal failed
      fi

      git branch -d "$branch" 2>/dev/null
      branch_delete_status=$?
      if [[ $branch_delete_status -ne 0 ]]; then
        return 5 # worktree removed but branch deletion failed
      fi
      return 0
    else
      return 4 # has worktree, skip
    fi
  else
    # Just delete branch
    (cd "$TMP_WORKTREE" && git branch -d "$branch" 2>/dev/null)
    branch_delete_status=$?
    if [[ $branch_delete_status -ne 0 ]]; then
      return 5 # branch deletion failed
    fi
    return 0
  fi
}

# ============================================================================
# Summary Functions
# ============================================================================

show_summary() {
  echo ""
  echo "📊 Summary:"
  echo ""

  # Show branches that became merged after FF/rebase
  if [[ ${#SUMMARY_MERGED_BRANCHES[@]} -gt 0 ]]; then
    echo "🔄 Branches that became merged (could be deleted):"
    for branch in "${SUMMARY_MERGED_BRANCHES[@]}"; do
      echo "  • $branch"
    done
    echo ""
  fi

  # In a dry run nothing is deleted: the same lists hold what WOULD be deleted.
  local deleted_label="Deleted"
  local deleted_suffix="deleted"
  if [[ $DRY_RUN == "true" ]]; then
    deleted_label="Would delete"
    deleted_suffix="would be deleted"
  fi

  # Show deleted branches
  if [[ ${#SUMMARY_DELETED_BRANCHES[@]} -gt 0 ]]; then
    echo "🗑️  $deleted_label branches:"
    for branch in "${SUMMARY_DELETED_BRANCHES[@]}"; do
      echo "  • $branch"
    done
    echo ""
  fi

  # Show deleted worktrees
  if [[ ${#SUMMARY_DELETED_WORKTREES[@]} -gt 0 ]]; then
    echo "🗑️  $deleted_label worktrees:"
    for worktree in "${SUMMARY_DELETED_WORKTREES[@]}"; do
      echo "  • $worktree"
    done
    echo ""
  fi

  # Show counts
  local merged_count=${#SUMMARY_MERGED_BRANCHES[@]}
  local deleted_count=${#SUMMARY_DELETED_BRANCHES[@]}
  local worktree_count=${#SUMMARY_DELETED_WORKTREES[@]}

  if [[ $merged_count -gt 0 || $deleted_count -gt 0 || $worktree_count -gt 0 ]]; then
    echo "📈 Totals:"
    if [[ $merged_count -gt 0 ]]; then
      echo "  • $merged_count branch(es) became merged"
    fi
    if [[ $deleted_count -gt 0 ]]; then
      echo "  • $deleted_count branch(es) $deleted_suffix"
    fi
    if [[ $worktree_count -gt 0 ]]; then
      echo "  • $worktree_count worktree(s) $deleted_suffix"
    fi
  else
    echo "ℹ️  No branches became merged or were deleted"
  fi
}

# ============================================================================
# Parse Arguments
# ============================================================================

while [[ $# -gt 0 ]]; do
  case $1 in
  --ff)
    DO_FF=true
    ;;
  --rebase)
    DO_REBASE=true
    ;;
  --delete-merged)
    DO_DELETE_MERGED=true
    ;;
  --delete-merged-worktrees)
    DELETE_MERGED_WORKTREES=true
    ;;
  --protect-branch)
    if [[ -z ${2:-} || ${2:-} == --* ]]; then
      echo "Error: --protect-branch requires a branch name argument" >&2
      exit 1
    fi
    PROTECTED_BRANCHES+=("$2")
    shift
    ;;
  --protect-worktree)
    if [[ -z ${2:-} || ${2:-} == --* ]]; then
      echo "Error: --protect-worktree requires a path argument" >&2
      exit 1
    fi
    PROTECTED_WORKTREES+=("$2")
    shift
    ;;
  --dry-run)
    DRY_RUN=true
    ;;
  --remove-orphans-only)
    REMOVE_ORPHANS_ONLY=true
    ;;
  --force)
    FORCE=true
    ;;
  -h | --help)
    show_help
    exit 0
    ;;
  -v | --version)
    show_version
    exit 0
    ;;
  --*)
    echo "Unknown option: $1" >&2
    echo "Use --help for usage information" >&2
    exit 1
    ;;
  *)
    # Not an option, treat as branch name
    SPECIFIC_BRANCHES+=("$1")
    ;;
  esac
  shift
done

# ============================================================================
# Configuration Initialization (after flag parsing)
# ============================================================================

# Initialize protected branches from git config (multi-value)
mapfile -t PROTECTED_BRANCHES_FROM_CONFIG < <(git config --get-all git-branch-maintenance.protectedBranch 2>/dev/null || true)

# Merge config branches with command-line specified branches
if [[ ${#PROTECTED_BRANCHES[@]} -eq 0 ]]; then
  # No command-line branches specified, use config or defaults
  if [[ ${#PROTECTED_BRANCHES_FROM_CONFIG[@]} -gt 0 ]]; then
    PROTECTED_BRANCHES=("${PROTECTED_BRANCHES_FROM_CONFIG[@]}")
  else
    PROTECTED_BRANCHES=("main" "develop")
  fi
else
  # Command-line branches specified, merge with config
  PROTECTED_BRANCHES+=("${PROTECTED_BRANCHES_FROM_CONFIG[@]}")
fi

# Initialize protected worktrees from git config (multi-value) if not specified on command line
if [[ ${#PROTECTED_WORKTREES[@]} -eq 0 ]]; then
  mapfile -t PROTECTED_WORKTREES < <(git config --get-all git-branch-maintenance.protectedWorktree 2>/dev/null || true)
fi

# The primary worktree (the main working tree) is implicitly protected -
# see is_protected_worktree.
declare -A MERGED_SET=()
declare -A MOVED_BRANCHES=()
WORKTREE_LIST=""
load_worktree_list
PRIMARY_WORKTREE=$(get_primary_worktree)

# Base branch for operations
BASE_BRANCH="origin/main"

# Temporary worktree settings
# The pg-gwm standing exceptions for this directory (zrGwmExceptions in the work deployment repo,
# machines/phillipg-mbp-02/default.nix) match /tmp/git-branch-maintenance-* and its contents;
# keep the prefix here and there in agreement.
# GBM_TMP_ROOT (default /tmp) and GBM_ORPHAN_MIN_AGE_MIN (default 1440) exist so
# tests never touch a real /tmp directory; the default root must stay /tmp.
GBM_TMP_ROOT="${GBM_TMP_ROOT:-/tmp}"
GBM_ORPHAN_MIN_AGE_MIN="${GBM_ORPHAN_MIN_AGE_MIN:-1440}"
TMP_WORKTREE="$GBM_TMP_ROOT/git-branch-maintenance-$$"
TMP_BRANCH="tmp-gbm"

# Summary tracking
SUMMARY_MERGED_BRANCHES=()
SUMMARY_DELETED_BRANCHES=()
SUMMARY_DELETED_WORKTREES=()

# ============================================================================
# Main Execution
# ============================================================================

# Callers that skip a full run (for example a pre-filter that finds no merged
# branches) use this to still bound the leak of killed runs' directories.
if [[ $REMOVE_ORPHANS_ONLY == "true" ]]; then
  remove_orphaned_tmp_worktrees
  exit 0
fi

# Validate working directory is clean (if doing operations that modify repo)
if [[ $DO_FF == "true" || $DO_REBASE == "true" || $DO_DELETE_MERGED == "true" ]]; then
  validate_clean_working_dir
fi

# Fetch all remotes
# A refused or failed fetch (for example an unattended launchd run whose
# remote access is blocked) is not fatal: continue with the local remote-tracking
# refs. Stale refs only make fewer branches look merged, so this is safe.
echo "Fetching all remotes..."
# --no-write-commit-graph: the scheduled hourly run must not rewrite the commit
# graph of a large repository on every fetch.
if ! git fetch --all --prune --no-write-commit-graph; then
  echo "Warning: git fetch failed; continuing with local remote-tracking data" >&2
fi

# Remove leftovers of killed earlier runs, then create the temporary worktree
remove_orphaned_tmp_worktrees
echo "Creating temporary worktree..."
create_tmp_worktree

# Merged set, computed once after the fetch and the temporary worktree setup
load_merged_set

echo ""
echo "Processing branches..."
echo ""

# Get branches to process
if [[ ${#SPECIFIC_BRANCHES[@]} -gt 0 ]]; then
  # Process only specified branches
  branches_to_process=("${SPECIFIC_BRANCHES[@]}")
else
  # Process all local branches
  branches_to_process=()
  while read -r branch; do
    branches_to_process+=("$branch")
  done < <(git for-each-ref --format='%(refname:short)' refs/heads)
fi

# Process each branch
for branch in "${branches_to_process[@]}"; do
  # Skip tmp-gbm itself
  [[ $branch == "$TMP_BRANCH" ]] && continue

  echo "Branch: $branch"

  worktree_path=$(get_branch_worktree "$branch")

  # Check if worktree is clean before attempting any operations
  if ! validate_worktree_clean "$worktree_path"; then
    status="skipped-dirty-worktree"
    print_branch_status "$branch" "$status"
    echo ""
    continue
  fi

  status=""

  # Try FF
  if [[ $DO_FF == "true" ]]; then
    set +e
    try_ff "$branch" "$worktree_path"
    ff_result=$?
    set -e
    case $ff_result in
    0)
      # Check if it was actually up-to-date or fast-forwarded
      branch_hash=$(git rev-parse "$branch" 2>/dev/null)
      base_hash=$(git rev-parse "$BASE_BRANCH" 2>/dev/null)
      if [[ $branch_hash == "$base_hash" ]]; then
        status="up-to-date"
      else
        status="fast-forwarded"
      fi
      ;;
    1) status="diverged" ;;
    esac
  fi

  # Check if branch is now merged after FF/rebase operations. The character
  # class matches "*"/"+"/" " - the three prefixes `git branch` uses
  # depending on whether/where the branch is checked out.
  if [[ $status == "fast-forwarded" || $status == "rebased" ]]; then
    mark_branch_moved "$branch"
    if is_branch_merged "$branch"; then
      SUMMARY_MERGED_BRANCHES+=("$branch")
    fi
  fi

  # Try rebase if requested and not already up-to-date
  if [[ $DO_REBASE == "true" && $status != "fast-forwarded" && $status != "up-to-date" ]]; then
    set +e
    try_rebase "$branch" "$worktree_path"
    rebase_result=$?
    set -e
    if [[ $rebase_result -eq 0 ]]; then
      status="rebased"
      # Check if branch is now merged after rebase
      mark_branch_moved "$branch"
      if is_branch_merged "$branch"; then
        SUMMARY_MERGED_BRANCHES+=("$branch")
      fi
    else
      status="rebase-failed"
    fi
  fi

  # Try delete
  if [[ $DO_DELETE_MERGED == "true" ]]; then
    set +e
    try_delete_merged "$branch" "$worktree_path"
    delete_result=$?
    set -e
    case $delete_result in
    0)
      SUMMARY_DELETED_BRANCHES+=("$branch")
      if [[ -n $worktree_path ]]; then
        status="deleted-with-worktree"
        SUMMARY_DELETED_WORKTREES+=("$worktree_path")
      else
        status="deleted"
      fi
      # A dry run deleted nothing: report the would-delete status instead.
      if [[ $DRY_RUN == "true" ]]; then
        status="would-$status"
      fi
      ;;
    2) status="protected-from-deletion" ;;
    3) status="not-merged" ;;
    4) status="has-worktree" ;;
    5) status="delete-failed" ;;
    esac
  fi

  # If no operations specified or status still empty, show current state
  if [[ -z $status ]]; then
    status=$(get_branch_status "$branch")
  fi

  # Print status
  print_branch_status "$branch" "$status"
  echo ""
done

# Show summary
show_summary

echo "✅ Done!"
