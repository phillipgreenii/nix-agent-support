{
  mkBashScript,
  pkgs,
}:
mkBashScript {
  name = "pg-disk-reclaimer";
  src = ./.;
  description = "Data-driven disk-space-reclaim CLI";
  # jq reads/validates the registry JSON file. pg2-txxyj.2 lands the
  # registry loading + validation engine (pgdr_read_registry /
  # pgdr_validate_registry in pg-disk-reclaimer.bash), which shells out to
  # jq directly. coreutils' `timeout` bounds each item's displayCommand in
  # cmd_list (pgdr_display_output) so one slow/hung command can't dominate
  # the whole listing -- must be a declared dep rather than relying on
  # whatever happens to be on the invoking user's PATH, per this repo's
  # standalone/self-contained principle.
  runtimeDeps = [
    pkgs.jq
    pkgs.coreutils
  ];

  # Tool paths (operator ruling, 2026-11-16: the bash tool pins its own tool
  # paths). The Go-cache helpers and the spool metrics call these by absolute
  # store path, so a launchd PATH that puts /usr/bin first (BSD find and date,
  # Apple jq) cannot change their behavior. pgrep is the system one on darwin
  # (procps does not build there) and procps' on Linux. The runtimeDeps PATH
  # suffix above stays for the rest of the script. Injected as plain
  # assignments AFTER pg-disk-reclaimer.bash is sourced, so they win over its
  # bare-name defaults; the check exports them too.
  exportedConfig = {
    PGDR_TOOL_FIND = "${pkgs.findutils}/bin/find";
    PGDR_TOOL_RM = "${pkgs.coreutils}/bin/rm";
    PGDR_TOOL_MV = "${pkgs.coreutils}/bin/mv";
    PGDR_TOOL_READLINK = "${pkgs.coreutils}/bin/readlink";
    PGDR_TOOL_MKDIR = "${pkgs.coreutils}/bin/mkdir";
    PGDR_TOOL_CHMOD = "${pkgs.coreutils}/bin/chmod";
    PGDR_TOOL_JQ = "${pkgs.jq}/bin/jq";
    # The stray-nix-gcroots size estimate (pgdr_stray_size) reads nix's sqlite
    # database and asks nix for its keep-* settings through these.
    PGDR_TOOL_SQLITE3 = "${pkgs.sqlite}/bin/sqlite3";
    PGDR_TOOL_NIX_STORE = "${pkgs.nix}/bin/nix-store";
    PGDR_TOOL_NIX = "${pkgs.nix}/bin/nix";
    PGDR_TOOL_GO = "${pkgs.go}/bin/go";
    PGDR_TOOL_PGREP =
      if pkgs.stdenv.hostPlatform.isDarwin then "/usr/bin/pgrep" else "${pkgs.procps}/bin/pgrep";
    # lsof is /usr/sbin/lsof on darwin, a directory the scheduled launchd job's
    # PATH does not list, so the sweep must not resolve it by name there.
    PGDR_TOOL_LSOF =
      if pkgs.stdenv.hostPlatform.isDarwin then "/usr/sbin/lsof" else "${pkgs.lsof}/bin/lsof";
  };

  # The lib bats suite sources pg-disk-reclaimer.bash directly (raw source,
  # not the assembled+wrapped script), so it needs jq/timeout on PATH
  # independently of runtimeDeps' `--suffix` wrapper (which only applies to
  # the shipped binary). Without this, `check-pg-disk-reclaimer`'s sandboxed
  # bats run has no jq/timeout and every pgdr_* test that shells out to them
  # fails.
  #
  # tests/test-pg-disk-reclaimer-tmp-sweep.bats (bead pg2-rym7f) exercises the
  # REAL find/rm/mv/ps/lsof against throwaway roots, builds a unix socket with
  # python3, and shellchecks pgdr-tmp-sweep.bash. ps and lsof may be unusable in
  # a darwin sandbox; the suite then skips the cases that need them (the sweep
  # fails closed without them) unless PGDR_REQUIRE_SWEEP_TOOLS=1 (tests/
  # sweep-tools.bash). The darwin gate that really runs them is the
  # `pg-disk-reclaimer-tmp-sweep-test` hook (bead pg2-sbvin).
  testDeps = [
    pkgs.jq
    pkgs.coreutils
    pkgs.findutils
    pkgs.go
    pkgs.gnugrep
    pkgs.gnused
    pkgs.lsof
    pkgs.python3
    pkgs.shellcheck
  ]
  ++ pkgs.lib.optional pkgs.stdenv.hostPlatform.isLinux pkgs.procps;
}
