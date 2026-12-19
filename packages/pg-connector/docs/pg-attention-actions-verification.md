# pg-attention-actions verification

## Agent guard: CLAUDECODE and export persistence (V2)

Settled against Claude Code 2.1.346 (`claude --version`), on 2026-12-19, by a live probe
run from the Bash tool of a real Claude Code session (no documentation citation).

| Question                                            | Answer              | Evidence                                                                                                                                                       |
| --------------------------------------------------- | ------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Is `CLAUDECODE` set in commands the Bash tool runs? | Yes, `CLAUDECODE=1` | `echo "CLAUDECODE=[$CLAUDECODE]"` printed `CLAUDECODE=[1]`; `env` also listed `CLAUDE_CODE_SESSION_ID`, `CLAUDE_CODE_ENTRYPOINT`, `CLAUDE_CODE_CHILD_SESSION`. |
| Does an export persist between Bash calls?          | No                  | Call 1 ran `export X=1`; call 2 ran `echo "X=[$X]"` and printed `X=[]`.                                                                                        |

Consequences for the run packet:

- The `run --human` refusal (exit 6) fires for agents when it keys on `CLAUDECODE` being set,
  because the Bash tool sets it.
- An agent cannot set the guard off persistently by exporting in a prior call, but it can still
  remove the variable per command (`env -u CLAUDECODE`), so the refusal stays a cheap accident
  guard only and the CETA rule does not depend on it.

Method note: the probe was a manual two-call experiment against the live session, not an
automated test; it needs a real, authenticated Claude Code session and so cannot run in the
unit gate or `checks.<system>`. Re-run it by repeating the two Bash calls above.
