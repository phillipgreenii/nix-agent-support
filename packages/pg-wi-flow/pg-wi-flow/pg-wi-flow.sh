# shellcheck shell=bash

# nix build already sources pg-wi-flow.bash (and, transitively, the three
# lib/ libraries it guards-sources) ahead of this body (mkBashScript's
# hasSupportBash injection); this guard only fires for a raw `bash
# pg-wi-flow.sh` run (e.g. local bats, or an interactive checkout run)
# where nothing has sourced it yet.
if ! declare -F pgwf_cmd_query >/dev/null 2>&1; then
  # shellcheck disable=SC1091 # sibling file, resolved at source time
  source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/pg-wi-flow.bash"
fi

show_help() {
  cat <<'HELP'
pg-wi-flow: bead-workflow CLI framework

Usage: pg-wi-flow COMMAND [ARGS...]

Packet tc-9ddu3.1.1 implements the read/reservation core: query, list,
next, claim, release. Packet tc-9ddu3.1.2 adds the render engine:
context, explain, history, duplicates, docs. tc-9ddu3.1.3 adds the
item-content and stage-transition write verbs: annotate, record-verdict,
round, advance, create-child, merge, close, close-duplicate. tc-9ddu3.1.4
adds the attention-axis write verbs: escalate, resolve.

Commands:
  query [--stage S]... [--attended]
      Print the fully built bd filter set for the requested query shape,
      one flag/value per line.

  list [--stage S]... [--attended] [--questions] [--unpooled]
       [--stale --days N | --stale --reserved-hours H]
      Print (as a JSON array) the items the query would admit, or one of
      the special --unpooled/--stale views. Query rows carry wi_class;
      a container row also carries wi_open_children and wi_waiting (true
      when none of its open children is ready).

  next [--stage S]... [--attended | --questions] | next --id ID
      Reserve the next claimable item, printing "ID STAGE WORKFLOW" or
      "none". An item with children is a container, with or without the
      container label: its highest-ranked ready descendant is reserved, or
      the container itself, at its workflow's closing stage, once all its
      children are closed. With --id,
      scopes to exactly that one bead instead of the general ready set
      (--stage is accepted but ignored in that mode); never claims any
      other bead.
      With --attended (or --questions, the same query), reserves from the
      attention query instead: items labeled human (questions and legacy
      human items); no stage work is ever reserved.

  claim ID
      Transfer a reservation to the caller's identity, printing
      "ID STAGE WORKFLOW" followed by the full assembled prompt.

  release ID
      Release ID, clearing the assignee in the same call as the status
      change.

  context [--render] ID [--role reviewer --concern C | --role researcher --gap G]
      Classify ID and resolve its kind/instructions/checklist/concerns/
      duplicates/applicable docs/lessons/premise/siblings/workflow.
      Without --render, prints WI_* lines; with --render, prints the fully
      assembled prompt.

  explain ID
      Classification, stage, workflow, kind, component, premise state,
      open questions, round count, and the current holder.

  history ID
      The verdict and round trail (wi_verdict_r<round>_<concern> records).

  duplicates ID
      Title/key-term duplicate candidates plus same-component related
      candidates.

  docs ID
      The applicable-docs candidate search on its own.

  annotate ID [--kind K] [--component C] [--premise P] [--acceptance T]
           [--append-description T] [--append-notes T] [--design T]
           [--worktree PATH]
      The only way to write item content. Flags are combinable in one
      call.

  record-verdict ID --concern C --json <file|->
      Run by a reviewer leaf; records C's verdict for the current round in
      item metadata. Stdin allowed via "-".

  round ID
      Reads every verdict recorded for the current round, merges them,
      increments the round counter, and prints the merged verdict (ready,
      gaps, blocked, "duplicate ID", or "related IDs") plus
      WI_MUST_ESCALATE=true when the counter reaches iteration_bound
      without ready.

  advance ID --to STAGE [--reason TEXT]
      Validates the target stage exists in ID's workflow (a move to a
      lower-order stage requires --reason), swaps the stage label, and
      adds the container label if ID has any children. Never creates a
      land bead.

  create-child PARENT --title T [--kind K] [--stage S]
               [--blocked-by ID]... [--description T]
      New child at the workflow's entry stage (or --stage, validated
      against the child's inherited workflow). PARENT gains the container
      label in the same call and stays open. Each --blocked-by adds a
      blocking edge from the child to ID (repeatable). When an ID is PARENT
      itself, the new bead is a SIBLING of PARENT (PARENT's own parent, or
      none) joined by the blocks edge only, and PARENT is not labeled
      container. A --kind land bead copies wi_worktree from its --blocked-by
      items when they all carry the same value.

  merge ID... --into SURVIVOR
      Closes each listed ID as a duplicate of SURVIVOR with related
      links; SURVIVOR gets a note listing the merged symptoms.

  close ID --reason TEXT [--trace "BULLET=DISPOSITION"]...
      Closes ID. With --trace, refuses unless every bullet parsed from
      ID's description has a disposition (an existing id, a plain label,
      or "filed:TITLE" to file a new entry-stage item).

  close-duplicate ID --of OF
      Refuses unless ID is newer than OF and OF is open on a fresh read;
      adds a related link.

  escalate ID [--question T --trigger t]... [--concern NAME]
      With --question/--trigger pairs: ID is the blocked work item.
      Computes a fingerprint per pair; reuses an OPEN question already
      carrying it (blocking edge added, nothing created) or creates a new
      question (labeled question+escalated+the trigger) that blocks ID;
      the question is NOT a bd child of ID (bd refuses a parent blocked by
      its own child) -- its "originating_item" metadata names ID instead,
      and context follows that link as the question's parent. With no
      --question at all: ID must already be a question -- bumps it from
      escalated to human + attention in one update (the resolver could not
      settle it).
      --concern NAME records the originating concern (for example
      destructive-actions) in the question's "originating_concern"
      metadata; an already-open reused question with none recorded adopts
      it.

  resolve ID (--decision D --rationale R [--authorizing-doc PATH] | --answer A |
             --abandon --reason-code r | --defer d)
      Exactly one outcome. --decision/--answer record and close (the
      parent resumes); --decision, --answer and --abandon refuse a
      q:intent question unless the actor's role is main (--defer is
      unguarded). Approving (--decision) a question whose
      originating concern is destructive-actions WITHOUT --authorizing-doc
      files one kind:docs follow-up under each parent it blocked (never
      refuses); WITH --authorizing-doc (a repo path, not checked) it files
      none. --abandon --reason-code
      <moot-premise|superseded|wont-do|duplicate> records and closes;
      moot-premise also files a groom-stage follow-up; if this was the
      parent's last open blocker, the parent is closed too. --defer defers.
      A legacy human item (not a question) is accepted too: --answer
      appends to notes, removes human, releases; --abandon closes; --defer
      defers.

Global options (before COMMAND):
  --actor NAME   Explicit actor override. Accepted ONLY outside Claude
                 Code (refused when PG_WI_FLOW_IDENT is already set --
                 inside Claude Code the actor always composes from
                 PG_WI_FLOW_IDENT plus the item's stage).
  -h, --help     Show this help message
  -v, --version  Show version information

Report bugs to: <https://github.com/phillipgreenii/phillipgreenii-nix-agent-support/issues>
HELP
}

case "${1:-}" in
-h | --help)
  show_help
  exit 0
  ;;
esac

while [[ $# -gt 0 ]]; do
  case "$1" in
  --actor)
    if [[ -n ${PG_WI_FLOW_IDENT:-} ]]; then
      echo "pg-wi-flow: --actor is not accepted inside Claude Code (PG_WI_FLOW_IDENT is set); the actor composes from the environment" >&2
      exit 1
    fi
    # shellcheck disable=SC2034 # consumed by pg-wi-flow.bash's pgwf_current_actor
    PGWF_EXPLICIT_ACTOR="$2"
    shift 2
    ;;
  --)
    shift
    break
    ;;
  -*)
    echo "pg-wi-flow: unknown option: $1" >&2
    exit 1
    ;;
  *)
    break
    ;;
  esac
done

if [[ $# -lt 1 ]]; then
  echo "pg-wi-flow: missing COMMAND" >&2
  show_help >&2
  exit 1
fi

command="$1"
shift

case "$command" in
query)
  pgwf_cmd_query "$@"
  ;;
list)
  pgwf_cmd_list "$@"
  ;;
next)
  pgwf_cmd_next "$@"
  ;;
claim)
  pgwf_cmd_claim "$@"
  ;;
release)
  pgwf_cmd_release "$@"
  ;;
context)
  pgwf_context_cmd "$@"
  ;;
explain)
  pgwf_cmd_explain "$@"
  ;;
history)
  pgwf_cmd_history "$@"
  ;;
duplicates)
  pgwf_cmd_duplicates "$@"
  ;;
docs)
  pgwf_cmd_docs "$@"
  ;;
annotate)
  pgwf_cmd_annotate "$@"
  ;;
record-verdict)
  pgwf_cmd_record_verdict "$@"
  ;;
round)
  pgwf_cmd_round "$@"
  ;;
advance)
  pgwf_cmd_advance "$@"
  ;;
create-child)
  pgwf_cmd_create_child "$@"
  ;;
merge)
  pgwf_cmd_merge "$@"
  ;;
close)
  pgwf_cmd_close "$@"
  ;;
close-duplicate)
  pgwf_cmd_close_duplicate "$@"
  ;;
escalate)
  pgwf_cmd_escalate "$@"
  ;;
resolve)
  pgwf_cmd_resolve "$@"
  ;;
*)
  echo "pg-wi-flow: unknown command: $command" >&2
  show_help >&2
  exit 1
  ;;
esac
