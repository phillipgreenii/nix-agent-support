# ccpool pool is full but no session is active

## What it means

ccpool pool <pool> is full but no session is active; <role> dispatches are declined at-capacity.

Every slot of ccpool pool <pool> is held (ccpool_pool_capacity counted >= max_sessions, so free is 0) while no counted session is starting, ready or working and none is waiting on a running background agent, and <role> dispatches were declined at-capacity in the last 15 minutes: the slots are held by idle or errored counted sessions, so the lane is stalled at capacity.

## Where to check

- Every slot of ccpool pool <pool> is held (ccpool_pool_capacity counted >= max_sessions, so free is 0) while no counted session is starting, ready or working and none is waiting on a running background agent, and <role> dispatches were declined at-capacity in the last 15 minutes: the slots are held by idle or errored counted sessions, so the lane is stalled at capacity.
- Inspect with `ccpool --pool ~/.local/state/<pool> list --json`.

## Possible causes

- For a pool with more than one slot this fires only when NO slot is active.

## Resolution

Remove the cause found above. The alert resolves on its own once the condition stops holding.
