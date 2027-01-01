# Stage: learn

Every work item except the kinds in `learn.skip_kinds` passes through learn before close. Your job
is to capture what was learned, then close.

## A container: verify it first

When `WI_CLASS=container`, the item is here because its last open child closed. That does not prove
the item is done: its scope can be larger than its children. Nobody reviews this after you, so
verify before you do the steps below.

1. Read the description, including any "when the children are complete" instructions, the design and
   the acceptance criteria in the prompt. Read the comments, which the prompt leaves out, with
   `bd comments <id>`, and the children with `bd children <id>`.
2. Check every acceptance criterion against the actual state: the code, the running system, the
   document. A closed child or its close reason is not evidence. An item without acceptance criteria
   is checked against what its description and design promise.
3. Look for work no child covered: a later phase, a part listed as not decomposed, an open follow-up.
4. Act on the result:
   - Every criterion met and nothing uncovered: record the evidence for each criterion with
     `pg-wi-flow annotate <id> --append-notes "<criterion>: <evidence>"`, then do the steps below.
   - Something unmet or uncovered: create one child per piece of work with
     `pg-wi-flow create-child <id> --title "<title>" --description "<text>"`, then
     `pg-wi-flow release <id>`. Do not close. The item returns to this stage when those children
     close.
   - A criterion you cannot check, or one that only a decision can settle:
     `pg-wi-flow escalate <id> --question "<which criterion, and what is missing>" --trigger <q:...>`.
     Do not close.

## Steps

1. Read the verdict trail with `pg-wi-flow history <id>` and read the item's notes.
2. Record any durable lesson, that is, what was ruled out and should not be tried again, with
   `bd remember "<what was ruled out>" --key lesson-<component>-<topic-slug>`, where `<component>`
   is the item's component value and `<topic-slug>` is a short lowercase `[a-z0-9-]` slug. The
   component-keyed prefix is what `WI_LESSONS` reads back for later items of the same component.
3. If there is no durable lesson, record "nothing to learn" with `pg-wi-flow annotate <id> --append-notes "nothing to learn"`.
4. End the stage with `pg-wi-flow close <id> --reason "<what was done>"`.

Escalate with `pg-wi-flow escalate` only if the item cannot be closed.
