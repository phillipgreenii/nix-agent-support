# ccpool janitor is not reaching some candidates

## What it means

the ccpool handler's janitor has left a candidate unexamined for more than 2 hours.

ccpool_janitor_oldest_unexamined_age_seconds is above 7200 (2 hours) for a pass: some candidate, for example a session or worktree, was seen and has not been examined since, so cleanup is not reaching it.

## Where to check

- First check the counters of the janitor_run rows in the handler's events.jsonl (candidates, examined, cached, unexamined per pass and role, and list_ms, probe_ms, scan_ms of a pass that records them) to see whether runs are cut by a timer, held to the examination cap or slow in one phase, then the ccpool_janitor_unexamined and ccpool_janitor_phase_seconds gauges by pass and role, then run the janitor by hand.

## Possible causes

- The condition above held for the rule's `for` window; the first check names the usual cause.

## Resolution

Remove the cause found above. The alert resolves on its own once the condition stops holding.
