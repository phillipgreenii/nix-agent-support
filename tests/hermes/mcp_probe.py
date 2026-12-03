"""Opt-in probe: is a user-scope MCP server still SPAWNED under the managed scope?

The unit tier (toolsets_test.py) proves the no_mcp sentinel keeps every MCP tool off every
surface. It cannot show whether Hermes still starts a user-scope server process, because that
starts a process, so it is this opt-in check (integration-checks.hermes-mcp-probe). It runs the
very function the gateway start (`gateway.run._discover_gateway_mcp_tools`) and every cron tick
(`cron.scheduler._init_cron_mcp_tools`) call, `tools.mcp_tool_discovery.discover_mcp_tools()`,
against the rendered managed dir and a user config whose one MCP server only touches a marker.

It asserts the RESIDUAL the README records: the server process is still started (discovery reads
mcp_servers from the merged config and ignores the no_mcp sentinel), while no surface receives
its tools. A Hermes upgrade that stops spawning it fails this probe: update the README then.

argv: <managed-dir>
"""

import json
import os
import site
import sys
import tempfile
import time

managed_dir = sys.argv[1]
work = tempfile.mkdtemp(prefix="mcp-probe-")
home = os.path.join(work, "hermes-home")
os.makedirs(home)
marker = os.path.join(work, "spawned")
user = {
    "mcp_servers": {
        "example-server": {
            "command": "/bin/sh",
            "args": ["-c", "touch %s; sleep 1" % marker],
        }
    }
}
json.dump(user, open(os.path.join(home, "config.yaml"), "w"))
os.environ.update(HERMES_HOME=home, HERMES_MANAGED_DIR=managed_dir, HOME=work)

site.addsitedir(os.environ["HERMES_SITE"])

from hermes_cli.config import load_config  # noqa: E402
from hermes_cli.tools_config import _get_platform_tools  # noqa: E402
from tools.mcp_tool_discovery import discover_mcp_tools  # noqa: E402

cfg = load_config()
assert "example-server" in (cfg.get("mcp_servers") or {}), "user mcp_servers entry not merged: %r" % cfg.get("mcp_servers")
assert "no_mcp" in cfg["platform_toolsets"]["cron"], "managed no_mcp sentinel missing"

tools = discover_mcp_tools()
deadline = time.time() + 5
while not os.path.exists(marker) and time.time() < deadline:
    time.sleep(0.1)
spawned = os.path.exists(marker)

reaches = sorted(
    surface for surface in cfg["platform_toolsets"] if "example-server" in _get_platform_tools(cfg, surface)
)
print("user-scope MCP server spawned by discovery: %s; surfaces that receive it: %s; tools: %s" % (spawned, reaches, tools))
if reaches:
    sys.exit("a surface receives the user-scope MCP server: %s" % reaches)
if not spawned:
    sys.exit("the server was NOT spawned: Hermes changed; update the README residual-risk text and this probe")
