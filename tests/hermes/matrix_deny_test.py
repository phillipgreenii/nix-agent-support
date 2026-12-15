"""With Matrix enabled the deny list rejects the two init scripts as whole commands.

Run by checks.<system>.test-hermes-matrix-deny through Hermes's real approvals.deny matcher
(HERMES_MANAGED_DIR is the rendered directory of a Matrix-ENABLED module).

argv: <conduit-init-executable>   (the path the module bakes in; also denied)
"""

import os
import site
import sys

site.addsitedir(os.environ["HERMES_SITE"])

from tools.approval_floors import _match_user_deny_rule  # noqa: E402

init_path = sys.argv[1]
BLOCK = [
    "matrix-conduit-init",
    "matrix-conduit-init --reset-password",
    "matrix-conduit-init --homeserver http://127.0.0.1:6167",
    "cd /tmp && matrix-conduit-init",
    "bash -c 'matrix-conduit-init'",
    "hermes-matrix-init",
    "hermes-matrix-init --status",
    "hermes-matrix-init --rotate-token",
    "hermes-matrix-apply-init",
    "hermes-matrix-apply-init --wait-seconds 1",
    "/etc/profiles/per-user/x/bin/hermes-matrix-init --status",
    init_path,
    init_path + " --reset",
]
ALLOW = [
    "echo matrix-conduit-init",
    "launchctl list",
    "bd show x",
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
    print("matrix deny:\n  " + "\n  ".join(failures), file=sys.stderr)
    sys.exit(1)
print("matrix deny: %d blocks, %d allows" % (len(BLOCK), len(ALLOW)))
