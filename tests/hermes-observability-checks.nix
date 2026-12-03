# Observability checks for home/programs/hermes and darwin/modules/hermes (design 7.10), imported
# by tests/hermes-checks.nix and consumed as checks.<system>.test-hermes-darwin-module,
# test-hermes-observability and test-hermes-alert-rules.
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
  alertsFile = ../home/programs/hermes/alerting/hermes-alerts.yaml;
  alertDir = ../home/programs/hermes/alerting;
  pgConnectorGrafana = ../packages/pg-connector/grafana;
  tools = [
    pkgs.bash
    pkgs.jq
    pkgs.yq-go
    pkgs.gnused
    pkgs.gnugrep
    pkgs.coreutils
  ];
  # the grafana alert folder list the stack allows (one title per line)
  allowedFolders = [
    "Host"
    "Daemon Health"
    "Claude Agents"
    "Work"
    "Build & Nix"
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
        alerts=${alertsFile}
        fail() { echo "FAIL: $*" >&2; exit 1; }

        echo "--- promtool (metric rules) and logcli (Loki rule)"
        bash ${pgConnectorGrafana}/check-alert-rules.sh "$alerts" ${alertDir}/rule-tests
        bash ${pgConnectorGrafana}/check-loki-rules.sh "$alerts" ${alertDir}/rule-tests/loki
        bash ${alertDir}/check-login-rule.sh "$alerts" ${alertDir}/rule-tests/loki

        echo "--- structure"
        json="$(yq -o=json -I=0 '.' "$alerts")"
        [ "$(jq -r '[.groups[].rules[].uid] | sort | join(",")' <<<"$json")" = hermes-claude-login-lapsed,hermes-cron-heartbeat-stale,hermes-cron-jobs-overdue,hermes-gateway-down ] ||
          fail "unexpected rule uids"
        jq -e '[.groups[].rules[].uid | length] | all(. <= 40)' <<<"$json" >/dev/null || fail "a uid is longer than 40"
        jq -e --argjson ok '${builtins.toJSON allowedFolders}' '[.groups[].folder] | all(. as $f | $ok | index($f))' <<<"$json" >/dev/null ||
          fail "a folder is not one of the allowed ones"
        jq -e '[.groups[].rules[] | select(.labels.severity | IN("critical","error","warning","info") | not)] | length == 0' <<<"$json" >/dev/null ||
          fail "a severity is outside critical/error/warning/info"

        echo "--- the metric names are Hermes's real gauges after the collector's OTLP translation"
        ${python} -I ${./hermes/alert_metrics_test.py} <<<"$json"

        touch $out
      '';
}
