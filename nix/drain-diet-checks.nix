# Hermetic bats checks that guard the drain context diet (the context size of the files a
# drain session loads, the pins on their text, the reachability of their pointers, the
# release-site markers, the bead-id rule for added lines, plugin self-containment and the
# contract with the downstream flake). Each check's source fileset contains only what its
# bats reads, so an unrelated edit does not rebuild it. Named
# checks.<system>.test-<bats basename>; `rg -n 'test-(drain|downstream|plugin-self|measure|no-bead)' flake.nix`
# finds them. Imported by flake.nix.
{ lib, pkgs }:
let
  fs = lib.fileset;
  market = ./../claude-marketplace;
  approver = ./../packages/claude-extended-tool-approver/internal;

  mk =
    {
      name,
      files,
      tools ? [ ],
      env ? "",
    }:
    let
      src = fs.toSource {
        root = ./..;
        fileset = fs.unions files;
      };
    in
    pkgs.runCommand "test-${name}"
      {
        nativeBuildInputs = [
          pkgs.bats
          pkgs.coreutils
          pkgs.gnugrep
          pkgs.gnused
          pkgs.gawk
          pkgs.findutils
        ]
        ++ tools;
      }
      ''
        ${env}
        bats --verbose-run ${src}/tests/${name}.bats
        touch $out
      '';
in
{
  test-measure-drain-context = mk {
    name = "measure-drain-context";
    tools = [ pkgs.jq ];
    files = [
      ./../scripts/measure-drain-context.sh
      ./../tests/fixtures/measure-drain-context
      ./../tests/measure-drain-context.bats
    ];
  };

  test-drain-context-budget = mk {
    name = "drain-context-budget";
    files = [
      ./../scripts/check-drain-context-budget.sh
      ./../scripts/drain-context-budget.table
      ./../tests/drain-context-budget.bats
      ./../claude-marketplace/pb/commands/drain-beads.md
      ./../claude-marketplace/beads-lifecycle/skills/beads-lifecycle/SKILL.md
      ./../claude-marketplace/pb/skills/drain-one/SKILL.md
      ./../claude-marketplace/pb/skills/drain-one/references/rules.md
      ./../claude-marketplace/pb/skills/drain-one/references/delegate.md
      ./../claude-marketplace/pb/skills/drain-one/references/land.md
      ./../home/programs/agent-rules/pgii-agent-rules.md
    ];
  };

  test-drain-release-paths = mk {
    name = "drain-release-paths";
    files = [
      ./../scripts/check-drain-release-paths.sh
      ./../tests/drain-release-paths.bats
      ./../claude-marketplace/pb/commands/drain-beads.md
      ./../claude-marketplace/pb/skills/drain-one
      ./../claude-marketplace/pb/skills/drain-stuck
    ];
  };

  test-drain-context-pins = mk {
    name = "drain-context-pins";
    files = [
      ./../tests/drain-context-pins.bats
      ./../tests/drain-context-pins.table
      ./../claude-marketplace/pb
      ./../claude-marketplace/beads-lifecycle
    ];
  };

  test-drain-pointers = mk {
    name = "drain-pointers";
    files = [
      ./../scripts/check-drain-pointers.sh
      ./../tests/drain-pointers.bats
      ./../tests/drain-pointers.allow
      # the whole marketplace: a pointer may resolve against another plugin's skill
      market
    ];
  };

  test-no-bead-ids-in-added-lines = mk {
    name = "no-bead-ids-in-added-lines";
    tools = [ pkgs.git ];
    env = ''
      export GFH_LIB="${pkgs.git-fixture-harness}/lib/scripts/git-fixture-harness.bash"
    '';
    files = [
      ./../scripts/check-no-bead-ids-in-added-lines.sh
      ./../tests/no-bead-ids-in-added-lines.bats
    ];
  };

  test-plugin-self-contained = mk {
    name = "plugin-self-contained";
    files = [
      ./../scripts/check-plugin-self-contained.sh
      ./../tests/plugin-self-contained.bats
      ./../tests/plugin-self-contained.allow
      ./../claude-marketplace/pb
      ./../claude-marketplace/beads-lifecycle
      ./../claude-marketplace/session-wrapup
    ];
  };

  test-downstream-invariants = mk {
    name = "downstream-invariants";
    files = [
      ./../tests/downstream-invariants.bats
      ./../claude-marketplace/pb
      ./../claude-marketplace/beads-lifecycle
    ];
  };

  test-drain-verbs-registered = mk {
    name = "drain-verbs-registered";
    files = [
      ./../tests/drain-verbs-registered.bats
      market
      (approver + "/cmddesc/registry_pb.go")
      (approver + "/rules/pb/pb.go")
    ];
  };

  test-skill-less-agent-constraints = mk {
    name = "skill-less-agent-constraints";
    files = [
      ./../tests/skill-less-agent-constraints.bats
      market
    ];
  };
}
