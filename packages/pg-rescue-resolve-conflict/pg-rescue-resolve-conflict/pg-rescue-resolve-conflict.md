# pg-rescue-resolve-conflict

> Resolve one resolve-conflict item: claim it, rebase its PR branch in a detached worktree leased from `pg-gwm` under `pg-rescue --chain conflict`, push through `pg-rescue-push-branch`, close the item, and end the lease with `pg-gwm expire`. Exit `0` for resolved, gave-up, stale (the head moved or the push lease was rejected: the item is closed), gone (already closed) and peer-held; `9` when pg-gwm refused the lease as busy or full (its exit 9 or 20: not counted as a failure); `1` for any other failure; `2` for a usage error.
> More information: <https://github.com/phillipgreenii/phillipgreenii-nix-agent-support>.

- Resolve one item (the repo name is looked up in the repo-dir map):

`pg-rescue-resolve-conflict --item-id {{item-id}} --repo {{owner/name}} --branch {{pr-branch}} --base {{main}} --head-sha {{40-hex-sha}} --repo-dir-map {{name}}={{path/to/clone}} --tracker-dir {{path/to/dir-containing-.beads}}`

- Bound the pg-gwm lease (seconds: queue wait, whole call, lease TTL; defaults 600, 900, 10800). The repository's post-checkout hook is accepted during a lease. `--worktree-root` is deprecated and ignored:

`WORKTREE_LEASE_WAIT={{600}} WORKTREE_LEASE_TIMEOUT={{900}} WORKTREE_LEASE_TTL={{10800}} pg-rescue-resolve-conflict {{options}}`

- Do not push a rebase an agent handler resolved (it goes to the give-up chain instead; the default is `true`, which pushes it):

`PUSH_AGENT_RESOLVED=false pg-rescue-resolve-conflict {{options}}`

- Send an item to the give-up chain after fewer failed runs (default 3; the count is the item's `script_failures` metadata):

`SCRIPT_MAX_FAILURES={{1}} pg-rescue-resolve-conflict {{options}}`

- Read why a run failed (outcome line and the run's stderr):

`cat ${XDG_STATE_HOME:-~/.local/state}/pg-rescue-resolve-conflict/{{run-id}}.{outcome,log}`

- Send an item to the give-up chain after fewer busy pg-gwm lease refusals (default 30; counted in the item's `script_lease_busy` metadata, apart from `script_failures`):

`SCRIPT_MAX_LEASE_BUSY={{5}} pg-rescue-resolve-conflict {{options}}`
