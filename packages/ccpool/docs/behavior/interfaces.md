# Interfaces — ccpool

This file follows the interface convention of the behavior-docs method
(`phillipgreenii-nix-agent-support · behavior-docs/docs/behavior`): an **interface** is a boundary
described by **what crosses it** and **what must hold**, never _how_ it is implemented. See the
[glossary](glossary.md) for terms, [actors](actors.md) for who sits on each side,
[invariants](invariants.md) for the rules, and [journeys](journeys.md) for the flows that exercise
these interfaces.

The four interfaces are described on **two axes** — the **kind** of party on the far side, and
whether that party is an **essential or optional** participant in what ccpool exists to do:

| Interface          | Boundary                                                  | Counterparty (kind)                       | Participation           | Initiator |
| ------------------ | --------------------------------------------------------- | ----------------------------------------- | ----------------------- | --------- |
| `INTF-CALLER`      | dispatch, status, consumption, capacity, cancel, metadata | `ACTOR-CCP-CALLER` (actor)                | essential, driving port | caller    |
| `INTF-AGENTSIGNAL` | the agent's own turn signals in                           | the agent binary (owner)                  | essential               | agent     |
| `INTF-DENY`        | a question denial out to the agent                        | `ACTOR-CCP-AGENT` (actor)                 | essential               | ccpool    |
| `INTF-NOTIFY`      | a notifying event out                                     | notification sink (implementer, optional) | optional                | ccpool    |

capacity reports free slots under ADR 0072's definition so a caller can decline to dispatch
instead of launching into a full pool, and reports none while the account's usage window is at its
limit (`INV-POOL-4`).

`INTF-CALLER`, `INTF-AGENTSIGNAL` and `INTF-DENY` are **essential** — driving a session, learning
what it did, and denying it a question it cannot ask are all core to what ccpool is for.
`INTF-NOTIFY` is **optional** — ccpool functions with no adapter configured at all.

```mermaid
flowchart LR
    CALLER["dispatching caller"] -- "INTF-CALLER: dispatch / status / capacity / cancel / metadata" --> CC["ccpool"]
    CC -- "launch, route prompts" --> AGENT["the agent inside the session"]
    AGENT -- "INTF-AGENTSIGNAL: ready / turn-ended / turn-failed / needs-input" --> CC
    CC -- "INTF-DENY: question denied, with reason" --> AGENT
    CC -- "INTF-NOTIFY: notifying event" --> SINK["notification sink (optional)"]
```

## `INTF-CALLER` — the dispatching caller's driving port <!-- uuid: f6597706-e22c-4168-a9ca-a1cb8752bbd0 -->

- **In (caller → ccpool), dispatch** — a prompt for a named session, with a mode: wait for the
  outcome, fire-and-forget, or fire-and-forget with ingestion confirmation
  (`INV-SESS-3`); optionally marked autonomous (`INV-AUTON-1`). A prompt whose first character
  is `/` is refused, before anything is delivered, unless the caller marks it a command
  (`reply --command`), which delivers it verbatim so a slash command or skill such as
  `/plugin:skill args` runs; a guarded plain-message form would never start a turn, so
  `reply` refuses with a message naming `--command` and the usage exit code 2 rather than
  drop it silently.
- **Out (ccpool → caller), dispatch reply** — the turn's outcome when waiting, or an immediate
  acknowledgement for fire-and-forget; a busy refusal when the target session is `working`
  (`INV-SESS-2`).
- **In/Out, status** — the caller reads a session's store state and reconciled state on demand
  (`INV-STATE-1`); ccpool never pushes either.
- **In, cancel** — interrupt the session's current turn; the session stays alive and idle
  afterward, distinct from closing it.
- **In/Out, metadata** — the caller sets and reads its own opaque key/value tags on a session;
  ccpool stores and returns them uninterpreted.
- **In/Out, consumption** — the caller reads a session's consumption on demand: model, token
  totals and an estimated cost in integer USD cents (`INV-METER-1`); ccpool never pushes it and
  applies no cap. `ccpool consumption <external_id> --json`; an unknown session exits 4 (NotFound).
- **Out (ccpool → caller), usage-limit refusal** — a dispatch, or a launch of a new session, while
  the account's usage window is at its limit is refused with its own outcome naming the window and
  its reset; the capacity read then reports no free slot plus the limit (`INV-POOL-4`).
- **Guarantee** — a dispatch aimed at a `working` session is refused, never queued or dropped
  silently (`INV-SESS-2`).
- **Exit codes** — the CLI reports these outcomes as exit codes, using the shared codes of the
  workspace `exitcode` package where one fits and app codes in 20 to 63 otherwise; 1 stays the
  generic error and 2 the usage error (also a `reply` prompt starting with `/` without `--command`). `reply` on a waiting dispatch: 0 reply printed, 6 timed out
  (shared Timeout), 21 the turn stopped for human input, 22 the turn failed. `reply` refusals and
  delivery outcomes: 20 usage window at its limit (also `new`), 23 the target session is working
  (busy), 24 an interrupt could not be confirmed (also `cancel`), 25 the prompt was confirmed
  dropped (`--confirm-ingest` window elapsed with no model turn), 26 the recorder could not say
  whether the prompt was ingested (the prompt was delivered and the model may be working). `result`
  reports 27 for a turn not yet completed. No ccpool outcome uses the shared Busy code 9. Callers
  (the router handler and the review runner) branch on these numbers, so a change lands with both.

## `INTF-AGENTSIGNAL` — the agent's own turn signals <!-- uuid: fb46d848-2b9f-4ef7-ad59-e9f9dac57256 -->

- **In (agent → ccpool)** — the agent binary's own signals for: ready to receive input, a turn
  ended, a turn failed, and awaiting input. ccpool is an **implementer** of this contract: it
  reacts to whichever signals the agent binary emits and states only its own obligations here,
  never restates the agent binary's own contract.
- **Guarantee** — every signal MUST be reflected in store state as one of the six values
  (`INV-STATE-2`) before any caller-visible read can observe it.

## `INTF-DENY` — question denial to the agent <!-- uuid: 1a3ba6e6-c94c-401f-80c3-f7a0017d9b2e -->

- **Out (ccpool → agent)** — under autonomous mode, a denial of an attempted question, carrying a
  reason, delivered before the question is ever posed to anyone (`INV-AUTON-1`).
- **Guarantee** — the denial MUST be reasoned, never bare — a bare refusal reads to the agent as
  "nobody is here," which invites giving up rather than adapting.

## `INTF-NOTIFY` — a notifying event out <!-- uuid: e820e45c-2e3c-401e-9b0c-fd1475b4c15a -->

- **Out (ccpool → sink)** — one event per transition into a notifying state, computed where every
  transition is observed (`INV-NOTIF-1`).
- **Guarantee** — ccpool emits the event and does not itself own delivery to a human; a
  misconfigured or absent sink MUST NOT be treated as an error in the transition itself.

## External references

The agent inside a session is a **consumed external contract with no behavior-docs set of its
own** (`INTF-AGENTSIGNAL`'s counterparty) — declared here in prose rather than in the imports
table below, which is reserved for elements another **behavior-docs set** defines.
