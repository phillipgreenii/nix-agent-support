"""Builds a fixture state.db with Hermes's OWN SessionDB (the real schema) and fills token counters.

    HERMES_SITE=<hermes site-packages> python3 -I usage_fixture.py <db-path>

Two recent sessions and one old one (started 3 days ago), so the window of the export is exercised.
"""

import os
import site
import sqlite3
import sys
import time

site.addsitedir(os.environ["HERMES_SITE"])

from hermes_state import SessionDB  # noqa: E402

path = sys.argv[1]
db = SessionDB(db_path=__import__("pathlib").Path(path))
db.create_session("recent-1", "cli")
db.update_token_counts("recent-1", input_tokens=100, output_tokens=50, cache_read_tokens=700,
                       cache_write_tokens=200, reasoning_tokens=7, api_call_count=3)
db.create_session("recent-2", "cli")
db.update_token_counts("recent-2", input_tokens=10, output_tokens=5, cache_read_tokens=90,
                       cache_write_tokens=0, reasoning_tokens=0, api_call_count=1)
db.create_session("old-1", "cli")
db.update_token_counts("old-1", input_tokens=5000, output_tokens=5000, cache_read_tokens=5000,
                       cache_write_tokens=5000, reasoning_tokens=5000, api_call_count=50)
db.close()

con = sqlite3.connect(path)
con.execute("UPDATE sessions SET started_at = ? WHERE id = 'old-1'", (time.time() - 3 * 86400,))
con.commit()
rows = con.execute("SELECT id, input_tokens, cache_read_tokens FROM sessions ORDER BY id").fetchall()
con.close()
assert rows == [("old-1", 5000, 5000), ("recent-1", 100, 700), ("recent-2", 10, 90)], rows
print("fixture state.db ready:", rows)
