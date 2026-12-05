"""The web, telemetry, update and lazy-install enforcement check (7.4).

Reads a rendered managed-scope directory (config.yaml as JSON, optional .env) and exits 2 with
one line per violation when:

  - a web, telemetry, update, lazy-install or kanban value differs from its pinned value,
  - a telemetry switch read from the environment is missing from the managed .env or not off,
  - a platform_toolsets list lacks the no_mcp sentinel,
  - a list that must name the unplanned plugins (plugins.disabled, dashboard.hidden_plugins) lacks one, or
  - a vendor API key (web, search or model vendor) appears, as a config key or as an
    environment variable name in the managed .env.

argv: <managed-dir>
"""

import json
import os
import re
import sys

PINNED = {
    ("web", "backend"): "",
    ("web", "search_backend"): "searxng",
    ("web", "extract_backend"): "",
    ("web", "keyless_fallback"): False,
    ("telemetry", "shared_metrics", "enabled"): False,
    ("telemetry", "shared_metrics", "send"): False,
    # the ingest endpoint stays on loopback, so a flipped enabled/send pair still cannot upload
    ("telemetry", "shared_metrics", "endpoint"): "http://127.0.0.1:9/v1/telemetry",
    ("computer_use", "cua_telemetry"): False,
    ("plugins", "entries", "claude-subscription-directsdk-experimental", "claude_code_telemetry"): False,
    ("updates", "check"): False,
    # no remote model catalog: the picker uses the snapshot shipped in the package
    ("model_catalog", "enabled"): False,
    ("plugins", "auto_update_check_hours"): 0,
    ("security", "allow_lazy_installs"): False,
    # the kanban dispatcher stays out of the gateway
    ("kanban", "dispatch_in_gateway"): False,
    ("kanban", "notify_in_gateway"): False,
    ("kanban", "review_dispatch"): False,
    # subagents stay on the DirectSDK provider and no fallback provider exists
    ("delegation", "provider"): "claude-subscription-directsdk-experimental",
    ("fallback_providers",): [],
    # the gateway's adapters never read an environment or system proxy
    ("gateway", "trust_env"): False,
}

# Telemetry switches Hermes (or a tool it spawns) reads from the environment: the managed .env
# MUST set each, to exactly this value.
PINNED_ENV = {
    "PHOTON_TELEMETRY": "false",
    "ANONYMIZED_TELEMETRY": "false",
}

# Surfaces that must exist; every platform_toolsets list must carry the no_mcp sentinel.
REQUIRED_SURFACES = ("cli", "cron", "telegram", "api_server")

# Lists that MUST contain every listed name (the managed list may carry more).
CONTAINS = {
    ("plugins", "disabled"): ["kanban", "hermes-achievements"],
    ("dashboard", "hidden_plugins"): ["kanban", "hermes-achievements"],
}

# A key NAME that carries a credential: *_api_key, *_token, *_secret, *_password and the
# well-known vendor variables. Matched case-insensitively on every config key and env name.
KEY_NAME = re.compile(r"(^|[_.-])(api[_-]?key|key|token|secret|password|credentials?)($|[_.-])", re.I)
VENDOR = re.compile(
    r"^(EXA|FIRECRAWL|PARALLEL|TAVILY|PERPLEXITY|KEENABLE|BRAVE|SERPER|SERPAPI|ANTHROPIC|OPENAI|"
    r"OPENROUTER|GEMINI|GOOGLE|MISTRAL|XAI|NOUS|GROQ|DEEPSEEK|FAL|ELEVENLABS)_",
    re.I,
)


def leaf_keys(node, prefix=()):
    if isinstance(node, dict):
        for k, v in node.items():
            yield from leaf_keys(v, prefix + (str(k),))
    else:
        yield prefix


def main(managed_dir):
    problems = []
    cfg = json.load(open(os.path.join(managed_dir, "config.yaml")))

    for path, want in PINNED.items():
        node = cfg
        try:
            for part in path:
                node = node[part]
        except (KeyError, TypeError):
            node = "<missing>"
        if node != want:
            problems.append("%s: want %r got %r" % (".".join(path), want, node))

    for path, names in CONTAINS.items():
        node = cfg
        try:
            for part in path:
                node = node[part]
        except (KeyError, TypeError):
            node = None
        if not isinstance(node, list):
            problems.append("%s: want a list, got %r" % (".".join(path), node))
            continue
        for name in names:
            if name not in node:
                problems.append("%s: lacks %r" % (".".join(path), name))

    toolsets = cfg.get("platform_toolsets")
    if not isinstance(toolsets, dict):
        problems.append("platform_toolsets: want a mapping, got %r" % (toolsets,))
        toolsets = {}
    for surface in REQUIRED_SURFACES:
        if surface not in toolsets:
            problems.append("platform_toolsets.%s: missing" % surface)
    for surface, names in toolsets.items():
        if not isinstance(names, list) or "no_mcp" not in names:
            problems.append("platform_toolsets.%s: lacks the no_mcp sentinel" % surface)

    for path in leaf_keys(cfg):
        name = path[-1]
        # Config keys are judged by credential-shaped NAME only: a vendor word alone is a
        # legitimate key (a platform surface such as google_chat is a toolset name).
        if KEY_NAME.search(name):
            problems.append("vendor key in config: %s" % ".".join(path))

    env_path = os.path.join(managed_dir, ".env")
    env = {}
    if os.path.exists(env_path):
        for line in open(env_path):
            line = line.strip()
            if not line or line.startswith("#") or "=" not in line:
                continue
            name = line.split("=", 1)[0].strip()
            if name.upper().startswith("EXPORT "):
                name = name[7:].strip()
            env[name] = line.split("=", 1)[1].strip()
            if KEY_NAME.search(name) or VENDOR.match(name):
                problems.append("vendor key in managed env: %s" % name)

    for name, want in PINNED_ENV.items():
        got = env.get(name, "<missing>")
        if got != want:
            problems.append("managed env %s: want %r got %r" % (name, want, got))

    if problems:
        print("\n".join(problems), file=sys.stderr)
        return 2
    return 0


sys.exit(main(sys.argv[1]))
