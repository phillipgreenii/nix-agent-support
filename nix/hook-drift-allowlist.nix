# Allowlist for the hook drift guard (`phillipgreenii.pre-commit.driftGuard`,
# pg-hooks-drift-guard in phillipg-nix-repo-base). Every entry is
# explicit: a path glob (matched against the repo-relative path; `*` also crosses
# `/`), the categories it allows, and the reason. The guard's patterns are never
# loosened. Keep the reasons free of tabs and newlines, and free of the words the
# guard itself detects, because this file is part of the scanned source tree.
#
# Categories: githooks-dir, githooks-ref, relative-hooks-path, config-link,
# removed-machinery.
[
  {
    path = "packages/claude-extended-tool-approver/internal/goldencorpus/testdata/corpus.json";
    categories = [
      "config-link"
      "removed-machinery"
    ];
    reason = "recorded transcript data for the approver golden corpus: verbatim captured shell commands from past sessions, including ones that mention the retired hook config and its bypass variable; it is data fed to the classifier, not machinery, and editing it would falsify the recording";
  }
  {
    path = "docs/superpowers/plans/2026-08-25-drain-beads-context-diet.md";
    categories = [ "config-link" ];
    reason = "frozen point-in-time plan snapshot; it describes the old config link code as it was before the hook bundle";
  }
  {
    path = "docs/superpowers/specs/2026-08-25-drain-beads-context-diet-design.md";
    categories = [ "config-link" ];
    reason = "frozen point-in-time design snapshot; it describes the old gitignored config link as it was before the hook bundle";
  }
  {
    path = "packages/pg-router/internal/config/config_test.go";
    categories = [ "config-link" ];
    reason = "test comment citing the old config link as the precedent the read-through design deliberately differs from";
  }
  {
    path = "packages/wtnew/wtnew/tests/test-wtnew.bats";
    categories = [ "config-link" ];
    reason = "fixture: an old config link planted in the canonical clone proves wtnew writes nothing into the new worktree";
  }
]
