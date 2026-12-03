"""The Hermes dashboard reads only series and fields that really exist.

Run by checks.<system>.test-hermes-grafana-dashboard with the package's own Python (HERMES_SITE is
its site-packages). The check passes this file's DIRECTORY into the store, so the schema module
beside it is importable once the directory is on sys.path (`python3 -I` leaves it off).

    python3 -I dashboard_queries_test.py <hermes.json>

Environment, set by the check from home/programs/hermes/observability.nix (no second copy here):
  DASHBOARD_SOURCES  JSON object, log source name -> Loki service_name (observability.nix `sources`)
  DECISION_ACTIONS   the decision-record action vocabulary (read by the schema module)

1. Metric names: every `hermes_*` series a Prometheus target reads is the collector's translation
   (dots to underscores) of a gauge Hermes exports (`_OBSERVABLE_METRIC_NAMES`), and every such
   gauge except the per-platform two (no chat platform is enabled) is read.
2. Loki fields: in a target over a JSONL source, every identifier used as a label filter
   (`| name op`), a grouping (`by (...)`), an `unwrap`, a `{{.name}}` template or a `{{name}}`
   legend is a field that source's writer emits. Fields come from observability_schema.SCHEMAS
   (tool calls, decisions, usage) and, for notifications, from the literal set below that mirrors
   notify.sh `record()`. `service_name`, `detected_level`, `__error__` and names a `regexp` stage
   extracts are allowed everywhere.
"""

import json
import os
import re
import site
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
site.addsitedir(os.environ["HERMES_SITE"])

import observability_schema  # noqa: E402
from agent.monitoring.gateway_health_export import _OBSERVABLE_METRIC_NAMES  # noqa: E402

# notify.sh record(): time, level, msg, event, key, bead, notify_level, reason, epoch.
NOTIFICATION_FIELDS = {"time", "level", "msg", "event", "key", "bead", "notify_level", "reason", "epoch"}
ALWAYS = {"service_name", "detected_level", "__error__"}
PLATFORM_ONLY = {"hermes_platform_up", "hermes_platform_degraded"}

dash = json.load(open(sys.argv[1], encoding="utf-8"))
sources = json.loads(os.environ["DASHBOARD_SOURCES"])

fields_by_service = {}
for kind, service in sources.items():
    if kind in observability_schema.SCHEMAS:
        fields_by_service[service] = set(observability_schema.SCHEMAS[kind])
    elif kind == "notifications":
        fields_by_service[service] = NOTIFICATION_FIELDS
    else:
        raise SystemExit("FAIL: no field list for the JSONL source %r (%s)" % (kind, service))

targets = [(p.get("title", ""), t) for p in dash["panels"] for t in p.get("targets", [])]
failures = []

# ---- 1. metric names
translated = {n.replace(".", "_") for n in _OBSERVABLE_METRIC_NAMES}
read = set()
for title, t in targets:
    if t["datasource"]["type"] == "prometheus":
        read |= set(re.findall(r"\bhermes_[a-z0-9_]+", t["expr"]))
unknown = read - translated
if unknown:
    failures.append("series Hermes does not export: %s" % sorted(unknown))
missing = (translated - PLATFORM_ONLY) - read
if missing:
    failures.append("gauges the dashboard does not read: %s" % sorted(missing))

# ---- 2. Loki field names
STRING = re.compile(r'`[^`]*`|"(?:[^"\\]|\\.)*"')
IDENT = r"[A-Za-z_][A-Za-z0-9_]*"
FILTER = re.compile(r"\|\s*(" + IDENT + r")\s*(?:=~|!~|!=|==|>=|<=|=|>|<)")
BY = re.compile(r"\b(?:by|without)\s*\(([^)]*)\)")
UNWRAP = re.compile(r"\bunwrap\s+(" + IDENT + r")")
TEMPLATE = re.compile(r"\{\{\s*\.(" + IDENT + r")\s*\}\}")
LEGEND = re.compile(r"\{\{\s*(" + IDENT + r")\s*\}\}")
EXTRACTED = re.compile(r"\(\?P<(" + IDENT + r")>")
SERVICE = re.compile(r'service_name="([^"]+)"')

checked = 0
for title, t in targets:
    if t["datasource"]["type"] != "loki":
        continue
    expr = t["expr"]
    services = set(SERVICE.findall(expr))
    allowed = set(ALWAYS) | set(EXTRACTED.findall(expr))
    for s in services:
        allowed |= fields_by_service.get(s, set())
    used = set(TEMPLATE.findall(expr)) | set(LEGEND.findall(t.get("legendFormat", "")))
    bare = STRING.sub('""', expr)
    used |= set(FILTER.findall(bare)) | set(UNWRAP.findall(bare))
    for group in BY.findall(bare):
        used |= {g.strip() for g in group.split(",") if g.strip()}
    bad = used - allowed
    if bad:
        failures.append("%s (%s): unknown field(s) %s for %s" % (title, t["refId"], sorted(bad), sorted(services)))
    checked += 1

if failures:
    print("FAIL: dashboard queries:\n  " + "\n  ".join(failures), file=sys.stderr)
    sys.exit(1)
print("dashboard queries: reads %d Hermes gauges; %d Loki targets use only real fields" % (len(read), checked))
