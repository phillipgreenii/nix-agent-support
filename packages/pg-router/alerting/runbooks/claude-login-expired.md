# pg-router Claude Code login expired

## What it means

The Claude Code login has expired, every ccpool role is dead until /login is run.

The ccpool handler's event log holds a session end with failure_signature api-auth in the last 15 minutes: a Claude Code session died because the login reached its time limit (Please run /login).

## Where to check

- Run /login, then check beads labelled human or drain-unclaimed-end that were struck during the outage.

## Possible causes

- Every ccpool role stops launching working sessions until someone runs /login in an interactive Claude Code session, and each failed session counts a strike against its bead.

## Resolution

The ccpool handler's event log holds a session end with failure_signature api-auth in the last 15 minutes: a Claude Code session died because the login reached its time limit (Please run /login).
