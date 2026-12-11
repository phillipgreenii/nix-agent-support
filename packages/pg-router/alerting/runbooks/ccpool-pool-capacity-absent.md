# ccpool pool capacity gauge is absent

## What it means

ccpool_pool_capacity has had no sample for 10 minutes; the pool-metrics emitter is down.

No ccpool_pool_capacity sample arrived in 10 minutes (the pool-metrics LaunchAgent emits about every 60 seconds) and that held for another 5 minutes.

## Where to check

- The router reads ccpool capacity directly and declines every ccpool dispatch with `pool capacity unknown` while it cannot, so no review, worker, feedback, drain or triager session launches.
- First check that the LaunchAgent com.phillipg.pg-router-ccpool-handler-pool-metrics is loaded and its log (StandardErrorPath) for emit errors, then that the OTLP collector accepts pushes, then run `ccpool capacity --emit-metrics --pool <dir>` by hand.

## Possible causes

- The condition above held for the rule's `for` window; the first check names the usual cause.

## Resolution

A pool-metrics agent that was never deployed on this machine fires this rule permanently: deploy it.
