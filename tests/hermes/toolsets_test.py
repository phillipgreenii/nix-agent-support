"""Tool list per surface, through Hermes's own toolset resolution.

For every surface Hermes resolves a tool list for, the list must contain web_search and every
"on" toolset's tools, and neither web_extract nor any "off" toolset's tools. The resolution is
the one the runtime uses: _get_platform_tools (gateway, cron, CLI, ACP all call it) followed by
model_tools._select_tool_names.

HERMES_MANAGED_DIR is the rendered directory; HERMES_HOME a throwaway home whose user config
tries to re-enable the web toolset and browser on cli, to prove managed scope wins, and holds an
mcp_servers entry that must reach no surface (the no_mcp sentinel in every platform list).
"""

import copy
import os
import site
import sys

site.addsitedir(os.environ["HERMES_SITE"])

from hermes_cli.config import load_config  # noqa: E402
from hermes_cli.platforms import get_all_platforms  # noqa: E402
from hermes_cli.tools_config import _get_platform_tools  # noqa: E402
from model_tools import _select_tool_names  # noqa: E402
from toolsets import TOOLSETS, resolve_toolset  # noqa: E402

ON = [
    "terminal", "file", "code_execution", "memory", "skills", "todo", "clarify", "cronjob",
    "session_search", "delegation", "vision", "search",
]
OFF = [
    "web", "browser", "image_gen", "video_gen", "video", "tts", "x_search", "desktop_ui",
    "computer_use", "kanban",
]

cfg = load_config()
disabled = (cfg.get("agent") or {}).get("disabled_toolsets") or []

on_tools = set()
for name in ON:
    on_tools |= set(resolve_toolset(name))
# `search` is exactly web_search; the others must not smuggle web_extract in.
assert "web_search" in on_tools and "web_extract" not in on_tools, on_tools
off_tools = set()
for name in OFF:
    off_tools |= set(TOOLSETS[name]["tools"])
off_tools -= on_tools  # a tool both lists name (none today) cannot be judged

surfaces = list(get_all_platforms()) + ["acp"]
failures = []
for surface in surfaces:
    enabled = sorted(_get_platform_tools(cfg, surface))
    tools = _select_tool_names(enabled, disabled, True)
    missing = sorted(on_tools - tools)
    if missing:
        failures.append("%s: missing %s (enabled=%s)" % (surface, missing, enabled))
    if "web_extract" in tools:
        failures.append("%s: web_extract present (enabled=%s)" % (surface, enabled))
    leaked = sorted(tools & off_tools)
    if leaked:
        failures.append("%s: off toolset tools present: %s" % (surface, leaked))

for required in ("cli", "cron", "telegram", "api_server"):
    assert required in surfaces, required

# A user-scope MCP server adds no tool to any surface. The control first: the fixture's server
# really is configured, and without the sentinel the same resolution would hand it to the surface.
servers = cfg.get("mcp_servers") or {}
assert "example-server" in servers, "fixture user mcp_servers missing: %r" % (servers,)
control = copy.deepcopy(cfg)
for name, toolsets in control["platform_toolsets"].items():
    control["platform_toolsets"][name] = [t for t in toolsets if t != "no_mcp"]
assert "example-server" in _get_platform_tools(control, "cli"), "control: sentinel-free config lacks the server"
for surface in surfaces:
    toolsets = (cfg.get("platform_toolsets") or {}).get(surface) or []
    if "no_mcp" not in toolsets:
        failures.append("%s: platform_toolsets lacks the no_mcp sentinel (%s)" % (surface, toolsets))
    enabled = _get_platform_tools(cfg, surface)
    if enabled & set(servers):
        failures.append("%s: MCP server toolset enabled: %s" % (surface, sorted(enabled & set(servers))))
    if any(name.startswith("mcp-") or name == "no_mcp" for name in enabled):
        failures.append("%s: MCP toolset enabled: %s" % (surface, sorted(enabled)))

if failures:
    print("tool list per surface:\n  " + "\n  ".join(failures), file=sys.stderr)
    sys.exit(1)
print("tool lists hold on %d surfaces" % len(surfaces))
