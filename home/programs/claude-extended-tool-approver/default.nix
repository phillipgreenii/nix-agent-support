{
  config,
  options,
  lib,
  pkgs,
  ...
}:

let
  cfg = config.phillipgreenii.programs.claude-extended-tool-approver;
  pkg = cfg.package;

  # routerEnabled (ADR 0071 Phase C, C0/C2) is the graceful-degradation switch:
  # when true, ceta contributes its full five-event surface to
  # programs.claude-hook-router.delegates INSTEAD OF firing through its own
  # committed claude-marketplace/pg-claude-extended-tool-approver/ plugin's
  # hooks.json (disabled below via marketplaces.overrides) -- avoiding the
  # double-dispatch that would otherwise result from BOTH the router's delegate
  # call AND ceta's own direct hook registration invoking this same binary for
  # the same event. When false (the default, and any context where the router
  # module's OPTIONS aren't even declared -- e.g. an evalModules check that
  # imports this module standalone, such as test-pg-wi-flow-module), ceta's
  # direct registration is untouched and remains the sole dispatch path -- the
  # rollback story ADR 0071 Phase C, C0 requires.
  #
  # The `options ? claude-hook-router` guard makes referencing
  # `config.phillipgreenii.programs.claude-hook-router` safe even when that
  # module isn't imported at all: `config...claude-hook-router.enable` would
  # otherwise throw "attribute 'claude-hook-router' missing" rather than
  # merely evaluating to a missing option. `&&` short-circuits, so the config
  # lookup only happens once the option is known to exist.
  routerModulePresent = options.phillipgreenii.programs ? claude-hook-router;
  routerEnabled = routerModulePresent && config.phillipgreenii.programs.claude-hook-router.enable;

  # marketplacesModulePresent guards the OTHER half of the graceful-degradation
  # wiring below (claude-code.marketplaces.overrides, declared by the separate
  # home/programs/claude-marketplaces module). Merely wrapping that
  # assignment's VALUE in `lib.mkIf false` is NOT enough to make it safe in an
  # evaluation context missing that module: the module system rejects an
  # attribute PATH with no declared option at all ("The option
  # `phillipgreenii.programs.claude-code.marketplaces' does not exist")
  # regardless of the mkIf condition, since that check is structural
  # (does this path correspond to a declared option?), not value-based. So
  # the assignment itself must not be emitted at all when the option isn't
  # declared -- see the `lib.optionalAttrs` uses below.
  marketplacesModulePresent = options.phillipgreenii.programs.claude-code ? marketplaces;

  # knownAbsentRoots (pg2-fxu7k) is DELIBERATELY the SAME nix option that
  # home/programs/agent-rules already renders into the prose Absolute-Path
  # Provenance rule (A-1): `config.phillipgreenii.programs.claude-code.
  # knownAbsentRoots`, a Darwin-conditional `[ "/home" "/mnt" "/repo" ]` /
  # empty-on-Linux default. That prose rule is the retro's own measured
  # evidence that a MONTH of asking the model to self-check did not move the
  # failed-Read/Bash-call rate (pg2-5q1xj); this module feeds the identical
  # list into a MECHANICAL deny instead of inventing a second, parallel
  # "roots that don't exist on this machine" option that could drift from the
  # one A-1 already renders. A machine that needs a different list still
  # configures ONE option (knownAbsentRoots) to change both the prose
  # sentence and this mechanical guard together.
  knownAbsentRoots = config.phillipgreenii.programs.claude-code.knownAbsentRoots;

  # extraTempRoots validation (pg2-t0hi5). A too-broad TEMP root would relax the
  # temp-repo carve-out's `.git` write refusals for REAL repositories, so each
  # root must be absolute, free of `:` (the join separator) and of `.`/`..`
  # segments, and must not be -- or be a parent of -- any of the forbidden
  # roots below (mirrors the forbidden-roots idea of the build-tmp design D5).
  # A root that is a CHILD of a forbidden root (e.g. /Volumes/gitrepos/build_tmp)
  # is fine.
  tempRootForbidden = [
    "/"
    "/Volumes"
    "/Volumes/gitrepos"
    "/Users"
    config.home.homeDirectory
  ];
  # Collapse repeated and trailing slashes: "/a//b/" -> "/a/b"; "/" -> "/".
  tempRootNorm = p: "/" + lib.concatStringsSep "/" (lib.filter (x: x != "") (lib.splitString "/" p));
  tempRootProblem =
    root:
    let
      n = tempRootNorm root;
      isAncestorOrEqual =
        f:
        let
          nf = tempRootNorm f;
        in
        n == "/" || nf == n || lib.hasPrefix "${n}/" nf;
      segs = lib.splitString "/" root;
    in
    if !(lib.hasPrefix "/" root) then
      "is not absolute"
    else if lib.hasInfix ":" root then
      "contains ':' (the CETA_EXTRA_TEMP_ROOTS separator)"
    else if lib.elem ".." segs || lib.elem "." segs then
      "contains a '.' or '..' segment"
    else if lib.any isAncestorOrEqual tempRootForbidden then
      "is, or is a parent of, a forbidden root (${lib.concatStringsSep ", " tempRootForbidden})"
    else
      null;

  # unattendedExtraReadOnlyRoots validation (pg2-b1lir W3, ruling pg2-r9kv7): the
  # same shape rules as a temp root (absolute, no `:`, no `.`/`..` segment, not `/`
  # or an ancestor of the home directory or the workspace volume) plus the ruling's
  # own exclusion: a root may not be, contain or sit under ~/.claude, whose
  # transcripts (~/.claude/projects) can hold secrets. The Go side drops the same
  # roots at run time (patheval.ExtendForUnattended); this fails the BUILD instead.
  claudeDir = "${config.home.homeDirectory}/.claude";
  unattendedRootProblem =
    root:
    let
      n = tempRootNorm root;
      c = tempRootNorm claudeDir;
    in
    if tempRootProblem root != null then
      tempRootProblem root
    else if n == c || lib.hasPrefix "${c}/" n || lib.hasPrefix "${n}/" c then
      "is, contains or sits under ${claudeDir} (transcripts can hold secrets; ruling pg2-r9kv7 excludes them)"
    else
      null;

  # extraReadOnlyPrefixRoots validation (pg2-d00wo0, ADR 0112): each entry is
  # `<parent>/<prefix>*` where <parent> is an absolute directory or the literal
  # token `$TMPDIR`, and <prefix> is an alphanumeric-led name ending in `-`. The
  # parent must pass the unattendedExtraReadOnlyRoots shape rules (absolute, no
  # `:`, no `.`/`..` segment, not `/`, `/Volumes`, `/Users`, the home directory or
  # a parent of one, not under ~/.claude). The Go side re-checks the same rules at
  # run time (patheval.parsePrefixRoot) and drops a bad entry; this fails the BUILD.
  prefixRootMatch = builtins.match "(.*)/([A-Za-z0-9][A-Za-z0-9._-]*-)\\*";
  prefixRootProblem =
    entry:
    let
      m = prefixRootMatch entry;
      parent = if m == null then null else builtins.elemAt m 0;
    in
    if m == null then
      "is not of the form <parent>/<prefix>* (prefix: alphanumeric first character, then letters, digits, '.', '_' or '-', ending in '-')"
    else if lib.hasInfix "*" parent then
      "has a wildcard in its parent (the only wildcard is the one trailing '*')"
    else if parent == "$TMPDIR" then
      null
    else if lib.hasInfix "$" parent then
      "has a variable in its parent (only the whole parent `$TMPDIR` is allowed)"
    else
      unattendedRootProblem parent;

  # sweptRoots rendering: one line per root, `<depth>\t<marker>\t<exempt,comma>\t<path>`,
  # newline-joined like CETA_INPUT_PROCESSORS.
  sweptRootLine =
    r:
    lib.concatStringsSep "\t" [
      (toString r.depth)
      r.marker
      (lib.concatStringsSep "," r.exempt)
      r.path
    ];
  sweptRootProblem =
    r:
    if !(lib.hasPrefix "/" r.path) then
      "is not absolute"
    else if lib.hasInfix ":" r.path then
      "contains ':'"
    else if lib.hasInfix "\n" r.path then
      "contains a newline"
    else if lib.any (f: lib.hasInfix "\t" f || lib.hasInfix "\n" f) ([ r.marker ] ++ r.exempt) then
      "has a marker or exempt entry containing a tab or newline"
    else if lib.any (e: lib.hasInfix "," e) r.exempt then
      "has an exempt entry containing ','"
    else
      null;

  # wrapProgram flags, contributed only by the settings that are active. The
  # binary is wrapped iff at least one flag is present; otherwise the unwrapped
  # package is used directly.
  wrapArgs =
    lib.optional (
      cfg.inputProcessors != [ ]
      # Newline-joined, matching internal/inputproc's CETA_INPUT_PROCESSORS
      # contract (a `:`-separated list was rejected there: a processor command
      # commonly embeds spaces in its own argv). Embedding a literal newline
      # inside this double-quoted wrapProgram argument is fine: it becomes a
      # real newline byte in the generated wrapper script's `export
      # CETA_INPUT_PROCESSORS="…"` line, which bash preserves verbatim inside
      # double quotes.
    ) ''--set CETA_INPUT_PROCESSORS "${lib.concatStringsSep "\n" cfg.inputProcessors}"''
    ++ lib.optional (
      cfg.extraReadWriteRoots != [ ]
    ) ''--set CETA_EXTRA_READWRITE_ROOTS "${lib.concatStringsSep ":" cfg.extraReadWriteRoots}"''
    ++ lib.optional (
      cfg.extraReadOnlyRoots != [ ]
    ) ''--set CETA_EXTRA_READONLY_ROOTS "${lib.concatStringsSep ":" cfg.extraReadOnlyRoots}"''
    # Named-prefix read roots (pg2-d00wo0): shell-escaped, NOT double-quoted, so the
    # literal `$TMPDIR` token and the `*` reach the wrapper verbatim and the binary
    # resolves $TMPDIR itself at run time (per-user, per-boot; not known at build time).
    ++
      lib.optional (cfg.extraReadOnlyPrefixRoots != [ ])
        "--set CETA_EXTRA_READONLY_PREFIX_ROOTS ${lib.escapeShellArg (lib.concatStringsSep ":" cfg.extraReadOnlyPrefixRoots)}"
    # --suffix, NOT --set (pg2-t0hi5): --set would silently discard a developer's
    # own CETA_EXTRA_TEMP_ROOTS from their shell; --suffix merges (existing value
    # first, ours appended, ":"-separated).
    ++ lib.optional (
      cfg.extraTempRoots != [ ]
    ) ''--suffix CETA_EXTRA_TEMP_ROOTS : "${lib.concatStringsSep ":" cfg.extraTempRoots}"''
    # Unattended-only read roots (pg2-b1lir W3): the binary reads this variable ONLY for
    # an unattended session (permission mode dontAsk or CCPOOL_AUTONOMOUS=1), never for an
    # interactive one. --set: nothing else defines it.
    ++
      lib.optional (cfg.unattendedExtraReadOnlyRoots != [ ])
        ''--set CETA_UNATTENDED_EXTRA_READONLY_ROOTS "${lib.concatStringsSep ":" cfg.unattendedExtraReadOnlyRoots}"''
    ++ lib.optional (
      knownAbsentRoots != [ ]
    ) ''--set CETA_DENIED_ROOTS "${lib.concatStringsSep ":" knownAbsentRoots}"''
    # Swept tmp roots (nix-out-link rule): --set, nothing else defines it. Baked in
    # so pool sessions (no CLAUDE_CODE_TMPDIR) have it too.
    ++ lib.optional (
      cfg.sweptRoots != [ ]
    ) ''--set CETA_SWEPT_ROOTS "${lib.concatStringsSep "\n" (map sweptRootLine cfg.sweptRoots)}"''
    # The per-machine tracker cut-over switch (internal/cutover). Off: nothing is
    # exported and the binary behaves as it always has.
    ++ lib.optional cfg.trackerCutover "--set CETA_TRACKER_CUTOVER 1";

  # With trackerCutover on, only these events stay registered (PostToolUse only
  # for background-shell registration).
  cutoverKeptEvents = {
    PreToolUse = true;
    PostToolUse = true;
  };

  hookPkg =
    if wrapArgs == [ ] then
      pkg
    else
      pkgs.symlinkJoin {
        name = "${pkg.name}-wrapped";
        paths = [ pkg ];
        nativeBuildInputs = [ pkgs.makeWrapper ];
        postBuild = ''
          wrapProgram $out/bin/claude-extended-tool-approver \
            ${lib.concatStringsSep " " wrapArgs}
        '';
      };
in
{
  options.phillipgreenii.programs.claude-extended-tool-approver = {
    enable = lib.mkEnableOption "claude-extended-tool-approver permission evaluator";
    package = lib.mkPackageOption pkgs "claude-extended-tool-approver" { };
    finalPackage = lib.mkOption {
      type = lib.types.package;
      readOnly = true;
      default = hookPkg;
      defaultText = lib.literalMD "`package`, wrapped to export the `CETA_*` settings of this module when any is set";
      description = ''
        Read-only output: the binary a hook MUST run, namely `package` wrapped to
        export every `CETA_*` setting of this module (the extra, named-prefix, temp
        and unattended-only roots, the input processors, and the denied roots), or
        `package` itself when none is set. This module installs it on the user's
        PATH. Anything that builds a PATH of its own for a claude session (the
        pg-router ccpool handler's `claudeBaseline`) MUST list THIS package, not
        `package` or `pkgs.claude-extended-tool-approver`: the plugins' hooks run a
        bare `claude-extended-tool-approver`, and the unwrapped binary carries none
        of the settings, so every configured root silently disappears in that
        session (bead pg2-1peo5k).
      '';
    };
    trackerCutover = lib.mkOption {
      type = lib.types.bool;
      default = false;
      description = ''
        Per-machine cut-over switch: hand CETA's recording over to the
        claude-tool-tracker. OFF by default, and no module, host or flake file in
        this repository sets it: a machine nobody has checked keeps all of CETA's
        recording. A consuming flake MUST set it to true only on a machine where the
        tracker is observed recording and its comparison with CETA is clean (or every
        difference is explained and accepted).

        On: the binary stops writing `tool_decisions`, `outcomes` and
        `decision_trace_entries`, stops flushing `rule_errors` to its database (they
        are `ceta.rule_errors` events), and `--source` defaults to `tracker` (the
        database stays readable with `--source ceta`); the
        `pg-claude-extended-tool-approver-recording` plugin, which carries the
        PermissionRequest, PermissionDenied, PostToolUseFailure and SessionEnd
        hooks, is turned off, so only PreToolUse and PostToolUse (background-shell
        registration) stay registered; and, under the hook router, only those two
        delegates are contributed. Off again is the revert: the same hooks and
        recording return. See the package README, "Tracker cut-over switch".
      '';
    };
    inputProcessors = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      default = [ ];
      description = ''
        ORDERED list of commands to rewrite bash commands before execution.
        Each is called as: <command> "<bash-command>" -- except that every
        processor AFTER the first receives the PREVIOUS processor's output as
        its "<bash-command>" instead of the original, so the list composes
        into a single pipeline rather than each processor seeing the same
        input independently. Claude Code runs every matching PreToolUse hook
        in parallel and keeps only the LAST hook's updatedInput wholesale, so
        a second, independent REWRITE-ONLY hook registered directly with
        Claude Code would silently lose to ceta's own rewrite: a rewrite-only
        processor MUST still enter through this list instead of registering a
        hook of its own (bead tc-7m85u) -- that internal composition seam,
        one level BELOW ceta, is unchanged by ADR 0071 (packet C2's own Out
        of scope).

        This is no longer the only way a DECISION-MAKING delegate reaches
        Claude Code, though: since ADR 0071's hook router, such a delegate
        may instead register through
        `programs.claude-hook-router.delegates`, one layer ABOVE ceta
        entirely, which the router dispatches in its own banded priority
        order rather than threading through this pipeline. `inputProcessors`
        stays the required seam only for a processor that needs to compose
        INSIDE ceta's own PreToolUse rewrite.

        Exit 0 + non-empty stdout = rewrite; exit 1+ or empty stdout =
        decline, which passes the PRIOR text through UNCHANGED to the next
        processor in the list (a decline is not the same as removing the
        processor -- the remaining processors still run).

        Each processor runs in a process group of its own with its OWN 3s
        budget (the budget is per processor, not shared across the list); on
        expiry the whole group for THAT processor is killed, that processor
        is treated as a decline, and the chain continues with the remaining
        processors. A process a processor forks MUST NOT keep stdout open
        after the processor exits: the read is cut off 250ms later, the
        possibly-truncated rewrite is discarded (again a decline), and the
        forked process is killed. Every outcome is reported on stderr; none
        of them block the tool call.

        Each processor's environment additionally carries CETA_SESSION_ID,
        CETA_AGENT_ID, CETA_AGENT_TYPE and CETA_CWD, taken from the hook
        payload ceta already parsed. CETA_AGENT_ID/CETA_AGENT_TYPE are
        present but EMPTY in the main session -- only a subagent invocation
        populates them -- so a processor must treat an empty value as "the
        main session," never as "unknown agent."

        LIMITATION -- processors run only when ceta's own verdict is Approve
        or Ask, never on NoOpinion (abstain). Measured 2026-09-16: Claude
        Code matches its settings/--allowedTools allowlist against the
        REWRITTEN command, so rewriting an abstained (allowlisted) command
        can turn a silent auto-run into an interactive prompt -- an `export
        X=1;` / `X=1 <cmd>` prefix on an otherwise-allowlisted command needed
        `Bash(export:*)` to still auto-run. See `phillipgreenii-nix-agent-support`
        ADR 0070.

        DROP RULE (pg2-jwilh) -- a rewrite is DROPPED (ceta emits no
        updatedInput, so the ORIGINAL command runs) when the hook payload cwd
        is inside a linked git worktree AND the rewritten command has a simple
        command whose executable is not git-named but which has a git-named
        word among its arguments (e.g. `rtk git commit`, `rtk rg -n git src`).
        Claude Code's worktree-isolation guard refuses exactly such commands in
        a session isolated with EnterWorktree, and it judges the REWRITTEN
        command. Each drop is logged on stderr. Rewrites of other commands, and
        every rewrite outside a linked worktree, are kept. See ADR 0070.
      '';
    };
    extraReadWriteRoots = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      default = [ ];
      description = ''
        Additional absolute paths whose subtrees the path-safety evaluator
        classifies read-write (exported as CETA_EXTRA_READWRITE_ROOTS, a
        ":"-separated list). Checked after all built-in zones. Empty by default
        so this repo stays generic; set org/machine paths in the consuming flake.
      '';
    };
    extraReadOnlyRoots = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      default = [ ];
      description = ''
        Additional absolute paths whose subtrees the path-safety evaluator
        classifies read-only (exported as CETA_EXTRA_READONLY_ROOTS, a
        ":"-separated list). Checked after all built-in zones. The option
        DEFAULT is empty so the option itself stays generic, but this module
        contributes a base set of home read-only inspection roots when enabled
        (see config, pg2-t76k8); definitions list-merge, so consumer/machine
        additions here are additive on top of that base set.
      '';
    };
    extraReadOnlyPrefixRoots = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      default = [ ];
      example = [
        "/Users/someone/.cache/pd-*"
        "$TMPDIR/pd-*"
      ];
      description = ''
        Named-prefix read-only roots (exported as CETA_EXTRA_READONLY_PREFIX_ROOTS, a
        ":"-separated list). Each entry is `<parent>/<prefix>*`: the path-safety
        evaluator classifies read-only every DIRECT child of `<parent>` whose name is
        `<prefix>` followed by one or more of `A-Za-z0-9._-`, and everything beneath
        that child. It never grants `<parent>` itself, a child whose name merely
        resembles the prefix (`pd` or `pdx-foo` for `pd-*`), a nested directory, or
        anything reached through a symlink or `..` that leaves a matching child. Use it
        where `extraReadOnlyRoots` cannot name a directory exactly (agent scratch
        directories with a generated suffix) without granting the whole parent.

        `<parent>` is an absolute directory, or the literal token `$TMPDIR`: the
        process's own temp directory, resolved when the hook runs (a per-user,
        per-boot `/var/folders/.../T/` is not known at build time). `$TMPDIR` is
        honoured only when it is a directory strictly inside `/private/var/folders`,
        `/private/tmp` or `/tmp`. `<prefix>` MUST start with a letter or digit and end
        with `-`; the only wildcard is that one trailing `*`.

        The parent must pass the `unattendedExtraReadOnlyRoots` shape rules (absolute,
        no `:`, no `.` or `..` segment, not `/`, `/Volumes`, `/Volumes/gitrepos`,
        `/Users`, the home directory or a parent of one, and not, containing or under
        `~/.claude`); the module asserts this. Checked after every built-in zone and
        after the secrets and denyRead guards. Empty by default so this repo stays
        generic; set machine paths in the consuming flake. Definitions list-merge. See
        ADR 0112.
      '';
    };
    extraTempRoots = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      default = [ ];
      description = ''
        Additional absolute directory roots under which a path is classified
        TEMPORARY/disposable (exported as CETA_EXTRA_TEMP_ROOTS, a ":"-separated
        list, merged with any value already in the environment via the
        wrapper's `--suffix`). Temp classification drives the temp-repo carve-out
        (ADR 0059: a git fixture under a temp root is exempt from the `.git`
        write and repo-locating env-var refusals) and the Delete permission for
        temp paths. Use it for a Go build/test temp tree or a Claude Code temp
        tree that does not live under /tmp, /private/tmp or $TMPDIR. Empty by
        default so this repo stays generic; set org/machine paths in the
        consuming flake. Definitions list-merge.

        TWO FACETS, kept separate: this option does NOT make the path-safety
        evaluator treat the root as readable or writable (its /tmp handling is
        hard-wired). A root that must be BOTH temp and usable by path-safety MUST
        be listed in BOTH `extraTempRoots` and `extraReadWriteRoots`.

        Every root must be absolute and must not be `/`, `/Volumes`,
        `/Volumes/gitrepos`, `/Users`, the home directory, or a parent of one of
        those (a too-broad temp root would relax the `.git` write refusals for
        real repositories); the module asserts this.
      '';
    };
    unattendedExtraReadOnlyRoots = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      default = [ ];
      description = ''
        Absolute paths whose subtrees the path-safety evaluator classifies read-only for
        an UNATTENDED session ONLY (exported as CETA_UNATTENDED_EXTRA_READONLY_ROOTS, a
        ":"-separated list): a pg-router pool session, whose permission mode is `dontAsk`
        or whose environment carries CCPOOL_AUTONOMOUS=1. An interactive session never
        sees them, unlike `extraReadOnlyRoots`, which every session shares. Checked after
        every built-in zone and after the secrets and denyRead guards, so a root can only
        make an unknown path known. The session's own $TMPDIR is granted read-write by
        the binary itself, not listed here. Bead pg2-b1lir W3 (ruling pg2-r9kv7). Empty by
        default so this repo stays generic; set machine paths in the consuming flake.
        Definitions list-merge.

        Every root must pass the `extraTempRoots` shape rules (absolute, no `:`, no `.` or
        `..` segment, not `/`, `/Volumes`, `/Volumes/gitrepos`, `/Users`, the home
        directory or a parent of one) and MUST NOT be, contain or sit under `~/.claude`;
        the module asserts this.
      '';
    };
    sweptRoots = lib.mkOption {
      type = lib.types.listOf (
        lib.types.submodule {
          options = {
            path = lib.mkOption {
              type = lib.types.str;
              description = "Absolute root directory (no ':' or newline).";
            };
            marker = lib.mkOption {
              type = lib.types.str;
              description = "Entry directly under `path` that must exist for the root to count.";
            };
            depth = lib.mkOption {
              type = lib.types.ints.positive;
              description = "Sweep depth: a swept unit is `path/<c1>/.../<cdepth>`.";
            };
            exempt = lib.mkOption {
              type = lib.types.listOf lib.types.str;
              default = [ "shared" ];
              description = "First path components directly under `path` that the sweep skips.";
            };
          };
        }
      );
      default = [ ];
      description = ''
        Tmp roots a sweep deletes whole units from, exported as CETA_SWEPT_ROOTS
        (one line per root: `<depth>\t<marker>\t<exempt,comma>\t<path>`). The
        nix-out-link rule learns the swept roots from here, not from the session
        environment, so interactive and pool sessions alike have them. Each
        enabled tmp-root module contributes its root. Empty by default (no flag).
        Definitions list-merge.
      '';
    };
  };

  config = lib.mkIf (config.phillipgreenii.programs.claude-code.enable && cfg.enable) {

    assertions =
      map (root: {
        assertion = tempRootProblem root == null;
        message = "phillipgreenii.programs.claude-extended-tool-approver.extraTempRoots: \"${root}\" ${toString (tempRootProblem root)}";
      }) cfg.extraTempRoots
      ++ map (entry: {
        assertion = prefixRootProblem entry == null;
        message = "phillipgreenii.programs.claude-extended-tool-approver.extraReadOnlyPrefixRoots: \"${entry}\" ${toString (prefixRootProblem entry)}";
      }) cfg.extraReadOnlyPrefixRoots
      ++ map (root: {
        assertion = unattendedRootProblem root == null;
        message = "phillipgreenii.programs.claude-extended-tool-approver.unattendedExtraReadOnlyRoots: \"${root}\" ${toString (unattendedRootProblem root)}";
      }) cfg.unattendedExtraReadOnlyRoots
      ++ map (r: {
        assertion = sweptRootProblem r == null;
        message = "phillipgreenii.programs.claude-extended-tool-approver.sweptRoots: \"${r.path}\" ${toString (sweptRootProblem r)}";
      }) cfg.sweptRoots;

    # Base read-only inspection roots (pg2-t76k8): home dot-files/dirs that are
    # safe to READ for inspection but are deliberately NOT base-code path-safety
    # zones (broadening base zones was rejected in favor of this allow-list).
    # Fed through the existing extraReadOnlyRoots -> CETA_EXTRA_READONLY_ROOTS
    # plumbing; consumer definitions list-merge, so these stay present alongside
    # any org/machine additions. Absolute paths with ~ expanded to the HM home
    # directory, as CETA_EXTRA_READONLY_ROOTS expects (patheval symlink-resolves
    # each at runtime). Individual rc FILES are valid roots (pathContains
    # exact-matches a file). NOT ~/.config / ~/.gc / ~/.colima (secret-adjacent
    # or out of scope).
    phillipgreenii.programs = lib.mkMerge [
      {
        claude-extended-tool-approver.extraReadOnlyRoots = [
          "${config.home.homeDirectory}/.beads"
          "${config.home.homeDirectory}/.zshrc"
          "${config.home.homeDirectory}/.zshenv"
          "${config.home.homeDirectory}/.zprofile"
          "${config.home.homeDirectory}/.profile"
          "${config.home.homeDirectory}/.local/bin"
          "${config.home.homeDirectory}/.local/state"
        ];
      }

      # The two blocks below are each gated on the DECLARING module's options
      # actually being present (routerModulePresent /
      # marketplacesModulePresent), not merely on routerEnabled -- see those
      # bindings' comments above for why `lib.mkIf routerEnabled { ... }`
      # alone is not sufficient when the option path itself is undeclared
      # (e.g. test-pg-wi-flow-module's isolated evalModules context, which
      # imports neither claude-hook-router nor claude-marketplaces).

      (lib.optionalAttrs routerModulePresent {
        # ADR 0071 Phase C, C2: ceta's full real six-event surface, migrated
        # to the router's shared delegates registration point. PreToolUse is
        # the only event with real decision work (handlePreToolUse:
        # permissionDecision/updatedInput); the other five (PostToolUse,
        # PermissionRequest, PermissionDenied, SessionEnd, PostToolUseFailure)
        # are pure side-effect handlers that unconditionally print `{}`
        # (confirmed by re-reading cmd/claude-extended-tool-approver/main.go)
        # -- i.e. observe-contract delegates. Every entry carries NO
        # matcher (match-all), matching ceta's real claude-marketplace/
        # claude-extended-tool-approver/hooks/hooks.json registration today.
        # Ceta's own internal inputProcessors chain is unchanged by this
        # migration -- it remains a separate, already-solved composition
        # layer one level below the router.
        #
        # Per Phase C1's ordering-mechanism correction, the lib.mkOrder wrap
        # goes on the WHOLE LIST assigned here (matching ADR 0020's
        # banded mkOrder convention precedent), never on a
        # per-element priority field.
        claude-hook-router.delegates = lib.mkIf routerEnabled (
          lib.mkOrder 1000 (
            lib.filter (d: !cfg.trackerCutover || cutoverKeptEvents ? ${d.event}) [
              {
                name = "ceta";
                event = "PreToolUse";
                matcher = null;
                command = "claude-extended-tool-approver";
                contract = "decide+rewrite";
                priority = 1000;
              }
              {
                name = "ceta";
                event = "PostToolUse";
                matcher = null;
                command = "claude-extended-tool-approver";
                contract = "observe";
                priority = 1000;
              }
              {
                name = "ceta";
                event = "PermissionRequest";
                matcher = null;
                command = "claude-extended-tool-approver";
                contract = "observe";
                priority = 1000;
              }
              {
                name = "ceta";
                event = "PermissionDenied";
                matcher = null;
                command = "claude-extended-tool-approver";
                contract = "observe";
                priority = 1000;
              }
              {
                name = "ceta";
                event = "SessionEnd";
                matcher = null;
                command = "claude-extended-tool-approver";
                contract = "observe";
                priority = 1000;
              }
              {
                name = "ceta";
                event = "PostToolUseFailure";
                matcher = null;
                command = "claude-extended-tool-approver";
                contract = "observe";
                priority = 1000;
              }
            ]
          )
        );
      })

      (lib.optionalAttrs marketplacesModulePresent {
        # Graceful degradation (ADR 0071 Phase C, C0): once the router is
        # enabled, ceta contributes its five delegates above INSTEAD OF
        # firing through its own committed marketplace plugin's hooks.json --
        # both registrations invoking the same binary for the same event
        # would double-dispatch. Disabled (the default): no override is
        # contributed, so the plugin's own `defaultEnabled = true` applies
        # and ceta's direct registration remains the sole, unmodified
        # fallback dispatch path.
        claude-code.marketplaces.overrides = lib.mkMerge [
          (lib.mkIf routerEnabled {
            claude-extended-tool-approver = false;
          })
          # The recording hooks live in their own plugin so the switch can leave
          # them unregistered per machine; off by default (override absent).
          (lib.mkIf cfg.trackerCutover {
            pg-claude-extended-tool-approver-recording = false;
          })
        ];
      })
    ];

    home = {
      # Plugin registration + content (plugin.json, skills, hooks/hooks.json) now
      # live in the committed claude-marketplace/ tree, built by the nix
      # marketplace package. The marketplace's hooks.json uses a BARE
      # `claude-extended-tool-approver` command; installing hookPkg here puts the
      # (possibly rtk/inputProcessor-wrapped) binary on PATH so that bare command
      # resolves to THIS binary. A session with a PATH of its own (a pool session)
      # gets the same binary through `finalPackage` (bead pg2-1peo5k).
      #
      # sqlite3 and jq are what the plugin's identify-hook-misses skill shells out
      # to (reading the tracker's event_span view, slicing the evaluate export), so
      # they ship with the plugin instead of depending on the machine having them.
      packages = [
        cfg.finalPackage
        pkgs.sqlite
        pkgs.jq
      ];
    };
  };
}
