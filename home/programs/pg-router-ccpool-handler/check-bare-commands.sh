# shellcheck shell=bash
# check-bare-commands: the build-time check that a command role's payload finds
# every program it runs by bare name on the PATH its pg-wrap spec sets.
# (PATH is set to coreutils by the nix wrapper that prepends this file.)
#
# check-bare-commands --name <role> --payload <program> --dirs <file>
#   [--absent <file>] [--declared <file>] [--require-manifest] [--report <file>]
#
#   --dirs      the spec PATH list D, one directory per line
#   --absent    bareCommandsAbsent, one `<name><TAB><reason>` per line
#   --declared  command.bareCommands, one name per line (each treated as a
#               caller); used only when the payload ships no manifest
#   --report    every non-failing line (UNCHECKED, used exemptions) is also
#               appended here
#
# The rule (design: Role build check):
#   (a) the payload's manifest M exists, else UNCHECKED (a failure only with
#       --require-manifest and no declared list);
#   (b) every caller line resolves in D, or in W of the payload and of every
#       wrapper ancestor, or is named in --absent (its reason is printed);
#   (c) every system line has the four system directories in D;
#   (d) every manifest reached through wrapper lines passes the same rule
#       (depth 4 or less, a visited set); a reached program without a manifest
#       prints UNCHECKED;
#   (e) every @<class> config line prints UNCHECKED (config-supplied: <class>);
#   (f) no --absent entry goes unused.
set -u
set -f

name=""
payload=""
dirsf=""
absentf=""
declaredf=""
report=""
require=0
while [ $# -gt 0 ]; do
  case "$1" in
  --name | --payload | --dirs | --absent | --declared | --report)
    if [ $# -lt 2 ]; then
      echo "check-bare-commands: $1 needs a value" >&2
      exit 2
    fi
    case "$1" in
    --name) name="$2" ;;
    --payload) payload="$2" ;;
    --dirs) dirsf="$2" ;;
    --absent) absentf="$2" ;;
    --declared) declaredf="$2" ;;
    --report) report="$2" ;;
    esac
    shift 2
    ;;
  --require-manifest)
    require=1
    shift
    ;;
  *)
    echo "check-bare-commands: unknown argument: $1" >&2
    exit 2
    ;;
  esac
done
if [ -z "$name" ] || [ -z "$payload" ] || [ -z "$dirsf" ]; then
  echo "check-bare-commands: --name, --payload and --dirs are required" >&2
  exit 2
fi

maxdepth=4
failed=0
declare -A absent_reason=()
declare -A absent_used=()
declare -A seen=()
dirs=()
while IFS= read -r d || [ -n "$d" ]; do
  [ -n "$d" ] && dirs+=("$d")
done <"$dirsf"
dirs_joined=""
for d in "${dirs[@]+"${dirs[@]}"}"; do
  dirs_joined="${dirs_joined:+$dirs_joined:}$d"
done
if [ -n "$absentf" ]; then
  while IFS=$'\t' read -r n r || [ -n "$n" ]; do
    [ -n "$n" ] && absent_reason[$n]="$r"
  done <"$absentf"
fi

if [ -n "$report" ]; then : >>"$report"; fi
say() {
  printf '%s\n' "$*"
  if [ -n "$report" ]; then printf '%s\n' "$*" >>"$report"; fi
}
bad() {
  printf '%s\n' "$*" >&2
  failed=1
}

# resolves_in <name> <colon-joined dirs>: print the first directory holding an
# executable file <dir>/<name>.
resolves_in() {
  local d
  local IFS=:
  for d in $2; do
    if [ -n "$d" ] && [ -f "$d/$1" ] && [ -x "$d/$1" ]; then
      printf '%s' "$d"
      return 0
    fi
  done
  return 1
}

has_system_dirs() {
  local want have found
  for want in /usr/bin /bin /usr/sbin /sbin; do
    found=0
    for have in "${dirs[@]+"${dirs[@]}"}"; do
      [ "$have" = "$want" ] && found=1
    done
    [ "$found" = 1 ] || return 1
  done
}

# walk <program> <manifest> <depth> <ancestor W, colon-joined>
walk() {
  local prog="$1" man="$2" depth="$3" anc="$4"
  local base pf w chain n cls rest q sub
  base="$(basename "$prog")"
  pf="$(dirname "$(dirname "$prog")")/share/bare-commands/$base.path"
  w=""
  if [ -f "$pf" ]; then w="$(cat "$pf")"; fi
  chain="$w"
  if [ -n "$anc" ]; then chain="${w:+$w:}$anc"; fi
  seen[$prog]=1
  while read -r n cls rest || [ -n "$n" ]; do
    case "$n" in
    "" | "#"*) continue ;;
    "@"*)
      say "UNCHECKED (config-supplied: ${n#@})"
      continue
      ;;
    esac
    case "$cls" in
    caller)
      if resolves_in "$n" "$dirs_joined" >/dev/null || resolves_in "$n" "$chain" >/dev/null; then
        :
      elif [ -n "${absent_reason[$n]+x}" ]; then
        absent_used[$n]=1
        say "$name: $prog: bare command '$n' is not on its spec PATH, allowed by bareCommandsAbsent: ${absent_reason[$n]}"
      else
        bad "$name: $prog names bare command '$n' (caller), not on its spec PATH"
      fi
      ;;
    system)
      if ! has_system_dirs; then
        bad "$name: $prog names bare command '$n' (system), not on its spec PATH"
      fi
      ;;
    wrapper)
      if ! q="$(resolves_in "$n" "$w")"; then
        bad "$name: $prog names bare command '$n' (wrapper), not on its spec PATH"
        continue
      fi
      sub="$q/$n"
      if [ -n "${seen[$sub]+x}" ]; then continue; fi
      if [ $((depth + 1)) -gt "$maxdepth" ]; then
        bad "$name: $prog: wrapper chain through '$n' is deeper than $maxdepth"
        continue
      fi
      local subman
      subman="$(dirname "$(dirname "$sub")")/share/bare-commands/$n.txt"
      if [ -f "$subman" ]; then
        walk "$sub" "$subman" $((depth + 1)) "$chain"
      else
        say "UNCHECKED: $name: $sub ships no bare-command manifest"
      fi
      ;;
    *)
      bad "$name: $man: line for '$n' has unknown supplier '$cls'"
      ;;
    esac
  done <"$man"
}

manifest="$(dirname "$(dirname "$payload")")/share/bare-commands/$(basename "$payload").txt"
if [ -f "$manifest" ]; then
  walk "$payload" "$manifest" 0 ""
else
  declared_man=""
  if [ -n "$declaredf" ] && [ -s "$declaredf" ]; then
    declared_man="$(mktemp)"
    while IFS= read -r n || [ -n "$n" ]; do
      [ -n "$n" ] && printf '%s caller\n' "$n"
    done <"$declaredf" >"$declared_man"
  fi
  if [ -n "$declared_man" ]; then
    walk "$payload" "$declared_man" 0 ""
    rm -f "$declared_man"
  else
    say "UNCHECKED: $name: $payload ships no bare-command manifest"
    if [ "$require" = 1 ]; then
      bad "$name: $payload ships no bare-command manifest and none is declared (bareCommands.requireManifest is set)"
    fi
  fi
fi

for n in "${!absent_reason[@]}"; do
  if [ -z "${absent_used[$n]+x}" ]; then
    bad "$name: bareCommandsAbsent entry '$n' is unused (stale): no reached caller line names it, or it resolves on the PATH"
  fi
done
exit "$failed"
