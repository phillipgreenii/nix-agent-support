# drain-one reference: respond to a claimed support-request

Read in full when the probe line (or the claim line) says `type=support-request`, instead of steps 3 to 7. The rules are `SR-1`, `SR-4`, `SR-5`, `SR-6` and `SR-8` in the `beads-lifecycle` skill's `references/support-requests.md`; follow them and read the request's comments first. This file holds only what is specific to a drain session.

- No worktree and no lease: do not isolate, delegate or land. A response that needs a repository reads it by path.
- Write the text of the response (or of the context ask) to a file in the session's scratch directory, then pass it to the helper.
- Respond with `support-request respond --request <id> --responder agent --response-file <file>` and `--resolution answered` for a question or a fault diagnosis, `--resolution done` for an action.
- A request you cannot respond to for lack of context takes `ask-context` (`SR-6`), then the release below.
- A request you must not answer (`SR-5`: a refusal, or one that needs a rung above you) takes `support-request hand-up --request <id> --from agent --findings-file <file>`.

## How each ending maps to the outcome

| Ending                                                                          | What closes or releases the claim                                       | Outcome returned |
| ------------------------------------------------------------------------------- | ----------------------------------------------------------------------- | ---------------- |
| `respond`                                                                       | the helper closes the request; the finish step runs no close of its own | `closed`         |
| `hand-up --from agent`                                                          | the helper releases the claim in its own update                         | `released`       |
| `ask-context`, then the release below (the context request is its open blocker) | the release below clears the claim and leaves the request `open`        | `released`       |

<!-- release-site: request-release -->

```bash
support-request release --bead <request-id>
```

A helper verb that fails or is refused ends none of the three ways above: leave the helper's output in a bead comment, release the claim through `pb:drain-stuck` (ESCALATE), and return `released`. Never retry a refused verb unchanged, and never fall back to a plain close of the request.
