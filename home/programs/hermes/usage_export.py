"""Token and cache figures from Hermes's state.db, appended as one JSON line to the usage log.

    python3 -I usage_export.py --db STATE_DB --log-file FILE [--window-seconds N]
    python3 -I usage_export.py --log-file FILE --print-log-file

Reads the `sessions` table (read-only) for the sessions started within the window (default one
day) and sums their input, output, cache-read, cache-write and reasoning tokens and API calls.
`cache_hit_rate` is cache_read / (input + cache_read + cache_write), the share of prompt tokens
served from the prompt cache, or null when no prompt token was counted. The line carries the
observability stack's JSONL contract (`time`, `level`, `msg`), so the usage log source ships it
to Loki as it is. The figures are what Hermes recorded: lower bounds, as the dashboard's token
analytics are.

It is a script, not a schedule: the job that runs it is declared with the other cron jobs.
"""

import argparse
import datetime
import json
import os
import sqlite3
import sys
import time

COUNTERS = (
    "input_tokens",
    "output_tokens",
    "cache_read_tokens",
    "cache_write_tokens",
    "reasoning_tokens",
    "api_call_count",
)


def collect(db_path, window_seconds, now):
    uri = "file:%s?mode=ro" % db_path
    con = sqlite3.connect(uri, uri=True, timeout=10)
    try:
        sums = ", ".join("COALESCE(SUM(%s), 0)" % c for c in COUNTERS)
        row = con.execute(
            "SELECT COUNT(*), %s FROM sessions WHERE started_at >= ?" % sums,
            (now - window_seconds,),
        ).fetchone()
    finally:
        con.close()
    totals = dict(zip(COUNTERS, (int(v) for v in row[1:])))
    prompt = totals["input_tokens"] + totals["cache_read_tokens"] + totals["cache_write_tokens"]
    return {
        "sessions": int(row[0]),
        **totals,
        "cache_hit_rate": (totals["cache_read_tokens"] / prompt) if prompt else None,
    }


def main(argv):
    p = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    p.add_argument("--db")
    p.add_argument("--log-file", required=True)
    p.add_argument("--window-seconds", type=int, default=86400)
    p.add_argument("--print-log-file", action="store_true")
    args = p.parse_args(argv)
    if args.print_log_file:
        print(args.log_file)
        return 0
    if not args.db:
        p.error("--db is required")
    if not os.path.isfile(args.db):
        print("usage_export: no state database at %s" % args.db, file=sys.stderr)
        return 1
    now = time.time()
    record = {
        "time": datetime.datetime.fromtimestamp(now, datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
        "level": "info",
        "msg": "usage",
        "window_seconds": args.window_seconds,
        **collect(args.db, args.window_seconds, now),
    }
    os.makedirs(os.path.dirname(args.log_file), exist_ok=True)
    with open(args.log_file, "a", encoding="utf-8") as f:
        f.write(json.dumps(record, separators=(",", ":")) + "\n")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
