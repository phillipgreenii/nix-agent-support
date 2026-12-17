#!/usr/bin/env bash
# check-drain-release-paths.sh: every line that releases a claim (`--assignee ""` or a
# `support-request release` line)
# in the drain artifacts MUST be preceded, within 3 lines, by a release-site marker
#
#   <!-- release-site: pre-isolation|commented|stuck-exit|summary|request-release -->
#
# (a marker at the end of the preceding line counts; a fenced release line measures
# the window from the opening fence, and a marker MUST sit OUTSIDE every fence, because
# plugin-conformance would extract one inside a fence as a command).
#
# Kind rules, judged inside the nearest preceding heading's section:
#   commented      the section (heading to next heading) mentions `pb drain reclaim` or a comment
#   stuck-exit     the section contains `bd comment` before the site
#   pre-isolation  only in the pb drain-beads command
#   summary        only in a section whose heading names Outcomes
# The phrase `leave it parked` near a release is a violation unless its line names a
# section or a file; the dated allow row below keeps today's single occurrence until the
# phase that removes it (inert after P6a).
#
# SCOPE: ONLY the three drain artifacts below. process-handoff, unstick-beads,
# unblock-human-beads and the handoff-triager also contain `--assignee ""` and are NOT
# release sites of this plan. Root: $DRP_ROOT, else the repository root of this script.
#
#   check-drain-release-paths.sh            exit 0 clean, 1 violations, 2 usage/liveness
set -euo pipefail

root="${DRP_ROOT:-$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)}"
pb="$root/claude-marketplace/pb"
# Dated allow rows: file|phrase|removed-by. Delete the row in the phase that removes the text.
ALLOW_LEAVE_PARKED="commands/drain-beads.md|removed by P6a"

scan=("$pb/commands/drain-beads.md")
while IFS= read -r f; do scan+=("$f"); done < <(find "$pb/skills/drain-one" "$pb/skills/drain-stuck" -type f -name '*.md' | sort)
[ -f "$pb/commands/drain-beads.md" ] && [ "${#scan[@]}" -ge 10 ] || {
  echo "check-drain-release-paths: liveness failure: the drain artifacts were not found under $pb" >&2
  exit 2
}

fail=0
sites=0
bad() {
  echo "FAIL: $1" >&2
  fail=1
}

for f in "${scan[@]}"; do
  rel="${f#"$pb"/}"
  mapfile -t L <"$f"
  n=${#L[@]}
  infence=0
  fence_open=0
  heading_line=1
  heading_text=""
  for ((i = 0; i < n; i++)); do
    line="${L[$i]}"
    lno=$((i + 1))
    if [[ $line =~ ^[[:space:]]*\`\`\` ]]; then
      if [ "$infence" = 0 ]; then
        infence=1
        fence_open=$lno
      else
        infence=0
      fi
      continue
    fi
    if [ "$infence" = 0 ] && [[ $line =~ ^#+[[:space:]] ]]; then
      heading_line=$lno
      heading_text="$line"
    fi
    if [[ $line == *"release-site:"* ]] && [ "$infence" = 1 ]; then
      bad "$rel:$lno: a release-site marker inside a fenced block"
    fi
    if [[ $line == *"leave it parked"* ]]; then
      near=0
      for ((k = i - 3; k <= i + 3; k++)); do
        [ "$k" -ge 0 ] && [ "$k" -lt "$n" ] && [[ ${L[$k]} == *'--assignee ""'* ]] && near=1
      done
      if [ "$near" = 1 ] && ! [[ $line == *section* || $line == *.md* ]] && [[ $ALLOW_LEAVE_PARKED != "$rel|"* ]]; then
        bad "$rel:$lno: 'leave it parked' near a release without naming a section or file"
      fi
    fi
    [[ $line == *'--assignee ""'* || $line == *"support-request release"* ]] || continue
    [[ $line == *"release-site:"* ]] && continue
    sites=$((sites + 1))
    anchor=$lno
    [ "$infence" = 1 ] && anchor=$fence_open
    kind=""
    for ((k = anchor - 4; k <= anchor - 2; k++)); do
      [ "$k" -ge 0 ] || continue
      if [[ ${L[$k]} =~ \<!--[[:space:]]release-site:[[:space:]]([a-z-]+)[[:space:]]--\> ]]; then
        kind="${BASH_REMATCH[1]}"
      fi
    done
    if [ -z "$kind" ]; then
      bad "$rel:$lno: release line without a release-site marker within 3 lines"
      continue
    fi
    section="$(printf '%s\n' "${L[@]:$((heading_line - 1)):$((lno - heading_line))}")"
    # The whole section (heading to the next heading), for the `commented` kind.
    send=$n
    for ((k = lno; k < n; k++)); do
      if [[ ${L[$k]} =~ ^#+[[:space:]] ]]; then
        send=$k
        break
      fi
    done
    wholesection="$(printf '%s\n' "${L[@]:$((heading_line - 1)):$((send - heading_line + 1))}")"
    # A marker's own kind word ("commented") MUST NOT satisfy its own check.
    wholesection="${wholesection//<!-- release-site: [a-z-]* -->/}"
    case "$kind" in
    commented)
      [[ $wholesection == *"pb drain reclaim"* || $wholesection == *"comment"* ]] ||
        bad "$rel:$lno: 'commented' site whose section mentions neither 'pb drain reclaim' nor a comment"
      ;;
    stuck-exit)
      [[ $section == *"bd comment"* ]] ||
        bad "$rel:$lno: 'stuck-exit' site with no 'bd comment' earlier in its section"
      ;;
    pre-isolation)
      [ "$rel" = "commands/drain-beads.md" ] ||
        bad "$rel:$lno: 'pre-isolation' is allowed only in the drain-beads command"
      ;;
    summary)
      [[ $heading_text == *Outcomes* ]] ||
        bad "$rel:$lno: 'summary' is allowed only in an Outcomes section"
      ;;
    request-release)
      [[ $line == *"support-request release"* ]] ||
        bad "$rel:$lno: 'request-release' site that is not a support-request release line"
      ;;
    *) bad "$rel:$lno: unknown release-site kind '$kind'" ;;
    esac
  done
done

[ "$sites" -ge 1 ] || {
  echo "check-drain-release-paths: liveness failure: no release site found" >&2
  exit 2
}
[ "$fail" = 0 ] || exit 1
echo "ok: $sites release sites carry a valid marker"
