# shellcheck shell=bash disable=SC2154
# The home-commit job: commits the changes under the tracked paths of a git directory (HOME_COMMIT_DIR,
# the paths in HOME_COMMIT_PATHS, one per line) with a message that lists the changed files, so the
# git history of the directory is the review trail for the agent's own edits. It never wakes the
# model (the last line is always the quiet gate) and the agent gets no git allowance. Paths the
# repository's .gitignore excludes are never added. Nothing changed means no commit.
dir="$HOME_COMMIT_DIR"
[ -n "$dir" ] && [ -d "$dir" ] || {
  echo "home-commit: no such directory: $dir" >&2
  exit 1
}
git -C "$dir" rev-parse --git-dir >/dev/null 2>&1 || {
  echo "home-commit: not a git repository: $dir" >&2
  exit 1
}
paths=()
while IFS= read -r p; do
  [ -n "$p" ] || continue
  # a path that exists, or that the repository still tracks (a deleted file is a change)
  if [ -n "$(git -C "$dir" ls-files -- "$p")" ]; then
    paths+=("$p")
  elif [ -e "$dir/$p" ] && ! git -C "$dir" check-ignore -q -- "$p"; then
    paths+=("$p")
  fi
done <<<"$HOME_COMMIT_PATHS"
if [ "${#paths[@]}" -gt 0 ]; then
  git -C "$dir" add -A -- "${paths[@]}" || exit $?
  mapfile -t files < <(git -C "$dir" diff --cached --name-only -- "${paths[@]}")
  if [ "${#files[@]}" -gt 0 ]; then
    changed="$(printf '%s\n' "${files[@]}")"
    msg="$(printf 'Record changes under tracked paths\n\n%s\n' "$(sed 's/^/- /' <<<"$changed")")"
    git -C "$dir" \
      -c user.name=hermes-home-commit -c user.email=hermes-home-commit@localhost \
      -c commit.gpgsign=false \
      commit --quiet --no-verify -m "$msg" -- "${files[@]}" >/dev/null || exit $?
  fi
fi
echo '{"wakeAgent": false}'
