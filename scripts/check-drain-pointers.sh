#!/usr/bin/env bash
# check-drain-pointers.sh: print every pointer in the pb, beads-lifecycle and
# session-wrapup skill, command and agent text that does not resolve, one
# `<file>|<kind>|<token>` line each (file relative to claude-marketplace/). The caller
# (tests/drain-pointers.bats) subtracts its dated allowlist. Exit 0 when the scan ran;
# exit 2 on a liveness failure (nothing scanned).
#
# Resolved kinds:
#   ref    a `references/<name>.md` token. It resolves against the owning skill's
#          directory (a command or an agent resolves against pb/skills/drain-one), or
#          against ANOTHER skill when that skill is named on the same line or within the
#          3 preceding lines (`<plugin>:<skill>` or "the `<skill>` skill's"), and a
#          `../<skill>/references/<name>.md` path resolves against the owning skill's
#          sibling directory.
#   inst   an installed-plugin path under pgii-marketplaces/<marketplace>/<plugin>/...
#          (resolved as the same path under claude-marketplace/<plugin>/)
#   title  a fixed list of quoted section titles; each must appear in the plugin text
#   rule   a rule id cited in drain-one or drain-stuck text MUST be defined as a bold
#          bullet (the id inside ** **) in a beads-lifecycle file
#
# Override the root with DP_ROOT (a tree holding claude-marketplace/).
set -euo pipefail

root="${DP_ROOT:-$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)}"
mp="$root/claude-marketplace"
TITLES=(
  "Which agent receives a drain dispatch"
  "STAMP REFUSAL"
  "Self-pinned recovery"
  "Stall-phrase check"
  "POST-DEPLOY VERIFICATION GATE"
  "Report statuses (both paths)"
)

files=()
for p in pb beads-lifecycle session-wrapup; do
  [ -d "$mp/$p" ] || continue
  while IFS= read -r f; do files+=("$f"); done < <(find "$mp/$p/skills" "$mp/$p/commands" "$mp/$p/agents" -type f -name '*.md' 2>/dev/null | sort)
done
[ "${#files[@]}" -ge 10 ] || {
  echo "check-drain-pointers: liveness failure: only ${#files[@]} files found under $mp" >&2
  exit 2
}

# Every skill directory, once: plugin/skills/<name>.
mapfile -t SKILLDIRS < <(find "$mp" -mindepth 3 -maxdepth 3 -type d -path '*/skills/*' | sort)

lifecycle_bold="$(find "$mp/beads-lifecycle" -type f -name '*.md' -print0 2>/dev/null | xargs -0 cat 2>/dev/null | grep -Eo '\*\*[^*]+\*\*' || true)"
all_text="$(cat "${files[@]}")"

declare -A seen_rule=()

for f in "${files[@]}"; do
  rel="${f#"$mp"/}"
  if [[ $rel =~ ^([^/]+)/skills/([^/]+)/ ]]; then
    owner="$mp/${BASH_REMATCH[1]}/skills/${BASH_REMATCH[2]}"
  else
    owner="$mp/pb/skills/drain-one"
  fi
  mapfile -t L <"$f"

  while IFS=: read -r lno tok; do
    [ -n "${tok:-}" ] || continue
    i=$((lno - 1))
    name="${tok##*/}"
    ok=0
    if [[ $tok == ../* ]]; then
      sk="${tok#../}"
      sk="${sk%%/*}"
      [ -f "$owner/../$sk/references/$name" ] && ok=1
    else
      [ -f "$owner/references/$name" ] && ok=1
      if [ "$ok" = 0 ]; then
        ctx=""
        for ((k = i > 3 ? i - 3 : 0; k <= i; k++)); do ctx+="${L[$k]} "; done
        for d in "${SKILLDIRS[@]}"; do
          sk="${d##*/skills/}"
          if [[ $ctx == *"$sk"* ]] && [ -f "$d/references/$name" ]; then
            ok=1
            break
          fi
        done
      fi
    fi
    [ "$ok" = 1 ] || echo "$rel|ref|$tok"
  done < <(grep -n -o -E '(\.\./[a-z0-9-]+/)?references/[A-Za-z0-9._-]+\.md' "$f" || true)

  while IFS=: read -r _ tok; do
    [ -n "${tok:-}" ] || continue
    rest="${tok#*pgii-marketplaces/}"
    rest="${rest#*/}"
    [ -f "$mp/$rest" ] || echo "$rel|inst|$tok"
  done < <(grep -n -o -E 'pgii-marketplaces/[A-Za-z0-9._-]+/[a-z-]+/(skills|commands|agents)/[A-Za-z0-9._/-]+\.md' "$f" || true)

  if [[ $rel == pb/skills/drain-one/* || $rel == pb/skills/drain-stuck/* ]]; then
    while IFS=: read -r _ id; do
      [ -n "${id:-}" ] || continue
      [ -z "${seen_rule[$id]:-}" ] || continue
      seen_rule[$id]=1
      # In-shell match: no printf|grep pipeline, so no pipeline exit status can flip it.
      # The haystack is newline-wrapped so a line start/end counts as a boundary.
      if ! [[ $'\n'"$lifecycle_bold"$'\n' =~ [^A-Z0-9-]${id}[^0-9] ]]; then
        echo "$rel|rule|$id"
        # fd 3 is open under bats only: record the facts a future failure needs.
        if { true >&3; } 2>/dev/null; then
          printf 'check-drain-pointers: rule %s flagged in %s: bold_len=%d, regrep_matches=%s\n' \
            "$id" "$rel" "${#lifecycle_bold}" \
            "$(printf '%s\n' "$lifecycle_bold" | grep -Ec "(^|[^A-Z0-9-])${id}([^0-9]|$)" || true)" >&3
        fi
      fi
    done < <(grep -n -o -E '\b(AW|LV|CR|BF|[BDFPWJ])-[0-9]+\b' "$f" || true)
  fi
done

for t in "${TITLES[@]}"; do
  [[ $all_text == *"$t"* ]] || echo "pb|title|$t"
done
exit 0
