#!/usr/bin/env bash
# measure-drain-context.sh: read-only context measurements over one Claude Code
# transcript (JSONL) of a drain session. jq only; no network; never writes.
#
#   measure-drain-context.sh <transcript.jsonl> [--per-bead] [--reads-before-mutations]
#
# Points (main-thread assistant messages only; a message with isSidechain true is
# ignored). ctx(A) = input_tokens + cache_creation_input_tokens + cache_read_input_tokens.
#   harness      ctx of the very first assistant message
#   C1           ctx of the message that CONTAINS the first `pb drain claim-next` call
#   C2           ctx of the next main-thread assistant message
#   D1           ctx of the first assistant message after the pb:drain-one Skill call
#   C3           ctx of the message that contains the SECOND claim-next call ("none" if absent)
#   bead1_delta  C3 - C2 ("none" when C3 is none)
# Output is key=value, one per line.
#
# --per-bead: for each bead (the span from one claim-next message to the next) the ctx
#   delta of every reference Read and every subagent dispatch (the ctx of the next
#   message minus the ctx of the message that issued it), plus totals.
# --reads-before-mutations: a mutating command (bd create, update, close, comment,
#   label, defer, dep, reopen; pb drain claim-next, release, reclaim, stamp-refuse) in
#   the main thread needs, before the first mutation at all, a beads-lifecycle Skill
#   call, and, before the first mutation of each class, a Read of that class's
#   reference file. Exempt from the release-or-close class (as the beads-lifecycle
#   trigger table exempts them): a release that only clears the claim (no label,
#   --defer or deferred status), and a `bd close <id>` preceded in the transcript by
#   a `pb drain verify-landed`, `git merge-base --is-ancestor` or `pg-git-lander land`
#   call since the last `pb drain claim-next` (the verb takes a sha, never a bead id, so the
#   bead's span is the match; a verification before an earlier claim does not count). A
#   reference also counts as read when a Bash `cat`, `head`, `bat`, `less` or `sed -n` of
#   its file precedes the mutation (sessions read references that way). Prints `violation <class> <command-index>` and exits 1 when any.
set -euo pipefail

usage() {
  echo "usage: measure-drain-context.sh <transcript.jsonl> [--per-bead] [--reads-before-mutations]" >&2
  exit 2
}

[ $# -ge 1 ] || usage
transcript="$1"
shift
per_bead=0
rbm=0
for a in "$@"; do
  case "$a" in
  --per-bead) per_bead=1 ;;
  --reads-before-mutations) rbm=1 ;;
  *) usage ;;
  esac
done
[ -r "$transcript" ] || {
  echo "measure-drain-context: cannot read $transcript" >&2
  exit 2
}

read -r -d '' PROG <<'JQ' || true
def ctx: (.message.usage // {}) | ((.input_tokens // 0) + (.cache_creation_input_tokens // 0) + (.cache_read_input_tokens // 0));
def blocks: (.message.content | if type == "array" then . else [] end);
def uses: [blocks[] | select(.type == "tool_use")];
def bashcmds: [uses[] | select(.name == "Bash") | (.input.command // "")];
[ .[] | select(.type == "assistant" and (.isSidechain != true) and (.message.usage != null)) ] as $A
| ($A | length) as $n
| [ range(0; $n) | select($A[.] | bashcmds | any(test("pb drain claim-next"))) ] as $claims
| [ range(0; $n) | select($A[.] | uses | any(.name == "Skill" and ((.input.skill // "") | test("drain-one$")))) ] as $d1src
| def at($i): if $i < $n then ($A[$i] | ctx) else null end;
  def show($v): if $v == null then "none" else ($v | tostring) end;
  (if $mode == "points" then
     ( "harness=" + show(at(0)),
       "C1=" + show(if ($claims | length) > 0 then at($claims[0]) else null end),
       "C2=" + show(if ($claims | length) > 0 then at($claims[0] + 1) else null end),
       "D1=" + show(if ($d1src | length) > 0 then at($d1src[0] + 1) else null end),
       "C3=" + show(if ($claims | length) > 1 then at($claims[1]) else null end),
       "bead1_delta=" + show(if ($claims | length) > 1 and at($claims[0] + 1) != null then (at($claims[1]) - at($claims[0] + 1)) else null end) )
   elif $mode == "perbead" then
     ( range(0; $claims | length) as $k
       | $claims[$k] as $s
       | (if $k + 1 < ($claims | length) then $claims[$k + 1] else $n end) as $e
       | [ range($s; $e)
           | . as $j
           | $A[$j] | uses[]
           | select((.name == "Read" and ((.input.file_path // "") | test("/references/"))) or .name == "Agent" or .name == "Task")
           | { kind: (if .name == "Read" then "read" else "subagent" end),
               what: (if .name == "Read" then .input.file_path else (.input.description // .input.subagent_type // "dispatch") end),
               delta: (if $j + 1 < $n then (at($j + 1) - at($j)) else 0 end) } ] as $items
       | ($items[] | "bead \($k + 1) \(.kind) \(.what) delta=\(.delta)"),
         "bead \($k + 1) total_read_delta=\([$items[] | select(.kind == "read") | .delta] | add // 0) total_subagent_delta=\([$items[] | select(.kind == "subagent") | .delta] | add // 0)" )
   else
     ( [ range(0; $n) as $j | $A[$j] | uses[] | { name: .name, cmd: (.input.command // ""), skill: (.input.skill // ""), path: (.input.file_path // "") } ] as $ev
       | [ $ev | to_entries[] | .key as $i | .value | select(.name == "Bash" and (.cmd | test("\\bbd (create|update|close|comment|comments add|label|defer|dep|reopen)\\b|pb drain (claim-next|release|reclaim|stamp-refuse)"))) | { i: $i, cmd: .cmd } ] as $muts
       | def verified($c; $i): ([ $ev | to_entries[] | select(.key < $i and .value.name == "Bash" and (.value.cmd | test("pb drain claim-next"))) | .key ] | max // -1) as $since
                                | ($c | test("bd close")) and ([ $ev | to_entries[] | select(.key > $since and .key < $i and .value.name == "Bash" and (.value.cmd | test("pb drain verify-landed|merge-base --is-ancestor|pg-git-lander land"))) ] | length > 0);
         def classes($c; $i): [ (if ($c | test("worktree-review")) then "worktree-review" else empty end),
                            (if ($c | test("--add-label[ =]\\S*escalated")) then "escalate" else empty end),
                            (if ($c | test("--defer|--status deferred|bd defer")) then "park-or-defer" else empty end),
                            (if ($c | test("--add-label[ =]\\S*human|bd dep ")) then "human-or-dep" else empty end),
                            (if (($c | test("bd close")) and (verified($c; $i) | not))
                                or (($c | test("--status open.*--assignee|--assignee.*--status open")) and ($c | test("--add-label|--remove-label|--defer|--status deferred")))
                             then "release-or-close" else empty end) ];
         def file($cl): {"park-or-defer": "blocker-modeling.md", "human-or-dep": "blocker-modeling.md", "escalate": "escalation-labels.md", "release-or-close": "premise-freshness.md", "worktree-review": "worktree-review.md"}[$cl];
         def readbefore($i; $f): [ $ev | to_entries[] | select(.key < $i and ((.value.name == "Read" and (.value.path | endswith("/" + $f))) or (.value.name == "Bash" and (.value.cmd | contains($f)) and (.value.cmd | test("(^|[;&| ])(cat|head|bat|less|sed -n) "))))) ] | length > 0;
         def skillbefore($i): [ $ev | to_entries[] | select(.key < $i and .value.name == "Skill" and (.value.skill | test("beads-lifecycle"))) ] | length > 0;
         ( if ($muts | length) > 0 and ((skillbefore($muts[0].i)) | not) then "violation lifecycle-skill \($muts[0].i)" else empty end ),
         ( ["worktree-review", "escalate", "park-or-defer", "human-or-dep", "release-or-close"][] as $cl
           | ([ $muts[] | select(classes(.cmd; .i) | index($cl)) ] | first // null) as $m
           | select($m != null)
           | select((readbefore($m.i; file($cl))) | not)
           | "violation \($cl) \($m.i)" ) )
   end)
JQ

jq -r -s --arg mode points "$PROG" "$transcript"
[ "$per_bead" = 0 ] || jq -r -s --arg mode perbead "$PROG" "$transcript"
if [ "$rbm" = 1 ]; then
  viol="$(jq -r -s --arg mode rbm "$PROG" "$transcript")"
  if [ -n "$viol" ]; then
    printf '%s\n' "$viol"
    exit 1
  fi
fi
