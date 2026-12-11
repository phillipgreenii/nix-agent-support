# Beads metrics not collected

## What it means

The exporter has not collected bead metrics for a database for about 15 minutes (`beads_exporter_up` stayed below 1 across the 10 minute window and the 5 minute `for`), so the Beads dashboard numbers for that database are missing (`beads-collect-failing`, warning).

## Where to check

- The Beads dashboard, Collection health panel (errors by reason).
- Run `BEADS_DIR=<dir> bd --readonly --sandbox list -n 0 --json` to see the bd error directly.
- The exporter log (in Loki: `{service_name="beads-exporter"}`).

## Possible causes

- `stale_issues_jsonl`: a leftover `issues.jsonl` that bd would auto-import and clobber rows with.
- bd failing for the database (a version drift, a locked or corrupted database).
- The dolt server or this database is down; the rule is already suppressed while the mysql probe for the `beads-dolt` target reports that.

## Not caused by

The exporter process being down (the launchd health rules page for that) and an unreachable database server (the mysql-probe rule pages for that).

## Resolution

For `stale_issues_jsonl`, run `mv $BEADS_DIR/issues.jsonl $BEADS_DIR/issues.jsonl.disabled-$(date +%s)` and wait one poll. Otherwise fix the bd error shown by the command above. The alert resolves once a collection succeeds and stays resolved for the `keep_firing_for` window.
