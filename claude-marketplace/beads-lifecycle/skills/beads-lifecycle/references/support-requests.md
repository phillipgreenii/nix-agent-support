# Support-request rules, responder side (SR-1 to SR-8)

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
