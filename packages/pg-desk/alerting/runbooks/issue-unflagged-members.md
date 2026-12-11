# pg-desk holds watched-query members that are not flagged watched

## What it means

`pg_desk_issue_unflagged_members` has been non-zero for a backend for over 10 minutes, two consecutive polls (`pg-desk-issue-unflagged-members`, warning), or the series is missing while pg-desk is up. Members of a watched query exist in pg-desk but are not flagged watched, so they are not refreshed as watched issues. Members whose baseline has been open under one day are excluded.

## Where to check

- `pg-desk doctor` lists the unflagged members per backend.
- The poll log in `~/Library/Logs/pg-desk-serve.log` for errors writing the watched flag.

## Possible causes

- A poll wrote the members but the flagging step failed.
- A watch query was changed and its members were not re-flagged yet.
- The store cannot be read (when the series is missing).

## Resolution

Let one more poll run; if the count stays above 0, read the serve log for the failing step and fix it. The alert resolves once the count reads 0.
