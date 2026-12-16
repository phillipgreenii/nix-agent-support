# pg-router-health-snapshot

> Gather the raw state a pg-router health review reads into one file, and print the file's path.
> The file has six sections (core, host, listeners, ccpool, beads, alerts); each ends with `status: ok` or `status: denied: <reason>`.
> It judges nothing. Exit 0 on a partial snapshot; non-zero only when the file cannot be written.
> More information: `pg-router-health-snapshot --help`.

- Write a snapshot to a new temporary file and print its path:

`pg-router-health-snapshot`

- Write the snapshot to a chosen file:

`pg-router-health-snapshot --out {{path/to/snapshot.txt}}`

- Point at a different Prometheus, Grafana (token from `PG_ROUTER_PROBE_GRAFANA_TOKEN`) or router state directory:

`pg-router-health-snapshot --prometheus-url {{http://127.0.0.1:9090}} --grafana-url {{http://127.0.0.1:3000}} --state-dir {{path/to/pg-router-state}}`

- Read the snapshot, then judge from it:

`cat "$(pg-router-health-snapshot)"`
