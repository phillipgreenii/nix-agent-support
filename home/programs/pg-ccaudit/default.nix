{
  config,
  lib,
  pkgs,
  ...
}:
let
  cfg = config.phillipgreenii.programs.pg-ccaudit;
in
{
  options.phillipgreenii.programs.pg-ccaudit = {
    enable = lib.mkEnableOption ''
      pg-ccaudit (indexes Claude Code transcripts into SQLite so a tool-error
      waste review is a QUERY rather than a multi-gigabyte JSONL scan). Scanning
      the corpus raw is what stalled two supervised agent runs; the shipped review
      skill's first instruction is therefore to query the database and never to
      read the transcripts directly
    '';
    package = lib.mkPackageOption pkgs "pg-ccaudit" { };

    databasePath = lib.mkOption {
      type = lib.types.str;
      default = "${config.xdg.dataHome}/pg-ccaudit/transcripts.db";
      defaultText = lib.literalExpression ''"''${config.xdg.dataHome}/pg-ccaudit/transcripts.db"'';
      description = ''
        Where the index lives. GLOBAL, not per-project — cross-project analysis
        over every project directory is the point of the index, so a per-repo
        database would answer none of the questions it exists for. Follows the
        `~/.local/share/beads-dolt` precedent.
      '';
    };

    transcriptRoot = lib.mkOption {
      type = lib.types.str;
      default = "${config.home.homeDirectory}/.claude/projects";
      defaultText = lib.literalExpression ''"''${config.home.homeDirectory}/.claude/projects"'';
      description = "Root of the Claude Code transcript tree to index.";
    };

    goldSetPath = lib.mkOption {
      type = lib.types.str;
      default = "${builtins.dirOf cfg.databasePath}/goldset.jsonl";
      defaultText = lib.literalExpression ''"''${dirOf databasePath}/goldset.jsonl"'';
      description = ''
        The mistake census's hand-labelled evaluation set (bead `pg2-oisvb`,
        acceptance criterion 4).

        It is DERIVED from `databasePath` rather than defaulted independently, so
        that overriding where the index lives moves the gold set with it. The two
        are a matched pair: a gold set that silently stayed behind would be scored
        against candidate keys drawn from a different index, and every precision
        and recall figure computed from it would be quietly meaningless.

        It lives OUTSIDE any repository on purpose — every entry quotes a real
        transcript or the operator's own critique of real work. Only a small
        synthetic fixture is committed, for the tests.
      '';
    };

    sweep = {
      enable = lib.mkEnableOption ''
        the scheduled pg-ccaudit ingest sweep: a launchd user agent on darwin, a
        systemd user timer (`pg-ccaudit-ingest.timer`) on Linux. Without it
        nothing refreshes the index, and every query answers from old data.

        This is deliberately a TIMER and deliberately NOT a Claude Code
        session-end hook. A session-end hook only fires when a session terminates
        cleanly, and abnormally-killed sessions are precisely the interesting ones
        — a stalled or crashed session is itself evidence of the waste being
        measured — so hooking session end would systematically omit the strongest
        signal in the corpus. The launchd agent is registered by the parallel
        darwin module (per `phillipgreenii-nix-personal` ADR 0049), the systemd
        units by this one; this is the public-facing enable flag for both
      '';

      intervalSeconds = lib.mkOption {
        type = lib.types.int;
        default = 900;
        description = ''
          How often (seconds) to run `pg-ccaudit ingest` (launchd StartInterval;
          on Linux the pause between the end of one run and the next). 900 (~15 minutes) is
          affordable only because ingest resumes each transcript from a stored
          byte offset and parses just the appended delta; without that the active
          session's file would be re-parsed in full on every tick.
        '';
      };

      thinking = lib.mkOption {
        type = lib.types.bool;
        default = false;
        description = ''
          Also index thinking blocks. DEFAULT OFF: they are ~94 MB corpus-wide
          and no shipped query reads them. Turning this on creates an additional
          `thinking` table; the default database carries exactly the specified
          schema and nothing else.
        '';
      };
    };
  };

  config = lib.mkIf cfg.enable {
    # Linux only: on darwin the parallel darwin module registers the launchd agent.
    systemd.user = lib.mkIf (cfg.sweep.enable && pkgs.stdenv.hostPlatform.isLinux) {
      services.pg-ccaudit-ingest = {
        Unit = {
          Description = "pg-ccaudit: index new Claude Code transcript records from the recorder";
          # Ordering only: with the recorder down, ingest says so and exits 0.
          After = [ "pg-claude-code-recorder.service" ];
        };
        Service = {
          Type = "oneshot";
          ExecStart = "${cfg.package}/bin/pg-ccaudit ingest --quiet${lib.optionalString cfg.sweep.thinking " --thinking"}";
          Nice = 10;
          # No start timeout: the first load reads the whole history and may run
          # for hours. It commits page by page, so stopping it loses nothing.
          TimeoutStartSec = "infinity";
          # A user unit does not read home.sessionVariables.
          Environment = [
            "PG_CCAUDIT_DB=${cfg.databasePath}"
            "XDG_STATE_HOME=${config.xdg.stateHome}"
          ];
        };
      };
      timers.pg-ccaudit-ingest = {
        Unit.Description = "pg-ccaudit: run the ingest sweep periodically";
        Timer = {
          OnBootSec = "${toString cfg.sweep.intervalSeconds}s";
          OnUnitInactiveSec = "${toString cfg.sweep.intervalSeconds}s";
        };
        Install.WantedBy = [ "timers.target" ];
      };
    };

    home.packages = [ cfg.package ];

    # The CLI resolves both paths from these variables, so the launchd agent, an
    # interactive shell and the review skill all address the SAME index without
    # any of them hardcoding a path.
    home.sessionVariables = {
      PG_CCAUDIT_DB = cfg.databasePath;
      PG_CCAUDIT_ROOT = cfg.transcriptRoot;
      PG_CCAUDIT_GOLD = cfg.goldSetPath;
    };
  };
}
