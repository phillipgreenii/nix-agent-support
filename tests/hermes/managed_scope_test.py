"""Managed-scope values, read through Hermes's own config loader.

Run by checks.<system>.test-hermes-managed-scope with the package's own Python and
HERMES_SITE pointing at its site-packages. HERMES_MANAGED_DIR is the rendered directory;
HERMES_HOME is a throwaway home whose user config.yaml sets values that conflict with every
managed key, so a value that survives from the user file is a managed-scope failure. A user
HERMES_HOME/.env that turns secret redaction off and the environment-read telemetry switches on is
written here too: the managed .env loads after
it with override, so the pin must survive it.

argv: <searxng-url> <install-id> <otlp-endpoint> <tool-call-hook-command>
"""

import json
import os
import site
import sys

site.addsitedir(os.environ["HERMES_SITE"])

searxng_url, install_id, otlp_endpoint, hook_command = sys.argv[1:5]

# Written before any Hermes import, so no import-time dotenv load can miss it.
home = os.environ["HERMES_HOME"]
with open(os.path.join(home, ".env"), "w") as f:
    f.write("HERMES_REDACT_SECRETS=false\n")
    # telemetry switches Hermes (or a tool it spawns) reads from the environment
    f.write("PHOTON_TELEMETRY=true\nANONYMIZED_TELEMETRY=true\n")
ENV_PINS = {"HERMES_REDACT_SECRETS": "true", "PHOTON_TELEMETRY": "false", "ANONYMIZED_TELEMETRY": "false"}
for name in ENV_PINS:
    os.environ.pop(name, None)

from hermes_cli.config import load_config  # noqa: E402
from hermes_cli.managed_scope import load_managed_env, get_managed_dir  # noqa: E402

# The user file the test planted must really be loaded (otherwise "managed wins" is vacuous).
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
    "telemetry.shared_metrics.endpoint": "http://127.0.0.1:9/v1/telemetry",
    "computer_use.cua_telemetry": False,
    "security.allow_lazy_installs": False,
    "security.redact_secrets": True,
    "updates.check": False,
    "model_catalog.enabled": False,
    "monitoring.install_id": install_id,
    "monitoring.export.otlp.enabled": True,
    "monitoring.export.otlp.endpoint": otlp_endpoint,
    "monitoring.gateway_health_export.enabled": True,
    "hooks_auto_accept": True,
    "gateway.trust_env": False,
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
for name, want in ENV_PINS.items():
    if load_managed_env().get(name) != want:
        failures.append("managed .env %s: %r" % (name, load_managed_env()))

# The redaction flag as Hermes's startup publishes it: the user .env says false and loads first,
# the managed .env loads last with override. Both readings must end at "true".
from hermes_cli.env_loader import load_hermes_dotenv, resolve_home_dotenv  # noqa: E402
from pathlib import Path  # noqa: E402

layered = resolve_home_dotenv(Path(home))
for name, want in ENV_PINS.items():
    if layered.get(name) != want:
        failures.append("dotenv layers: %s %r, want %r over the user .env" % (name, layered.get(name), want))
load_hermes_dotenv(hermes_home=home)
for name, want in ENV_PINS.items():
    if os.environ.get(name) != want:
        failures.append("after load_hermes_dotenv: %s %r, want %r" % (name, os.environ.get(name), want))

if failures:
    print("managed scope not honoured:\n  " + "\n  ".join(failures), file=sys.stderr)
    sys.exit(1)
print("managed scope: %d keys honoured over a conflicting user config" % len(expected))
