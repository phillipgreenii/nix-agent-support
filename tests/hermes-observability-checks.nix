# Observability checks for home/programs/hermes and darwin/modules/hermes (design 7.10), imported
# by tests/hermes-checks.nix and consumed as checks.<system>.test-hermes-darwin-module,
# test-hermes-observability, test-hermes-alert-rules and test-hermes-grafana-dashboard.
#
# All values are EXAMPLE values.
{
  lib,
  pkgs,
  hermesPackage,
  hermes, # the evaluated phillipgreenii.programs.hermes of a default enabled user
  evalHermes,
  site,
  python,
}:
let
  obsData = import ../home/programs/hermes/observability.nix { inherit lib; };
  darwin = import ./hermes-darwin-module.nix { inherit lib pkgs evalHermes; };
  obsCmds = hermes.observability.commands;
  # the globs the system-scope module REGISTERS (derived from the same option values the writers use)
  registered = darwin.enabled.phillipgreenii.observability.logSources;
  alertsFile = ../home/programs/hermes/alerting/rules.yaml;
  matrixAlertsFile = ../home/programs/hermes/alerting/matrix-rules.yaml;
  lokiAlertsFile = ../home/programs/hermes/alerting/loki-rules.yaml;
  matrixLokiAlertsFile = ../home/programs/hermes/alerting/matrix-loki-rules.yaml;
  deleteFile = ../home/programs/hermes/grafana/alerts-delete.yaml;
  alertDir = ../home/programs/hermes/alerting;
  tools = [
    pkgs.bash
    pkgs.jq
    pkgs.yq-go
    pkgs.gnused
    pkgs.gnugrep
    pkgs.coreutils
  ];
  dashboardFile = ../home/programs/hermes/grafana/hermes.json;
  dashboardFixtures = ./hermes/grafana-fixtures;
  # every Loki service name the module registers: the JSONL sources plus the two raw logs
  serviceNames = lib.mapAttrsToList (_: s: s.serviceName) obsData.sources ++ [
    obsData.errorsServiceName
    obsData.agentLogServiceName
  ];
in
{
  inherit (darwin) failures;

  # The darwin companion's two gate states and its registrations (eval only).
  darwinModule = pkgs.runCommand "test-hermes-darwin-module" { } (
    if darwin.failures == [ ] then
      "touch $out"
    else
      ''
        echo "hermes darwin module cases failed: ${lib.concatStringsSep "; " darwin.failures}" >&2
        exit 1
      ''
  );

  # The three writers, against the real Hermes where Hermes is involved:
  #  - the post_tool_call hook is driven through `hermes hooks test` (the production payload
  #    serializer and spawn path), reading the hook from the rendered managed scope;
  #  - the decision-record writer and the usage export run as installed;
  #  - each one's baked output path (printed by the installed command, with no override) matches the
  #    glob the system-scope module registers, both derived from the same option values.
  observability =
    pkgs.runCommand "test-hermes-observability"
      {
        nativeBuildInputs = [
          pkgs.jq
          pkgs.coreutils
        ];
        DECISION_ACTIONS = lib.concatStringsSep " " obsData.decisionActions;
      }
      ''
        export HOME="$TMPDIR/home"
        export HERMES_HOME="$TMPDIR/hermes-home"
        export HERMES_MANAGED_DIR=${hermes.managedDir}
        export HERMES_SITE=${site}
        export PYTHONDONTWRITEBYTECODE=1
        mkdir -p "$HOME" "$HERMES_HOME"
        schema() { ${python} -I ${./hermes/observability_schema.py} "$@"; }
        hermes=${hermesPackage}/bin/hermes
        fail() { echo "FAIL: $*" >&2; exit 1; }

        echo "--- the validator itself rejects bad records"
        schema selftest

        echo "--- baked paths match the registered globs (same option values, no override)"
        match() { # <what> <printed path> <registered glob>
          [ "$(dirname "$2")" = "$(dirname "$3")" ] || { echo "$1: $2 is not in the directory of $3" >&2; return 1; }
          case "$(basename "$2")" in
            $(basename "$3")) ;;
            *) echo "$1: $(basename "$2") does not match $(basename "$3")" >&2; return 1 ;;
          esac
          echo "$1: $2 matches $3"
        }
        match tool-calls "$(${obsCmds.toolCallHook}/bin/hermes-tool-call-log --print-log-file)" ${lib.escapeShellArg registered.hermes-tool-calls.path} || fail "tool-calls path"
        match decisions "$(${obsCmds.decisionRecord}/bin/hermes-decision-record --print-log-file)" ${lib.escapeShellArg registered.hermes-decisions.path} || fail "decisions path"
        match usage "$(${obsCmds.usageExport}/bin/hermes-usage-export --print-log-file)" ${lib.escapeShellArg registered.hermes-usage.path} || fail "usage path"
        # another source's glob must NOT match (the comparison is not vacuous)
        if match negative "$(${obsCmds.toolCallHook}/bin/hermes-tool-call-log --print-log-file)" ${lib.escapeShellArg registered.hermes-decisions.path} 2>/dev/null; then
          fail "the path comparison accepted another source's glob"
        fi

        echo "--- the managed scope's hook is that very command"
        [ "$(jq -r '.hooks.post_tool_call | length' ${hermes.managedDir}/config.yaml)" = 1 ] || fail "want exactly one post_tool_call hook"
        [ "$(jq -r '.hooks.post_tool_call[0].command' ${hermes.managedDir}/config.yaml)" = ${obsCmds.toolCallHook}/bin/hermes-tool-call-log ] ||
          fail "the managed hook is not the tool-call writer"

        export ${obsData.logDirEnv}="$TMPDIR/obs"
        calls="$TMPDIR/obs/${obsData.relFile "tool-calls"}"

        echo "--- the tool-call hook through hermes hooks test (the production serializer)"
        $hermes hooks test post_tool_call | tee "$TMPDIR/hook1.out"
        grep -q 'exit=0' "$TMPDIR/hook1.out" || fail "the hook did not exit 0"
        printf '%s' '{"args":{"path":"notes/example.md"},"session_id":"sess-2","tool_call_id":"call-2","duration_ms":7}' > "$TMPDIR/payload.json"
        $hermes hooks test post_tool_call --for-tool read_file --payload-file "$TMPDIR/payload.json" | tee "$TMPDIR/hook2.out"
        grep -q 'exit=0' "$TMPDIR/hook2.out" || fail "the second hook run did not exit 0"
        schema tool-calls "$calls" --count 2
        [ "$(sed -n 1p "$calls" | jq -c '[.tool, .command, .session, .tool_call_id, .duration_ms]')" = '["terminal","echo hello","test-session","test-call",42]' ] ||
          fail "first line: $(sed -n 1p "$calls")"
        [ "$(sed -n 2p "$calls" | jq -c '[.tool, .command, .session, .tool_call_id, .duration_ms]')" = '["read_file",null,"sess-2","call-2",7]' ] ||
          fail "second line: $(sed -n 2p "$calls")"

        echo "--- the decision-record writer"
        dr=${obsCmds.decisionRecord}/bin/hermes-decision-record
        decisions="$TMPDIR/obs/${obsData.relFile "decisions"}"
        $dr --finding example-finding-1 --bead none --action none --reason "nothing new since the last wake"
        $dr --finding example-finding-2 --bead example-bead-1 --action comment --reason "owner exists, added the new evidence"
        ${lib.concatMapStringsSep "\n" (a: ''
          $dr --finding "example-finding-${a}" --bead none --action ${a} --reason "covers ${a}"
        '') (lib.filter (a: a != "none" && a != "comment") obsData.decisionActions)}
        schema decisions "$decisions"
        before="$(wc -l < "$decisions")"
        reject() { # <label> <args...>
          label="$1"; shift
          if $dr "$@" 2>"$TMPDIR/err"; then fail "accepted: $label"; fi
          grep -q 'hermes-decision-record' "$TMPDIR/err" || fail "$label was rejected without a message"
        }
        reject "no finding" --bead none --action none --reason r
        reject "no bead" --finding f --action none --reason r
        reject "no action" --finding f --bead none --reason r
        reject "no reason" --finding f --bead none --action none
        reject "empty reason" --finding f --bead none --action none --reason ""
        reject "unknown action" --finding f --bead none --action deleted --reason r
        reject "dangling option" --finding f --bead none --action none --reason
        [ "$(wc -l < "$decisions")" = "$before" ] || fail "a rejected record was written"

        echo "--- the usage export against a fixture state.db written by Hermes's own SessionDB"
        ${python} -I ${./hermes/usage_fixture.py} "$TMPDIR/state.db"
        ${obsCmds.usageExport}/bin/hermes-usage-export --db "$TMPDIR/state.db"
        usage="$TMPDIR/obs/${obsData.relFile "usage"}"
        schema usage "$usage" --count 1
        # window of one day: the two recent sessions only. input 110, output 55, cache read 790,
        # cache write 200, reasoning 7, api calls 4; hit rate 790 / (110 + 790 + 200) = 0.7181...
        jq -e '.sessions == 2 and .input_tokens == 110 and .output_tokens == 55 and .cache_read_tokens == 790
          and .cache_write_tokens == 200 and .reasoning_tokens == 7 and .api_call_count == 4
          and (.cache_hit_rate > 0.7181 and .cache_hit_rate < 0.7182)' "$usage" >/dev/null ||
          fail "usage figures: $(cat "$usage")"
        ${obsCmds.usageExport}/bin/hermes-usage-export --db "$TMPDIR/state.db" --window-seconds 864000
        jq -se '.[1].sessions == 3 and .[1].input_tokens == 5110' "$usage" >/dev/null || fail "wide window: $(cat "$usage")"
        if ${obsCmds.usageExport}/bin/hermes-usage-export --db "$TMPDIR/missing.db" 2>"$TMPDIR/err"; then fail "a missing state.db was accepted"; fi
        grep -q 'no state database' "$TMPDIR/err" || fail "missing db without a message"

        touch $out
      '';

  # Promtool over the metric rules, logcli over the Loki rule, the lapsed-login fixture check, and
  # structure checks that tie the rule file to Hermes's real metric names.
  alertRules =
    pkgs.runCommand "test-hermes-alert-rules"
      {
        nativeBuildInputs = tools ++ [
          pkgs.prometheus.cli
          pkgs.grafana-loki
        ];
      }
      ''
        export HOME="$TMPDIR"
        export HERMES_SITE=${site}
        prom=${alertsFile}
        matrix_prom=${matrixAlertsFile}
        loki=${lokiAlertsFile}
        matrix_loki=${matrixLokiAlertsFile}
        delete=${deleteFile}
        fail() { echo "FAIL: $*" >&2; exit 1; }

        echo "--- the rules' own behaviour checks (promtool and the log-rule harness run in the contract checks)"
        bash ${alertDir}/check-login-rule.sh "$loki" ${alertDir}/tests/loki
        bash ${alertDir}/check-init-incomplete-rule.sh "$matrix_loki" ${alertDir}/tests/last-result

        echo "--- structure"
        json="$(yq -o=json -I=0 '.' "$prom")"
        [ "$(jq -r '[.groups[].rules[].alert] | sort | join(",")' <<<"$json")" = hermes-cron-heartbeat-stale,hermes-cron-jobs-overdue,hermes-gateway-down ] ||
          fail "unexpected rule uids"
        ljson="$(yq -o=json -I=0 '.' "$loki")"
        [ "$(jq -r '[.groups[].rules[].alert] | join(",")' <<<"$ljson")" = hermes-claude-login-lapsed ] || fail "unexpected Loki rule uids"
        mjson="$(yq -o=json -I=0 '.' "$matrix_prom")"
        [ "$(jq -r '[.groups[].rules[].alert] | join(",")' <<<"$mjson")" = hermes-matrix-platform-down ] || fail "unexpected Matrix metric rule uids"
        mljson="$(yq -o=json -I=0 '.' "$matrix_loki")"
        [ "$(jq -r '[.groups[].rules[].alert] | sort | join(",")' <<<"$mljson")" = hermes-matrix-init-incomplete,hermes-matrix-sync-stopped ] ||
          fail "unexpected Matrix Loki rule uids"
        all="$(jq -s '[.[].groups[].rules[]]' <<<"$json $ljson $mjson $mljson")"
        jq -e 'all(.[]; .alert == .labels.rule_uid and (.alert | length) <= 40)' <<<"$all" >/dev/null || fail "alert name differs from rule_uid, or a uid is longer than 40"
        jq -e 'all(.[]; .labels.severity | IN("critical","error","warning","info"))' <<<"$all" >/dev/null ||
          fail "a severity is outside critical/error/warning/info"
        jq -e '[.groups[].rules[] | select(.alert == "hermes-matrix-sync-stopped") | .expr | contains("service_name=\"hermes-errors\"")] | all' <<<"$mljson" >/dev/null ||
          fail "the deaf-bot rule does not read the errors source"
        jq -e '[.groups[].rules[] | .expr | (contains("[5m]) >= 8") and contains("hermes_gateway_up"))] | all' <<<"$mjson" >/dev/null ||
          fail "the channel-down rule lacks the host-awake guard or the gateway-up condition"
        echo "--- the Grafana delete file removes exactly the native uids and holds no rule"
        djson="$(yq -o=json -I=0 '.' "$delete")"
        jq -e 'has("groups") | not' <<<"$djson" >/dev/null || fail "the Grafana file is not delete-only"
        [ "$(jq -r '[.deleteRules[].uid] | sort | join(",")' <<<"$djson")" = "$(jq -r '[.[].alert] | sort | join(",")' <<<"$all")" ] ||
          fail "delete uids differ from the native rules"

        echo "--- the metric names are Hermes's real gauges after the collector's OTLP translation"
        ${python} -I ${./hermes/alert_metrics_test.py} <<<"$json"
        ALERT_WANT="hermes_platform_up hermes_gateway_up" ${python} -I ${./hermes/alert_metrics_test.py} <<<"$mjson"

        touch $out
      '';

  # The Grafana dashboard (home/programs/hermes/grafana/hermes.json), with no Grafana, Loki or
  # Prometheus running: structure, which Loki streams it reads, the Hermes gauge and JSONL field
  # names (dashboard_queries_test.py), that every PromQL and LogQL query parses (promtool, logcli),
  # the raw-log pipelines against fixture lines (logcli --stdin), and the alert list's filter
  # against the rule titles. The JSONL panels cannot run through logcli --stdin (stdin lines carry
  # no structured metadata), so their field names are pinned by the schema step instead.
  grafanaDashboard =
    pkgs.runCommand "test-hermes-grafana-dashboard"
      {
        nativeBuildInputs = tools ++ [
          pkgs.prometheus.cli
          pkgs.grafana-loki
        ];
        DECISION_ACTIONS = lib.concatStringsSep " " obsData.decisionActions;
        DASHBOARD_SOURCES = builtins.toJSON (lib.mapAttrs (_: s: s.serviceName) obsData.sources);
        SERVICE_NAMES = lib.concatStringsSep " " serviceNames;
      }
      ''
        export HOME="$TMPDIR"
        export HERMES_SITE=${site}
        export PYTHONDONTWRITEBYTECODE=1
        d=${dashboardFile}
        fx=${dashboardFixtures}
        alerts=${alertsFile}
        loki_alerts=${lokiAlertsFile}
        matrix_alerts=${matrixAlertsFile}
        matrix_loki_alerts=${matrixLokiAlertsFile}
        fail() { echo "FAIL: $*" >&2; exit 1; }
        subst() { sed 's/\$__range/1h/g; s/\$__interval/1m/g; s/\$__rate_interval/1m/g'; }

        echo "--- structure"
        jq -e '.uid == "hermes"' "$d" >/dev/null || fail "uid is not hermes"
        jq -e '[.panels[] | select(.type == "row")] | length == 8' "$d" >/dev/null || fail "want 8 rows"
        jq -e '[.panels[] | select(.type != "row")] | length == 39' "$d" >/dev/null || fail "want 39 panels"
        jq -e '[.panels[] | select(.type == "row") | .collapsed] | all(. == false)' "$d" >/dev/null || fail "a row is collapsed"
        jq -e '[.panels[].id] | length == (unique | length)' "$d" >/dev/null || fail "panel ids are not unique"
        jq -e '(.templating.list // []) | length == 0' "$d" >/dev/null || fail "one Hermes per machine: no template variables"
        jq -e '[.panels[] | select(.type == "alertlist")] | length == 1' "$d" >/dev/null || fail "want exactly one alertlist"
        jq -e '[.panels[].targets[]?] | length > 0 and all(.datasource.type as $t | ($t == "prometheus" or $t == "loki") and .datasource.uid == $t)' "$d" >/dev/null ||
          fail "a target's datasource is not prometheus or loki"
        jq -e '[.panels[] | select(.type != "row" and .type != "alertlist") | (.targets // []) | length > 0] | all' "$d" >/dev/null ||
          fail "a panel has no query"
        if grep -Eq 'https?://|/Users/|/home/' "$d"; then fail "the dashboard names an absolute URL or a home path"; fi
        # every window follows the time picker ($__range, or $__interval with a panel interval)
        if jq -r '.panels[].targets[]?.expr' "$d" | grep -E '\[[0-9]+(ms|s|m|h|d|w)\]'; then
          fail "a query has a literal window; use [\$__range] or [\$__interval]"
        fi

        echo "--- the Loki streams it reads are exactly the registered ones"
        read_names="$(jq -r '.panels[].targets[]? | select(.datasource.type == "loki") | .expr' "$d" | grep -oP 'service_name="\K[^"]+' | sort -u)"
        want_names="$(printf '%s\n' $SERVICE_NAMES | sort -u)"
        [ "$read_names" = "$want_names" ] || fail "Loki streams read: $(echo $read_names), registered: $(echo $want_names)"
        jq -e '[.panels[].targets[]? | select(.datasource.type == "loki") | .expr | test("service_name=\"")] | all' "$d" >/dev/null ||
          fail "a Loki target has no service_name selector"

        echo "--- Hermes gauge names and JSONL field names"
        ${python} -I ${./hermes}/dashboard_queries_test.py "$d"

        echo "--- every PromQL query parses (promtool)"
        jq '{groups: [{name: "hermes-dashboard", rules: [[.panels[].targets[]? | select(.datasource.type == "prometheus")] | to_entries[]
              | {record: "hermes_dashboard:q\(.key)", expr: (.value.expr | gsub("\\$__range"; "1h") | gsub("\\$__(rate_)?interval"; "1m"))}]}]}' \
          "$d" > "$TMPDIR/rules.yaml"
        [ "$(jq '.groups[0].rules | length' "$TMPDIR/rules.yaml")" -gt 0 ] || fail "no Prometheus targets"
        promtool check rules "$TMPDIR/rules.yaml" || fail "a PromQL query does not parse"

        echo "--- every LogQL query parses (logcli)"
        n="$(jq '[.panels[].targets[]? | select(.datasource.type == "loki")] | length' "$d")"
        for i in $(seq 0 $((n - 1))); do
          e="$(jq -r --argjson i "$i" '[.panels[].targets[]? | select(.datasource.type == "loki")][$i].expr' "$d" | subst)"
          if parsed="$(logcli query --stdin --quiet "$e" </dev/null 2>&1)"; then rc=0; else rc=$?; fi
          case "$parsed" in
            *"metrics Query: not supported"*) ;;
            "") [ "$rc" = 0 ] || fail "Loki query $i exited $rc: $e" ;;
            *) fail "Loki query $i does not parse: $e: $parsed" ;;
          esac
        done
        echo "$n Loki queries parse"

        echo "--- the raw-log pipelines against the fixtures"
        expr_of() { jq -r --arg t "$1" --arg r "$2" '.panels[] | select(.title == $t) | .targets[] | select(.refId == $r) | .expr' "$d"; }
        # the Nth log pipeline inside count_over_time(... [$__range]) of an expression on stdin
        pipe() { grep -oP 'count_over_time\(\K.*?(?= \[\$__range\])' | sed -n "$1p"; }
        run() { logcli query --stdin --quiet --output=raw "$1" <"$2"; }
        # the distinct non-empty values of label $2 the pipeline $1 extracts from file $3
        extracted() { run "$1 | line_format \"{{.$2}}\"" "$3" | grep . | sort -u | paste -sd, -; }

        p="$(expr_of 'Errors and warnings by logger in range' A | pipe 1)"
        [ -n "$p" ] || fail "no pipeline in the logger panel"
        got="$(extracted "$p" logger "$fx/errors.log")"
        [ "$got" = cron.scheduler,gateway.platforms,gateway.run,tools.approval ] || fail "loggers: got $got"

        p="$(expr_of 'Approval blocks in range' A | pipe 1)"
        [ "$(run "$p" "$fx/errors.log" | grep -c .)" = 1 ] || fail "approval blocks: want 1 line"

        woken="$(expr_of 'Cron runs in range' A | pipe 1)"
        quiet="$(expr_of 'Cron runs in range' B | pipe 1)"
        [ "$(extracted "$woken" cron_job "$fx/agent.log")" = check-example-woken ] || fail "woken runs: $(extracted "$woken" cron_job "$fx/agent.log")"
        [ "$(extracted "$quiet" cron_job "$fx/agent.log")" = check-example-quiet,usage-export ] || fail "quiet runs: $(extracted "$quiet" cron_job "$fx/agent.log")"
        rate="$(expr_of 'Wake rate of the checks in range' A)"
        [ "$(pipe 1 <<<"$rate")" = "$woken" ] && [ "$(pipe 2 <<<"$rate")" = "$woken" ] || fail "the wake rate does not count the same woken runs as the stat"
        checks="$(pipe 3 <<<"$rate")"
        case "$checks" in "$quiet "*) ;; *) fail "the wake rate's quiet pipeline does not extend the stat's: $checks" ;; esac
        [ "$(extracted "$checks" cron_job "$fx/agent.log")" = check-example-quiet ] || fail "quiet checks: $(extracted "$checks" cron_job "$fx/agent.log")"

        recent="$(expr_of 'Recent cron runs' A)"
        run "$recent" "$fx/agent.log" > "$TMPDIR/recent"
        [ "$(grep -c . "$TMPDIR/recent")" = 4 ] || fail "recent cron runs: want 4 lines, got $(cat "$TMPDIR/recent")"
        if grep -q 'scheduler tick' "$TMPDIR/recent"; then fail "recent cron runs selected the unrelated scheduler line"; fi

        echo "--- the alert list's filter matches every rule title"
        name="$(jq -r '.panels[] | select(.type == "alertlist") | .options.alertName | ascii_downcase' "$d")"
        [ -n "$name" ] || fail "the alert list has no name filter"
        for f in "$alerts" "$loki_alerts" "$matrix_alerts" "$matrix_loki_alerts"; do yq -o=json -I=0 '.' "$f"; done | jq -s -e --arg n "$name" '[.[].groups[].rules[].annotations.title | ascii_downcase | contains($n)] | all' >/dev/null ||
          fail "a rule title does not contain the alert list's filter $name"
        jq -e --arg n "$name" '[.links[] | select(.url | contains("search=" + $n))] | length == 1' "$d" >/dev/null ||
          fail "want one link to the alert rules filtered by $name"

        touch $out
      '';
}
