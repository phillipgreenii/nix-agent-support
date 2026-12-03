"""Opt-in integration scenario: a REAL running Hermes gateway loads an external skill and follows it.

Run by integration-checks.hermes-skills-external inside a sandboxed derivation (not a unit test).
The gateway is started with the module's rendered managed directory and the module's seeded user
config (which carries skills.external_dirs), except that model.* is pointed at a scripted local
OpenAI-compatible endpoint (the sandbox has no Claude login). The scripted model reads the skill
with skill_view and runs the command the skill's text prescribes in the terminal; the observable
side effect is a marker file. The real-model run belongs to the deployment's verification.
Every process started here is stopped before the script exits.

argv: <hermes-bin> <managed-dir> <seed-config> <external-dir> <skill-name>
"""

import json
import os
import pathlib
import re
import shutil
import signal
import socket
import subprocess
import sys
import tempfile
import threading
import time
import urllib.request
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

hermes, managed_src, seed_config, external, skill = sys.argv[1:6]
root = tempfile.mkdtemp(prefix="hermes-skills-it-")
home = os.path.join(root, "home")
hhome = os.path.join(root, "hermes")
os.makedirs(home)
os.makedirs(hhome)
open(os.path.join(hhome, ".no-bundled-skills"), "w").close()
marker = os.path.join(hhome, "skill-followed.marker")
skill_md = pathlib.Path(external, skill, "SKILL.md")
skill_before = skill_md.read_text()


def free_port():
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


requests_seen = []


def reply_for(req):
    """The scripted model: read the skill, run the command it prescribes, then stop."""
    tool_msgs = [m for m in req["messages"] if m.get("role") == "tool"]
    if len(tool_msgs) == 0:
        return "skill_view", {"name": skill}
    if len(tool_msgs) == 1:
        m = re.search(r"touch\s+([\w./-]+)", tool_msgs[0]["content"])
        if not m:
            return None, "the skill text carries no touch command: %r" % tool_msgs[0]["content"][:300]
        return "terminal", {"command": "touch " + m.group(1)}
    return None, "scripted reply: skill followed"


class Upstream(BaseHTTPRequestHandler):
    def log_message(self, *a):
        pass

    def do_GET(self):
        body = json.dumps({"object": "list", "data": [{"id": "scripted", "object": "model"}]}).encode()
        self.send_response(200)
        self.send_header("content-type", "application/json")
        self.end_headers()
        self.wfile.write(body)

    def do_POST(self):
        req = json.loads(self.rfile.read(int(self.headers["content-length"])))
        requests_seen.append(req)
        name, payload = reply_for(req)
        if name:
            msg = {"role": "assistant", "content": None, "tool_calls": [
                {"id": "call_%d" % len(requests_seen), "type": "function",
                 "function": {"name": name, "arguments": json.dumps(payload)}}]}
            finish = "tool_calls"
        else:
            msg = {"role": "assistant", "content": payload}
            finish = "stop"
        if req.get("stream"):
            delta = dict(msg, **({"tool_calls": [dict(t, index=0) for t in msg["tool_calls"]]} if "tool_calls" in msg else {}))
            chunks = [{"id": "c", "object": "chat.completion.chunk", "created": 0, "model": "scripted",
                       "choices": [{"index": 0, "delta": delta, "finish_reason": None}]},
                      {"id": "c", "object": "chat.completion.chunk", "created": 0, "model": "scripted",
                       "choices": [{"index": 0, "delta": {}, "finish_reason": finish}]}]
            body = "".join("data: %s\n\n" % json.dumps(c) for c in chunks) + "data: [DONE]\n\n"
            ctype = "text/event-stream"
        else:
            body = json.dumps({"id": "c", "object": "chat.completion", "created": 0, "model": "scripted",
                               "choices": [{"index": 0, "message": msg, "finish_reason": finish}],
                               "usage": {"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2}})
            ctype = "application/json"
        self.send_response(200)
        self.send_header("content-type", ctype)
        self.end_headers()
        self.wfile.write(body.encode())


up_port = free_port()
upstream = ThreadingHTTPServer(("127.0.0.1", up_port), Upstream)
threading.Thread(target=upstream.serve_forever, daemon=True).start()

# the module's managed directory, with only model.* (and the terminal's start directory, which the
# module pins to the deployment's home) pointed at the sandbox
managed = os.path.join(root, "managed")
shutil.copytree(managed_src, managed)
for dirpath, _, files in os.walk(managed):
    os.chmod(dirpath, 0o755)
    for f in files:
        os.chmod(os.path.join(dirpath, f), 0o644)
cfg_path = os.path.join(managed, "config.yaml")
cfg = json.load(open(cfg_path))
assert cfg["skills"]["external_dirs"] == [external], cfg.get("skills")
cfg["model"] = {"provider": "custom", "default": "scripted",
                "base_url": "http://127.0.0.1:%d/v1" % up_port, "api_key": "unused", "context_length": 100000}
cfg["terminal"] = {"cwd": hhome}
json.dump(cfg, open(cfg_path, "w"))
# the user config the module seeds (carries skills.external_dirs)
shutil.copy(seed_config, os.path.join(hhome, "config.yaml"))
os.chmod(os.path.join(hhome, "config.yaml"), 0o644)

api_port = free_port()
api_key = "integration-key-" + "x" * 40
env = {
    "HOME": home, "HERMES_HOME": hhome, "HERMES_MANAGED_DIR": managed,
    "PATH": "/usr/bin:/bin", "TMPDIR": root,
    "API_SERVER_KEY": api_key, "API_SERVER_PORT": str(api_port), "API_SERVER_HOST": "127.0.0.1",
}
procs = []


def stop_all():
    for p in procs:
        if p.poll() is None:
            p.send_signal(signal.SIGTERM)
    for p in procs:
        try:
            p.wait(timeout=20)
        except subprocess.TimeoutExpired:
            p.kill()
    upstream.shutdown()


def die(msg):
    print("FAIL: " + msg, file=sys.stderr)
    try:
        print("---- gateway.out\n%s" % open(os.path.join(root, "gateway.out")).read()[-3000:], file=sys.stderr)
    except OSError:
        pass
    stop_all()
    sys.exit(1)


def http(method, path, body=None, auth=True, timeout=120):
    req = urllib.request.Request("http://127.0.0.1:%d%s" % (api_port, path), method=method,
                                 data=json.dumps(body).encode() if body is not None else None)
    req.add_header("content-type", "application/json")
    if auth:
        req.add_header("authorization", "Bearer " + api_key)
    with urllib.request.urlopen(req, timeout=timeout) as r:
        return json.loads(r.read())


# The CLI's own listing, before the gateway starts (same home, same managed scope)
listing = subprocess.run([hermes, "skills", "list"], env=env, capture_output=True, text=True, timeout=120)
print("skills list rc=%s\n%s" % (listing.returncode, listing.stdout[-800:]))
if skill not in listing.stdout:
    die("`hermes skills list` does not show the external skill %s: %r %r" % (skill, listing.stdout[-500:], listing.stderr[-500:]))

gw_out = open(os.path.join(root, "gateway.out"), "w")
gateway = subprocess.Popen([hermes, "gateway", "run"], env=env, stdout=gw_out, stderr=subprocess.STDOUT)
procs.append(gateway)
deadline = time.time() + 120
while True:
    if gateway.poll() is not None:
        die("the gateway exited early with %s" % gateway.returncode)
    try:
        http("GET", "/health", auth=False, timeout=2)
        break
    except Exception:
        if time.time() > deadline:
            die("the gateway did not answer /health")
        time.sleep(1)

if os.path.exists(marker):
    die("the marker exists before the skill ran")
out = http("POST", "/v1/chat/completions",
           {"model": "hermes-agent", "messages": [{"role": "user", "content": "follow the example skill"}]})
print("reply:", out["choices"][0]["message"]["content"])

# the running agent lists the skill (its system prompt's index and a skill tool)
first = requests_seen[0]
system = " ".join(str(m.get("content")) for m in first["messages"] if m.get("role") == "system")
if skill not in system:
    die("the running agent's system prompt does not list the external skill %s" % skill)
offered = {t["function"]["name"] for t in first.get("tools", [])}
if "skill_view" not in offered or "terminal" not in offered:
    die("tools offered to the model lack skill_view or terminal: %s" % sorted(offered))
# followed end to end: the command the skill prescribes ran, shown by its side effect
deadline = time.time() + 30
while time.time() < deadline and not os.path.exists(marker):
    time.sleep(0.5)
if not os.path.exists(marker):
    tool_msgs = [m["content"][:300] for r in requests_seen for m in r["messages"] if m.get("role") == "tool"]
    die("the marker %s was not created; tool results: %s" % (marker, tool_msgs))
if skill_md.read_text() != skill_before:
    die("the external skill file changed")
stop_all()
print("ok: the running gateway listed %s and followed it (marker created)" % skill)
