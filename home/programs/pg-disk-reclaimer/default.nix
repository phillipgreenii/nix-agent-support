{
  config,
  lib,
  pkgs,
  options,
  osConfig ? null,
  ...
}:

let
  cfg = config.phillipgreenii.programs.pg-disk-reclaimer;
  tomlFormat = pkgs.formats.toml { };

  # The observability surface is declared at darwin/system scope. Read it
  # null-safely from osConfig (as home/programs/pg-keep-awake does): absent
  # osConfig, an absent `phillipgreenii.observability` or an absent metrics
  # signal all mean "no metrics". Same gate as the collector's metrics spool
  # receiver.
  obs = if osConfig == null then { } else osConfig.phillipgreenii.observability or { };
  metricsAvailable = (obs.enable or false) && ((obs.signals or { }).metrics or { }).enable or false;
  isDarwin = pkgs.stdenv.hostPlatform.isDarwin;

  # Read from the `options` argument, never from `config`/`pkgs` (using those to
  # choose attribute NAMES is infinite recursion; see home/programs/pa-monitor).
  hasLaunchdRegistry = options.phillipgreenii.programs ? launchdServices;

  # Directory of the scheduled run's logs. The stdout file is JSON lines and its
  # *.jsonl name matches the default log-source glob
  # ${XDG_STATE_HOME}/pg-disk-reclaimer/*.jsonl (darwin/modules/pg-disk-reclaimer),
  # not the stderr file or a rotated archive.
  autoLogDir = "${config.xdg.stateHome}/pg-disk-reclaimer";

  # Registry items for the largest growers on the Data volume (measured on
  # 2026-11-03). Each `path` exists independently of its contents so the CLI's
  # existence guard works (it does not expand globs); the size commands and
  # variants spell out the globs themselves.
  # The recorder store item only works when the recorder's own retention is
  # enabled: its `remove` exits non-zero with removal_disabled otherwise, which
  # made every scheduled run that reached the item report a failure. Read the
  # flag null-safely (the recorder module may not be imported); absent means off.
  recorderStoreId = "pg-claude-code-recorder-store";
  recorderRemoveEnabled = lib.attrByPath [
    "phillipgreenii"
    "programs"
    "pg-claude-code-recorder"
    "remove"
    "enable"
  ] false config;

  growerEntries = [
    {
      id = recorderStoreId;
      description = "pg-claude-code-recorder store: the recorder's own retention command";
      path = "~/.local/share/pg-claude-code-recorder";
      displayCommand = "du -sh ~/.local/share/pg-claude-code-recorder";
      displayTimeoutSeconds = 300;
      sizeKind = "upper_bound";
      sizeMethod = "du-whole-store";
      sizeBasis = "du -sk over the whole recorder store, which also holds live data; the retention command removes only settled Conversations older than the recorder's own remove.after, so it frees at most this much.";
      variants = [
        {
          # Level 3 (deep): a removed Conversation is restorable with the
          # recorder's `extract`, but restoring costs a manual step, so this is
          # not cheap enough for level 2. The recorder refuses to remove anything
          # unless its own remove.enable is set, and it never bypasses its age.
          aggressiveness = 3;
          variantDescription = "recorder retention: remove every settled Conversation older than remove.after (restorable with extract)";
          dryRunCommand = "pg-claude-code-recorder remove --dry-run";
          removeCommand = "pg-claude-code-recorder remove --all-eligible --yes";
        }
      ];
    }
    {
      id = "pg-ccaudit-index";
      description = "pg-ccaudit index: files whose newest event is older than 45 days";
      path = "~/.local/share/pg-ccaudit";
      displayCommand = "du -sh ~/.local/share/pg-ccaudit";
      displayTimeoutSeconds = 300;
      sizeCommand = "du -sk ~/.local/share/pg-ccaudit/transcripts.db* 2>/dev/null | awk '{s+=$1} END {print s+0}'";
      sizeKind = "upper_bound";
      sizeMethod = "du-whole-db";
      sizeBasis = "du -sk over transcripts.db and its WAL/SHM files (the gold set and lock file are excluded); the prune keeps every file whose newest event is within 45 days, so it frees at most this much.";
      variants = [
        {
          # Level 4 (costly or irreversible): pruned rows are gone from the index.
          # The index is fed by the recorder's change feed with a cursor kept in the
          # index, so removed history is not re-read, and a recorder resync could only
          # restore what the recorder itself still holds. Retention window: 45 days,
          # several times the look-back of the analysis skills (improvement-retro,
          # tool-error-waste-review), which work in weeks; see
          # docs/retention.md in packages/pg-ccaudit. VACUUM needs up to about 2 x the
          # database size plus the WAL plus a margin free (the command refuses with a
          # non-zero exit, not 75, when that is not available, so a refusal reports
          # failed), so this is not a low-disk-space emergency tool and is never part
          # of the scheduled run (levels 1 to 3 only).
          aggressiveness = 4;
          variantDescription = "pg-ccaudit prune: drop indexed files whose newest event is older than 45 days, then VACUUM (no undo)";
          dryRunCommand = "pg-ccaudit prune --days 45";
          removeCommand = "pg-ccaudit prune --days 45 --yes";
        }
      ];
    }
    {
      id = "ceta-asks-db";
      description = "claude-extended-tool-approver decision log: rows older than 90 days, sampled into fixtures first";
      path = "~/.local/share/claude-extended-tool-approver";
      displayCommand = "du -sh ~/.local/share/claude-extended-tool-approver";
      displayTimeoutSeconds = 300;
      sizeCommand = "du -sk ~/.local/share/claude-extended-tool-approver/asks.db* 2>/dev/null | awk '{s+=$1} END {print s+0}'";
      sizeKind = "upper_bound";
      sizeMethod = "du-whole-db";
      sizeBasis = "du -sk over asks.db and its WAL/SHM files (the backups directory is excluded); archive keeps every decision row newer than 90 days, so it frees at most this much.";
      variants = [
        {
          # Level 4 (costly or irreversible): the archive command deletes the old
          # decision rows for good; only a representative sample (every annotated
          # miss and match, plus a spread per tool and outcome) survives in the
          # fixtures file it writes first. Retention window: 90 days, enough
          # history for identify-hook-misses and engine A/B replays, which work on
          # recent behaviour, and annotated ground truth survives in the fixtures.
          # VACUUM needs free space about the size of the database. Never part of
          # the scheduled run (levels 1 to 3 only). See
          # packages/claude-extended-tool-approver/docs/retention.md.
          aggressiveness = 4;
          variantDescription = "CETA archive: sample fixtures, delete decision rows older than 90 days, then VACUUM (no undo beyond the fixtures)";
          dryRunCommand = "claude-extended-tool-approver archive --days 90 --dry-run";
          removeCommand = "mkdir -p ~/.local/share/claude-extended-tool-approver/archive-fixtures && claude-extended-tool-approver archive --days 90 --yes --fixtures-out ~/.local/share/claude-extended-tool-approver/archive-fixtures/archive-$(date +%Y-%m-%d).json";
        }
      ];
    }
    {
      id = "pg2-scratch-caches";
      description = "~/.cache/pg2-*-scratch: per-bead scratch directories untouched for 7 days";
      path = "~/.cache";
      displayCommand = "du -sch ~/.cache/pg2-*-scratch | tail -1";
      displayTimeoutSeconds = 300;
      sizeCommand = "du -sk ~/.cache/pg2-*-scratch 2>/dev/null | awk '{s+=$1} END {print s+0}'";
      sizeKind = "upper_bound";
      sizeMethod = "du-all-scratch-dirs";
      sizeBasis = "du -sk summed over every pg2-*-scratch directory, including ones modified in the last 7 days that the variant keeps, so a reclaim frees at most this much.";
      variants = [
        {
          # Level 2 (caches): scratch is by definition disposable and nothing
          # needs it after a week; a deleted file is simply regenerated or lost
          # scratch, which no later step depends on. Directories modified within
          # 7 days are left alone.
          aggressiveness = 2;
          variantDescription = "delete files in pg2-*-scratch directories not modified for 7 days";
          dryRunCommand = "find ~/.cache/pg2-*-scratch -type f -mtime +7 2>/dev/null | wc -l";
          removeCommand = "find ~/.cache/pg2-*-scratch -type f -mtime +7 -delete 2>/dev/null; true";
        }
      ];
    }
    {
      id = "library-caches";
      description = "~/Library/Caches: per-app caches not accessed for 30 days";
      path = "~/Library/Caches";
      displayCommand = "du -sh ~/Library/Caches";
      displayTimeoutSeconds = 300;
      sizeKind = "upper_bound";
      sizeMethod = "du-whole-root";
      sizeBasis = "du -sk over the whole caches directory, including files accessed within 30 days that the variant keeps, so a reclaim frees at most this much.";
      variants = [
        {
          # Level 2 (caches): apps refill their own caches on demand (a slow
          # first launch, a re-download of cached data). Only files not accessed
          # for 30 days are removed, so anything in active use stays.
          aggressiveness = 2;
          variantDescription = "delete cache files not accessed for 30 days";
          dryRunCommand = "find ~/Library/Caches -type f -atime +30 2>/dev/null | wc -l";
          removeCommand = "find ~/Library/Caches -type f -atime +30 -delete 2>/dev/null; true";
        }
      ];
    }
    {
      id = "treefmt-eval-cache";
      description = "~/.cache/treefmt/eval-cache: treefmt evaluation-cache databases not modified for 30 days";
      path = "~/.cache/treefmt/eval-cache";
      displayCommand = "du -sh ~/.cache/treefmt/eval-cache";
      displayTimeoutSeconds = 300;
      sizeKind = "upper_bound";
      sizeMethod = "du-whole-root";
      # treefmt 2.6.0 `--help` documents --clear-cache as "reset the evaluation
      # cache" and --no-cache; no size cap was found (read from the help text,
      # not the source). treefmt keeps one <64-hex>.db per tree root, so every
      # worktree adds a file and nothing prunes them.
      sizeBasis = "du -sk over the whole eval-cache directory, including .db files modified within 30 days that the variant keeps, so a reclaim frees at most this much.";
      variants = [
        {
          # Level 2 (caches): a removed database is re-created by the next treefmt
          # run in that tree, which is slower once and has no correctness effect.
          # Modification time, not access time, because access time is unreliable
          # on this setup (on the audit date 1431 files were over 30 days by atime
          # but 1467 by mtime).
          aggressiveness = 2;
          variantDescription = "delete treefmt eval-cache .db files not modified for 30 days";
          dryRunCommand = "find ~/.cache/treefmt/eval-cache -type f -name '*.db' -mtime +30 2>/dev/null | wc -l";
          removeCommand = "find ~/.cache/treefmt/eval-cache -type f -name '*.db' -mtime +30 -delete 2>/dev/null; true";
        }
      ];
    }
    {
      # Measured 2026-12-27 on a Linux host at 87 percent full: 28 GiB, the single
      # largest item, of which 16.1 GiB was unused for 3 days. A host that exports
      # GOCACHE elsewhere (the shared build_tmp cache) configures its own item for
      # that path with the same two built-in commands.
      id = "go-build-cache";
      description = "~/.cache/go-build: Go build cache entries unused for 3 days (Go's own trim rule)";
      path = "~/.cache/go-build";
      displayCommand = "du -sh ~/.cache/go-build";
      displayTimeoutSeconds = 300;
      sizeKind = "upper_bound";
      sizeMethod = "du-whole-root";
      sizeBasis = "du -sk over the whole build cache, including entries used within 3 days that the trim keeps, so a reclaim frees at most this much.";
      variants = [
        {
          # Level 3 (deep): the Go build cache is the reference case of the scale.
          # A trimmed entry is rebuilt from local sources (minutes of CPU, the
          # standard library twice under -race), with no network. 3 days keeps the
          # entries a working week still touches, and the trim never removes
          # README, trim.txt, testexpire.txt or fuzz/.
          aggressiveness = 3;
          variantDescription = "go-cache-trim: remove Go build cache entries unused for 3 days";
          dryRunCommand = "${reclaimerBin} go-cache-trim --cache ~/.cache/go-build --older-than-days 3 --dry-run";
          removeCommand = "${reclaimerBin} go-cache-trim --cache ~/.cache/go-build --older-than-days 3";
        }
      ];
    }
    {
      # Measured 2026-12-27: 14 GiB of rootless podman storage holding only
      # images (build layers and base images), no containers and no volumes.
      id = "podman-storage";
      description = "~/.local/share/containers/storage: unused rootless podman images (containers and volumes are never touched)";
      path = "~/.local/share/containers/storage";
      displayCommand = "du -sh ~/.local/share/containers/storage";
      displayTimeoutSeconds = 300;
      sizeKind = "upper_bound";
      sizeMethod = "du-whole-root";
      sizeBasis = "du -sk over the whole storage directory, which also holds containers and volumes and the images a container uses that the prune keeps, so a reclaim frees at most this much.";
      variants = [
        {
          # Level 4 (costly or irreversible): a removed image comes back only by a
          # pull or a rebuild, which needs the network (the scale's level 4 rule),
          # so it sits behind the confirmation gate and the scheduled run never
          # reaches it. `image prune --all` removes only images no container uses;
          # containers and volumes are not touched. Exit 75 (skipped, not failed)
          # on a host with no podman, where the directory may still exist.
          aggressiveness = 4;
          variantDescription = "podman image prune --all: remove every image no container uses (re-pulled or rebuilt on demand)";
          dryRunCommand = "command -v podman >/dev/null 2>&1 || exit 75; podman system df";
          removeCommand = "command -v podman >/dev/null 2>&1 || exit 75; podman image prune --all --force";
        }
      ];
    }
    {
      id = "nix-store-gc";
      description = "/nix/store: unrooted store paths, removed by nix-collect-garbage (no generations are deleted)";
      path = "/nix/store";
      displayCommand = "command -v nix-collect-garbage >/dev/null 2>&1 && nix-collect-garbage --dry-run 2>&1 | tail -1";
      displayTimeoutSeconds = 300;
      sizeCommand = "echo 0";
      sizeKind = "lower_bound";
      sizeMethod = "not-measured";
      sizeBasis = "nix-collect-garbage --dry-run reports a path count, not bytes, and sizing the dead set needs a walk of the store, so the size is reported as 0 and the real freed amount is only known after the run (6.4 GiB on 2026-12-27 after stale out-links were removed).";
      variants = [
        {
          # Level 4 (touches live shared state), not the level 2 the scale gives a
          # plain content-addressed GC: an unrooted path is also the output of a
          # `nix build --no-link` that a concurrent agent session has built but not
          # yet used, so a collection can delete it from under that session. It
          # deletes no generation and no GC root, so nothing is forfeited. Never
          # part of the scheduled run (levels 1 to 3 only).
          aggressiveness = 4;
          variantDescription = "nix-collect-garbage: delete unrooted store paths (no generations or roots are removed)";
          dryRunCommand = "command -v nix-collect-garbage >/dev/null 2>&1 || exit 75; nix-collect-garbage --dry-run";
          removeCommand = "command -v nix-collect-garbage >/dev/null 2>&1 || exit 75; nix-collect-garbage";
        }
      ];
    }
  ];

  # The stray-nix-gcroots item (see the strayGcRoots options). The library is
  # sourced by ABSOLUTE store path inside a ( ) subshell, like the tmp sweep, and
  # reads its roots from two environment variables that default to the real ones;
  # a test harness overrides them to stay hermetic.
  stray = cfg.strayGcRoots;
  strayLib = "${../../../packages/pg-disk-reclaimer/pg-disk-reclaimer/pgdr-stray-gcroots.bash}";
  strayCanonicalFile = pkgs.writeText "pg-disk-reclaimer-stray-canonical-roots" (
    lib.concatMapStrings (g: g + "\n") (stray.canonicalRoots ++ stray.extraCanonicalRoots)
  );
  straySweptFile = pkgs.writeText "pg-disk-reclaimer-stray-swept-roots" (
    lib.concatMapStrings (
      r: "${r.path}\t${r.marker}\t${toString r.depth}\t${lib.concatStringsSep "," r.exempt}\n"
    ) stray.sweptRoots
  );
  strayInvoke =
    call:
    ": ; ( PGDR_GCROOTS_AUTO_DIR=\"\${PGDR_GCROOTS_AUTO_DIR:-/nix/var/nix/gcroots/auto}\"; PGDR_NIX_STORE_DIR=\"\${PGDR_NIX_STORE_DIR:-/nix/store}\"; PGDR_NIX_DB=\"\${PGDR_NIX_DB:-/nix/var/nix/db/db.sqlite}\"; . ${lib.escapeShellArg strayLib} && ${call} ${
      toString (stray.minAgeDays * 1440)
    } ${lib.escapeShellArg strayCanonicalFile} ${lib.escapeShellArg straySweptFile} )";
  strayCommand = mode: strayInvoke "pgdr_stray_gcroots ${mode}";
  strayEntry = {
    id = "stray-nix-gcroots";
    description = "stray-nix-gcroots: user-owned out-links in the auto GC-root directory older than ${toString stray.minAgeDays} days that are neither canonical roots nor inside a swept tmp root";
    path = "/nix/var/nix/gcroots/auto";
    displayCommand = strayCommand "dry";
    displayTimeoutSeconds = 300;
    sizeCommand = strayInvoke "pgdr_stray_size";
    sizeKind = "estimate";
    sizeMethod = "gcroot-closure-delta";
    sizeBasis = ''
      MEASURES: the KiB (bytes / 1024) a GC could free once the listed links are removed: the
      summed narSize of the live closure of all GC roots (`nix-store --gc --print-roots`, minus
      `{temp:*}` roots) minus that of the same roots without the candidate links. The closure is
      computed from nix's SQLite database ($PGDR_NIX_DB, opened read-only) without running the
      collector, following keep-derivations (a live path keeps its deriver) and keep-outputs (a
      live .drv keeps its DerivationOutputs) as `nix config show` reports them. With no
      candidates it prints 0 and never opens the database.
      WHY AN ESTIMATE: it reads nix's internal SQLite schema (a schema change makes it print
      nothing, so the size is shown as unknown); narSize is the NAR size, not on-disk APFS usage;
      and a root created or dropped between the two steps shifts the figure. Removal frees
      nothing until the next GC runs.
    '';
    variants = lib.optional (stray.removeAtLevel != null) {
      # Level 4 (costly or irreversible) is the default: removing a link lets the
      # next nix GC delete its closure, and rebuilding or re-downloading that
      # closure costs minutes and the network, and a link the operator wanted is
      # not restorable. A consumer that has judged these links finished-session
      # scratch (the same class as the claude-code-tmp level-1 variant) sets the
      # level lower through strayGcRoots.removeAtLevel and records why beside it.
      aggressiveness = stray.removeAtLevel;
      variantDescription = "remove user-owned out-links older than ${toString stray.minAgeDays} days that point into the store and are not canonical or inside a swept tmp unit";
      dryRunCommand = strayCommand "dry";
      removeCommand = strayCommand "apply";
    };
  };

  # The cache-scratch-entries item (see the cacheScratch options). Same shape as
  # the stray item: the library is sourced by ABSOLUTE store path inside a ( )
  # subshell and reads $HOME/.cache, so a test harness overrides HOME.
  cs = cfg.cacheScratch;
  csLib = "${../../../packages/pg-disk-reclaimer/pg-disk-reclaimer/pgdr-cache-scratch.bash}";
  # Top-level ~/.cache names that other items of this module already own, read from
  # their paths instead of being listed twice (a glob or a bare ~/.cache path owns
  # no single name). Other modules' items cannot be read here (this item is itself
  # part of registryEntries, so reading the merged list recurses infinitely); they
  # extend `extraAllowlist` instead.
  csDerivedNames = lib.concatMap (
    e:
    let
      m = builtins.match "~/\\.cache/([^/*]+)(/.*)?" e.path;
    in
    lib.optional (m != null) (builtins.head m)
  ) growerEntries;
  csAllowlistFile = pkgs.writeText "pg-disk-reclaimer-cache-scratch-allowlist" (
    lib.concatMapStrings (n: n + "\n") (
      lib.unique (cs.allowlist ++ cs.extraAllowlist ++ csDerivedNames)
    )
  );
  csInvoke =
    mode:
    ": ; ( . ${lib.escapeShellArg csLib} && pgdr_cache_scratch ${mode} ${toString cs.minAgeDays} ${lib.escapeShellArg csAllowlistFile} )";
  csEntry = {
    id = "cache-scratch-entries";
    description = "~/.cache top-level entries not on the tool-cache allowlist, untouched for ${toString cs.minAgeDays} days and not open: abandoned agent scratch";
    path = "~/.cache";
    displayCommand = csInvoke "dry";
    displayTimeoutSeconds = 300;
    sizeCommand = csInvoke "size";
    sizeKind = "upper_bound";
    sizeMethod = "du-non-allowlisted-entries";
    sizeBasis = "du -sk summed over every top-level ~/.cache entry that is not on the allowlist, including entries modified within ${toString cs.minAgeDays} days or held open that the variant keeps, so a reclaim frees at most this much.";
    variants = [
      {
        # Level 2 (caches), by analogy with pg2-scratch-caches: this is scratch
        # that agents leave directly under ~/.cache against the rule that scratch
        # belongs under CLAUDE_CODE_TMPDIR; nothing needs it once no file in the
        # tree changed for ${toString cs.minAgeDays} days (operator ruling, Phillip,
        # 2026-12-03: "b, but make it 30 days") and no process holds a file open
        # in it, so a removal loses only disposable files, never state a later
        # step reads. Not level 1 because the allowlist is a denylist in disguise:
        # an unlisted tool cache would be rebuilt, which costs time. Not level 3
        # because nothing here is costly or manual to restore.
        aggressiveness = 2;
        variantDescription = "remove top-level ~/.cache entries not on the allowlist whose whole tree is untouched for ${toString cs.minAgeDays} days and that have no open file";
        dryRunCommand = csInvoke "dry";
        removeCommand = csInvoke "apply";
      }
    ];
  };

  # The CLI's schema validator rejects a present-but-null displayTimeoutSeconds,
  # sizeCommand, sizeKind, sizeMethod, sizeBasis or heldSizeCommand (absent
  # means "use the default"), so an unset optional
  # (null) field must be DROPPED from the rendered entry, never written as
  # `null`. Applies to the item level only: variants carry no optional fields.
  dropNullFields = lib.filterAttrs (_name: value: value != null);
  renderedRegistryEntries = map dropNullFields cfg.registryEntries;

  registryFile =
    (pkgs.formats.json { }).generate "pg-disk-reclaimer-registry.json"
      renderedRegistryEntries;
  telemetryFile = tomlFormat.generate "pg-disk-reclaimer-telemetry.toml" (
    {
      enabled = true;
    }
    // lib.optionalAttrs (cfg.telemetry.spoolDir != null) { spool_dir = cfg.telemetry.spoolDir; }
  );

  # The reclaimer reads its registry from ${XDG_CONFIG_HOME:-$HOME/.config}/pg-disk-reclaimer
  # and has no registry flag, and the registry names the commands a run executes. An
  # attention action therefore runs it with XDG_CONFIG_HOME pointing at this store
  # directory (the same rendered files this module installs), so a user-writable file
  # under the caller's home cannot decide what an allowed dry run executes or what the
  # operator's apply click deletes.
  configPin = pkgs.linkFarm "pg-disk-reclaimer-pinned-config" (
    [
      {
        name = "pg-disk-reclaimer/registry.json";
        path = registryFile;
      }
    ]
    ++ lib.optional cfg.telemetry.enable {
      name = "pg-disk-reclaimer/telemetry.toml";
      path = telemetryFile;
    }
  );

  # Attention-item actions (the low-disk example). Defined only when the registry
  # module is declared: defining an undeclared option fails evaluation even under
  # mkIf false, and tests evaluate this module without the actions module.
  hasAttentionActions = options.phillipgreenii.programs ? pg-attention-actions;
  aa = cfg.attentionActions;
  reclaimerBin = "${cfg.package}/bin/pg-disk-reclaimer";
  actionsOf = config.phillipgreenii.programs.pg-attention-actions.actions;

  # Selection facts for one reclaim argv: its verb flags, aggressiveness ceiling and item ids.
  parseReclaim =
    argv:
    let
      rest = lib.drop 1 argv;
      isReclaim = rest != [ ] && lib.head rest == "reclaim";
      args = lib.drop 1 rest;
      levelIdx = lib.filter (i: lib.elemAt args i == "--aggressiveness") (
        lib.range 0 (lib.length args - 1)
      );
      levelAt = if levelIdx == [ ] then null else lib.head levelIdx;
      level = if levelAt == null then null else lib.toIntBase10 (lib.elemAt args (levelAt + 1));
      ids = lib.filter (a: !(lib.hasPrefix "-" a)) (
        lib.imap0 (i: a: if levelAt != null && i == levelAt + 1 then "--" else a) args
      );
    in
    {
      inherit isReclaim level ids;
      apply = lib.elem "--apply" args;
    };

  registryIds = map (e: e.id) cfg.registryEntries;

  # True when some selected item has a variant at level 4 or 5 within the ceiling:
  # under --apply the tool then asks its own confirmation on the terminal.
  selectionAsks =
    p:
    lib.any (
      e:
      lib.elem e.id p.ids && lib.any (v: v.aggressiveness >= 4 && v.aggressiveness <= p.level) e.variants
    ) cfg.registryEntries;

  reclaimArgv =
    extra:
    [
      reclaimerBin
      "reclaim"
      "--aggressiveness"
      (toString aa.aggressiveness)
    ]
    ++ extra
    ++ aa.itemIds;
  applyAsks = selectionAsks {
    level = aa.aggressiveness;
    ids = aa.itemIds;
  };

  # Every entry whose argv[0] is this module's reclaimer binary, wherever defined.
  reclaimEntries = lib.filterAttrs (
    _: a: (parseReclaim a.argv).isReclaim && lib.head a.argv == reclaimerBin
  ) actionsOf;

  reclaimAssertions = lib.concatLists (
    lib.mapAttrsToList (
      id: a:
      let
        p = parseReclaim a.argv;
        where = "pg-disk-reclaimer attention action '${id}'";
        missing = lib.filter (i: !(lib.elem i registryIds)) p.ids;
      in
      [
        {
          assertion = missing == [ ];
          message = "${where}: argv names item ids absent from the reclaimer registry: ${lib.concatStringsSep ", " missing}";
        }
        {
          assertion = (a.env.XDG_CONFIG_HOME or null) == "${configPin}";
          message = "${where}: env.XDG_CONFIG_HOME MUST be the store directory holding this module's rendered registry (${configPin}), so a user-writable registry cannot decide what the action executes";
        }
        {
          assertion = !p.apply || a.agent == "human_only";
          message = "${where}: a reclaim --apply entry MUST be agent = human_only (agents run only a dry run)";
        }
        {
          assertion = !p.apply || p.level == null || !(selectionAsks p) || a.requires_interactive;
          message = "${where}: --apply with a level 4 or 5 variant within --aggressiveness ${toString p.level} asks its own confirmation on the terminal, so the entry MUST set requires_interactive = true";
        }
        {
          assertion = !p.apply || p.level == null || selectionAsks p || a.confirm;
          message = "${where}: --apply with no level 4 or 5 variant selected never asks, so the entry MUST set confirm = true";
        }
      ]
    ) reclaimEntries
  );
in
{
  options.phillipgreenii.programs.pg-disk-reclaimer = {
    enable = lib.mkEnableOption "pg-disk-reclaimer";
    package = lib.mkPackageOption pkgs "pg-disk-reclaimer" { };

    growerEntries.enable = lib.mkOption {
      type = lib.types.bool;
      default = true;
      description = ''
        Contribute the registry items for the largest growers on the Data
        volume: the pg-claude-code-recorder store (through the recorder's own
        retention command only), the pg-ccaudit index (pruned to 45 days) and
        the claude-extended-tool-approver decision log (pruned to 90 days),
        both level 4, `~/.cache/pg2-*-scratch` and `~/Library/Caches`, the
        Go build cache `~/.cache/go-build` (entries unused for 3 days, level 3),
        rootless podman image storage (level 4) and the Nix store GC (level 4).
        Each has a size, a dry-run command and an age cutoff.
      '';
    };

    strayGcRoots = {
      enable = lib.mkOption {
        type = lib.types.bool;
        default = true;
        description = ''
          Contribute the registry item `stray-nix-gcroots`: a scheduled backstop
          that lists (dry run) and removes user-owned out-links older than
          `minAgeDays` whose GC-root entry sits in `/nix/var/nix/gcroots/auto`,
          that point into the store, and that are neither canonical roots
          (`canonicalRoots`, `extraCanonicalRoots`) nor allowed links of a swept
          tmp root (`sweptRoots`). It never touches the root-owned auto entries,
          the store or any directory. To keep a root deliberately, register it as
          a direct root under `/nix/var/nix/gcroots/per-user/$USER` (which the
          item does not read) or add it to `extraCanonicalRoots`. The default
          removal level is 4, behind the confirmation gate, so nothing is deleted
          automatically unless a consumer lowers `removeAtLevel`.
        '';
      };
      minAgeDays = lib.mkOption {
        type = lib.types.ints.positive;
        default = 7;
        description = "Only links whose own modification time is older than this many days are candidates.";
      };
      removeAtLevel = lib.mkOption {
        type = lib.types.nullOr (lib.types.ints.between 1 5);
        default = 4;
        description = ''
          Aggressiveness level of the removal variant. The default 4 puts it
          behind the confirmation gate (the scheduled `auto` job only reaches
          levels 1 to 3, so it never removes anything). A consumer that has
          decided the links are finished-session scratch MAY set 1 so the
          scheduled job removes them; record that ruling beside the setting.
          `null` registers the item for listing only (no removal variant).
        '';
      };
      canonicalRoots = lib.mkOption {
        type = lib.types.listOf lib.types.str;
        default = [
          "/nix/var/nix/profiles/*"
          "${config.home.homeDirectory}/.local/state/nix/profiles/*"
          "${config.home.homeDirectory}/.nix-profile*"
          "${config.home.homeDirectory}/.local/state/home-manager/gcroots/*"
          "*/pg-hooks/gen-*/bundle"
          "*/.flox/run/*"
          "*/.devbox/nix/profile/*"
          "*/.direnv/*"
        ];
        defaultText = lib.literalMD "profiles, home-manager roots, per-clone hook bundles, flox, devbox and direnv links";
        description = ''
          Shell globs (`*` also matches `/`) of out-link paths that are kept on
          purpose and never listed.
        '';
      };
      extraCanonicalRoots = lib.mkOption {
        type = lib.types.listOf lib.types.str;
        default = [ ];
        description = "Further canonical globs, added to `canonicalRoots` (for example a build result link kept on purpose).";
      };
      sweptRoots = lib.mkOption {
        type = lib.types.listOf (
          lib.types.submodule {
            options = {
              path = lib.mkOption {
                type = lib.types.str;
                description = "Absolute path of the swept tmp root.";
              };
              marker = lib.mkOption {
                type = lib.types.str;
                description = "Marker file name; the root counts only while `<path>/<marker>` exists.";
              };
              depth = lib.mkOption {
                type = lib.types.ints.positive;
                description = "Depth of the swept units below the root.";
              };
              exempt = lib.mkOption {
                type = lib.types.listOf lib.types.str;
                default = [ "shared" ];
                description = "Top-level names the sweep never removes; links below them are not inside a swept unit.";
              };
            };
          }
        );
        default = [ ];
        description = ''
          Swept tmp roots, contributed by the tmp-root modules. A link strictly
          inside a swept unit (at least depth + 1 components below the root, first
          component not exempt) is removed with its unit by the sweep, so the
          backstop leaves it alone.
        '';
      };
    };

    cacheScratch = {
      enable = lib.mkOption {
        type = lib.types.bool;
        default = true;
        description = ''
          Contribute the registry item `cache-scratch-entries`: it removes a
          top-level `~/.cache` entry when its name is not on the allowlist, no
          file anywhere under it was modified in the last `minAgeDays` days and
          no process has a file open under it. Entries are removed whole (after
          `chmod -R u+w`, for read-only Go module trees). Level 2 (caches); the
          item `pg2-scratch-caches` stays: it trims files in `pg2-*-scratch`
          after 7 days, a shorter age than this item's.
        '';
      };
      minAgeDays = lib.mkOption {
        type = lib.types.ints.positive;
        default = 30;
        description = "An entry is a candidate only when nothing in its tree was modified within this many days (operator ruling, Phillip, 2026-12-03: \"b, but make it 30 days\").";
      };
      allowlist = lib.mkOption {
        type = lib.types.listOf lib.types.str;
        default = [
          ".DS_Store"
          ".keep"
          "bat"
          "buf"
          "bun"
          "colima"
          "dconf"
          "devbox"
          "fastfetch"
          "flox"
          "gh"
          "ghostty"
          "lua-language-server"
          "nix"
          "nix-output-monitor"
          "node"
          "nvim"
          "opencode"
          "pip"
          "pre-commit"
          "prek"
          "prisma"
          "puppeteer"
          "pyright-python"
          "starship"
          "tilt-dev"
          "tldr"
          "treefmt"
          "typescript"
          "uv"
          "yarn"
          # tool-owned state found in the 2026-12-03 census keep list
          "taskfile"
          "chrome-tabs-exporter"
          "lat-menubar"
          "pa-monitor"
          "pg-disk-reclaimer"
          "pg-review"
          "tmux-nerd-font-window-name"
          # held until someone shows they are scratch
          "claude-agents-tui"
          "contained-claude-tests"
          "gh-zpr"
          "mmdr"
          "otel-spool"
          "pa-poll.last"
          "pgm-store"
          "pkg"
          "tooling"
        ];
        description = ''
          Top-level `~/.cache` entry names that are never removed. The seed is the
          tool caches and tool-owned state found by the 2026-12-03 census. Names
          that other items of this module already own (from their `path`) are
          added automatically. A module that owns another top-level entry MUST add
          its name to `extraAllowlist` rather than replacing this list.
        '';
      };
      extraAllowlist = lib.mkOption {
        type = lib.types.listOf lib.types.str;
        default = [ ];
        description = "Further top-level `~/.cache` names that are never removed, appended to `allowlist` (a `listOf` merges by concatenation, so any module can contribute).";
      };
    };

    auto = {
      enable = lib.mkEnableOption ''
        a scheduled launchd job (darwin only) that runs `pg-disk-reclaimer auto`:
        it picks aggressiveness 1, 2 or 3 from the free space on the Data
        volume, reclaims, logs one JSON line per run, and logs an ERROR line
        (the alert) when free space is below the lowest threshold. Levels 4 and
        5 are never run by it. A run on battery power is skipped (one JSON line
        with skipped true and reason battery); `pg-disk-reclaimer auto
        --ignore-power` overrides that for a manual run. Needs phillipgreenii-nix-personal's HM
        `launchdServices` registry
      '';

      thresholds = {
        level1BelowGb = lib.mkOption {
          type = lib.types.ints.positive;
          default = 60;
          description = "Run aggressiveness 1 when the Data volume has less than this many GiB free.";
        };
        level2BelowGb = lib.mkOption {
          type = lib.types.ints.positive;
          default = 45;
          description = "Run aggressiveness 2 when the Data volume has less than this many GiB free.";
        };
        level3BelowGb = lib.mkOption {
          type = lib.types.ints.positive;
          default = 30;
          description = ''
            Run aggressiveness 3 when the Data volume has less than this many GiB
            free, and raise the alert (an ERROR line in the run log). This is the
            lowest threshold. MUST be less than or equal to level2BelowGb, which
            MUST be less than or equal to level1BelowGb.
          '';
        };
      };

      maxLevel = lib.mkOption {
        type = lib.types.ints.between 1 3;
        default = 3;
        description = ''
          Highest aggressiveness the scheduled run may use (passed as
          `--max-level`). Free space that selects a higher level runs this level
          instead; the alert still keys on the lowest threshold. 1 keeps the run
          to the fast items. The scheduled run never overlaps itself (a lock) and
          kills any item's remove command after 30 minutes; a consumer that sets
          this below 3 SHOULD record the ruling that chose it beside the setting.
        '';
      };

      intervalSeconds = lib.mkOption {
        type = lib.types.ints.positive;
        default = 900;
        description = ''
          How often launchd runs the job (StartInterval). This is a cadence, not
          a duration bound: a run that outlasts it makes launchd skip the tick
          (and the run lock would refuse an overlap anyway), so a long run only
          delays the next one. See docs/adr/0137.
        '';
      };

      sweepBudgetSeconds = lib.mkOption {
        type = lib.types.ints.unsigned;
        default = 300;
        description = ''
          Time box (PGDR_TMP_SWEEP_BUDGET_SECONDS, 0 = unlimited) for each
          scratch-root idle sweep (claude-code-tmp, build-tmp) inside the
          scheduled run. A sweep that spends it stops cleanly and the next run
          resumes from a cursor, so a smaller value spreads one walk over more
          runs instead of holding every run for the whole walk. Applies to the
          scheduled run only; the daily sweep keeps the library default.
        '';
      };
    };

    telemetry = {
      enable = lib.mkOption {
        type = lib.types.bool;
        default = metricsAvailable;
        defaultText = lib.literalMD "the observability stack's metrics signal is enabled (read null-safely from `osConfig`)";
        description = ''
          Write the reclaimer's own metrics (duration, outcome and level per
          registry item, and per whole `auto` run) as OTLP-JSON gauge files into
          the collector's file spool, the way `pn` does. Rendered as
          `~/.config/pg-disk-reclaimer/telemetry.toml`.
        '';
      };
      spoolDir = lib.mkOption {
        type = lib.types.nullOr lib.types.str;
        default = null;
        description = ''
          Absolute spool directory. When null the tool uses
          `''${XDG_STATE_HOME:-$HOME/.local/state}/otel-spool`, which the
          collector's metrics receiver reads (`metrics/` below it).
        '';
      };
    };

    attentionActions = {
      enable = lib.mkOption {
        type = lib.types.bool;
        default = cfg.growerEntries.enable;
        defaultText = lib.literalMD "`growerEntries.enable` (the default item ids are the grower entries)";
        description = ''
          Contribute the low-disk attention actions to the pg-attention-actions
          registry when that module is declared: `disk-reclaim-dry-run` (an agent
          MAY run it) and `disk-reclaim-apply` (human only), and a rule offering
          both next to the host disk alerts. Both pin the reclaimer's registry to
          this module's rendered copy in the store.
        '';
      };
      itemIds = lib.mkOption {
        type = lib.types.listOf lib.types.str;
        default = [
          "pg2-scratch-caches"
          "library-caches"
          "treefmt-eval-cache"
        ];
        description = ''
          Registry item ids the actions select. Each MUST exist in the merged
          registry (asserted), because the agent-run dry run is approved only with
          explicit ids.
        '';
      };
      aggressiveness = lib.mkOption {
        type = lib.types.ints.between 0 5;
        default = 2;
        description = ''
          The `--aggressiveness` ceiling both actions pass. The apply entry is
          interactive when the selection holds a level 4 or 5 variant within it
          (the tool then asks its own confirmation), and confirms in the menubar
          otherwise.
        '';
      };
    };

    # bead pg2-9lfsj: build-time aggregation option for the tool's registry,
    # mirroring the private work-deployment repo's `services.localProxy.registrations`
    # precedent (structured submodule data, no ordering requirement, so plain
    # `listOf` concatenation is enough -- unlike claude-hook-router delegates, which need
    # mkBefore/mkOrder/mkAfter banding because run order is user-visible).
    # Any module MAY append entries here, gated on its own feature's
    # `phillipgreenii.programs.<x>.enable` (capability-model skill: an
    # integration fragment gates on a feature flag, never on
    # capabilities.*/bundles.* directly) -- e.g. a generic tool's own feature
    # module contributing its cache-cleanup entry. The materialization below
    # (`xdg.configFile."pg-disk-reclaimer/registry.json"`) is colocated in this
    # same public module (single ownership); only entry DATA that is genuinely
    # employer-specific stays in the private work-deployment repo -- this
    # schema discloses nothing employer-specific.
    registryEntries = lib.mkOption {
      type = lib.types.listOf (
        lib.types.submodule {
          options = {
            id = lib.mkOption {
              type = lib.types.str;
              description = "Unique identifier for this reclaimable area.";
            };
            description = lib.mkOption {
              type = lib.types.str;
              description = "Human-facing description of this area.";
            };
            path = lib.mkOption {
              type = lib.types.str;
              description = ''
                Filesystem path this area occupies. Informational only -- `~` is
                written literally here and shell-expanded at CLI runtime, not by Nix.
              '';
            };
            displayCommand = lib.mkOption {
              type = lib.types.str;
              description = "Shell command run to display this area's current size/state.";
            };
            displayTimeoutSeconds = lib.mkOption {
              type = lib.types.nullOr lib.types.ints.positive;
              default = null;
              description = ''
                Per-item ceiling, in wall-clock seconds, for running this item's
                `displayCommand` (`list`) and for sizing it in `reclaim`. `null`
                (the default) leaves the key out of the registry JSON, so the CLI
                applies its global ceilings (`PGDR_DISPLAY_TIMEOUT_SECONDS` for
                `list`, `PGDR_SIZE_TIMEOUT_SECONDS` for `reclaim`). Set it on an
                item whose size genuinely takes longer, such as a very large cache.
              '';
            };
            sizeCommand = lib.mkOption {
              type = lib.types.nullOr lib.types.str;
              default = null;
              description = ''
                Shell command `reclaim` runs to size this item instead of
                `du -sk <path>` -- for an item where `du` over `path` is not what
                a reclaim frees, or is too slow. Its first output line MUST start
                with the reclaimable size as an integer count of KiB (the first
                whitespace-delimited field of the FIRST line is read; later lines
                are ignored). `null` (the default) leaves the key out of the
                registry JSON, so the CLI sizes the item with `du -sk <path>`.
              '';
            };
            sizeKind = lib.mkOption {
              type = lib.types.nullOr (
                lib.types.enum [
                  "exact"
                  "estimate"
                  "upper_bound"
                  "lower_bound"
                ]
              );
              default = null;
              description = ''
                What the number printed by `reclaim` means for this item (the size
                contract): `exact` (the CLI's default when unset), `estimate`,
                `upper_bound` (a reclaim frees at most this much) or `lower_bound`
                (at least this much). A non-exact kind is rendered with a prefix
                and its method, e.g. `~972.8M (estimate: sqlite-closure)`, and the
                total keeps one bucket per kind rather than merging them. A
                non-exact kind REQUIRES `sizeBasis`; the CLI's `validate`
                rejects it otherwise. For an item with several variants use the
                weakest case any variant needs. `null` (the default) leaves the
                key out of the registry JSON.
              '';
            };
            sizeMethod = lib.mkOption {
              type = lib.types.nullOr lib.types.str;
              default = null;
              description = ''
                Short tag naming how the size is derived (the CLI prints it for a
                non-exact kind, e.g. `sqlite-closure`). `null` (the default)
                leaves the key out, and the CLI assumes `du`.
              '';
            };
            sizeBasis = lib.mkOption {
              type = lib.types.nullOr lib.types.str;
              default = null;
              description = ''
                Documentation only, never printed by `reclaim`: what the size
                measures, why the approximation is acceptable, and what to
                revisit. REQUIRED (non-null) whenever `sizeKind` is not `exact`.
                `null` (the default) leaves the key out of the registry JSON.
              '';
            };
            heldSizeCommand = lib.mkOption {
              type = lib.types.nullOr lib.types.str;
              default = null;
              description = ''
                Shell command `reclaim` runs to size data that is removable but
                for a safety guard -- e.g. worktrees skipped because they are
                dirty or locked ("not stale" and "protected" data is NOT held).
                Same contract as `sizeCommand`: a bare integer count of KiB on
                the first line. It runs only after the main size succeeded, under
                its own timeout, so a held failure never voids the main size.
                Reported as `<id>: held, not removable: <size>` and as a separate
                held total, never added into the reclaimable total. `null` (the
                default) leaves the key out of the registry JSON.
              '';
            };
            variants = lib.mkOption {
              type = lib.types.listOf (
                lib.types.submodule {
                  options = {
                    aggressiveness = lib.mkOption {
                      type = lib.types.ints.unsigned;
                      description = ''
                        Aggressiveness level (0 to 5); unique within this item's variants.
                        `reclaim --aggressiveness N` selects variants at level N or below,
                        and a level of 4 or above asks for interactive confirmation under
                        `--apply`: ONE prompt per run, at most once, before anything runs,
                        and that one answer gates the whole run (declining exits 2, no
                        terminal to ask on exits 3, both with nothing run; no command
                        prompts mid-run; `--apply --yes` or `--apply --no` answers it without asking). The authoritative definition of each level, and the rule
                        that a non-obvious level needs a justifying comment, is
                        packages/pg-disk-reclaimer/pg-disk-reclaimer/docs/aggressiveness-scale.md
                        in the phillipgreenii-nix-agent-support repository.
                      '';
                    };
                    variantDescription = lib.mkOption {
                      type = lib.types.str;
                      description = "Human-facing description of what this variant reclaims.";
                    };
                    dryRunCommand = lib.mkOption {
                      type = lib.types.str;
                      description = "Shell command that previews this variant's reclaim without applying it.";
                    };
                    removeCommand = lib.mkOption {
                      type = lib.types.str;
                      description = "Shell command that actually applies this variant's reclaim.";
                    };
                  };
                }
              );
              default = [ ];
              description = ''
                Reclaim variants for this area, in the order the CLI should present
                them. An empty list means informational only -- never reclaimable.
              '';
            };
          };
        }
      );
      default = [ ];
      description = ''
        Reclaimable-area entries for pg-disk-reclaimer's registry, rendered to
        `xdg.configFile."pg-disk-reclaimer/registry.json"`. Any module MAY append
        entries here (a `listOf` merges by concatenation) rather than
        hand-authoring the registry JSON directly. Shape mirrors the tool's own
        schema fixture
        (packages/pg-disk-reclaimer/pg-disk-reclaimer/tests/fixtures/valid.json).

        A variant command MAY exit 75 (EX_TEMPFAIL, never 1) to say "skipped,
        retry later": `reclaim` records the item as skipped, not failed, in a
        dry run and under `--apply`, and does not count its size as reclaimed.
        The built-in `go-cache-trim --cache DIR --older-than-days N` and
        `go-cache-wipe --cache DIR` subcommands (the wipe exits 75 while a go
        or golangci-lint process runs) are meant to be called from these
        commands by absolute package path.
      '';
    };
  };

  config = lib.mkMerge [
    (lib.mkIf cfg.enable {
      home.packages = [ cfg.package ];

      programs.tldr.customPages = lib.mkIf config.programs.tldr.enable {
        pg-disk-reclaimer = {
          platform = "common";
          source = "${cfg.package}/share/tldr/pages.common/pg-disk-reclaimer.md";
        };
      };

      # Colocated with the option above (single ownership) -- was previously
      # hand-authored per-consumer (the private work-deployment repo's machine config);
      # every consumer now gets this materialization for free just by setting
      # `enable` and appending to `registryEntries`.
      xdg.configFile."pg-disk-reclaimer/registry.json".source = registryFile;
    })

    (lib.mkIf (cfg.enable && cfg.telemetry.enable) {
      xdg.configFile."pg-disk-reclaimer/telemetry.toml".source = telemetryFile;
    })

    {
      phillipgreenii.programs.pg-disk-reclaimer.registryEntries = lib.mkIf (
        cfg.enable && cfg.growerEntries.enable
      ) (lib.filter (e: e.id != recorderStoreId || recorderRemoveEnabled) growerEntries);
    }

    (lib.mkIf (cfg.enable && cfg.strayGcRoots.enable) {
      phillipgreenii.programs.pg-disk-reclaimer.registryEntries = [ strayEntry ];
    })

    (lib.mkIf (cfg.enable && cfg.cacheScratch.enable) {
      phillipgreenii.programs.pg-disk-reclaimer.registryEntries = [ csEntry ];
    })

    (lib.mkIf (cfg.enable && cfg.auto.enable) {
      assertions = [
        {
          assertion =
            cfg.auto.thresholds.level1BelowGb >= cfg.auto.thresholds.level2BelowGb
            && cfg.auto.thresholds.level2BelowGb >= cfg.auto.thresholds.level3BelowGb;
          message = "phillipgreenii.programs.pg-disk-reclaimer.auto.thresholds must satisfy level1BelowGb >= level2BelowGb >= level3BelowGb.";
        }
        {
          assertion = !isDarwin || hasLaunchdRegistry;
          message = "phillipgreenii.programs.pg-disk-reclaimer.auto.enable on darwin needs phillipgreenii.programs.launchdServices, which phillipgreenii-nix-personal's home module declares (personal ADR 0055); import it alongside this module.";
        }
      ];
    })

    (lib.optionalAttrs hasAttentionActions (
      lib.mkIf (cfg.enable && aa.enable) {
        assertions = reclaimAssertions;
        phillipgreenii.programs.pg-attention-actions = {
          actions = {
            disk-reclaim-dry-run = {
              label = "Preview disk reclaim (dry run)";
              description = "pg-disk-reclaimer reclaim --aggressiveness ${toString aa.aggressiveness} ${lib.concatStringsSep " " aa.itemIds}: sizes what a reclaim would free; deletes nothing.";
              argv = reclaimArgv [ ];
              agent = "allowed";
              timeout_seconds = 540;
              env.XDG_CONFIG_HOME = "${configPin}";
            };
            disk-reclaim-apply = {
              label = "Reclaim disk space";
              description = "pg-disk-reclaimer reclaim --aggressiveness ${toString aa.aggressiveness} --apply ${lib.concatStringsSep " " aa.itemIds}: deletes what the selected registry items select. Human only.";
              argv = reclaimArgv [ "--apply" ];
              agent = "human_only";
              destructive = true;
              requires_interactive = applyAsks;
              confirm = !applyAsks;
              # An interactive action has no timeout; a confirmed one gets a generous
              # ceiling because the deletion itself can run long.
              timeout_seconds = if applyAsks then null else 1800;
              env.XDG_CONFIG_HOME = "${configPin}";
            };
          };
          rules = [
            {
              source = "pg-connector-alert-alertmanager";
              type = "alert";
              match_keys = [
                "host-disk-low"
                "host-disk-early-warning"
              ];
              action_ids = [
                "disk-reclaim-dry-run"
                "disk-reclaim-apply"
              ];
            }
          ];
        };
      }
    ))

    # LaunchAgent registration via the HM-scoped launchdServices registry (the
    # tmp-sweep pattern): gated on the flag and the platform at ENTRY level (mkIf)
    # and on the option's declaration at attribute level (optionalAttrs).
    (lib.optionalAttrs hasLaunchdRegistry {
      phillipgreenii.programs.launchdServices.userAgents.pg-disk-reclaimer-auto =
        lib.mkIf (cfg.enable && cfg.auto.enable && isDarwin)
          {
            label = "com.phillipg.pg-disk-reclaimer-auto";
            # --apply is safe here: `auto` only ever chooses levels 1 to 3, and the
            # confirmation gate is level 4.
            script = ''
              export PGDR_TMP_SWEEP_BUDGET_SECONDS=${toString cfg.auto.sweepBudgetSeconds}
              exec ${cfg.package}/bin/pg-disk-reclaimer auto --apply \
                --below1-gb ${toString cfg.auto.thresholds.level1BelowGb} \
                --below2-gb ${toString cfg.auto.thresholds.level2BelowGb} \
                --below3-gb ${toString cfg.auto.thresholds.level3BelowGb} \
                --max-level ${toString cfg.auto.maxLevel}
            '';
            runAtLoad = true;
            keepAlive = false;
            # Not a service that stays running: the activation health check would
            # misread the gap between runs as a failure.
            healthCheck = false;
            backgroundBand = {
              serves = false;
              reason = "A timer-driven reclaim pass that nothing waits on for an answer; it frees disk and exits.";
            };
            serviceConfig = {
              StartInterval = cfg.auto.intervalSeconds;
              ProcessType = "Background";
              StandardOutPath = "${autoLogDir}/auto.jsonl";
              StandardErrorPath = "${autoLogDir}/launchd-stderr.log";
              EnvironmentVariables = {
                HOME = config.home.homeDirectory;
                XDG_CONFIG_HOME = config.xdg.configHome;
                # launchd's default PATH lacks the tools the registry commands
                # call (git, go, nix, brew, the recorder CLI).
                PATH = lib.concatStringsSep ":" [
                  "${config.home.profileDirectory}/bin"
                  "/etc/profiles/per-user/${config.home.username}/bin"
                  "/run/current-system/sw/bin"
                  "/nix/var/nix/profiles/default/bin"
                  "/opt/homebrew/bin"
                  "/usr/bin"
                  "/bin"
                ];
              };
            };
          };
    })
  ];
}
