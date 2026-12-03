"""Managed-scope values, read through Hermes's own config loader.

Run by checks.<system>.test-hermes-managed-scope with the package's own Python and
HERMES_SITE pointing at its site-packages. HERMES_MANAGED_DIR is the rendered directory;
HERMES_HOME is a throwaway home whose user config.yaml sets values that conflict with every
managed key, so a value that survives from the user file is a managed-scope failure.

argv: <searxng-url> <install-id> <otlp-endpoint> <tool-call-hook-command>
"""

import json
import os
import site
import sys

site.addsitedir(os.environ["HERMES_SITE"])

searxng_url, install_id, otlp_endpoint, hook_command = sys.argv[1:5]

from hermes_cli.config import load_config  # noqa: E402
from hermes_cli.managed_scope import load_managed_env, get_managed_dir  # noqa: E402

# The user file the test planted must really be loaded (otherwise "managed wins" is vacuous).
home = os.environ["HERMES_HOME"]
user_cfg = json.load(open(os.path.join(home, "config.yaml")))
assert user_cfg["model"]["default"] == "user-model", "fixture user config missing"

assert str(get_managed_dir()) == os.environ["HERMES_MANAGED_DIR"], get_managed_dir()
cfg = load_config()

DIRECTSDK = "claude-subscription-directsdk-experimental"
expected = {
    "model.provider": DIRECTSDK,
    "model.default": "sonnet",
    "plugins.entries.%s.extra_usage" % DIRECTSDK: "stop",
    "plugins.entries.%s.claude_code_telemetry" % DIRECTSDK: False,
    "plugins.auto_update_check_hours": 0,
    "plugins.enabled": ["memory-wiki"],
    "dashboard.hidden_plugins": ["kanban", "hermes-achievements"],
    "kanban.dispatch_in_gateway": False,
    "kanban.notify_in_gateway": False,
    "kanban.review_dispatch": False,
    "delegation.max_concurrent_children": 2,
    "delegation.provider": DIRECTSDK,
    "fallback_providers": [],
    "approvals.mode": "manual",
    "approvals.cron_mode": "deny",
    "approvals.unattended_mode": "deny",
    "approvals.single_query_mode": "deny",
    "web.search_backend": "searxng",
    "web.backend": "",
    "web.extract_backend": "",
    "web.keyless_fallback": False,
    "telemetry.shared_metrics.enabled": False,
    "telemetry.shared_metrics.send": False,
    "security.allow_lazy_installs": False,
    "updates.check": False,
    "monitoring.install_id": install_id,
    "monitoring.export.otlp.enabled": True,
    "monitoring.export.otlp.endpoint": otlp_endpoint,
    "monitoring.gateway_health_export.enabled": True,
    "hooks_auto_accept": True,
}


def dig(d, dotted):
    node = d
    # plugin ids contain dashes but no dots, so a plain split is safe
    for part in dotted.split("."):
        node = node[part]
    return node


failures = []
for key, want in expected.items():
    try:
        got = dig(cfg, key)
    except (KeyError, TypeError):
        got = "<missing>"
    if got != want:
        failures.append("%s: want %r got %r" % (key, want, got))

# every surface carries the no_mcp sentinel, over the user's own lists
from hermes_cli.platforms import get_all_platforms  # noqa: E402

for surface in list(get_all_platforms()) + ["acp"]:
    got = cfg["platform_toolsets"].get(surface)
    if not isinstance(got, list) or "no_mcp" not in got:
        failures.append("platform_toolsets.%s: lacks no_mcp (%r)" % (surface, got))
# mcp_servers itself is user-controlled: the config merge recurses into mappings
if "example-server" not in (cfg.get("mcp_servers") or {}):
    failures.append("mcp_servers: the fixture's user entry vanished (the merge is expected to keep it)")

# With the main provider pinned, "auto" auxiliary routes refuse to guess another logged-in provider
from agent.auxiliary_client import _discovery_chain_allowed  # noqa: E402

if _discovery_chain_allowed(cfg["model"]["provider"], "compression"):
    failures.append("auxiliary discovery chain is allowed with the main provider pinned")

# the disable list is the full set test-hermes-plugins judges; here it must at least hold the two
# dashboard plugins whatever the user config says
for name in ("kanban", "hermes-achievements"):
    if name not in (cfg["plugins"].get("disabled") or []):
        failures.append("plugins.disabled lacks %s" % name)

deny = cfg["approvals"].get("deny")
managed_deny = json.load(open(os.path.join(os.environ["HERMES_MANAGED_DIR"], "config.yaml")))["approvals"]["deny"]
if not deny or deny != managed_deny:
    failures.append("approvals.deny: user list replaced the managed list (%r)" % (deny,))
if deny and "git push*" not in deny:
    failures.append("approvals.deny lacks the git push entry")

# the hook is Hermes's own parse of the merged config: exactly the managed one, not the user's
from agent.shell_hooks import iter_configured_hooks  # noqa: E402

specs = [h for h in iter_configured_hooks(cfg) if h.event == "post_tool_call"]
if [h.command for h in specs] != [hook_command]:
    failures.append("post_tool_call hooks: %r, want only %r" % ([h.command for h in specs], hook_command))

if load_managed_env().get("SEARXNG_URL") != searxng_url:
    failures.append("managed .env SEARXNG_URL: %r" % (load_managed_env(),))

if failures:
    print("managed scope not honoured:\n  " + "\n  ".join(failures), file=sys.stderr)
    sys.exit(1)
print("managed scope: %d keys honoured over a conflicting user config" % len(expected))
