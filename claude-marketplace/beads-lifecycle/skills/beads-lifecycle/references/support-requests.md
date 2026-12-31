# Support-request rules: responder side (SR-1 to SR-8) and filing side (SR-9 to SR-13)

A support-request is a bead of type `support-request` that blocks the work bead whose agent could
not continue. It carries `kind` (`question`, `action`, `fault`), `resolution` (`answered`, `done`,
`declined`, `withdrawn`), `responder` (`agent`, `triager`, `operator`) and `filed_by`. The work
bead lists the responses it has absorbed in `folded_requests`. Every write below goes through the
`support-request` helper, which prints `outcome=<word>` as its first line; branch on that word.

**SR-1 (the fold check at take-up).** Before any other work, an agent MUST check for responses it
has not folded, at each of these points: when it claims a bead, when bead grooming starts on one
(grooming never claims), when a triager is dispatched on a request, and before a request is put to
the operator. A fold count above 0 or `fold=unknown` as the last pair of the claimed line of
`pb drain show --probe` or `pb drain claim-next`, or a count above 0 from `support-request
pending --bead <id>`, means fold first. `outcome=unregistered` from `pending` means the type is not
registered and no request can exist: proceed. A request waiting on a context request folds that
answer into the request first (SR-4).

**SR-2 (what is folded).** Fold each response by how the request ended:

- `answered` and `done`: fold the response and anything reported back.
- A request closed with no `resolution` is read as `answered`; fold its close reason.
- `declined`: fold it as a decision. The notes line records the refusal and its reason, and the
  agent looks for another way. When there is none, the agent files a new support-request that
  describes the situation (what was asked, why it was refused, that no way forward is seen), not
  the refused ask again. An agent never closes a work bead because a request was refused.
- `withdrawn`: carries no response and is not counted as waiting; nothing is folded.

**SR-3 (a fold is judgment).** The response may change the acceptance criteria or design, call for
the bead to be rewritten, split or closed, or leave it as it was. Make the change the response
calls for, rewrite the description's statement of intent only when the intent itself changed, and
add exactly one line to the bead's notes:

`Folded <request-id> (<resolution>, <responder>): <decision>`

Never paste the exchange into the bead: after the fold it states the work as it now stands. Then
record the fold with `support-request fold --bead <id> --request <request-id>`. The helper records
that a fold happened and never performs one.

**SR-4 (folding a context answer into a request).** Rewrite the request's body with `support-request
amend --replace` so that it stands alone again, and record the fold on the request as in SR-3. The
fold may instead end in a withdrawal of the request or a hand-up. A refused context request is
folded as a decision: respond with what you have, or hand up. A withdrawn one carries nothing.

**SR-5 (responding).** An agent that claims an unlabeled request MUST respond and MUST NOT
implement: it answers the question, performs the action or diagnoses the fault, then closes the
request with `support-request respond` (`responder` `agent`). Who may use which verb:

| Verb        | Agent responder                             | Triager                                    | Operator      |
| ----------- | ------------------------------------------- | ------------------------------------------ | ------------- |
| respond     | Yes                                         | Yes                                        | Yes           |
| ask-context | Yes                                         | Yes                                        | Yes           |
| hand-up     | Yes                                         | Yes                                        | No rung above |
| decline     | No: it hands up                             | No: it hands up                            | Yes           |
| send-back   | No                                          | Yes                                        | Yes           |
| not-now     | No: it hands up                             | Yes, within the limits on automated defers | Yes           |
| cancel-work | Only for a moot premise (the existing exit) | Only when the evidence shows it moot/done  | Yes           |

Only the operator declines; a responder that would refuse hands the request up with its reasoning,
and one that knows the answer is "do it differently" gives that as a response. A request is sent
back at most once: one whose body already carries a send-back note MUST NOT be sent back again, so
the responder responds or hands it up. The triager MUST NOT answer the same matter twice: a request
that follows up a triager response goes to the operator (read who responded from the closed
request's `responder`, not from its rung label).

**SR-6 (missing context).** A responder that cannot respond for lack of context files a `question`
with `support-request ask-context`, which blocks the request and states exactly what is missing. It
carries no label by default, so an ordinary agent claims it; the responder MAY choose another rung.
A responder that holds a claim on the request releases it afterwards with `support-request
release`, so the request is offered again once the context request closes.

**SR-7 (closing a work bead with an open request).** A work bead that has an open support-request
blocker MUST be closed through `support-request cancel-work`, never a plain `bd close`: it
withdraws, deepest first, each open request that blocks no other open bead, then closes the work
bead, and forces the close only when a shared request stays open. A plain close fails because `bd`
refuses to close a bead an open blocker still blocks.

**SR-8 (a session without the helper).** A session that has no `support-request` command, or is
denied it, cannot respond or record a fold, so it MUST NOT claim a request. A request it claimed
is released at once (`bd update <id> --status open --assignee ""`) and skipped for the rest of the
session. A work bead it claimed that has a closed support-request blocker whose `resolution` is not
`withdrawn` and whose id is not in the bead's `folded_requests` is released the same way and
skipped, because working it would be working without the answer. `bd` alone answers the check:
`bd dep list <id> --type blocks --json` lists the blockers (keep the closed ones of type
`support-request`), `bd show <request-id> --json` gives each one's `resolution`, and `bd show <id>
--json` gives the bead's `folded_requests`. A router worker, which remembers nothing between
dispatches, makes both checks before it claims and ends without claiming.

**SR-9 (before filing).** An agent that cannot finish a claimed bead MUST first run the freshness
probes (F-1) and take the mechanical exits that apply: a moot premise closes, a bead blocker
becomes an edge (D-2), finished work that will not land becomes a landing bead, a live external
event becomes a defer (D-10). Only what remains is filed. It MUST then list every request ever
filed for the bead, open and closed, with `support-request list --bead <id>`, and MUST NOT file an
ask an earlier request already made. When the context has changed, the new body says what the
earlier request asked, what the response was and what changed. A `withdrawn` request does not
count as asked: the ask may be filed again.

**SR-10 (one ask per request).** File one request per ask, so several asks are several requests:
`support-request file --blocks <bead-id> --kind question|action|fault`, with the text read from
files. Before filing, look for an open request that already asks the same thing
(`support-request open`); when one does, add the bead to it with `support-request add-bead
--request <id> --bead <bead-id>` and amend only what the bead's own situation adds, instead of
filing a duplicate. A `question` SHOULD list options with pros and cons and a recommendation. An
`action` MUST give exact steps, where to run them, what success looks like and what to report. A
`fault` MUST carry what was tried, the freshness-probe line, any precondition and its key, and
where the work is preserved. The context is scoped to the ask: a responder MUST be able to respond
without opening another bead, so the body copies in the part of the situation the response depends
on, names the work bead only as a reference, and never says "the comments above".

**SR-11 (the rung).** The filer chooses the rung by judgment. It SHOULD prefer `escalated`, MAY file
with no label when another agent with fresh context, time or access could respond, and MAY go
straight to `human` when a person is required. "A person is required" means a MAJOR step (DEC-1)
awaiting his answer, a fact or intent only he has, or an operator-only action. An approver or
classifier denial SHOULD NOT be filed at all when the repository's documented-alternatives list has
an entry for it, and otherwise SHOULD go on `escalated`. If your loaded rules have no DEC section,
judge "a person is required" as before. `human` is written only through the helper and only
on a request, never on the work bead with a label flag. The filer passes the labels its tracker
requires. The work bead gets no label and no stop text: no comment and no description change.

**SR-12 (releasing, and the next stop).** Release the work bead with `support-request release --bead
<id>` after every edge exists and has been read back; it releases only when the bead has an open
blocking edge, otherwise the agent keeps the claim, folds the responses (SR-2) and continues. A
session never claims a request it filed: it skips each id it filed for the rest of the session
through its claim step's skip option. A response that does not settle the matter becomes a new
request that carries the earlier response and why it did not apply; when the earlier request's
`responder` is `triager` (read it from the closed request, not from its rung label), the new
request goes to the operator with `human`. A refusal that leaves no way forward becomes a new
request that describes the situation (SR-2), not the refused ask again.

**SR-13 (the degraded exit).** When the helper refuses because the type is not registered (name the
runbook the line carries), when filing failed, or when the helper is absent or denied, the agent
withdraws what it filed for the stop as far as it can and then writes ONE comment with the findings,
every ask and each id the helper reported as stranded, and ONE `bd update` that adds `escalated` to
the work bead and releases the claim (`--add-label escalated --status open --assignee ""`, B-1 to
B-3). This is the only case in which an agent labels a work bead, and it stays after the rollout.

**SR-14 (a ruling, not a request).** For a MINOR decision that you settle yourself, record a ruling
instead of filing a request. Write the body to a file as `Ruling: <what> — <why> — <cost if wrong>`
lines, then record it in one call as a closed `decision` bead labelled `ruling`, with a
`discovered-from` edge to the work bead (that edge type does not block it):

```text
bd create --type decision --title "Ruling: <what>" --body-file <body-file> --labels ruling --status closed --deps discovered-from:<work-bead> --silent
```

A ruling is not a support-request and never settles a MAJOR question. A subagent does not record
it: it returns its `Ruling:` lines to its dispatcher, who records them. To list what was decided
since a date (written YYYY-MM-DD), run these; `bd list` cannot select both responders in one call,
so the answered requests take one line per responder (`agent`, then `triager`):

```text
bd list --type decision --label ruling --status closed --created-after <YYYY-MM-DD>
bd list --type support-request --status closed --closed-after <YYYY-MM-DD> --metadata-field responder=<agent|triager>
```
