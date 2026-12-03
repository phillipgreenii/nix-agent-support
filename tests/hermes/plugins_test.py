"""Bundled plugins, the kanban dispatcher and the dashboard tabs, through Hermes's own loader.

Run by checks.<system>.test-hermes-plugins with the package's own Python (no network, a
throwaway HERMES_HOME). HERMES_MANAGED_DIR is the rendered directory; the user config.yaml sets
plugins.disabled = [], kanban.dispatch_in_gateway = true, dashboard.hidden_plugins = [] and an
mcp_servers entry, so a value that survives from the user file is a managed-scope failure.

The same run pins the bundled plugin set: every bundled plugin directory the loader discovers
(and the model-provider directories, which plugins.disabled does not reach) must be in the
reviewed lists, so a Hermes upgrade that adds one fails here until someone reviews it.

argv: <expectations.json> <expected_plugins.json>
  expectations.json:      disabled, hiddenDashboard, dashboardOff, protected, backendsOff (policy.nix)
  expected_plugins.json:  loaded, inert, categoryOwned, modelProviders (checked in)
"""

import asyncio
import json
import os
import site
import sys

site.addsitedir(os.environ["HERMES_SITE"])

expect = json.load(open(sys.argv[1]))
expected_set = json.load(open(sys.argv[2]))

from hermes_cli.config import load_config  # noqa: E402
from hermes_cli.kanban_db_dispatch import review_dispatch_enabled  # noqa: E402
from hermes_cli.plugins_cmd import _plugin_status  # noqa: E402
from hermes_cli.plugins import get_bundled_plugins_dir  # noqa: E402
from hermes_cli.plugins_discovery import (  # noqa: E402
    collect_directory_manifests,
    gate_manifest,
    manifest_key,
    resolve_manifest_winners,
)
from hermes_cli.web_routers.dashboard_ui import get_dashboard_plugins  # noqa: E402
from hermes_cli.web_server import _get_dashboard_plugins  # noqa: E402
from hermes_cli.web_server_dashboard import (  # noqa: E402
    _plugin_api_mount_skip_reason,
    _plugin_enable_sets_here,
)

# The user file the test planted must really be loaded (otherwise "managed wins" is vacuous).
user_cfg = json.load(open(os.path.join(os.environ["HERMES_HOME"], "config.yaml")))
assert user_cfg["kanban"]["dispatch_in_gateway"] is True, "fixture user config missing"
assert user_cfg["plugins"]["disabled"] == [], "fixture user config missing"

cfg = load_config()
failures = []

# ---- the kanban dispatcher is off in the gateway --------------------------------------------
for key in ("dispatch_in_gateway", "notify_in_gateway", "review_dispatch"):
    if cfg["kanban"].get(key) is not False:
        failures.append("kanban.%s: %r, want False" % (key, cfg["kanban"].get(key)))
if review_dispatch_enabled():
    failures.append("review_dispatch_enabled() is on")

# ---- the lists the managed scope sets win over the user's -------------------------------------
disabled = cfg["plugins"].get("disabled")
if disabled != expect["disabled"]:
    failures.append("plugins.disabled: %r, want %r" % (disabled, expect["disabled"]))
hidden = cfg["dashboard"].get("hidden_plugins")
if hidden != expect["hiddenDashboard"]:
    failures.append("dashboard.hidden_plugins: %r, want %r" % (hidden, expect["hiddenDashboard"]))

# ---- the dashboard plugins: the API mount, the route and the status ---------------------------
dash = {p["name"]: p for p in _get_dashboard_plugins()}
enabled_set, disabled_set = _plugin_enable_sets_here()
for name in expect["dashboardOff"]:
    if name not in dash:
        failures.append("dashboard plugin %s is not discovered (the check would be vacuous)" % name)
        continue
    reason = _plugin_api_mount_skip_reason(dash[name], enabled_set, disabled_set)
    if reason != "explicitly disabled":
        failures.append("%s API mount: %r, want 'explicitly disabled'" % (name, reason))
    if _plugin_status(name, enabled_set, disabled_set) != "disabled":
        failures.append("%s plugin status is not 'disabled'" % name)

served = [p["name"] for p in asyncio.run(get_dashboard_plugins(None))]
for name in expect["hiddenDashboard"]:
    if name in served:
        failures.append("/api/dashboard/plugins still lists %s (served: %s)" % (name, served))

# ---- every disabled key reports "disabled via config" -----------------------------------------
winners = resolve_manifest_winners(collect_directory_manifests())
by_key = {manifest_key(m): m for m in winners.values()}
enabled_cfg = set(cfg["plugins"].get("enabled") or [])
disabled_cfg = set(disabled or [])
for key in expect["disabled"]:
    if key in expect["dashboardOff"]:
        continue  # a dashboard manifest name, judged above
    manifest = by_key.get(key)
    if manifest is None:
        failures.append("plugins.disabled names %s, which no bundled manifest has" % key)
        continue
    verdict = gate_manifest(manifest, disabled_cfg, enabled_cfg).error
    if verdict != "disabled via config":
        failures.append("%s: verdict %r, want 'disabled via config'" % (key, verdict))

# ---- no protected name is disabled; none is in both lists -------------------------------------
def is_protected(name):
    return any(name == p or name.startswith(p + "/") for p in expect["protected"])


for name in disabled_cfg:
    if is_protected(name):
        failures.append("protected name %s is in plugins.disabled" % name)
for key, manifest in by_key.items():
    if is_protected(key):
        verdict = gate_manifest(manifest, disabled_cfg, enabled_cfg).error
        if verdict in ("disabled via config", "listed in both plugins.enabled and plugins.disabled — disabled wins"):
            failures.append("protected plugin %s is disabled by the loader (%s)" % (key, verdict))
both = enabled_cfg & disabled_cfg
if both:
    failures.append("in both plugins.enabled and plugins.disabled: %s" % sorted(both))

# ---- the bundled plugin set is exactly the reviewed one ---------------------------------------
bundled_dir = get_bundled_plugins_dir()
discovered = {manifest_key(m) for m in collect_directory_manifests() if m.source == "bundled"}
for category in ("memory", "context_engine", "cron_providers", "config_backends", "computer_use"):
    for child in sorted((bundled_dir / category).iterdir()):
        if child.is_dir() and not child.name.startswith(("_", ".")):
            discovered.add("%s/%s" % (category, child.name))
expected_all = (
    set(expected_set["loaded"])
    | set(expected_set["inert"])
    | set(expected_set["categoryOwned"])
    | set(expect["backendsOff"])
)
if discovered != expected_all:
    failures.append(
        "bundled plugins differ from the reviewed set: unreviewed %s, gone %s"
        % (sorted(discovered - expected_all), sorted(expected_all - discovered))
    )
if set(expected_set["loaded"]) & set(expect["backendsOff"]):
    failures.append("expected loaded and disabled lists overlap")

loaded = set()
for key, manifest in by_key.items():
    if manifest.source == "bundled" and gate_manifest(manifest, disabled_cfg, enabled_cfg).action != "placeholder":
        loaded.add(key)
if loaded != set(expected_set["loaded"]):
    failures.append(
        "loaded bundled plugins differ: unreviewed %s, gone %s"
        % (sorted(loaded - set(expected_set["loaded"])), sorted(set(expected_set["loaded"]) - loaded))
    )

providers = {
    child.name
    for child in (bundled_dir / "model-providers").iterdir()
    if child.is_dir() and (child / "plugin.yaml").exists()
}
if providers != set(expected_set["modelProviders"]):
    failures.append(
        "bundled model providers differ: unreviewed %s, gone %s"
        % (sorted(providers - set(expected_set["modelProviders"])), sorted(set(expected_set["modelProviders"]) - providers))
    )
if len(providers) != 39:
    failures.append("expected 39 bundled model-provider directories, found %d" % len(providers))

if failures:
    print("plugin policy not honoured:\n  " + "\n  ".join(failures), file=sys.stderr)
    sys.exit(1)
print("plugin policy honoured: %d disabled names, kanban dispatch off" % len(disabled_cfg))
