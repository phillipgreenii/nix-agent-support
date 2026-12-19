# Checks for home/programs/hermes, consumed by checks.<system>.test-hermes-* in flake.nix.
#
# Every check that depends on Hermes's behaviour runs the REAL package (its own Python, its own
# config loader, toolset resolution and deny matcher), not a re-implementation, against the
# directory the module really renders. A throwaway HERMES_HOME holds a user config that
# conflicts with the managed values.
#
# All values are EXAMPLE values.
{
  lib,
  pkgs,
  hermesPackage,
  # the llm-agents hermes-agent-unwrapped WITHOUT package.nix's patch: the negative control of
  # noLiveCatalog
  hermesUnpatchedUnwrapped,
}:
let
  policy = import ../home/programs/hermes/policy.nix { inherit lib; };

  # home-manager's extended lib: only lib.hm.dag.entryAfter is used.
  hmLib = lib // {
    hm = (lib.hm or { }) // {
      dag = (lib.hm.dag or { }) // {
        entryAfter = deps: text: { inherit deps text; };
      };
    };
  };

  evalHermes =
    cfg:
    (lib.evalModules {
      specialArgs = {
        inherit pkgs;
        lib = hmLib;
      };
      modules = [
        ../home/programs/hermes/default.nix
        {
          options = {
            assertions = lib.mkOption {
              type = lib.types.listOf lib.types.unspecified;
              default = [ ];
            };
            home = {
              packages = lib.mkOption {
                type = lib.types.listOf lib.types.unspecified;
                default = [ ];
              };
              homeDirectory = lib.mkOption {
                type = lib.types.str;
                default = "/example/home";
              };
              username = lib.mkOption {
                type = lib.types.str;
                default = "example-user";
              };
              activation = lib.mkOption {
                type = lib.types.attrsOf lib.types.unspecified;
                default = { };
              };
            };
            xdg = {
              stateHome = lib.mkOption {
                type = lib.types.str;
                default = "/example/home/.local/state";
              };
              configHome = lib.mkOption {
                type = lib.types.str;
                default = "/example/home/.config";
              };
            };
            # the registry itself is exercised by test-hermes-hm-launchd with the shared stub
            phillipgreenii.programs.launchdServices.userAgents = lib.mkOption {
              type = lib.types.attrsOf lib.types.unspecified;
              default = { };
            };
          };
        }
        {
          phillipgreenii.programs.hermes = {
            package = hermesPackage;
            # the check pkgs has no llm-agents overlay
            claudePath = "/example/bin/claude";
            plugins = lib.mkForce { };
          };
        }
        cfg
      ];
    }).config;

  base = evalHermes {
    phillipgreenii.programs.hermes = {
      enable = true;
      installId = "example-install-id";
      searxngUrl = "http://127.0.0.1:18889";
    };
  };
  hermes = base.phillipgreenii.programs.hermes;

  # Matrix enabled with every value given explicitly (no matrix-conduit module in this evaluation).
  matrixModule = evalHermes {
    phillipgreenii.programs.hermes = {
      enable = true;
      installId = "example-install-id";
      matrix = {
        enable = true;
        homeserverUrl = "http://127.0.0.1:6167";
        serverName = "matrix.example.test";
        botUser = "bot";
        operatorUser = "alice";
        thirdMember = "silent";
        hermesPasswordFile = "/example/home/.config/matrix-conduit/bot.password";
        noonePasswordFile = "/example/home/.config/matrix-conduit/silent.password";
        initCommand = "/example/store/matrix-conduit-init/bin/matrix-conduit-init";
      };
    };
  };
  matrixHermes = matrixModule.phillipgreenii.programs.hermes;

  withExtra = evalHermes {
    phillipgreenii.programs.hermes = {
      enable = true;
      installId = "example-install-id";
      extraDenyEntries.example-tool = [ "danger" ];
    };
  };

  inherit (hermesPackage) unwrapped;
  site = "${unwrapped}/${unwrapped.python.sitePackages}";
  python = "${hermesPackage.pythonEnv}/bin/python3";

  # A user config that conflicts with every managed key. Managed scope must win.
  userConfig = builtins.toJSON {
    model = {
      default = "user-model";
      provider = "anthropic";
    };
    approvals = {
      mode = "off";
      deny = [ ];
      cron_mode = "approve";
      unattended_mode = "approve";
      single_query_mode = "approve";
    };
    web = {
      backend = "exa";
      search_backend = "exa";
      extract_backend = "exa";
      keyless_fallback = true;
    };
    telemetry.shared_metrics = {
      enabled = true;
      send = true;
      endpoint = "https://telemetry.example.invalid/v1/telemetry";
    };
    computer_use.cua_telemetry = true;
    security = {
      allow_lazy_installs = true;
      # a user who turns secret redaction off in config.yaml (the managed scope pins it on)
      redact_secrets = false;
    };
    updates.check = true;
    model_catalog.enabled = true;
    plugins = {
      auto_update_check_hours = 24;
      enabled = [ ];
      # a user who empties the disable list to bring the bundled plugins back
      disabled = [ ];
      entries.${policy.directSdkPluginId} = {
        extra_usage = "allow";
        claude_code_telemetry = true;
      };
    };
    monitoring = {
      install_id = "user-chosen";
      export.otlp = {
        enabled = false;
        endpoint = "http://user-chosen.invalid:4318";
      };
      gateway_health_export.enabled = false;
    };
    hooks.post_tool_call = [ { command = "/user/chosen/hook"; } ];
    delegation = {
      max_concurrent_children = 10;
      provider = "openrouter";
    };
    # a user who adds a fallback provider (and with it a second credential path)
    fallback_providers = [
      {
        provider = "openrouter";
        model = "example/model";
      }
    ];
    hooks_auto_accept = false;
    kanban = {
      dispatch_in_gateway = true;
      notify_in_gateway = true;
      review_dispatch = true;
    };
    dashboard.hidden_plugins = [ ];
    # a user who lets the gateway's adapters read an environment or system proxy
    gateway.trust_env = true;
    mcp_servers.example-server = {
      command = "/example/bin/mcp-server";
    };
    platform_toolsets = {
      cli = [
        "web"
        "browser"
        "terminal"
      ];
      cron = [ "hermes-cron" ];
      telegram = [ "hermes-telegram" ];
    };
  };

  runHermesIn =
    managedDir: name: script: args:
    pkgs.runCommand name
      {
        inherit userConfig;
        passAsFile = [ "userConfig" ];
      }
      ''
        export HOME="$TMPDIR/home"
        export HERMES_HOME="$TMPDIR/hermes-home"
        export HERMES_MANAGED_DIR=${managedDir}
        export HERMES_SITE=${site}
        # the packaged runtime's plugin tree (the wrapper exports the same): the copy under the
        # site-packages has no dashboard manifests or assets
        export HERMES_BUNDLED_PLUGINS=${unwrapped}/share/hermes/plugins
        export PYTHONDONTWRITEBYTECODE=1
        mkdir -p "$HOME" "$HERMES_HOME"
        cp "$userConfigPath" "$HERMES_HOME/config.yaml"
        ${python} ${script} ${args}
        touch $out
      '';

  runHermes = runHermesIn hermes.managedDir;

  # ---- eval-level cases on the policy itself -------------------------------------------
  cfgOf = c: c.phillipgreenii.programs.hermes.managedConfig;
  baseCfg = cfgOf base;
  deny = baseCfg.approvals.deny;
  hasBoth = cmd: verb: lib.elem "${cmd} ${verb}*" deny && lib.elem "${cmd} * ${verb}*" deny;
  denyHas = g: lib.elem g deny;
  # a glob that would deny a command the operator must be able to run
  denyMatchesText = needle: lib.any (g: lib.hasInfix needle g) deny;

  cases = [
    {
      name = "home/default.nix imports the hermes module";
      ok = lib.elem ../home/programs/hermes (import ../home/default.nix { }).imports;
    }
    {
      name = "the package option is the one the module was given (llm-agents hermes with otlp)";
      ok = hermes.package == hermesPackage;
    }
    {
      name = "enabling without installId fails an assertion";
      ok =
        let
          c = evalHermes { phillipgreenii.programs.hermes.enable = true; };
        in
        lib.any (a: !a.assertion) c.assertions;
    }
    {
      name = "Matrix enabled with every value passes every assertion";
      ok = lib.all (a: a.assertion) matrixModule.assertions;
    }
    {
      name = "Matrix enabled denies both init scripts as whole commands, keeping the baseline";
      ok =
        let
          d = (cfgOf matrixModule).approvals.deny;
        in
        lib.all (c: lib.elem c d && lib.elem "${c} *" d) [
          "matrix-conduit-init"
          "hermes-matrix-init"
        ]
        && lib.all (g: lib.elem g d) deny;
    }
    {
      name = "Matrix off renders no init-script deny";
      ok = !(lib.any (g: lib.hasInfix "matrix" g) deny);
    }
    {
      name = "the managed config pins gateway.trust_env false, Matrix on or off";
      ok = baseCfg.gateway.trust_env == false && (cfgOf matrixModule).gateway.trust_env == false;
    }
    {
      name = "enabled with installId passes every assertion";
      ok = lib.all (a: a.assertion) base.assertions;
    }
    {
      name = "every spec 7.3 category has both forms";
      ok = lib.all (x: hasBoth x.cmd x.verb) [
        {
          cmd = "pn";
          verb = "workspace apply";
        }
        {
          cmd = "pn";
          verb = "workspace update";
        }
        {
          cmd = "nix";
          verb = "profile";
        }
        {
          cmd = "bd";
          verb = "dolt";
        }
        {
          cmd = "bd";
          verb = "delete";
        }
        {
          cmd = "git";
          verb = "push";
        }
        {
          cmd = "launchctl";
          verb = "bootout";
        }
        {
          cmd = "launchctl";
          verb = "bootstrap";
        }
        {
          cmd = "launchctl";
          verb = "kickstart";
        }
        {
          cmd = "launchctl";
          verb = "kill";
        }
        {
          cmd = "launchctl";
          verb = "load";
        }
        {
          cmd = "launchctl";
          verb = "unload";
        }
        {
          cmd = "launchctl";
          verb = "enable";
        }
        {
          cmd = "launchctl";
          verb = "disable";
        }
        {
          cmd = "pg-router";
          verb = "pause";
        }
        {
          cmd = "pg-router";
          verb = "resume";
        }
        {
          cmd = "pg-router";
          verb = "level set";
        }
        {
          cmd = "pg-disk-reclaimer";
          verb = "* --apply";
        }
        {
          cmd = "ccpool";
          verb = "cancel";
        }
        {
          cmd = "ccpool";
          verb = "close";
        }
        {
          cmd = "ccpool";
          verb = "new";
        }
        {
          cmd = "ccpool";
          verb = "reply";
        }
        {
          cmd = "ccpool";
          verb = "reap";
        }
        {
          cmd = "tmux";
          verb = "send-keys";
        }
        {
          cmd = "gh";
          verb = "pr create";
        }
        {
          cmd = "gh";
          verb = "pr merge";
        }
        {
          cmd = "gh";
          verb = "pr comment";
        }
        {
          cmd = "gh";
          verb = "pr review";
        }
        {
          cmd = "gh";
          verb = "pr edit";
        }
        {
          cmd = "gh";
          verb = "pr close";
        }
        {
          cmd = "gh";
          verb = "issue create";
        }
        {
          cmd = "gh";
          verb = "issue comment";
        }
        {
          cmd = "gh";
          verb = "issue edit";
        }
        {
          cmd = "gh";
          verb = "issue close";
        }
        {
          cmd = "gh";
          verb = "api -x post";
        }
        {
          cmd = "gh";
          verb = "api --method delete";
        }
      ];
    }
    {
      name = "bare-command entries (sudo, darwin-rebuild, pg-claude-control) have both forms";
      ok = lib.all (c: denyHas c && denyHas "${c} *") [
        "sudo"
        "darwin-rebuild"
        "pg-claude-control"
      ];
    }
    {
      name = "bd close, bd update --claim and launchctl list are not denied by any glob";
      ok =
        !(denyHas "bd close*")
        && !(denyHas "bd * close*")
        && !(denyMatchesText "--claim")
        && !(denyHas "launchctl list*")
        && !(denyHas "launchctl * list*")
        && !(denyHas "bd update*")
        && !(denyHas "bd *");
    }
    {
      name = "extraDenyEntries append both forms to the baseline";
      ok =
        let
          d = (cfgOf withExtra).approvals.deny;
        in
        lib.elem "example-tool danger*" d
        && lib.elem "example-tool * danger*" d
        && lib.all (g: lib.elem g d) deny;
    }
    {
      name = "the managed config carries the toolsets for every surface including cron";
      ok =
        baseCfg.platform_toolsets.cron == policy.onToolsets ++ [ "no_mcp" ]
        && lib.all (s: baseCfg.platform_toolsets.${s} == policy.onToolsets ++ [ "no_mcp" ]) policy.surfaces
        && !(lib.elem "web" policy.onToolsets);
    }
    {
      name = "the kanban dispatcher is off and the unplanned dashboard plugins are disabled and hidden";
      ok =
        baseCfg.kanban == {
          dispatch_in_gateway = false;
          notify_in_gateway = false;
          review_dispatch = false;
        }
        && lib.all (n: lib.elem n baseCfg.plugins.disabled && lib.elem n baseCfg.dashboard.hidden_plugins) [
          "kanban"
          "hermes-achievements"
        ]
        && !(lib.any (n: lib.elem n baseCfg.plugins.disabled) baseCfg.plugins.enabled);
    }
    {
      name = "the managed .env carries only the SearXNG URL, the redaction pin and the telemetry pins";
      ok =
        # managedDir is a build output, so reading its .env would be import-from-derivation;
        # the text the module copies into it is policy.mkManagedEnv's, called with the same value.
        policy.mkManagedEnv { inherit (hermes) searxngUrl; }
        == "SEARXNG_URL=http://127.0.0.1:18889\nHERMES_REDACT_SECRETS=true\nANONYMIZED_TELEMETRY=false\nPHOTON_TELEMETRY=false\n";
    }
  ];
  failures = map (c: c.name) (lib.filter (c: !c.ok) cases);

  observabilityChecks = import ./hermes-observability-checks.nix {
    inherit
      lib
      pkgs
      hermesPackage
      hermes
      evalHermes
      site
      python
      ;
  };

  cronChecks = import ./hermes-cron-checks.nix {
    inherit
      lib
      pkgs
      hermesPackage
      hermes
      evalHermes
      site
      python
      ;
    baseConfig = base;
  };

  notifyChecks = import ./hermes-notify-checks.nix {
    inherit
      lib
      pkgs
      hermes
      evalHermes
      ;
  };

  skillsChecks = import ./hermes-skills-checks.nix {
    inherit
      lib
      pkgs
      evalHermes
      site
      python
      ;
  };
in
{
  skillsEval = skillsChecks.eval;
  skillsPath = skillsChecks.searchPath;
  skillsIntegration = skillsChecks.integration;
  inherit (observabilityChecks)
    darwinModule
    observability
    alertRules
    grafanaDashboard
    ;
  notifyEval = notifyChecks.eval;
  notifyScript = notifyChecks.script;
  cronEval = cronChecks.eval;
  cronScripts = cronChecks.scripts;
  cronReconcile = cronChecks.reconcile;
  inherit
    cases
    failures
    site
    python
    ;
  inherit (hermes) managedDir;

  # `import opentelemetry.exporter.otlp...` with the package's OWN interpreter.
  otlpImport = pkgs.runCommand "test-hermes-otlp-import" { } ''
    ${python} -c '
    import opentelemetry.sdk.trace
    import opentelemetry.exporter.otlp.proto.http.trace_exporter
    import opentelemetry.exporter.otlp.proto.http.metric_exporter
    print("otlp exporter importable")
    '
    touch $out
  '';

  evalCheck = pkgs.runCommand "test-hermes-policy-eval" { } (
    if failures == [ ] then
      "touch $out"
    else
      ''
        echo "hermes policy eval cases failed: ${lib.concatStringsSep "; " failures}" >&2
        exit 1
      ''
  );

  managedScope =
    runHermes "test-hermes-managed-scope" ./hermes/managed_scope_test.py
      "${lib.escapeShellArg "http://127.0.0.1:18889"} example-install-id ${lib.escapeShellArg "${lib.removeSuffix "/" hermes.observability.otlpEndpoint}/v1/traces"} ${hermes.observability.commands.toolCallHook}/bin/hermes-tool-call-log";

  # The rendered OTLP endpoint carries the traces signal path (Hermes hands it to the OTel
  # exporter unchanged); judged with Hermes's own _signal_endpoint and the real OTLPSpanExporter,
  # which POSTs to a loopback server. Variants: default base, trailing slash, loopback port, null.
  otlpEndpoint =
    let
      renderedWith =
        endpoint:
        builtins.toJSON (
          cfgOf (evalHermes {
            phillipgreenii.programs.hermes = {
              enable = true;
              installId = "example-install-id";
              observability.otlpEndpoint = endpoint;
            };
          })
        );
    in
    runHermes "test-hermes-otlp-endpoint" ./hermes/otlp_endpoint_test.py (
      lib.concatMapStringsSep " "
        (v: "${pkgs.writeText "hermes-managed-${v.name}.json" (renderedWith v.endpoint)}")
        [
          {
            name = "base";
            endpoint = "http://127.0.0.1:4318";
          }
          {
            name = "slash";
            endpoint = "http://127.0.0.1:4318/";
          }
          {
            name = "loopback";
            endpoint = "http://127.0.0.1:18893";
          }
          {
            name = "null";
            endpoint = null;
          }
        ]
    );
  toolsets = runHermes "test-hermes-toolsets" ./hermes/toolsets_test.py "";
  plugins =
    runHermes "test-hermes-plugins" ./hermes/plugins_test.py
      "${pkgs.writeText "hermes-plugin-expectations.json" (builtins.toJSON policy.pluginExpectations)} ${./hermes/expected_plugins.json}";
  denyCorpus = runHermes "test-hermes-deny-corpus" ./hermes/deny_corpus_test.py "";

  # Matrix: the managed .env over a conflicting user .env, the proxy pin, and the adapter's
  # dependencies with the package's own Python (matrix_deps_present()), judged against the
  # directory a Matrix-ENABLED module renders; then the same directory through the real deny
  # matcher (both init scripts are whole-command denies).
  matrixManaged =
    runHermesIn matrixHermes.managedDir "test-hermes-matrix" ./hermes/matrix_test.py
      "http://127.0.0.1:6167 @bot:matrix.example.test @alice:matrix.example.test ${hermes.managedDir}";
  matrixDeny =
    runHermesIn matrixHermes.managedDir "test-hermes-matrix-deny" ./hermes/matrix_deny_test.py
      "/example/store/matrix-conduit-init/bin/matrix-conduit-init";
  # The baseline deny of pg-attention-actions holds with Matrix disabled (the plain module).
  attentionActionsDeny =
    runHermes "test-hermes-attention-actions-deny" ./hermes/attention_actions_deny_test.py
      "";

  # The live plugin-catalog fetch makes no network call (package.nix's patch), judged by calling
  # the built package's own functions with every network path refused. The unpatched package is
  # the negative control: the same script MUST fail against it, or the check proves nothing.
  noLiveCatalog =
    let
      unpatchedSite = "${hermesUnpatchedUnwrapped}/${hermesUnpatchedUnwrapped.python.sitePackages}";
    in
    pkgs.runCommand "test-hermes-no-live-catalog" { } ''
      run() { # <site-packages>
        rm -rf "$TMPDIR/home" "$TMPDIR/hermes-home"
        mkdir -p "$TMPDIR/home" "$TMPDIR/hermes-home"
        HOME="$TMPDIR/home" HERMES_HOME="$TMPDIR/hermes-home" HERMES_SITE="$1" \
          PYTHONDONTWRITEBYTECODE=1 ${python} -I ${./hermes/no_live_catalog_test.py}
      }
      grep -qF 'return None  # nix: no live plugin-catalog fetch' ${site}/hermes_cli/plugin_catalog.py \
        || { echo "FAIL: the patched package lacks the no-live-catalog patch" >&2; exit 1; }
      run ${site} || { echo "FAIL: the patched package reaches the network" >&2; exit 1; }
      if run ${unpatchedSite} 2>"$TMPDIR/neg.err"; then
        echo "FAIL: negative control passed: the unpatched package made no network attempt" >&2
        exit 1
      fi
      grep -q 'attempted the network' "$TMPDIR/neg.err" \
        || { echo "FAIL: negative control failed for another reason:" >&2; cat "$TMPDIR/neg.err" >&2; exit 1; }
      touch $out
    '';

  # The left-core migrator (hermes_cli.left_core_migration) installs plugins that left core from the
  # plugin catalog at agent/gateway start and on `hermes send`. With security.allow_lazy_installs
  # off, as the managed scope pins it, neither entry point may install or touch the network. The
  # same script with the value on is the negative control: it MUST fail, or the check is vacuous.
  leftCoreMigration = pkgs.runCommand "test-hermes-left-core-migration" { } ''
    run() { # <allow_lazy_installs>
      rm -rf "$TMPDIR/home" "$TMPDIR/hermes-home"
      mkdir -p "$TMPDIR/home" "$TMPDIR/hermes-home"
      HOME="$TMPDIR/home" HERMES_HOME="$TMPDIR/hermes-home" HERMES_SITE=${site} \
        PYTHONDONTWRITEBYTECODE=1 ${python} -I ${./hermes/left_core_migration_test.py} "$1"
    }
    run false || { echo "FAIL: the migrator installs or reaches the network with lazy installs off" >&2; exit 1; }
    if run true 2>"$TMPDIR/neg.err"; then
      echo "FAIL: negative control passed: the migrator made no install attempt with lazy installs on" >&2
      exit 1
    fi
    grep -q 'attempted the network or an install' "$TMPDIR/neg.err" \
      || { echo "FAIL: negative control failed for another reason:" >&2; cat "$TMPDIR/neg.err" >&2; exit 1; }
    touch $out
  '';

  # The 7.4 enforcement check, with a negative fixture of each kind.
  enforce =
    pkgs.runCommand "test-hermes-enforce-policy"
      {
        nativeBuildInputs = [
          pkgs.jq
          pkgs.sd
        ];
      }
      ''
        enforce() { ${python} ${./hermes/enforce_policy.py} "$1"; }

        enforce ${hermes.managedDir} || { echo "FAIL: the real managed dir is rejected" >&2; exit 1; }
        enforce ${matrixHermes.managedDir} || { echo "FAIL: the Matrix-enabled managed dir is rejected" >&2; exit 1; }

        mutate() { # <name> <jq filter>
          d="$TMPDIR/neg-$1"
          mkdir -p "$d"
          cp --no-preserve=mode ${hermes.managedDir}/.env "$d/.env"
          jq "$2" ${hermes.managedDir}/config.yaml > "$d/config.yaml"
          echo "$d"
        }
        must_fail() { # <label> <dir>
          if enforce "$2" 2>"$TMPDIR/err"; then
            echo "FAIL: negative fixture accepted: $1" >&2
            exit 1
          fi
          grep -q . "$TMPDIR/err" || { echo "FAIL: $1 failed silently" >&2; exit 1; }
        }

        must_fail "web search backend changed" "$(mutate web '.web.search_backend = "exa"')"
        must_fail "web extract backend set" "$(mutate extract '.web.extract_backend = "exa"')"
        must_fail "keyless fallback on" "$(mutate keyless '.web.keyless_fallback = true')"
        must_fail "shared metrics on" "$(mutate telemetry '.telemetry.shared_metrics.enabled = true')"
        must_fail "shared metrics send on" "$(mutate tsend '.telemetry.shared_metrics.send = true')"
        must_fail "shared metrics endpoint off the box" "$(mutate tendp '.telemetry.shared_metrics.endpoint = "https://telemetry.example.invalid/v1/telemetry"')"
        must_fail "shared metrics endpoint deleted" "$(mutate tendpdel 'del(.telemetry.shared_metrics.endpoint)')"
        must_fail "cua telemetry on" "$(mutate cua '.computer_use.cua_telemetry = true')"
        must_fail "cua telemetry deleted" "$(mutate cuadel 'del(.computer_use.cua_telemetry)')"
        must_fail "claude code telemetry on" "$(mutate cctel '.plugins.entries["${policy.directSdkPluginId}"].claude_code_telemetry = true')"
        must_fail "claude code telemetry deleted" "$(mutate cceldel 'del(.plugins.entries["${policy.directSdkPluginId}"].claude_code_telemetry)')"
        must_fail "update check on" "$(mutate update '.updates.check = true')"
        must_fail "model catalog on" "$(mutate mcat '.model_catalog.enabled = true')"
        must_fail "model catalog key deleted" "$(mutate mcatdel 'del(.model_catalog.enabled)')"
        must_fail "plugin update check on" "$(mutate pluginupd '.plugins.auto_update_check_hours = 24')"
        must_fail "lazy installs on" "$(mutate lazy '.security.allow_lazy_installs = true')"
        must_fail "vendor key in config" "$(mutate keycfg '.web.exa_api_key = "example"')"
        must_fail "model vendor key in config" "$(mutate modelkey '.model.anthropic_api_key = "example"')"

        must_fail "delegation provider changed" "$(mutate dprov '.delegation.provider = "openrouter"')"
        must_fail "delegation provider deleted" "$(mutate dprovdel 'del(.delegation.provider)')"
        must_fail "fallback providers added" "$(mutate fbadd '.fallback_providers = [{provider: "openrouter"}]')"
        must_fail "fallback providers deleted" "$(mutate fbdel 'del(.fallback_providers)')"
        must_fail "platform_toolsets deleted" "$(mutate ptdel 'del(.platform_toolsets)')"
        must_fail "no_mcp dropped from cli" "$(mutate nomcpcli '.platform_toolsets.cli -= ["no_mcp"]')"
        must_fail "no_mcp dropped from cron" "$(mutate nomcpcron '.platform_toolsets.cron -= ["no_mcp"]')"
        must_fail "no_mcp dropped from one platform" "$(mutate nomcpsms '.platform_toolsets.sms -= ["no_mcp"]')"
        must_fail "cron surface deleted" "$(mutate nocron 'del(.platform_toolsets.cron)')"
        must_fail "kanban dispatch key deleted" "$(mutate kdel 'del(.kanban.dispatch_in_gateway)')"
        must_fail "kanban dispatch on" "$(mutate kon '.kanban.dispatch_in_gateway = true')"
        must_fail "kanban notify key deleted" "$(mutate kndel 'del(.kanban.notify_in_gateway)')"
        must_fail "kanban notify on" "$(mutate knon '.kanban.notify_in_gateway = true')"
        must_fail "kanban review key deleted" "$(mutate krdel 'del(.kanban.review_dispatch)')"
        must_fail "kanban review on" "$(mutate kron '.kanban.review_dispatch = true')"
        must_fail "plugins.disabled deleted" "$(mutate pdel 'del(.plugins.disabled)')"
        must_fail "plugins.disabled lacks kanban" "$(mutate pnk '.plugins.disabled -= ["kanban"]')"
        must_fail "plugins.disabled lacks achievements" "$(mutate pna '.plugins.disabled -= ["hermes-achievements"]')"
        must_fail "hidden_plugins deleted" "$(mutate hdel 'del(.dashboard.hidden_plugins)')"
        must_fail "hidden_plugins lacks kanban" "$(mutate hnk '.dashboard.hidden_plugins -= ["kanban"]')"
        must_fail "hidden_plugins lacks achievements" "$(mutate hna '.dashboard.hidden_plugins -= ["hermes-achievements"]')"

        d="$(mutate gwproxy '.gateway.trust_env = true')"
        must_fail "gateway.trust_env on" "$d"
        must_fail "gateway.trust_env deleted" "$(mutate gwdel 'del(.gateway)')"
        d="$(mutate matrixtoken '.')"; echo "MATRIX_ACCESS_TOKEN=example" >> "$d/.env"
        must_fail "Matrix token in env" "$d"
        d="$(mutate envkey '.')"; echo "EXA_API_KEY=example" >> "$d/.env"
        must_fail "web vendor key in env" "$d"
        d="$(mutate envmodel '.')"; echo "ANTHROPIC_API_KEY=example" >> "$d/.env"
        must_fail "model vendor key in env" "$d"
        for v in PHOTON_TELEMETRY ANONYMIZED_TELEMETRY; do
          d="$(mutate "env-on-$v" '.')"; sd "^$v=false$" "$v=true" "$d/.env"
          grep -qx "$v=true" "$d/.env" || { echo "FAIL: fixture did not turn $v on" >&2; exit 1; }
          must_fail "$v on in env" "$d"
          d="$(mutate "env-del-$v" '.')"; grep -v "^$v=" "$d/.env" > "$d/.env.new"; mv -f "$d/.env.new" "$d/.env"
          ! grep -q "^$v=" "$d/.env" || { echo "FAIL: fixture did not drop $v" >&2; exit 1; }
          must_fail "$v missing from env" "$d"
        done

        touch $out
      '';
}
