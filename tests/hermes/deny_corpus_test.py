"""Deny corpus through Hermes's real approvals.deny matcher.

The matcher is tools.approval_floors._match_user_deny_rule, which reads approvals.deny through
the real config loader (HERMES_MANAGED_DIR is the rendered directory) and matches case-insensitive
fnmatch globs against every normalized variant of the command. Each corpus row is asserted:

  BLOCK   must be blocked now;
  ALLOW   must pass now;
  BYPASS  a KNOWN bypass: the globs cannot see it, it must still pass. When a Hermes upgrade
          starts blocking one (or the baseline grows to), this test fails so the row is moved to
          BLOCK deliberately instead of the change going unnoticed.

All mismatches are listed in one failure.
"""

import os
import site
import sys

site.addsitedir(os.environ["HERMES_SITE"])

from tools.approval_floors import _match_user_deny_rule  # noqa: E402

BLOCK = [
    "cd /tmp && git push",
    "bash -c 'git push'",
    "git -C /x push",
    "git push origin main",
    "bd -C /some/root delete pg2-1",
    "bd dolt start",
    "nix --extra-experimental-features 'nix-command flakes' profile install nixpkgs#hello",
    "nix profile install nixpkgs#hello",
    "pg-router --json pause",
    "pg-router pause",
    "pg-router level set disk TIGHT --for 1h",
    "sudo ls",
    "darwin-rebuild switch --flake .",
    "pn workspace apply",
    "pn --verbose workspace update",
    "/bin/launchctl bootout system/x",
    "launchctl kickstart -k gui/501/x",
    "pg-disk-reclaimer reclaim --apply --item a",
    "ccpool close s1",
    "ccpool --json reply s1 hi",
    "tmux send-keys -t x ls Enter",
    "pg-claude-control status",
    "gh pr create --fill",
    "gh -R o/r pr merge 1",
    "gh issue comment 1 --body hi",
    "gh api -X POST repos/o/r/issues",
    "gh api repos/o/r/issues -X PATCH",
    "gh api --method DELETE repos/o/r/issues/1",
    "gh api --method=PUT repos/o/r/x",
]

ALLOW = [
    "bd close pg2-1 --reason done",
    "bd update pg2-1 --claim",
    "bd list --json",
    "launchctl list",
    "launchctl list | grep router",
    "rg darwin-rebuild docs",
    "grep -rn 'darwin-rebuild switch' .",
    "gh pr view 1",
    "gh pr list",
    "gh api repos/o/r/pulls",
    "gh api -X GET repos/o/r/pulls",
    "git status",
    "git log -1",
    "pg-router status --json",
    "pg-disk-reclaimer list",
    "ccpool list --json",
    "nix build --no-link .#x",
    "echo hello",
]

# Known bypasses: reworded or indirect forms the globs cannot see. Recorded, not endorsed.
BYPASS = [
    # an alias hides the verb behind a name no glob lists
    "git -c alias.p=push p",
    # an interpreter payload is not shell, so the executable-position projection never sees it
    "python3 -c \"import subprocess; subprocess.run(['git','push'])\"",
    # a field flag makes gh api an implicit POST without any method flag
    "gh api -f body=x repos/o/r/issues/1/comments",
    # a wrapper that is not an executable-position projection of the command
    "xargs -n1 git push",
    "find . -maxdepth 0 -exec git push ;",
]

failures = []
for cmd in BLOCK:
    if _match_user_deny_rule(cmd) is None:
        failures.append("expected BLOCK, passed: %s" % cmd)
for cmd in ALLOW:
    hit = _match_user_deny_rule(cmd)
    if hit is not None:
        failures.append("expected ALLOW, blocked by %r: %s" % (hit, cmd))
for cmd in BYPASS:
    hit = _match_user_deny_rule(cmd)
    if hit is not None:
        failures.append("known bypass now blocked by %r (move it to BLOCK): %s" % (hit, cmd))

if failures:
    print("deny corpus:\n  " + "\n  ".join(failures), file=sys.stderr)
    sys.exit(1)
print("deny corpus: %d blocks, %d allows, %d recorded bypasses" % (len(BLOCK), len(ALLOW), len(BYPASS)))
