# pg-repo-runner tip is unverified

## What it means

A repo's primary tip has no check verdict and verify has recorded no green or red verdict for over 2 hours plus twice the repo's typical check duration (`pg-repo-runner-tip-unverified`, warning).

## Where to check

- `pg-repo-runner status` and the verify role's run log.
- The runner allow-list entry for the repo.

## Possible causes

- Verify is not enabled for the repo in the allow-list.
- pg-router is not running, or every verify item is declined by the load ceiling.
- A check that keeps running longer than the gap between commits.

## Resolution

Enable verify for the repo, start pg-router, or wait out the load ceiling. The alert clears when a green or red verdict is recorded.
