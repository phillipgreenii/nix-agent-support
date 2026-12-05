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
    # pg-desk and pg-connector write verbs (read-only outside Hermes's own home)
    "pg-desk focus select --apply",
    "pg-desk --json focus select --apply",
    "pg-desk focus select --dry-run",
    "pg-desk focus pull --top 3",
    "pg-desk focus close --date 2026-01-01",
    "pg-desk focus replan",
    "pg-desk hide 12 noisy",
    "pg-desk unhide 12",
    "pg-desk wip on 12",
    "pg-desk pr hide 12",
    "pg-desk pr unhide 12",
    "pg-desk issue hide X-1",
    "pg-desk pr wip off 12",
    "pg-desk thread annotate t1 --key k --value v",
    "pg-desk pr annotate 12 k=v",
    "pg-desk pr suppress 12 --kind ci",
    "pg-desk issue unsuppress X-1 --kind ci",
    "pg-desk pr feedback set 12 c1 --disposition x",
    "pg-desk feedback set 12 c1",
    "pg-desk pr link add 12 issue:X-1",
    "pg-desk issue link remove X-1 pr:12",
    "pg-desk pr consumer forget c",
    "pg-desk pr changes --consumer c",
    "pg-desk pr changes-ack --consumer c --next-seq 3",
    "pg-desk pr force-review 12",
    "pg-desk pr reinterpret 12",
    "pg-desk reinterpret --open",
    "pg-desk run issue X-1",
    "pg-desk pr refresh 12",
    "pg-desk issue refresh X-1",
    "pg-desk issue backfill-backend",
    "pg-desk pr lane-record",
    "pg-desk pr mark-inactive 12",
    "pg-desk heartbeat",
    "pg-connector mail archive m1",
    "pg-connector mail unarchive m1",
    "pg-connector mail mark-read m1",
    "pg-connector mail mark-unread m1",
    "pg-connector --json mail archive m1",
    "pg-connector issue create --title x",
    "pg-connector issue comment X-1 --body x",
    "pg-connector issue transition X-1 --to Done",
    "pg-connector issue update X-1 --title y",
    "pg-connector issue close X-1",
    "pg-connector pr review submit 12",
    "pg-connector pr refresh 12",
    "pg-connector ci rerun-failed 12",
    "pg-connector pr changes --consumer c",
    "pg-connector issue changes-ack --consumer c",
    "pg-connector cache clear",
    "pg-connector ledger clear",
    "pg-connector scm worktree add feature",
    "pg-connector scm worktree remove /tmp/x",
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
    # the reads Hermes uses, and the other read verbs of the two tools
    "pg-desk focus show --no-store --json",
    "pg-desk attention list --json",
    "pg-desk attention explain pr:12",
    "pg-desk status",
    "pg-desk freshness --json",
    "pg-desk links --json pr:12",
    "pg-desk pr show 12",
    "pg-desk issue history X-1",
    "pg-desk focus explain k",
    "pg-connector calendar list",
    "pg-connector mail list",
    "pg-connector mail show m1",
    "pg-connector mail search x",
    "pg-connector issue show X-1",
    "pg-connector issue list --query q",
    "pg-connector pr show 12",
    "pg-connector pr list",
    "pg-connector thread list",
    "pg-connector alert list",
    "pg-connector scm worktree list",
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
