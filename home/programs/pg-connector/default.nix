{
  config,
  lib,
  pkgs,
  options,
  # Set by the nix-darwin / NixOS home-manager integration; null for a
  # standalone home-manager activation (no system scope to read from).
  osConfig ? null,
  ...
}:
let
  cfg = config.phillipgreenii.programs.pg-connector;
  gh = cfg.github;
  jr = cfg.jira;

  # The one shutdown deadline, in seconds, owned here: it is passed to both
  # daemons (`serve --shutdown-deadline`) and launchd's ExitTimeOut is derived
  # from it, so the daemon's own hard exit always comes before launchd's SIGKILL.
  shutdownDeadlineSeconds = 40;
  exitTimeOutMarginSeconds = 7;
  exitTimeOutSeconds = shutdownDeadlineSeconds + exitTimeOutMarginSeconds;

  # Whether the composing flake imports personal's home module, which declares
  # the HM launchdServices registry (personal ADR 0055). Read from the module
  # `options` argument, never from `config`/`pkgs` (using those to choose
  # attribute NAMES is infinite recursion); see home/programs/pa-monitor for
  # the full reasoning. A linux host may not import personal at all, so the
  # entry below is only defined where the option exists.
  hasLaunchdRegistry = options.phillipgreenii.programs ? launchdServices;
  # Same reasoning for home-manager's programs.tldr: read from `options`, and the
  # custom page is defined only where the option exists.
  hasTldr = options ? programs && options.programs ? tldr;
  # `backend.query` for every configured query that declares non-empty `params`
  # AND is marked watched (bead pg2-eclw3j.4): the backend's own config decoder
  # rejects the combination, so the module fails it at eval time instead of at
  # the first call. Only the object form can carry either key.
  parameterizedWatched = lib.concatLists (
    lib.mapAttrsToList (
      backend: block:
      lib.mapAttrsToList (query: _: "${backend}.${query}") (
        lib.filterAttrs (
          _: q: builtins.isAttrs q && (q.watched or false) == true && (q.params or { }) != { }
        ) (if builtins.isAttrs (block.queries or null) then block.queries else { })
      )
    ) cfg.backends
  );
  isDarwin = pkgs.stdenv.hostPlatform.isDarwin;
  wantsLaunchd = gh.enable && gh.supervisor == "launchd";
  wantsJiraLaunchd = jr.enable && jr.supervisor == "launchd";

  # The Tier-2 backends the umbrella execs by BARE name (see the comment at
  # home.packages below), plus the GitHub daemon when it is enabled: the ONE list
  # both home.packages and `lib.backendBinDirs` read, so the PATH entries a
  # pg-wrap spec needs cannot drift from what the module installs. A package
  # added to home.packages directly, bypassing this list, is caught by
  # checks.test-pg-connector-home-rendering (backendBinDirsCases). A backend
  # added to or removed from THIS list MUST be mirrored in that test's pinned
  # `expectedBackendNames` (tests/pg-connector-home-render.nix), which is the
  # only thing that notices a backend dropped from here.
  backendPackages = lib.unique (
    [
      pkgs.pg-connector-issue-beads
      pkgs.pg-connector-issue-jira
      pkgs.pg-connector-scm-git
      pkgs.pg-connector-activity-git
      pkgs.pg-connector-thread-slack
      pkgs.pg-connector-calendar-osx-bridge
      pkgs.pg-connector-calendar-task-focus
      pkgs.pg-connector-alert-grafana
      pkgs.pg-connector-alert-alertmanager
      pkgs.pg-connector-alert-pagerduty
      pkgs.pg-connector-router-pg-router
      pkgs.pg-connector-mail-osx-bridge
    ]
    ++ lib.optional gh.enable gh.package
    # The Jira daemon's own binary (jira.package) when it is not the stock one
    # already listed above; lib.unique keeps a default-package list unchanged.
    ++ lib.optional jr.enable jr.package
  );

  binDirOf = p: "${lib.getBin p}/bin";

  # ---- pg-connector-github (docket pg2-z5fax, Phase 2) ----------------------
  # The two OLD GitHub instance names. Option A of the design's Registration
  # rule keeps them: every `--backend` pin, `sources[]` row, ledger key and
  # `backends.<name>` block stays valid, while the command behind each name
  # becomes the daemon's client mode (`pr` or `ci`).
  githubInstances = {
    "pg-connector-pr-github" = "pr";
    "pg-connector-ci-github-actions" = "ci";
  };

  # The registry is rewritten only when the daemon will actually be supervised
  # (or the operator opted out of that safety with allowUnsupervised), so a
  # shared home-manager config that sets `enable = true` cannot turn a host with
  # no supervisor into a client with no daemon.
  rewriteRegistry = gh.enable && (gh.supervisor != "none" || gh.allowUnsupervised);

  # OTel settings come from the system-scope observability stack, read
  # null-safely (same convention as home/programs/pa-monitor): an absent
  # osConfig, an absent `phillipgreenii.observability`, or a stack without
  # `mkEmitterEnv` all mean "no OTel endpoint" and never fail evaluation.
  obs = if osConfig == null then { } else osConfig.phillipgreenii.observability or { };
  emitterEnv =
    if obs ? mkEmitterEnv then
      obs.mkEmitterEnv {
        serviceName = "pg-connector-github";
        protocol = "grpc";
      }
    else
      { };

  # The `pr` and `ci` settings come from the SAME backends.<name> options that
  # render the umbrella's blocks (one place to declare queries). The daemon's
  # config accepts only `queries` under `pr` and nothing under `ci`, so a
  # backends block is never copied verbatim; `rate_reserve_points` is a
  # top-level daemon key.
  prBlock = cfg.backends."pg-connector-pr-github" or { };
  stateDir = "${config.home.homeDirectory}/.local/state/pg-connector-github";

  # Everything except the stamp: the hash is taken over this body, so the same
  # settings always give the same hash and a changed setting changes it.
  githubConfigBody =
    gh.settings
    // lib.filterAttrs (_: v: v != null) {
      inherit (gh) host;
      gh_path = lib.getExe pkgs.gh;
      state_dir = stateDir;
      socket_path = "${stateDir}/sock";
      supervisor_label = "com.phillipg.pg-connector-github-daemon";
      otel_endpoint = emitterEnv.OTEL_EXPORTER_OTLP_ENDPOINT or null;
      graphql_points_per_hour = gh.graphqlPointsPerHour;
      rate_reserve_points = prBlock.rate_reserve_points or null;
      pr = lib.optionalAttrs (prBlock ? queries) { inherit (prBlock) queries; };
      ci = { };
    };
  githubConfigHash = builtins.hashString "sha256" (builtins.toJSON githubConfigBody);
  githubConfigFile = pkgs.writeText "pg-connector-github-config.json" (
    builtins.toJSON (githubConfigBody // { config_hash = githubConfigHash; })
  );

  # The two fields the daemon's config package documents, stamped into every
  # umbrella-side block for the two instances so a stale registry fails loudly.
  githubStamp = {
    config_hash = githubConfigHash;
    config_path = toString githubConfigFile;
  };

  # THE one place the argv is built, and the one place a registration is
  # rewritten: every registry list renders through renderEntries below, so the
  # lists cannot diverge (the registry rejects one name with two commands).
  githubArgv = kind: [
    "pg-connector-github"
    "--config"
    (toString githubConfigFile)
    kind
  ];
  rewriteGithubEntry =
    entry:
    let
      name = if builtins.isString entry then entry else entry.name;
      base =
        if builtins.isString entry then
          {
            inherit name;
            previousNames = [ ];
          }
        else
          entry;
    in
    if rewriteRegistry && githubInstances ? ${name} then
      base // { command = githubArgv githubInstances.${name}; }
    else
      entry;

  # ---- pg-connector-issue-jira (docket pg2-2qyyh.2, Phase 2) -----------------
  # The Jira daemon's registry rewrite is DEPLOY-GATED: `jira.registry.rewrite`
  # is false by default, so enabling the daemon renders its config file and
  # supervisor entry while the old registration stays exactly as it is, until a
  # later phase flips the gate. Like the GitHub rewrite it also needs a
  # supervisor (or allowUnsupervised), so a host with nothing keeping the
  # daemon alive never gets a client with no daemon.
  rewriteJira = jr.enable && jr.registry.rewrite && (jr.supervisor != "none" || jr.allowUnsupervised);

  jiraEmitterEnv =
    if obs ? mkEmitterEnv then
      obs.mkEmitterEnv {
        serviceName = "pg-connector-issue-jira-daemon";
        protocol = "grpc";
      }
    else
      { };
  jiraStateDir = "${config.home.homeDirectory}/.local/state/pg-connector-issue-jira-daemon";
  # The stable token LINK path inside the state dir; the one string a consumer
  # (the daemon-only pjira config) reads through `jira.tokenFileDefault`.
  jiraTokenLinkDefault = "${jiraStateDir}/jira-token";
  # An explicit tokenFile must name a file strictly inside the state dir
  # (the daemon's own validation): absolute, under `<state_dir>/`, no `..`.
  jiraTokenInStateDir =
    jr.tokenFile == null
    || (
      lib.hasPrefix "${jiraStateDir}/" jr.tokenFile
      && !builtins.elem ".." (lib.splitString "/" jr.tokenFile)
    );

  # The queries are declared ONCE, in the umbrella's backends.<instance> block,
  # and copied verbatim (string, list or { expr, watched }) into the daemon's
  # file, so the daemon's `watched` values and the umbrella's block cannot drift.
  jiraQueries = (cfg.backends.${jr.instance} or { }).queries or { };

  # Everything except the stamp (the hash is taken over this body). The keys
  # this module derives win over a same-named entry of `jira.settings`; none of
  # the daemon's budget or retention keys is rendered by default.
  jiraConfigBody =
    jr.settings
    // lib.filterAttrs (_: v: v != null) {
      state_dir = jiraStateDir;
      socket_path = "${jiraStateDir}/sock";
      supervisor_label = "com.phillipg.pg-connector-issue-jira-daemon";
      otel_endpoint = jiraEmitterEnv.OTEL_EXPORTER_OTLP_ENDPOINT or null;
      inherit (jr) instance;
      pjira_path = jr.pjiraPath;
      pjira_env = jr.pjiraEnvironment;
      queries = jiraQueries;
      # Opt-in keychain token handoff: nothing is rendered unless tokenFile is set.
      token_link = jr.tokenFile;
      keychain_service = if jr.tokenFile == null then null else jr.keychainService;
      keychain_account = if jr.tokenFile == null then null else jr.keychainAccount;
    };
  jiraConfigHash = builtins.hashString "sha256" (builtins.toJSON jiraConfigBody);
  jiraConfigFile = pkgs.writeText "pg-connector-issue-jira-config.json" (
    builtins.toJSON (jiraConfigBody // { config_hash = jiraConfigHash; })
  );
  jiraStamp = {
    config_hash = jiraConfigHash;
    config_path = toString jiraConfigFile;
  };
  jiraArgv = [
    "pg-connector-issue-jira"
    "--config"
    (toString jiraConfigFile)
    "--instance"
    jr.instance
  ];
  rewriteJiraEntry =
    entry:
    let
      name = if builtins.isString entry then entry else entry.name;
      base =
        if builtins.isString entry then
          {
            inherit name;
            previousNames = [ ];
          }
        else
          entry;
    in
    if rewriteJira && name == jr.instance then base // { command = jiraArgv; } else entry;

  # A registration (bead pg2-91y12, ADR 0062 amendment, INV-REG-4): either a
  # plain string (a bare binary name on PATH, name = binary, exactly as
  # before) or an instance `{ name, command }`. `name` is the instance's
  # identity everywhere pg-connector uses one (sources[] label, --backend
  # pin, backends.<name> key, cache and ledger key); `command` is an argv
  # LIST whose first word is a bare binary name on PATH and whose remaining
  # words are its arguments (never a shell string), so one backend binary
  # can be registered more than once, e.g. the beads backend once per
  # tracker: { name = "pg-connector-issue-beads-pg2"; command = [
  # "pg-connector-issue-beads" "--beads-dir" "/path/to/tracker" ]; }. The
  # rendering below passes values through untouched: a string renders as a
  # string and the submodule as exactly { name, command }.
  backendEntry = lib.types.either lib.types.str (
    lib.types.submodule {
      options = {
        name = lib.mkOption {
          type = lib.types.str;
          description = "Instance name: the sources[] label, the `--backend` pin, the `backends.<name>` key, and the cache/ledger key. MUST NOT contain a path separator or `__`.";
        };
        command = lib.mkOption {
          type = lib.types.nonEmptyListOf lib.types.str;
          description = "argv run for this instance: the first word is a bare binary name resolved on PATH, the rest are its arguments. The JSON request still arrives on stdin.";
        };
        previousNames = lib.mkOption {
          type = lib.types.listOf lib.types.str;
          default = [ ];
          example = [ "pg-connector-issue-beads" ];
          description = "Former names of this instance (bead pg2-ik9ew), rendered as `previous_names`. On first use under the new name, pg-connector adopts the change ledger a previous name left behind (same type, query and instance discriminator), so a rename does not orphan it and re-emit every live entry as `added`. Renaming a backend WITHOUT declaring its old name here orphans the old ledger. Empty (the default) renders no key.";
        };
      };
    }
  );

  # ---- the beads backend's bd budget (docket pg2-2qyyh.5) ----------------------
  # Each set `bdBudget` value is appended as its flag to the argv of EVERY
  # registration whose binary is the beads backend; a bare-string registration
  # of that binary becomes `{ name = <same name>; command = [ binary flags... ]; }`.
  # Nothing is appended while no value is set, so an unconfigured deployment
  # renders exactly what it did before and the backend's own defaults apply.
  # Two instances given the same `group` render the same `--budget-group` and so
  # share one budget (the instances behind one dolt server).
  beadsBinary = "pg-connector-issue-beads";
  bb = cfg.bdBudget;
  durationArg = v: if builtins.isInt v then "${toString v}s" else v;
  budgetFlags = lib.concatLists [
    (lib.optionals (bb.maxConcurrent != null) [
      "--bd-max-concurrent"
      (toString bb.maxConcurrent)
    ])
    (lib.optionals (bb.maxPerMinute != null) [
      "--bd-max-per-minute"
      (toString bb.maxPerMinute)
    ])
    (lib.optionals (bb.waitBound != null) [
      "--bd-wait-bound"
      (durationArg bb.waitBound)
    ])
    (lib.optionals (bb.writeReserve != null) [
      "--bd-write-reserve"
      (toString bb.writeReserve)
    ])
    (lib.optionals (bb.group != null) [
      "--budget-group"
      bb.group
    ])
  ];
  rewriteBudgetEntry =
    entry:
    let
      isBeads =
        if builtins.isString entry then
          entry == beadsBinary
        else
          builtins.head entry.command == beadsBinary;
    in
    if budgetFlags == [ ] || !isBeads then
      entry
    else if builtins.isString entry then
      {
        name = entry;
        previousNames = [ ];
        command = [ beadsBinary ] ++ budgetFlags;
      }
    else
      entry // { command = entry.command ++ budgetFlags; };

  # An instance renders as { name, command } plus previous_names only when it
  # declares some (an empty list renders no key, so a rename-free config is
  # byte-for-byte what it was before); a plain string renders untouched.
  renderEntry =
    entry:
    if builtins.isString entry then
      entry
    else
      {
        inherit (entry) name command;
      }
      // lib.optionalAttrs (entry.previousNames != [ ]) { previous_names = entry.previousNames; };
  renderEntries =
    v:
    if builtins.isList v then
      map (e: renderEntry (rewriteBudgetEntry (rewriteJiraEntry (rewriteGithubEntry e)))) v
    else if v == null then
      null
    else
      renderEntry (rewriteBudgetEntry (rewriteJiraEntry (rewriteGithubEntry v)));

  # connector.<type> as pg-connector's own registry.go actually requires it:
  # pr/issue/ci MUST be either a non-empty list or ABSENT entirely
  # (validateBackendList rejects an explicit connector.<type>: [] with
  # "omit the key entirely if no backend should be registered"), and scm
  # MUST be either a bare binary name or absent (never a literal `null`
  # scalar). So an unset/empty entry here is dropped from the rendered
  # connector: mapping rather than rendered as `[]`/`null` — this matters
  # for any host that only registers some capabilities, not just one that
  # registers all four the way ZR's machine config does.
  renderedConnector = lib.mapAttrs (_: renderEntries) (
    lib.filterAttrs (_: v: v != null) {
      pr = if cfg.connector.pr == [ ] then null else cfg.connector.pr;
      issue = if cfg.connector.issue == [ ] then null else cfg.connector.issue;
      ci = if cfg.connector.ci == [ ] then null else cfg.connector.ci;
      scm = cfg.connector.scm;
      # thread (bead pg2-2j5ac.40.3): mirrors pr/issue/ci's identical
      # empty-list-omission pattern above -- registry.go's
      # validateBackendList rejects an explicit `connector.thread: []`.
      thread = if cfg.connector.thread == [ ] then null else cfg.connector.thread;
      # calendar (docket pg2-o2dmu): mirrors thread's identical
      # empty-list-omission pattern -- registry.go's validateBackendList
      # rejects an explicit `connector.calendar: []` the same way. Default
      # stays [ ] in THIS repo's module (public flake, no employer-specific
      # calendar names hardcoded here) -- the real registration lives in the
      # consuming machine flake (the private work-deployment repo).
      calendar = if cfg.connector.calendar == [ ] then null else cfg.connector.calendar;
      # alert (bead pg2-9tql6): mirrors thread/calendar's
      # identical empty-list-omission pattern above -- registry.go's
      # validateBackendList rejects an explicit `connector.alert: []` the
      # same way.
      alert = if cfg.connector.alert == [ ] then null else cfg.connector.alert;
      # router: the read-only dispatch-history capability; the same
      # empty-list-omission pattern as alert (registry validation rejects an
      # explicit `connector.router: []`).
      router = if cfg.connector.router == [ ] then null else cfg.connector.router;
      # mail (docket pg2-qc5uc): mirrors thread/calendar's identical
      # empty-list-omission pattern -- registry.go's validateBackendList
      # rejects an explicit `connector.mail: []` the same way. Default stays
      # [ ] in THIS repo's module (public flake, no machine-specific mailbox
      # or person values hardcoded here) -- the real registration lives in
      # the consuming machine flake (the private work-deployment repo).
      mail = if cfg.connector.mail == [ ] then null else cfg.connector.mail;
    }
  );

  # attention.sources/search.sources (bead pg2-8hcnx) are top-level,
  # always-list-valued registrations, independent of connector.<type> --
  # see registry.go's own AttentionSources/SearchSources doc comments.
  # Like connector.<type>'s own list entries, pg-connector's registry.go
  # rejects an explicit `sources: []` (validateBackendList's "omit the key
  # entirely if no backend should be registered" error), so an empty list
  # here means the whole attention:/search: mapping is omitted entirely
  # rather than rendered with an empty sources: [].
  renderedAttention = lib.optionalAttrs (cfg.attention.sources != [ ]) {
    sources = renderEntries cfg.attention.sources;
  };
  renderedSearch = lib.optionalAttrs (cfg.search.sources != [ ]) {
    sources = renderEntries cfg.search.sources;
  };
  # activity.sources (docket pg2-vfmp7.1): same top-level, always-list-valued
  # shape and the same empty-list omission as attention/search -- the registry
  # rejects an explicit `activity: {sources: []}`, so an empty list omits the
  # whole activity: mapping.
  renderedActivity = lib.optionalAttrs (cfg.activity.sources != [ ]) {
    sources = renderEntries cfg.activity.sources;
  };

  # attentionBackendExtra renders one attention.perBackend.<name> entry onto
  # the wire's own opaque per-backend config vocabulary, omitting the key when
  # it is unset (null) rather than rendering a literal `null` on the wire --
  # mirrors renderedAttention/renderedSearch's identical "omit rather than
  # render null" convention above. Two backends read a per-backend attention
  # key: the alerts backend (`attention_query`) and the beads backend
  # (`attention_labels`, bead pg2-wyeq4). The deadline keys
  # (`attention_threshold`/`attention_exclude`) were retired with the PR, Jira
  # and beads backends' former deadline-based `list_attention` code, since
  # `pg-desk` evaluates entity attention; the beads label-driven op is new.
  attentionBackendExtra =
    entry:
    lib.filterAttrs (_: v: v != null) {
      # attention_query (bead pg2-9tql6): names the alerts backend's own
      # `queries` entry that `list_attention` runs.
      attention_query = entry.attentionQuery;
      # attention_labels (bead pg2-wyeq4): the labels that mark a bead for the
      # beads backend's `list_attention`. A null (unset) value omits the key;
      # an explicit empty list renders `[ ]`, which the backend answers as
      # unavailable naming the key.
      attention_labels = entry.attentionLabels;
    };

  # alertBackendExtra (bead pg2-9tql6) renders one alertBackends.<name>
  # entry: its freeform backend-native keys (e.g. a Grafana `base_url`)
  # verbatim, plus `queries` (caller-facing name -> QueryExpr, i.e. a
  # string or a list of strings) only when non-empty -- an empty `queries`
  # is omitted rather than rendered as `{}`, mirroring the "omit rather
  # than render empty" convention above. No query names are built in.
  alertBackendExtra =
    entry:
    (removeAttrs entry [
      "queries"
      "timeouts"
    ])
    // lib.optionalAttrs (entry.queries != { }) { inherit (entry) queries; }
    // lib.optionalAttrs (entry.timeouts != { }) { inherit (entry) timeouts; };

  # renderedBackends folds attention.perBackend's own per-backend entries
  # into cfg.backends' existing opaque per-backend blocks (bead pg2-7wqkr):
  # a backend named under EITHER map contributes an entry in the result: a
  # name present only in attention.perBackend (not yet given any other
  # backends.<name> config) still gets one, and a name present in both
  # gets attention.perBackend's own keys merged alongside (never
  # clobbering) whatever cfg.backends already set for it directly.
  #
  # alertBackends (bead pg2-9tql6) folds in the same way, layered between
  # the two: cfg.backends < alertBackends < attention.perBackend.
  renderedBackends = lib.listToAttrs (
    map
      (name: {
        inherit name;
        value =
          (cfg.backends.${name} or { })
          // lib.optionalAttrs (rewriteRegistry && githubInstances ? ${name}) githubStamp
          // lib.optionalAttrs (rewriteJira && name == jr.instance) jiraStamp
          // alertBackendExtra (
            cfg.alertBackends.${name} or {
              queries = { };
              timeouts = { };
            }
          )
          // attentionBackendExtra (
            cfg.attention.perBackend.${name} or {
              attentionQuery = null;
              attentionLabels = null;
            }
          );
      })
      (
        lib.unique (
          lib.attrNames cfg.backends
          ++ lib.attrNames cfg.alertBackends
          ++ lib.attrNames cfg.attention.perBackend
          ++ lib.optionals rewriteRegistry (lib.attrNames githubInstances)
          ++ lib.optional rewriteJira jr.instance
        )
      )
  );

  # The complete rendered document: extraConfig's keys (any non-pg-connector
  # top-level keys a host supplies) plus this module's own connector:/
  # attention:/search:/backends:/state:/configSchemaVersion: keys, each
  # included only when it has something to say -- an empty backends:/
  # state: block is harmless to pg-connector's own unknown-fields-tolerant
  # top-level decode, but there is no reason to render noise for a host
  # that leaves them unset, and configSchemaVersion specifically MUST be
  # omitted (not rendered as `null`) so its absence keeps meaning schema
  # version 1.
  renderedConfig =
    cfg.extraConfig
    // lib.optionalAttrs (renderedConnector != { }) { connector = renderedConnector; }
    // lib.optionalAttrs (renderedAttention != { }) { attention = renderedAttention; }
    // lib.optionalAttrs (renderedSearch != { }) { search = renderedSearch; }
    // lib.optionalAttrs (renderedActivity != { }) { activity = renderedActivity; }
    // lib.optionalAttrs (renderedBackends != { }) { backends = renderedBackends; }
    // lib.optionalAttrs (cfg.state != { }) { inherit (cfg) state; }
    // lib.optionalAttrs (cfg.configSchemaVersion != null) { inherit (cfg) configSchemaVersion; };
in
{
  options.phillipgreenii.programs.pg-connector = {
    enable = lib.mkEnableOption "pg-connector CLI (unified pluggable connector umbrella CLI)";
    package = lib.mkPackageOption pkgs "pg-connector" { };

    # Phase 7 (pg2-2j5ac.28.5): this module OWNS the config file pg-connector
    # reads. Since pg-pr was retired (pg2-ijsep) pg-connector is its sole
    # reader; the file keeps its historical path $XDG_CONFIG_HOME/pg-pr/config.yaml
    # (see the xdg.configFile entry below for why). connector/backends/state/
    # configSchemaVersion mirror the shape the design of record's section
    # 4.7/4.8 gives that file; extraConfig carries any other top-level keys a
    # host wants in the same file (for example `self_login`), which
    # pg-connector's own decode ignores.
    connector = lib.mkOption {
      type = lib.types.submodule {
        options = {
          pr = lib.mkOption {
            type = lib.types.listOf backendEntry;
            default = [ ];
            description = "Registered `pr` capability backends (bare binary names resolved on PATH, or `{ name, command }` instances), in fan-out order.";
          };
          issue = lib.mkOption {
            type = lib.types.listOf backendEntry;
            default = [ ];
            description = "Registered `issue` capability backends (bare binary names resolved on PATH, or `{ name, command }` instances), in fan-out order.";
          };
          ci = lib.mkOption {
            type = lib.types.listOf backendEntry;
            default = [ ];
            description = "Registered `ci` capability backends (bare binary names resolved on PATH, or `{ name, command }` instances), in fan-out order.";
          };
          scm = lib.mkOption {
            type = lib.types.nullOr backendEntry;
            default = null;
            description = "Registered `scm` capability backend (bare binary name or one `{ name, command }` instance; single-valued -- no analogous second-backend future today).";
          };
          # thread (bead pg2-2j5ac.40.3, Phase 13): a WHOLLY NEW capability
          # with no existing field to reuse -- list-of-str, default [ ],
          # mirroring pr/issue/ci's exact shape (never scm's single-valued
          # one). Without this field, a machine config setting
          # `connector.thread = [ "pg-connector-thread-slack" ]` is a hard
          # Nix eval error ("option does not exist").
          thread = lib.mkOption {
            type = lib.types.listOf backendEntry;
            default = [ ];
            description = "Registered `thread` capability backends (bare binary names resolved on PATH, or `{ name, command }` instances), in fan-out order.";
          };
          # calendar (docket pg2-o2dmu): a WHOLLY NEW capability, mirroring
          # thread's exact shape (list-of-str, default [ ]) rather than
          # scm's single-valued one. Without this field, a machine config
          # setting `connector.calendar = [ "pg-connector-calendar-osx-bridge" ]`
          # is a hard Nix eval error ("option does not exist"). Default
          # MUST stay [ ] here (this repo is a public flake) -- the real
          # registration plus real calendars/important_people values live
          # in the consuming machine flake (the private work-deployment repo).
          calendar = lib.mkOption {
            type = lib.types.listOf backendEntry;
            default = [ ];
            description = "Registered `calendar` capability backends (bare binary names resolved on PATH, or `{ name, command }` instances), in fan-out order.";
          };
          # alert (bead pg2-9tql6): a WHOLLY NEW capability, mirroring
          # thread's exact shape (list-of-str, default [ ]). Without this
          # field, a machine config setting
          # `connector.alert = [ "pg-connector-alert-grafana" ]` is a hard
          # Nix eval error ("option does not exist"). Default MUST stay
          # [ ] here (this repo is a public flake) -- the real
          # registration plus real base_url/queries values live in the
          # consuming machine flake.
          alert = lib.mkOption {
            type = lib.types.listOf backendEntry;
            default = [ ];
            description = "Registered `alert` capability backends (bare binary names resolved on PATH, or `{ name, command }` instances), in fan-out order.";
          };
          # router: the read-only dispatch-history capability, shaped like alert
          # (list of backend entries, default [ ]; the real registration lives in
          # the consuming machine flake).
          router = lib.mkOption {
            type = lib.types.listOf backendEntry;
            default = [ ];
            description = "Registered `router` capability backends (bare binary names resolved on PATH, or `{ name, command }` instances), in fan-out order. A backend's `command` setting (under `backends.<name>`) names the pg-router binary it runs.";
          };
          # mail (docket pg2-qc5uc): a WHOLLY NEW capability, mirroring
          # thread's exact shape (list-of-str, default [ ]). Without this
          # field, a machine config setting
          # `connector.mail = [ "pg-connector-mail-osx-bridge" ]` is a hard
          # Nix eval error ("option does not exist"). Default MUST stay
          # [ ] here (this repo is a public flake) -- the real
          # registration plus real per-backend config live in the
          # consuming machine flake (rendered via the free-form `backends`
          # option, so no new option is needed for them).
          mail = lib.mkOption {
            type = lib.types.listOf backendEntry;
            default = [ ];
            description = "Registered `mail` capability backends (bare binary names resolved on PATH, or `{ name, command }` instances), in fan-out order.";
          };
        };
      };
      default = { };
      description = ''
        The `connector:` registry rendered into the shared config file: which
        backend binary serves each capability. Mirrors the hand-written
        registry ZR's machine config previously wrote directly into its own
        `xdg.configFile` entry.
      '';
    };

    # attention.sources/search.sources (bead pg2-8hcnx): the two
    # always-list-valued, top-level registrations pg-connector's own
    # registry.go reads INDEPENDENTLY of connector.<type>
    # (Registry.AttentionSources/Registry.SearchSources) -- this module
    # previously exposed no option for either key, so a host's
    # `pg-connector attention list`/`pg-connector search <query>` always
    # saw zero registered backends regardless of connector: contents.
    attention = lib.mkOption {
      type = lib.types.submodule {
        options = {
          sources = lib.mkOption {
            type = lib.types.listOf backendEntry;
            default = [ ];
            description = "Registered `attention.sources` backends (bare binary names resolved on PATH, or `{ name, command }` instances), fanned out to by `pg-connector attention list`, in config order.";
          };

          # perBackend (bead pg2-7wqkr): attention.sources (above) only
          # says WHICH backends `pg-connector attention list` fans out to
          # -- it carries no per-backend SEMANTICS. This is that shape,
          # rendered onto each named backend's own opaque backends.<name>
          # config block (see attentionBackendExtra/renderedBackends
          # above) rather than requiring a host to hand-write raw
          # backends.<name>.attention_query attrs itself. The alerts backend
          # reads `attentionQuery` and the beads backend reads
          # `attentionLabels` (bead pg2-wyeq4); the deadline
          # `threshold`/`exclude` options were removed with the PR, Jira and
          # beads backends' former deadline-based `list_attention` code
          # (`pg-desk` evaluates entity attention).
          perBackend = lib.mkOption {
            type = lib.types.attrsOf (
              lib.types.submodule {
                options = {
                  # attentionQuery (bead pg2-9tql6): an alerts backend's
                  # `list_attention` runs one named query from its own
                  # `queries` (see `alertBackends`).
                  attentionQuery = lib.mkOption {
                    type = lib.types.nullOr lib.types.str;
                    default = null;
                    description = ''
                      The name of the entry in this backend's
                      `alertBackends.<name>.queries` that `list_attention`
                      runs; rendered as `attention_query`. `null` (the
                      default) omits the key, in which case the backend
                      returns its unfiltered firing set. Only consulted by
                      an alerts backend (e.g. `pg-connector-alert-grafana`).
                    '';
                  };
                  # attentionLabels (bead pg2-wyeq4): the beads backend's
                  # `list_attention` is a label-driven to-do list.
                  attentionLabels = lib.mkOption {
                    type = lib.types.nullOr (lib.types.listOf lib.types.str);
                    default = null;
                    example = [
                      "attention"
                      "human-focus"
                    ];
                    description = ''
                      The bead labels that put a bead on this instance's
                      attention list; rendered as `attention_labels`. A bead
                      carrying ANY of them, in status open, in_progress or
                      blocked, is reported by `list_attention`. There is no
                      built-in default: `null` omits the key, and an empty list
                      or a missing key makes the backend answer `unavailable`
                      naming `attention_labels` rather than return an unscoped
                      result. Set per beads instance (the name given in
                      `attention.sources`), so the two trackers can use
                      different labels. Only consulted by the beads backend
                      (`pg-connector-issue-beads`).
                    '';
                  };
                };
              }
            );
            default = { };
            description = ''
              Per-backend attention semantics (the alerts backend's named
              query, the beads backend's label set), keyed by backend name
              (the binary name, or the instance `name` for a `{ name,
              command }` registration).
              Independent of `attention.sources` -- a backend configured
              here has no effect on `pg-connector attention list` unless
              it is ALSO registered under `attention.sources`.
            '';
          };
        };
      };
      default = { };
      description = ''
        The `attention:` registry rendered into the shared config file:
        which backend binaries `pg-connector attention list` fans out to,
        plus each backend's own attention semantics (`perBackend`).
        Independent of `connector.<type>` -- a backend may be registered
        here as well as under `connector.<type>`.
      '';
    };

    search = lib.mkOption {
      type = lib.types.submodule {
        options = {
          sources = lib.mkOption {
            type = lib.types.listOf backendEntry;
            default = [ ];
            description = "Registered `search.sources` backends (bare binary names resolved on PATH, or `{ name, command }` instances), fanned out to by `pg-connector search <query>`, in config order.";
          };
        };
      };
      default = { };
      description = ''
        The `search:` registry rendered into the shared config file: which
        backend binaries `pg-connector search <query>` fans out to.
        Independent of `connector.<type>` -- a backend may be registered
        here as well as under `connector.<type>`.
      '';
    };

    # activity.sources (docket pg2-vfmp7.1): the top-level registration read
    # independently of connector.<type> by the registry's activity parse.
    # Shaped as a submodule (like `search`) so a later `perBackend` option can
    # be added without changing this option path; per-backend activity
    # semantics are, for now, ordinary keys on each backend's opaque
    # `backends.<name>` block.
    activity = lib.mkOption {
      type = lib.types.submodule {
        options = {
          sources = lib.mkOption {
            type = lib.types.listOf backendEntry;
            default = [ ];
            description = "Registered `activity.sources` backends (bare binary names resolved on PATH, or `{ name, command }` instances) serving the `activity` capability's `list_activity`, in config order.";
          };
        };
      };
      default = { };
      description = ''
        The `activity:` registry rendered into the shared config file: which
        backend binaries serve the `activity` capability. Independent of
        `connector.<type>`. An empty `sources` omits the whole `activity:`
        mapping (the registry rejects an explicit empty list).
      '';
    };

    # alertBackends (bead pg2-9tql6): per-alert-backend config rendered under
    # backends.<name> -- design section 5.1's registry entry. Only the
    # backend-independent `queries` shape (name -> QueryExpr, i.e. a string or
    # a list of strings; a list means run each and union) is typed here;
    # every other key is backend-native and passes through verbatim
    # (freeform), e.g. a Grafana `base_url`. This module MUST NOT bake in
    # query names or machine values -- those belong in the consuming
    # machine flake.
    alertBackends = lib.mkOption {
      type = lib.types.attrsOf (
        lib.types.submodule {
          freeformType = lib.types.attrsOf lib.types.anything;
          options.queries = lib.mkOption {
            type = lib.types.attrsOf (lib.types.either lib.types.str (lib.types.listOf lib.types.str));
            default = { };
            description = ''
              Named queries for this alerts backend: a caller-facing name
              mapped to a query expression, either one string or a list of
              strings (a list runs each and unions the results). What a
              query string means is backend-native (e.g. an Alertmanager
              matcher set for Grafana). The module ships NO built-in names.
              Empty (the default) omits `queries` from the rendered block.
            '';
          };
          options.timeouts = lib.mkOption {
            type = lib.types.attrsOf lib.types.str;
            default = { };
            example = {
              list_history = "180s";
            };
            description = ''
              Per-op call deadline overrides for this alerts backend, op name
              to Go duration string (1s to 300s), rendered as the backend's
              `timeouts` block. `list_history` is the key that governs the
              history op (default 120s); `list` and `show` are the other
              configurable ops. Empty (the default) omits `timeouts` from the
              rendered block.
            '';
          };
        }
      );
      default = { };
      description = ''
        Per-alerts-backend config blocks, keyed by registered backend NAME (the
        binary name for a plain string, the instance name for a
        `{ name, command }` instance; e.g. `pg-connector-alert-grafana`), rendered under `backends.<name>:` in
        the shared config file. Declare `queries` here and any backend-native
        keys (e.g. `base_url`) as plain attributes; name the query
        `list_attention` runs via `attention.perBackend.<name>.attentionQuery`.
        Layered over `backends.<name>` and under `attention.perBackend`
        when the same name appears in more than one.
      '';
    };

    backends = lib.mkOption {
      type = lib.types.attrsOf (lib.types.attrsOf lib.types.anything);
      default = { };
      description = ''
        Per-backend opaque config blocks, keyed by registered backend NAME (the
        binary name for a plain string, the instance name for a
        `{ name, command }` instance; e.g. `pg-connector-pr-github`). Each value is rendered verbatim under
        `backends.<name>:` in the shared config file; pg-connector copies it
        into every wire request sent to that backend without interpreting
        it, treating it as fully opaque (mirrors the umbrella's own
        "treat config as opaque" rule -- this module MUST NOT validate a
        backend's own keys either). A backend documents its own recognized
        keys itself.

        A configured query (`queries.<name>`) may be a string, a list of
        strings, or `{ expr = <string or list>; watched = true; params = { <name> = "<regex>"; }; }`;
        the object form marks the query's members watched (`watched`) and/or
        declares the parameters its `{name}` placeholders take (`params`: parameter
        name to the regular expression a `--param name=value` MUST fully match).
        A query with `params` MUST NOT be `watched` (an assertion fails the
        evaluation), and it is run only by `pg-connector issue list --query
        <name> --param name=value`, which needs a backend that declares
        `vocabulary.query_params`; the backend binary and this config MUST ship
        in the same apply (a new config with an old backend binary makes every
        named query on that backend answer `query_not_recognized`). The same declaration renders
        into the umbrella's block and, with `github.enable`, into the GitHub
        daemon's own config, so a query is declared once. Nothing is watched
        by default.
      '';
    };

    # bdBudget (docket pg2-2qyyh.5): the beads backend's own flags. Every option
    # is null by default and a null renders nothing, so the backend's compiled-in
    # defaults apply (9 in flight, 92 starts per minute, a 5s wait bound, 2 write
    # slots, one budget per tracker directory).
    bdBudget = {
      maxConcurrent = lib.mkOption {
        type = lib.types.nullOr lib.types.ints.positive;
        default = null;
        example = 9;
        description = "Rendered as `--bd-max-concurrent`: the number of `bd` processes in flight at once across every instance of one budget group. `null` renders no flag (the backend's default, 9, applies).";
      };
      maxPerMinute = lib.mkOption {
        type = lib.types.nullOr lib.types.ints.positive;
        default = null;
        example = 92;
        description = "Rendered as `--bd-max-per-minute`: the cap on `bd` process starts per minute. `null` renders no flag (the backend's default, 92, applies).";
      };
      waitBound = lib.mkOption {
        type = lib.types.nullOr (lib.types.either lib.types.ints.unsigned lib.types.str);
        default = null;
        example = "5s";
        description = ''
          Rendered as `--bd-wait-bound`: how long a call waits for the budget
          before it is denied with the retryable wire error `unavailable`. A
          number is seconds; a string is a Go duration (`"5s"`, `"1500ms"`).
          It MUST stay shorter than the shortest poll interval of a caller that
          pins a beads instance (the documented shortest is 10 seconds), or a
          denied poll overlaps the next one. `null` renders no flag (the
          backend's default, 5s, applies).
        '';
      };
      writeReserve = lib.mkOption {
        type = lib.types.nullOr lib.types.ints.unsigned;
        default = null;
        example = 2;
        description = "Rendered as `--bd-write-reserve`: the slots only writes may take, so a burst of reads cannot starve a write. `null` renders no flag (the backend's default, 2, applies).";
      };
      group = lib.mkOption {
        type = lib.types.nullOr lib.types.str;
        default = null;
        example = "shared-dolt";
        description = "Rendered as `--budget-group`: instances naming the same group share one budget (use it for two trackers served by one dolt server). `null` renders no flag, so each tracker directory has its own budget.";
      };
    };

    ownsChanges = lib.mkOption {
      type = lib.types.attrsOf lib.types.bool;
      default = { };
      example = {
        some-issue-backend = true;
      };
      description = ''
        Whether a registered backend instance OWNS its issue changes (it keeps
        its own change feed and the umbrella's `issue changes` reads it),
        keyed by instance name. An instance not named here does not own its
        changes. This is the single source of truth home/programs/pg-desk reads
        for each watched query's `owns_changes` (watch.issue.backends); it is
        never rendered into the shared config file (the backend itself declares
        the capability at runtime). The Jira daemon's instance is set true
        whenever `jira.enable` is set.
      '';
    };

    state = lib.mkOption {
      type = lib.types.attrsOf lib.types.anything;
      default = { };
      description = "The `state:` block rendered into the shared config file (e.g. `consumer_prune_after`, `fanout_concurrency`).";
    };

    configSchemaVersion = lib.mkOption {
      type = lib.types.nullOr lib.types.ints.positive;
      default = null;
      description = ''
        The `configSchemaVersion:` rendered into the shared config file.
        Absent (the default, `null`) means schema version 1, for backward
        compatibility with configs written before this option existed --
        leaving it unset is not an error.
      '';
    };

    # pg-connector-github (docket pg2-z5fax, Phase 2): the daemon-backed GitHub
    # connector. Off by default; with it off the module renders and installs
    # exactly what it did before this option set existed.
    github = {
      enable = lib.mkEnableOption ''
        pg-connector-github: installs the binary, renders the daemon config,
        registers the supervisor entry, and rewrites the registry so the
        `pg-connector-pr-github` and `pg-connector-ci-github-actions` instance
        names run the daemon's client mode (see `supervisor` and
        `allowUnsupervised` for when the registry is rewritten)
      '';

      package = lib.mkPackageOption pkgs "pg-connector-github" { };

      supervisor = lib.mkOption {
        type = lib.types.enum [
          "launchd"
          "none"
        ];
        default = if pkgs.stdenv.hostPlatform.isDarwin then "launchd" else "none";
        defaultText = lib.literalExpression ''if pkgs.stdenv.hostPlatform.isDarwin then "launchd" else "none"'';
        description = ''
          How the daemon is kept running. `launchd` adds the home-manager
          launchd user-agent entry; `none` registers no service and the
          operator MAY run `serve` by hand. With `none` and no
          `allowUnsupervised`, the registry is NOT rewritten and the old
          backends stay registered (an evaluation warning says so).
        '';
      };

      allowUnsupervised = lib.mkOption {
        type = lib.types.bool;
        default = false;
        description = "With `supervisor = \"none\"`, permit the registry rewrite anyway.";
      };

      pprof.enable = lib.mkOption {
        type = lib.types.bool;
        default = true;
        description = ''
          Expose Go's runtime profiler (`net/http/pprof`) for the daemon on a
          mode-0600 unix socket at `$XDG_STATE_HOME/pg-connector-github/pprof.sock`
          (the module writes the resolved absolute path into the launchd agent's
          `PG_CONNECTOR_GITHUB_PPROF_ADDR`). When `false` the variable is absent
          and the daemon opens no profiling listener. Only the `launchd`
          supervisor sets the variable. Capture recipe:
          `docs/go-daemon-profiling-runbook.md` in `phillipg-nix-repo-base`.
        '';
      };

      host = lib.mkOption {
        type = lib.types.nullOr lib.types.str;
        default = null;
        example = "github.example.com";
        description = ''
          The GitHub host, passed to every `gh` call as `GH_HOST`. `null` (the
          default) renders no key, so the daemon's compiled-in default applies.
          The module hardcodes no host, organisation, team or user.
        '';
      };

      graphqlPointsPerHour = lib.mkOption {
        type = lib.types.ints.positive;
        default = 4000;
        description = ''
          The daemon's GraphQL points-per-hour cap. 4000 is the post-cutover
          budget; the shadow run used 1500. The spend-over-cap alert rule and
          the dashboard's cap line carry the same literal, so a deployment
          that sets a different cap MUST change both.
        '';
      };

      settings = lib.mkOption {
        type = lib.types.attrsOf lib.types.anything;
        default = { };
        example = {
          summary_ttl = "90s";
          workers = 2;
        };
        description = ''
          The daemon's own settings, merged into the top level of the rendered
          config file (the snake_case keys of the daemon's defaults table; an
          unknown key fails the daemon's load, naming it). The keys this module
          derives itself (host, paths, label, OTel endpoint, the points cap,
          `rate_reserve_points`, `pr`, `ci` and the stamp) win over a same-named
          entry here.
        '';
      };

      configFile = lib.mkOption {
        type = lib.types.path;
        readOnly = true;
        internal = true;
        description = ''
          The rendered daemon config, a nix store path (so a config change
          changes the path). Read by the supervisor entry's wrapper and embedded
          in every rewritten registry argv as `--config <path>`.
        '';
      };

      configHash = lib.mkOption {
        type = lib.types.str;
        readOnly = true;
        internal = true;
        description = "The config hash stamped into the daemon config and every umbrella block.";
      };
    };

    # pg-connector-issue-jira (docket pg2-2qyyh.2, Phase 2): the daemon-backed Jira
    # connector. Off by default; with it off the module renders and installs
    # exactly what it did before this option set existed. The registry rewrite
    # is a separate, deploy-gated switch (`registry.rewrite`, off by default).
    jira = {
      enable = lib.mkEnableOption ''
        pg-connector-issue-jira: renders the daemon config and registers the
        supervisor entry. The registry is rewritten to the daemon's client mode
        only when `registry.rewrite` is also set
      '';

      package = lib.mkPackageOption pkgs "pg-connector-issue-jira" { };

      supervisor = lib.mkOption {
        type = lib.types.enum [
          "launchd"
          "none"
        ];
        default = if pkgs.stdenv.hostPlatform.isDarwin then "launchd" else "none";
        defaultText = lib.literalExpression ''if pkgs.stdenv.hostPlatform.isDarwin then "launchd" else "none"'';
        description = ''
          How the daemon is kept running. `launchd` adds the home-manager
          launchd user-agent entry; `none` registers no service and the
          operator MAY run `serve` by hand. With `none` and no
          `allowUnsupervised`, the registry is NOT rewritten even when
          `registry.rewrite` is set (an evaluation warning says so).
        '';
      };

      allowUnsupervised = lib.mkOption {
        type = lib.types.bool;
        default = false;
        description = "With `supervisor = \"none\"`, permit the registry rewrite anyway (when `registry.rewrite` is set).";
      };

      pprof.enable = lib.mkOption {
        type = lib.types.bool;
        default = true;
        description = ''
          Expose Go's runtime profiler (`net/http/pprof`) for the daemon on a
          mode-0600 unix socket at
          `$XDG_STATE_HOME/pg-connector-issue-jira-daemon/pprof.sock` (the module
          writes the resolved absolute path into the launchd agent's
          `PG_CONNECTOR_ISSUE_JIRA_PPROF_ADDR`). When `false` the variable is
          absent and the daemon opens no profiling listener. Only the `launchd`
          supervisor sets the variable. Capture recipe:
          `docs/go-daemon-profiling-runbook.md` in `phillipg-nix-repo-base`.
        '';
      };

      instance = lib.mkOption {
        type = lib.types.str;
        default = "pg-connector-issue-jira";
        description = ''
          The registered backend name the daemon serves: the `instance` key of
          the daemon's file, the `backends.<name>` block its `queries` are read
          from, and the registry entry the (gated) rewrite replaces.
        '';
      };

      pjiraPath = lib.mkOption {
        type = lib.types.nullOr lib.types.str;
        default = null;
        example = "/run/current-system/sw/bin/pjira";
        description = ''
          An ABSOLUTE path to `pjira`, rendered as `pjira_path`. There is no
          default: launchd supplies no `PATH`, so enabling the daemon without it
          fails evaluation with an assertion.
        '';
      };

      pjiraEnvironment = lib.mkOption {
        type = lib.types.attrsOf lib.types.str;
        default = { };
        description = "The ONLY environment the daemon gives every `pjira` process, rendered as `pjira_env`.";
      };

      tokenFile = lib.mkOption {
        type = lib.types.nullOr lib.types.str;
        default = null;
        example = lib.literalExpression "config.phillipgreenii.programs.pg-connector.jira.tokenFileDefault";
        description = ''
          Opts the daemon in to the keychain token handoff. The value is the
          stable LINK path (rendered as `token_link`) inside the daemon's state
          directory, never the token file itself: the daemon reads the token
          from the login keychain once at start, writes it to an owner-only file
          in the per-user temp directory, and points this symlink at it. The
          temp-dir path is not known at evaluation time and is not rendered.
          Use `tokenFileDefault` for the conventional path, and read this one
          option wherever the same path is needed (for example the daemon-only
          pjira config), so the two never drift. An explicit value outside the
          state directory fails evaluation (the daemon rejects it too).
          `null` (the default) renders no token key: no keychain read, no file.
          Requires `keychainAccount`.
        '';
      };

      tokenFileDefault = lib.mkOption {
        type = lib.types.str;
        readOnly = true;
        default = jiraTokenLinkDefault;
        description = "The conventional token link path, `<state dir>/jira-token`, derived from the daemon's state directory. Assign it to `tokenFile` to opt in.";
      };

      keychainService = lib.mkOption {
        type = lib.types.str;
        default = "zr-jira";
        description = "The login-keychain item (service) holding the Jira API token, rendered as `keychain_service` when `tokenFile` is set.";
      };

      keychainAccount = lib.mkOption {
        type = lib.types.str;
        default = "";
        example = "user@example.com";
        description = "The login-keychain account of the Jira token item, rendered as `keychain_account`. Required (non-empty) when `tokenFile` is set; evaluation fails otherwise.";
      };

      registry.rewrite = lib.mkOption {
        type = lib.types.bool;
        default = false;
        description = ''
          The deploy gate. When `true` (and the daemon is enabled and
          supervised, or `allowUnsupervised`), every registered entry named
          `instance`, in every registry list, is rewritten to
          `[ "pg-connector-issue-jira" "--config" <configFile> "--instance"
          <instance> ]` and the umbrella's `backends.<instance>` block gets the
          config stamp. When `false` (the default) NOTHING of the registry
          changes and the old entry stays registered as it is.
        '';
      };

      settings = lib.mkOption {
        type = lib.types.attrsOf lib.types.anything;
        default = { };
        example = {
          request_rate_per_second = 4;
        };
        description = ''
          The daemon's own settings, merged into the top level of the rendered
          config file (the snake_case keys of the daemon's defaults table: the
          budget, retention and TTL keys; an unknown key fails the daemon's
          load, naming it). The keys this module derives itself (paths, label,
          OTel endpoint, `instance`, `pjira_path`, `pjira_env`, `queries`, the
          token handoff keys and the stamp) win over a same-named entry here.
        '';
      };

      configFile = lib.mkOption {
        type = lib.types.path;
        readOnly = true;
        internal = true;
        description = ''
          The rendered daemon config, a nix store path (so a config change
          changes the path). Read by the supervisor entry's wrapper and embedded
          in every rewritten registry argv as `--config <path>`.
        '';
      };

      configHash = lib.mkOption {
        type = lib.types.str;
        readOnly = true;
        internal = true;
        description = "The config hash stamped into the daemon config and the umbrella block.";
      };
    };

    # Read-only helper for pg-wrap spec authors (bead pg2-p8xtx): set
    # unconditionally, like pg-router-ccpool-handler's `lib.renderWrapSpec`, so a
    # consumer can read it without enabling the module's own machinery.
    lib.backendBinDirs = lib.mkOption {
      type = lib.types.raw;
      readOnly = true;
      description = ''
        Read-only function `{ includeSelf ? false } -> [ "<store>/bin" ... ]`: the
        `bin` directory of every backend this module installs (the Tier-2
        `pg-connector-*` backends, and `pg-connector-github` when `github.enable`
        is set), in a stable order, as a list of PATH entries for the `keep`/`wrap`
        PATH of a pg-wrap spec. pg-connector execs its backends by bare name, so a
        spec that runs it under a strict base environment needs these on PATH.
        With `includeSelf = true` the umbrella's own `package` bin directory comes
        first. The list is derived from the same list `home.packages` installs, so
        it follows the module; a check fails when they diverge. Example:
        `PATH = lib.concatStringsSep ":" (cfg.lib.backendBinDirs { includeSelf = true; } ++ [ "/usr/bin" "/bin" ])`.
      '';
    };

    renderedConfig = lib.mkOption {
      type = lib.types.attrsOf lib.types.anything;
      readOnly = true;
      internal = true;
      description = "The complete attrset rendered into the shared config file (before YAML generation); exposed for the rendering tests.";
    };

    extraConfig = lib.mkOption {
      type = lib.types.attrsOf lib.types.anything;
      default = { };
      description = ''
        Extra top-level keys merged into the rendered shared config file
        verbatim, alongside `connector:`/`backends:`/`state:`/
        `configSchemaVersion:`. Exists for keys a host keeps in the same file that
        pg-connector does not itself define (for example `self_login`);
        pg-connector's own decode ignores everything outside the keys
        above.
      '';
    };
  };

  config = lib.mkMerge [
    {
      phillipgreenii.programs.pg-connector = {
        inherit renderedConfig;
        ownsChanges = lib.optionalAttrs jr.enable { ${jr.instance} = lib.mkDefault true; };
        lib.backendBinDirs =
          {
            includeSelf ? false,
          }:
          lib.optional includeSelf (binDirOf cfg.package) ++ map binDirOf backendPackages;
        github = {
          configFile = githubConfigFile;
          configHash = githubConfigHash;
        };
        jira = {
          configFile = jiraConfigFile;
          configHash = jiraConfigHash;
        };
      };
    }
    (lib.mkIf cfg.enable (
      {
        # cfg.package (the Tier-1 umbrella binary) dispatches to its Tier-2
        # capability backends by execing a bare binary name found on $PATH —
        # packages/pg-connector/pkg/scriptout/exec.go's runInvoke resolves the
        # binary named in the connector.<type> registry
        # (packages/pg-connector/cmd/pg-connector/registry.go) with no compiled-in
        # linkage between the binaries. All the backends therefore MUST ship
        # alongside cfg.package whenever this module is enabled, or dispatch to
        # that capability fails at runtime with "executable file not found in
        # $PATH". None of the seven has an independent CLI identity of its own
        # (each package's own meta.description says so — they speak only the
        # scriptout wire protocol) or a tldr page, so — unlike cfg.package — they
        # are not exposed as separate mkPackageOption overrides here; they are
        # read straight from pkgs, matching flake.nix's own package-attr names.
        # pg-connector-issue-jira joined the other four here (pg2-2j5ac.28.5):
        # the module previously omitted it entirely, alongside ZR's own
        # connector.issue registry. pg-connector-thread-slack joins in turn
        # (bead pg2-2j5ac.40.3): without this, the binary is never actually
        # installed even though its nix output exists. pg-connector-calendar-
        # osx-bridge joins in turn (docket pg2-o2dmu): installed
        # unconditionally, independent of whether connector.calendar is itself
        # populated -- mirrors every other Tier-2 backend's own
        # always-installed convention.
        # pg-connector-alert-grafana joins last (bead pg2-rejc3): also
        # always-installed, independent of whether connector.alert is itself
        # populated -- it answers the attention capability too.
        # pg-connector-mail-osx-bridge joins last (docket pg2-qc5uc): also
        # always-installed, independent of whether connector.mail is itself
        # populated -- it answers the attention and search capabilities too.
        # pg-connector-calendar-task-focus joins (bead pg2-t7me1.4): also
        # always-installed, independent of whether connector.calendar or
        # attention.sources name it -- it answers the attention capability too.
        # The backends live in `backendPackages` (top of this file), which
        # `lib.backendBinDirs` also reads; add a new backend THERE, not here.
        home.packages = [ cfg.package ] ++ backendPackages;

        # With github.enable but no supervisor and no allowUnsupervised the binary
        # and config are installed but the registry is left alone; say why, so a
        # shared home-manager config that sets enable = true on a Linux host is not
        # silently a no-op.
        warnings =
          lib.optional (gh.enable && !rewriteRegistry) (
            "phillipgreenii.programs.pg-connector.github.enable is set with supervisor = \"none\" and allowUnsupervised = false: "
            + "the pg-connector-github binary and config are installed, but the registry is NOT rewritten. The old "
            + "pg-connector-pr-github and pg-connector-ci-github-actions backends are no longer installed (only their instance names remain as config keys), and nothing on this host "
            + "would keep the daemon running. Set github.allowUnsupervised = true to rewrite the registry anyway."
          )
          ++ lib.optional (jr.enable && jr.registry.rewrite && !rewriteJira) (
            "phillipgreenii.programs.pg-connector.jira.registry.rewrite is set with supervisor = \"none\" and allowUnsupervised = false: "
            + "the registry is NOT rewritten and the old pg-connector-issue-jira backend stays registered, because nothing on this host "
            + "would keep the daemon running. Set jira.allowUnsupervised = true to rewrite the registry anyway."
          );

        # supervisor = "launchd" is a darwin-only construct: the HM registry the
        # entry below goes through has no Linux counterpart until pg2-opk5g. Both
        # failures are assertions (never a silent no-op), checked in this order so
        # a Linux host is told the platform reason, not the missing-option one.
        assertions = [
          {
            assertion = !wantsLaunchd || isDarwin;
            message = "phillipgreenii.programs.pg-connector.github.supervisor = \"launchd\" is only supported on darwin: launchd does not exist on this host, and the systemd supervisor is planned work (pg2-opk5g). Set github.supervisor = \"none\" (and github.allowUnsupervised = true to rewrite the registry anyway) and start `pg-connector-github serve` by hand.";
          }
          {
            assertion = !(wantsLaunchd && isDarwin) || hasLaunchdRegistry;
            message = "phillipgreenii.programs.pg-connector.github.supervisor = \"launchd\" needs phillipgreenii.programs.launchdServices, which phillipgreenii-nix-personal's home module declares (personal ADR 0055); import it alongside this module.";
          }
          {
            assertion = !wantsJiraLaunchd || isDarwin;
            message = "phillipgreenii.programs.pg-connector.jira.supervisor = \"launchd\" is only supported on darwin: launchd does not exist on this host, and the systemd supervisor is planned work (pg2-opk5g). Set jira.supervisor = \"none\" (and jira.allowUnsupervised = true to rewrite the registry anyway) and start `pg-connector-issue-jira serve` by hand.";
          }
          {
            assertion = !(wantsJiraLaunchd && isDarwin) || hasLaunchdRegistry;
            message = "phillipgreenii.programs.pg-connector.jira.supervisor = \"launchd\" needs phillipgreenii.programs.launchdServices, which phillipgreenii-nix-personal's home module declares (personal ADR 0055); import it alongside this module.";
          }
          {
            assertion = parameterizedWatched == [ ];
            message = "phillipgreenii.programs.pg-connector.backends: ${lib.concatStringsSep ", " parameterizedWatched} declare both `params` and `watched = true`. A parameterized query MUST NOT be watched: a watched query's ledger and change stream are keyed by query name alone, so a per-call value would mix result sets, and the backend rejects such a config. Remove `watched = true` (or the `params`).";
          }
          {
            assertion = !jr.enable || jr.tokenFile == null || jr.keychainAccount != "";
            message = "phillipgreenii.programs.pg-connector.jira.tokenFile is set but jira.keychainAccount is empty: the keychain token handoff needs the account of the keychain item.";
          }
          {
            assertion = !jr.enable || jr.tokenFile == null || jr.keychainService != "";
            message = "phillipgreenii.programs.pg-connector.jira.tokenFile is set but jira.keychainService is empty.";
          }
          {
            assertion = !jr.enable || jiraTokenInStateDir;
            message = "phillipgreenii.programs.pg-connector.jira.tokenFile must be an absolute path inside the daemon's state directory (${jiraStateDir}/..., no `..`); use jira.tokenFileDefault.";
          }
          {
            assertion = !jr.enable || (jr.pjiraPath != null && lib.hasPrefix "/" jr.pjiraPath);
            message = "phillipgreenii.programs.pg-connector.jira.enable needs jira.pjiraPath, an ABSOLUTE path to pjira: launchd supplies no PATH, so the daemon cannot find it by name.";
          }
        ];

        # The pg-connector-issue-list tldr page ships in the package (postInstall in
        # packages/pg-connector/default.nix), registered like pg-desk's. A
        # standalone eval that does not declare home-manager's programs.tldr
        # (several checks evaluate this module that way) skips it.
        # The config file (pg2-2j5ac.28.5): the path stays "pg-pr/config.yaml"
        # deliberately, even though pg-pr is retired (pg2-ijsep) and this module is
        # now the only writer and pg-connector the only reader. registry.go's
        # resolution order ($PG_PR_CONFIG -> $XDG_CONFIG_HOME/pg-pr/config.yaml ->
        # ~/.config/pg-pr/config.yaml) is a deployed contract that pg-desk, pg-decider,
        # and work-report also rely on, and the env var is exported by
        # consumer-repo services; renaming the path/env var is a coordinated
        # multi-package change tracked separately, not part of the pg-pr removal.
        xdg.configFile."pg-pr/config.yaml".source =
          (pkgs.formats.yaml { }).generate "pg-pr-config.yaml"
            renderedConfig;
      }
      // lib.optionalAttrs hasTldr {
        programs.tldr.customPages = {
          pg-connector-issue-list = lib.mkIf config.programs.tldr.enable {
            platform = "common";
            source = "${cfg.package}/share/tldr/pages.common/pg-connector-issue-list.md";
          };
          pg-connector-pr-review-publish = lib.mkIf config.programs.tldr.enable {
            platform = "common";
            source = "${cfg.package}/share/tldr/pages.common/pg-connector-pr-review-publish.md";
          };
          pg-connector-pr-reply = lib.mkIf config.programs.tldr.enable {
            platform = "common";
            source = "${cfg.package}/share/tldr/pages.common/pg-connector-pr-reply.md";
          };
        };
      }
    ))

    # The daemon's supervisor (docket pg2-z5fax, Phase 2): ONE HM launchd
    # user-agent entry that starts `pg-connector-github --config <path> serve` at
    # login and restarts it when it exits, with no logic of its own (the daemon
    # does its own housekeeping). Registered through the HM-scoped registry
    # (personal ADR 0055), gated on the option's DECLARATION at attribute level
    # (optionalAttrs; a definition of an undeclared option errors even under
    # mkIf false, and a Linux host may not import personal) and on the option
    # VALUES at value level (mkIf). supervisor = "launchd" without the registry
    # or off darwin is an assertion above, not a silent no-op; supervisor =
    # "none" registers nothing.
    #
    # An apply that changes the binary or the config restarts the agent: the
    # script embeds the package's store path and the rendered config's store
    # path, so either change changes the wrapper's store-path hash that the
    # registration embeds. manageLogs and logCollection stay at their defaults:
    # stdout and stderr go to launchd-stdout.log / launchd-stderr.log beside the
    # daemon's own logs, and the daemon rotates its own event and structured
    # logs.
    (lib.optionalAttrs hasLaunchdRegistry {
      phillipgreenii.programs.launchdServices.userAgents.pg-connector-github-daemon =
        lib.mkIf (cfg.enable && wantsLaunchd && isDarwin)
          {
            label = "com.phillipg.pg-connector-github-daemon";
            script = ''
              exec ${gh.package}/bin/pg-connector-github --config ${gh.configFile} serve --shutdown-deadline ${toString shutdownDeadlineSeconds}s
            '';
            runAtLoad = true;
            keepAlive = true;
            serviceConfig = {
              StandardOutPath = "${stateDir}/launchd-stdout.log";
              StandardErrorPath = "${stateDir}/launchd-stderr.log";
              # launchd SIGKILLs a job ExitTimeOut seconds after SIGTERM (default 5).
              # Derived from the one shutdown deadline this module also passes to
              # the daemon (`--shutdown-deadline`, see shutdownDeadlineSeconds):
              # the daemon's hard exit comes first, launchd's SIGKILL never races it.
              ExitTimeOut = exitTimeOutSeconds;
            }
            # Profiling endpoint (github.com/phillipgreenii/x/pprofserver): a 0600
            # unix socket under the daemon's own state dir (serve creates the
            # parent), so no port is allocated or exposed. launchd does not expand
            # $XDG_STATE_HOME in EnvironmentVariables, so the resolved stateDir is
            # written out. Absent when github.pprof.enable is false. Capture recipe:
            # docs/go-daemon-profiling-runbook.md in phillipg-nix-repo-base.
            // lib.optionalAttrs gh.pprof.enable {
              EnvironmentVariables.PG_CONNECTOR_GITHUB_PPROF_ADDR = "${stateDir}/pprof.sock";
            };
          };

      # The Jira daemon's supervisor (docket pg2-2qyyh.2): the same shape as the
      # GitHub entry above, with its own label, state directory, log names and
      # `service_name`. Registered whenever the daemon is enabled under launchd,
      # whether or not the (deploy-gated) registry rewrite is on.
      phillipgreenii.programs.launchdServices.userAgents.pg-connector-issue-jira-daemon =
        lib.mkIf (cfg.enable && wantsJiraLaunchd && isDarwin)
          {
            label = "com.phillipg.pg-connector-issue-jira-daemon";
            script = ''
              exec ${jr.package}/bin/pg-connector-issue-jira --config ${jr.configFile} serve --shutdown-deadline ${toString shutdownDeadlineSeconds}s
            '';
            runAtLoad = true;
            keepAlive = true;
            serviceConfig = {
              StandardOutPath = "${jiraStateDir}/launchd-stdout.log";
              StandardErrorPath = "${jiraStateDir}/launchd-stderr.log";
              # launchd SIGKILLs a job ExitTimeOut seconds after SIGTERM (default 5).
              # Derived from the one shutdown deadline this module also passes to
              # the daemon (`--shutdown-deadline`, see shutdownDeadlineSeconds):
              # the daemon's hard exit comes first, launchd's SIGKILL never races it.
              ExitTimeOut = exitTimeOutSeconds;
            }
            # Profiling endpoint: a 0600 unix socket under the daemon's state
            # dir; launchd does not expand $XDG_STATE_HOME, so the resolved
            # path is written out. Absent when jira.pprof.enable is false.
            // lib.optionalAttrs jr.pprof.enable {
              EnvironmentVariables.PG_CONNECTOR_ISSUE_JIRA_PPROF_ADDR = "${jiraStateDir}/pprof.sock";
            };
          };
    })
  ];
}
