"""The alert rules read Hermes's real gauge names, as the collector's OTLP translation spells them.

Run by checks.<system>.test-hermes-alert-rules with the package's own Python (HERMES_SITE is its
site-packages); the rule file as JSON arrives on stdin.

Hermes exports dotted names (`hermes.gateway.up`); the local collector translates with
UnderscoreEscapingWithoutSuffixes, so dots become underscores and nothing is appended. Every
`hermes_*` series a Prometheus rule reads MUST be the translation of a gauge Hermes really exports
(its own _OBSERVABLE_METRIC_NAMES), and each of the three gauges the design alerts on MUST be read.
"""

import json
import os
import re
import site
import sys

site.addsitedir(os.environ["HERMES_SITE"])

from agent.monitoring.gateway_health_export import _OBSERVABLE_METRIC_NAMES  # noqa: E402

translated = {n.replace(".", "_") for n in _OBSERVABLE_METRIC_NAMES}
doc = json.load(sys.stdin)
read = set()
for group in doc["groups"]:
    for rule in group["rules"]:
        a = rule["data"][0]
        if a["datasourceUid"] != "prometheus":
            continue
        read |= set(re.findall(r"\bhermes_[a-z0-9_]+\b(?!=)", a["model"]["expr"]))

unknown = read - translated
assert not unknown, "rules read series Hermes does not export: %s" % sorted(unknown)
# A label name in a matcher (hermes_platform="matrix") is not a series: the lookahead skips it.
# ALERT_WANT overrides the required set for a rule file that reads other gauges (the Matrix file).
want = set(
    os.environ.get(
        "ALERT_WANT",
        "hermes_gateway_up hermes_cron_scheduler_heartbeat_age_seconds hermes_cron_jobs_overdue",
    ).split()
)
assert want <= read, "rules do not read: %s" % sorted(want - read)
print("rules read:", ", ".join(sorted(read)))
