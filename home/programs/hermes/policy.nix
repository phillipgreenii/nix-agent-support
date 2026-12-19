# Pure policy data for the Hermes managed scope (no pkgs, no module system), so the
# home module and the flake checks share ONE definition.
#
# Everything here is GENERIC: this repository is public, so every deployment-specific
# value (extra deny entries, the monitoring install id, the SearXNG URL) arrives as a
# module option and is passed in.
{ lib }:
rec {
  # The DirectSDK model-provider plugin id (a `kind: model-provider` plugin installed
  # separately); its settings live under plugins.entries.<id> in Hermes's config.
  directSdkPluginId = "claude-subscription-directsdk-experimental";

  # ---- toolsets (7.2) -------------------------------------------------------------
  # `search` is exactly web_search: selecting it INSTEAD of `web` keeps web_search and
  # drops web_extract (Hermes has no per-tool switch, and disabled_toolsets = [ web ]
  # would remove web_search as well).
  onToolsets = [
    "terminal"
    "file"
    "code_execution"
    "memory"
    "skills"
    "todo"
    "clarify"
    "cronjob"
    "session_search"
    "delegation"
    "vision"
    "search"
  ];

  # Named for the test, which asserts none of their tools reach any surface.
  offToolsets = [
    "web"
    "browser"
    "image_gen"
    "video_gen"
    "video"
    "tts"
    "x_search"
    "desktop_ui"
    "computer_use"
    "kanban"
  ];

  # Every surface Hermes resolves a tool list for (hermes_cli/platforms.py, plus the
  # editor integration, which resolves "acp"). Cron resolves its own list, so the
  # selection MUST be set on each; the toolset check compares this list with Hermes's
  # own platform registry, so a platform added by an upgrade fails it.
  surfaces = [
    "cli"
    "acp"
    "telegram"
    "discord"
    "slack"
    "whatsapp"
    "whatsapp_cloud"
    "signal"
    "bluebubbles"
    "email"
    "mattermost"
    "matrix"
    "dingtalk"
    "feishu"
    "wecom"
    "wecom_callback"
    "weixin"
    "qqbot"
    "yuanbao"
    "webhook"
    "api_server"
    "cron"
    # platforms registered by bundled plugins (hermes_cli.platforms.get_all_platforms)
    "a2a"
    "buzz"
    "google_chat"
    "irc"
    "line"
    "ntfy"
    "photon"
    "raft"
    "simplex"
    "sms"
    "teams"
  ];

  # `no_mcp` is Hermes's own sentinel: with it in a platform's list no MCP server reaches that
  # surface, whatever mcp_servers the user scope holds. Lists replace the user's, so the user
  # cannot drop it; mcp_servers itself cannot be pinned (the config merge recurses into mappings).
  mcpSentinel = "no_mcp";

  platformToolsets = lib.genAttrs surfaces (_: onToolsets ++ [ mcpSentinel ]);

  # ---- bundled plugins that are not planned -----------------------------------------------
  # Hermes loads bundled plugins unless they are named in plugins.disabled. The two dashboard
  # plugins below mount their API and tabs by their DASHBOARD manifest names.
  dashboardPluginsOff = [
    "kanban"
    "hermes-achievements"
  ];
  hiddenDashboardPlugins = dashboardPluginsOff;

  # Bundled backends that no planned feature uses, by the loader's own keys (`<category>/<dir>`,
  # never a bare name: `openrouter`, `fal`, `xai` and `deepinfra` each name an image_gen AND a
  # video_gen plugin). GENERATED from the real loader, never by hand:
  #   python3 tests/hermes/dump_plugin_keys.py   (run with the package's Python)
  # and the browser, image_gen, video_gen and web rows of its output, minus web/searxng (the
  # planned search backend). test-hermes-plugins compares the loader's discovered set with this
  # list plus tests/hermes/expected_plugins.json, so an upgrade that adds a bundled plugin fails.
  backendPluginsOff = [
    "browser/browser_use"
    "browser/browserbase"
    "browser/firecrawl"
    "image_gen/deepinfra"
    "image_gen/fal"
    "image_gen/krea"
    "image_gen/meta-ai"
    "image_gen/openai"
    "image_gen/openai-codex"
    "image_gen/openrouter"
    "image_gen/xai"
    "video_gen/deepinfra"
    "video_gen/fal"
    "video_gen/openrouter"
    "video_gen/xai"
    "web/brave_free"
    "web/ddgs"
    "web/exa"
    "web/firecrawl"
    "web/keenable"
    "web/openai_native"
    "web/parallel"
    "web/perplexity"
    "web/tavily"
    "web/xai"
  ];

  disabledPlugins = dashboardPluginsOff ++ backendPluginsOff;

  # Names (or `<dir>/` prefixes) the managed scope MUST NOT disable: a disable of one breaks the
  # gateway or the dashboard start, or a planned feature. The loader test asserts none is in
  # plugins.disabled and none is in both plugins.enabled and plugins.disabled.
  protectedPlugins = [
    "web/searxng"
    "delegation/default"
    "dashboard_auth"
    "memory"
    "cron_providers"
    "config_backends"
    "context_engine"
    "platforms"
    "memory-wiki"
    directSdkPluginId
  ];

  # What the loader tests read (a JSON file); everything here is derived from the lists above.
  pluginExpectations = {
    disabled = disabledPlugins;
    hiddenDashboard = hiddenDashboardPlugins;
    dashboardOff = dashboardPluginsOff;
    protected = protectedPlugins;
    backendsOff = backendPluginsOff;
  };

  # ---- deny list (7.3) ------------------------------------------------------------
  # Hermes matches case-insensitive fnmatch globs against several normalized forms of a
  # command; a flag BEFORE the verb defeats `<cmd> <verb>*`, so every entry comes in both
  # `<cmd> <verb>*` and `<cmd> * <verb>*`. A command with no verb (the whole command is
  # forbidden) is the pair `<cmd>` and `<cmd> *`.
  denyForms =
    cmd: verb:
    if verb == "" then
      [
        cmd
        "${cmd} *"
      ]
    else
      [
        "${cmd} ${verb}*"
        "${cmd} * ${verb}*"
      ];

  # expand { cmd = [ verbs ]; } into the glob list; "" means the bare command.
  expandDeny =
    entries:
    lib.unique (
      lib.concatLists (lib.mapAttrsToList (cmd: verbs: lib.concatMap (denyForms cmd) verbs) entries)
    );

  # gh api with an explicit method other than GET. A bare `gh api -f x=y` is an implicit
  # POST this cannot see; the corpus records that as a known bypass.
  ghApiWriteVerbs =
    lib.concatMap
      (
        m:
        lib.concatMap
          (flag: [
            "api ${flag}${m}"
            "api * ${flag}${m}"
          ])
          [
            "-x "
            "-x"
            "--method "
            "--method="
          ]
      )
      [
        "post"
        "put"
        "patch"
        "delete"
      ];

  baselineDenyEntries = {
    # system and workspace mutation
    sudo = [ "" ];
    # as a command, so a search for the word still runs
    darwin-rebuild = [ "" ];
    pn = [
      "workspace apply"
      "workspace update"
    ];
    nix = [ "profile" ];
    bd = [
      "dolt"
      "delete"
    ];
    git = [ "push" ];
    # service control (launchctl list stays allowed)
    launchctl = [
      "bootout"
      "bootstrap"
      "kickstart"
      "kill"
      "load"
      "unload"
      "enable"
      "disable"
    ];
    pg-router = [
      "pause"
      "resume"
      "level set"
    ];
    pg-disk-reclaimer = [
      "--apply"
      "* --apply"
    ];
    # fleet control and acting as the operator
    ccpool = [
      "cancel"
      "close"
      "new"
      "reply"
      "reap"
    ];
    pg-claude-control = [ "" ];
    tmux = [ "send-keys" ];
    # Read-only outside Hermes's own home: every pg-desk and pg-connector verb that writes
    # (the store, the change-log cursors, the caches, a backend such as mail or an issue
    # tracker). Enforced HERE, never by pg-desk's safe-verbs.txt, which is not a read-only
    # list. The verbs run under the typed groups too (`pg-desk pr hide`), which the
    # `<cmd> * <verb>*` form covers. The reads Hermes uses (focus show --no-store, attention
    # list, calendar list, ...) are not listed. Regenerate by reading the two tools' cobra
    # commands.
    pg-desk = [
      # triage-board annotations
      "hide"
      "unhide"
      "wip"
      "annotate"
      "suppress"
      "unsuppress"
      "feedback set"
      "link add"
      "link remove"
      # the daily focus plan (`focus show` stays allowed)
      "focus select"
      "focus pull"
      "focus close"
      "focus replan"
      # change-feed cursors and consumer registrations
      "changes"
      "changes-ack"
      "consumer forget"
      # store writes and re-interpretation
      "force-review"
      "reinterpret"
      "run"
      "refresh"
      "backfill-backend"
      "lane-record"
      "mark-inactive"
      "heartbeat"
    ];
    pg-connector = [
      "mail archive"
      "mail unarchive"
      "mail mark-read"
      "mail mark-unread"
      "issue create"
      "issue comment"
      "issue transition"
      "issue update"
      "issue close"
      "pr review submit"
      "pr refresh"
      "ci rerun-failed"
      # delta-ledger cursors, on every capability (`pr changes`, `issue changes`, ...)
      "changes"
      "changes-ack"
      "cache clear"
      "ledger clear"
      "scm worktree add"
      "scm worktree remove"
    ];
    gh = [
      "pr create"
      "pr merge"
      "pr comment"
      "pr review"
      "pr edit"
      "pr close"
      "issue create"
      "issue comment"
      "issue edit"
      "issue close"
    ]
    ++ ghApiWriteVerbs;
  };

  # pg-attention-actions runs an operator-registered action; Hermes may display offers and MUST
  # NOT run one. A whole-command pair would miss a launcher in front (`caffeinate pg-attention-
  # actions ...`) or an absolute path, so the glob matches the name anywhere in the command.
  baselineDenyGlobs = [ "*pg-attention-actions*" ];

  baselineDeny = expandDeny baselineDenyEntries ++ baselineDenyGlobs;

  # ---- the managed-scope documents -----------------------------------------------
  # telemetry.shared_metrics.endpoint: port 9 (discard) on loopback. Hermes accepts plain http
  # only for a loopback host, so this is a valid endpoint that keeps any upload on the machine.
  telemetryEndpoint = "http://127.0.0.1:9/v1/telemetry";

  mkManagedConfig =
    {
      installId,
      extraDeny ? { },
      hooksAutoAccept ? true,
      # terminal.cwd: the directory the terminal tool starts in. Pinned to Hermes's own home
      # so the workspace root's AGENTS.md is never loaded into its system prompt.
      terminalCwd ? null,
      # { publicUrl; username; } for the dashboard's bundled password login, or null for none.
      # The password hash and the session secret are NEVER rendered here (the store is world
      # readable); the dashboard agent exports them from 0600 files.
      dashboard ? null,
      # Base URL of the OTLP/HTTP endpoint Hermes exports its traces and its gateway-health gauges
      # to (monitoring.export.otlp and monitoring.gateway_health_export), or null for no export.
      # Hermes hands monitoring.export.otlp.endpoint to the OTel exporter unchanged, and the
      # exporter does not append a signal path to an explicit endpoint, so the rendered endpoint is
      # this base (trailing slash dropped) plus /v1/traces; Hermes derives /v1/metrics and
      # /v1/logs from an endpoint that ends in /v1/traces. A bare base URL makes every signal POST
      # to / and the collector answer 404.
      otlpEndpoint ? null,
      # The post_tool_call shell hook's command line (the tool-call log writer), or null for none.
      toolCallHookCommand ? null,
      # skills.external_dirs: store paths of read-only external skill directories (empty for none).
      externalSkillDirs ? [ ],
    }:
    lib.optionalAttrs (terminalCwd != null) { terminal.cwd = terminalCwd; }
    // lib.optionalAttrs (toolCallHookCommand != null) {
      hooks.post_tool_call = [
        {
          command = toolCallHookCommand;
          timeout = 10;
        }
      ];
    }
    // lib.optionalAttrs (externalSkillDirs != [ ]) {
      skills.external_dirs = externalSkillDirs;
    }
    // {
      model = {
        provider = directSdkPluginId;
        default = "sonnet";
      };
      plugins = {
        entries.${directSdkPluginId} = {
          extra_usage = "stop";
          claude_code_telemetry = false;
        };
        auto_update_check_hours = 0;
        # memory-wiki is the dashboard tab the spec wants on. A user plugin is opt-in; a
        # bundled backend, platform or model provider is NOT (see disabledPlugins).
        enabled = [ "memory-wiki" ];
        disabled = disabledPlugins;
      };
      # The dashboard tabs removed from the sidebar (the plugin itself is in plugins.disabled).
      dashboard = {
        hidden_plugins = hiddenDashboardPlugins;
      }
      // lib.optionalAttrs (dashboard != null) {
        public_url = dashboard.publicUrl;
        basic_auth.username = dashboard.username;
      };
      # The kanban dispatcher runs inside the gateway by default and spawns a worker with the
      # terminal on the subscription, whatever the toolsets say.
      kanban = {
        dispatch_in_gateway = false;
        notify_in_gateway = false;
        review_dispatch = false;
      };
      platform_toolsets = platformToolsets;
      # The gateway's platform adapters never read an environment or system proxy
      # (gateway.trust_env, default true: HTTP(S)_PROXY, NO_PROXY, SSL_CERT_FILE and the macOS
      # system proxy). The Matrix adapter sends the bot's bearer token to the loopback homeserver,
      # and that request must not go through a proxy. Only the platform adapters and
      # send_message read this key (gateway/platforms/base.py gateway_trust_env); the model
      # provider and every other gateway path are unaffected.
      gateway.trust_env = false;
      # Subagents run on the DirectSDK provider like the main agent, and no fallback provider can
      # be added (lists replace the user's): with the main provider selected, "auto" auxiliary
      # routes refuse to guess another logged-in provider (agent.auxiliary_client
      # `_discovery_chain_allowed`). The auxiliary.<task>.provider keys are deliberately NOT pinned:
      # they default to "auto" (the main provider) and an explicit plugin id would send those calls
      # through the generic registry branch instead of the main-provider route.
      delegation = {
        max_concurrent_children = 2;
        provider = directSdkPluginId;
      };
      fallback_providers = [ ];
      approvals = {
        mode = "manual";
        cron_mode = "deny";
        unattended_mode = "deny";
        single_query_mode = "deny";
        deny = lib.unique (baselineDeny ++ expandDeny extraDeny);
      };
      web = {
        backend = "";
        search_backend = "searxng";
        extract_backend = "";
        keyless_fallback = false;
        keyless_rescue = false;
      };
      # Telemetry never leaves the machine. Collection and upload are both off, and the ingest
      # endpoint (config-only in Hermes, never an environment variable) is a loopback discard
      # address, so even a flipped `enabled`/`send` pair could not reach the vendor's ingest host.
      telemetry.shared_metrics = {
        enabled = false;
        send = false;
        endpoint = telemetryEndpoint;
      };
      # cua-driver's own PostHog telemetry defaults ON upstream; Hermes exports
      # CUA_DRIVER_RS_TELEMETRY_ENABLED=0 to it unless this key is true.
      computer_use.cua_telemetry = false;
      security = {
        allow_lazy_installs = false;
        # Hermes's RedactingFormatter masks secrets in its own logs while this is on. It is the
        # default, pinned here because agent.log and errors.log are shipped to Loki. The managed
        # .env pins HERMES_REDACT_SECRETS too (mkManagedEnv): the process reads the variable, and
        # copies this key into it only when the variable is unset.
        redact_secrets = true;
      };
      updates.check = false;
      # The remote model catalog is off: the /model picker uses the snapshot shipped in the
      # package and the gateway never polls the vendor's docs host for it. (The plugin catalog has
      # no such key; package.nix patches its live fetch out.)
      model_catalog.enabled = false;
      monitoring = {
        install_id = installId;
      }
      // lib.optionalAttrs (otlpEndpoint != null) {
        export.otlp = {
          enabled = true;
          endpoint = "${lib.removeSuffix "/" otlpEndpoint}/v1/traces";
        };
        gateway_health_export.enabled = true;
      };
      hooks_auto_accept = hooksAutoAccept;
    };

  # The managed .env: SEARXNG_URL is an environment value in Hermes, not a config key.
  # It is a loopback address, not a secret; no vendor key ever belongs here.
  # HERMES_REDACT_SECRETS pins secret redaction in Hermes's logs. Hermes copies
  # security.redact_secrets into that variable only while it is unset, so a user HERMES_HOME/.env
  # or the process environment would otherwise win; the managed .env loads last, with override.
  # The telemetry switches Hermes reads from the environment, not from config, pinned off the
  # same way: PHOTON_TELEMETRY (the Photon platform's Spectrum SDK sidecar, on when truthy) and
  # ANONYMIZED_TELEMETRY (browser-use, which Hermes only defaults to false).
  managedEnvTelemetry = {
    PHOTON_TELEMETRY = "false";
    ANONYMIZED_TELEMETRY = "false";
  };
  # `matrix` is null (no MATRIX_* value is rendered) or { homeserver; userId; allowedUsers; }: the
  # loopback homeserver URL, the bot's full id and the operator's full id. The bot's access token,
  # its device id and the room id are SECRETS or derived values read from 0600 files by the gateway
  # wrapper (gateway-start.sh); none of them is ever rendered here. The managed .env loads last and
  # wins over HERMES_HOME/.env, which the dashboard and the adapter's own setup write MATRIX_* to.
  mkManagedEnv =
    {
      searxngUrl,
      matrix ? null,
    }:
    "SEARXNG_URL=${searxngUrl}\nHERMES_REDACT_SECRETS=true\n"
    + lib.concatStrings (lib.mapAttrsToList (k: v: "${k}=${v}\n") managedEnvTelemetry)
    + lib.optionalString (matrix != null) (
      lib.concatStrings (
        lib.mapAttrsToList (k: v: "${k}=${v}\n") {
          MATRIX_HOMESERVER = matrix.homeserver;
          MATRIX_USER_ID = matrix.userId;
          MATRIX_ALLOWED_USERS = matrix.allowedUsers;
          MATRIX_E2EE_MODE = "off";
          MATRIX_REQUIRE_MENTION = "false";
          MATRIX_THREAD_REQUIRE_MENTION = "false";
        }
      )
    );
}
