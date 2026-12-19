"""The always-on deny list rejects any command naming pg-attention-actions.

Run by checks.<system>.test-hermes-attention-actions-deny through Hermes's real approvals.deny
matcher, against the managed directory of a module with Matrix DISABLED (the baseline holds
without the matrix-only entries).
"""

import os
import site
import sys

site.addsitedir(os.environ["HERMES_SITE"])

from approval.floors import _match_user_deny_rule  # noqa: E402

BLOCK = [
    "pg-attention-actions run x",
    "caffeinate pg-attention-actions run x",
    "/nix/store/x/bin/pg-attention-actions run x",
    "pg-attention-actions",
    "pg-attention-actions run x --human",
    "cd /tmp && pg-attention-actions list",
    "echo pg-attention-actions",
]
ALLOW = [
    "launchctl list",
    "bd show x",
    "pg-desk attention list",
]
failures = []
for cmd in BLOCK:
    if _match_user_deny_rule(cmd) is None:
        failures.append("expected BLOCK, passed: %s" % cmd)
for cmd in ALLOW:
    hit = _match_user_deny_rule(cmd)
    if hit is not None:
        failures.append("expected ALLOW, blocked by %r: %s" % (hit, cmd))
if failures:
    print("attention-actions deny:\n  " + "\n  ".join(failures), file=sys.stderr)
    sys.exit(1)
print("attention-actions deny: %d blocks, %d allows" % (len(BLOCK), len(ALLOW)))
