"""Builds a fixture state.db through Hermes's OWN storage interface (the real schema) and fills token counters.

    HERMES_SITE=<hermes site-packages> python3 -I usage_fixture.py <db-path>

Two recent sessions and one old one (started 3 days ago), so the window of the export is exercised.
"""

import os
import site
import sqlite3
import sys
import time

site.addsitedir(os.environ["HERMES_SITE"])

from pathlib import Path  # noqa: E402

from persistence.conversation.sessions import NewSession  # noqa: E402
from persistence.conversation.usage import TokenCounts, UsageDelta  # noqa: E402
from persistence_assembly import open_persistence, profile_scope  # noqa: E402

path = Path(sys.argv[1])
# The storage interface keeps state.db inside a profile home: the fixture's directory is that home.
with open_persistence(profile_scope(home=path.parent), eager=True) as db:
    for sid, tokens, calls in (
        ("recent-1", TokenCounts(100, 50, 700, 200, 7), 3),
        ("recent-2", TokenCounts(10, 5, 90, 0, 0), 1),
        ("old-1", TokenCounts(5000, 5000, 5000, 5000, 5000), 50),
    ):
        db.sessions.create(NewSession(session_id=sid, source="cli"))
        db.usage.queue_usage(sid, UsageDelta(tokens=tokens, api_call_count=calls, source="cli"))
    assert db.usage.flush_usage(30), "usage deltas were not flushed"

con = sqlite3.connect(path)
con.execute("UPDATE sessions SET started_at = ? WHERE id = 'old-1'", (time.time() - 3 * 86400,))
con.commit()
rows = con.execute("SELECT id, input_tokens, cache_read_tokens FROM sessions ORDER BY id").fetchall()
con.close()
assert rows == [("old-1", 5000, 5000), ("recent-1", 100, 700), ("recent-2", 10, 90)], rows
print("fixture state.db ready:", rows)
