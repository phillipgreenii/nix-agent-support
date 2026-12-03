"""The web, telemetry, update and lazy-install enforcement check (7.4).

Reads a rendered managed-scope directory (config.yaml as JSON, optional .env) and exits 2 with
one line per violation when:

  - a web, telemetry, update or lazy-install value differs from its pinned value, or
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
    ("updates", "check"): False,
    ("plugins", "auto_update_check_hours"): 0,
    ("security", "allow_lazy_installs"): False,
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

    for path in leaf_keys(cfg):
        name = path[-1]
        # Config keys are judged by credential-shaped NAME only: a vendor word alone is a
        # legitimate key (a platform surface such as google_chat is a toolset name).
        if KEY_NAME.search(name):
            problems.append("vendor key in config: %s" % ".".join(path))

    env_path = os.path.join(managed_dir, ".env")
    if os.path.exists(env_path):
        for line in open(env_path):
            line = line.strip()
            if not line or line.startswith("#") or "=" not in line:
                continue
            name = line.split("=", 1)[0].strip()
            if name.upper().startswith("EXPORT "):
                name = name[7:].strip()
            if KEY_NAME.search(name) or VENDOR.match(name):
                problems.append("vendor key in managed env: %s" % name)

    if problems:
        print("\n".join(problems), file=sys.stderr)
        return 2
    return 0


sys.exit(main(sys.argv[1]))
