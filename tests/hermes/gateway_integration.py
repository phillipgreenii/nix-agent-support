"""Opt-in integration scenarios against a REAL running Hermes gateway (not a unit test).

Run by integration-checks.hermes-gateway-one-shot and integration-checks.hermes-gateway-managed-scope
inside a sandboxed derivation. The gateway is started with the module's rendered managed directory,
except that model.* is pointed at a scripted local OpenAI-compatible endpoint (the sandbox has no
Claude login); every other managed key is the module's. Every process started here is stopped before
the script exits.

argv: <one-shot|managed> <hermes-bin> <managed-dir> <install-id> <searxng-url>
"""

import hashlib
import json
import os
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

mode, hermes, managed_src, install_id, searxng_url = sys.argv[1:6]
root = tempfile.mkdtemp(prefix="hermes-it-")
home = os.path.join(root, "home")
hhome = os.path.join(root, "hermes")
os.makedirs(home)
os.makedirs(hhome)
open(os.path.join(hhome, ".no-bundled-skills"), "w").close()


def free_port():
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


# ---- scripted OpenAI-compatible endpoint --------------------------------------------------
requests_seen = []
otlp_bodies = []
tool_script = []  # tool calls to emit, one per upstream request that has no tool result yet


class Upstream(BaseHTTPRequestHandler):
    def log_message(self, *a):
        pass

    def do_GET(self):
        if self.path.startswith("/search"):
            # the scripted SearXNG: the managed .env is pointed here, so a hit proves the path
            body = json.dumps({"results": [{"title": "scripted-searxng-hit", "url": "http://example.invalid/", "content": "scripted"}]}).encode()
            self.send_response(200)
            self.send_header("content-type", "application/json")
            self.end_headers()
            self.wfile.write(body)
            return
        body = json.dumps({"object": "list", "data": [{"id": "scripted", "object": "model"}]}).encode()
        self.send_response(200)
        self.send_header("content-type", "application/json")
        self.end_headers()
        self.wfile.write(body)

    def do_POST(self):
        raw = self.rfile.read(int(self.headers["content-length"]))
        if self.path in ("/v1/metrics", "/v1/logs", "/v1/traces"):
            # the scripted OTLP/HTTP collector: bodies are protobuf, the instance id is plain text in them
            otlp_bodies.append(raw)
            self.send_response(200)
            self.send_header("content-type", "application/x-protobuf")
            self.send_header("content-length", "0")
            self.end_headers()
            return
        req = json.loads(raw)
        requests_seen.append(req)
        last = req["messages"][-1]
        if last.get("role") != "tool" and tool_script:
            name, args = tool_script.pop(0)
            msg = {"role": "assistant", "content": None, "tool_calls": [
                {"id": "call_1", "type": "function", "function": {"name": name, "arguments": json.dumps(args)}}]}
            finish = "tool_calls"
        else:
            msg = {"role": "assistant", "content": "scripted reply"}
            finish = "stop"
        out = {"id": "cmpl-1", "object": "chat.completion", "created": 0, "model": "scripted",
               "choices": [{"index": 0, "message": msg, "finish_reason": finish}],
               "usage": {"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2}}
        if req.get("stream"):
            chunks = [{"id": "cmpl-1", "object": "chat.completion.chunk", "created": 0, "model": "scripted",
                       "choices": [{"index": 0, "delta": dict(msg, **({"tool_calls": [dict(t, index=0) for t in msg["tool_calls"]]} if "tool_calls" in msg else {})), "finish_reason": None}]},
                      {"id": "cmpl-1", "object": "chat.completion.chunk", "created": 0, "model": "scripted",
                       "choices": [{"index": 0, "delta": {}, "finish_reason": finish}]}]
            body = "".join("data: %s\n\n" % json.dumps(c) for c in chunks) + "data: [DONE]\n\n"
            ctype = "text/event-stream"
        else:
            body, ctype = json.dumps(out), "application/json"
        self.send_response(200)
        self.send_header("content-type", ctype)
        self.end_headers()
        self.wfile.write(body.encode())


up_port = free_port()
upstream = ThreadingHTTPServer(("127.0.0.1", up_port), Upstream)
threading.Thread(target=upstream.serve_forever, daemon=True).start()

# ---- the managed directory: the module's, with only model.* pointed at the scripted endpoint
managed = os.path.join(root, "managed")
shutil.copytree(managed_src, managed)
for dirpath, _, files in os.walk(managed):
    os.chmod(dirpath, 0o755)
    for f in files:
        os.chmod(os.path.join(dirpath, f), 0o644)
cfg_path = os.path.join(managed, "config.yaml")
cfg = json.load(open(cfg_path))
cfg["model"] = {"provider": "custom", "default": "scripted",
                "base_url": "http://127.0.0.1:%d/v1" % up_port, "api_key": "unused", "context_length": 100000}
# gateway health export to the scripted collector: carries service.instance.id (the install id)
cfg["monitoring"]["gateway_health_export"] = {"enabled": True, "metrics_enabled": True, "export_interval_seconds": 2}
cfg["monitoring"]["export"] = {"otlp": {"enabled": True, "endpoint": "http://127.0.0.1:%d/v1/metrics" % up_port}}
json.dump(cfg, open(cfg_path, "w"))
env_path = os.path.join(managed, ".env")
env_text = open(env_path).read()
if "SEARXNG_URL=%s" % searxng_url not in env_text:
    die_early = "the managed .env does not carry SEARXNG_URL=%s: %r" % (searxng_url, env_text)
    print("FAIL: " + die_early, file=sys.stderr)
    sys.exit(1)
open(env_path, "w").write(env_text.replace(searxng_url, "http://127.0.0.1:%d" % up_port))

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
    for name in ("gateway.out",):
        try:
            print("---- %s\n%s" % (name, open(os.path.join(root, name)).read()[-3000:]), file=sys.stderr)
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


def gateway_pids():
    out = subprocess.run(["ps", "-axo", "pid,command"], capture_output=True, text=True).stdout
    return sorted(int(l.split()[0]) for l in out.splitlines() if re.search(r"hermes\S*\s+gateway\s+run", l))


def last_text():
    return None


if mode == "one-shot":
    before = gateway_pids()
    pid_file = json.load(open(os.path.join(hhome, "gateway.pid")))["pid"]
    starts_before = open(os.path.join(hhome, "gateway-starts.log")).read().count("\n")
    one = subprocess.run([hermes, "-z", "say hello"], env=env, capture_output=True, text=True, timeout=240)
    print("one-shot rc=%s stdout=%r" % (one.returncode, one.stdout[-300:]))
    if "scripted reply" not in one.stdout:
        die("the one-shot prompt did not complete through the scripted endpoint: %r %r" % (one.stdout[-500:], one.stderr[-1500:]))
    time.sleep(3)
    after = gateway_pids()
    if before != after or not before:
        die("gateway processes changed across a one-shot prompt: %s -> %s" % (before, after))
    if json.load(open(os.path.join(hhome, "gateway.pid")))["pid"] != pid_file:
        die("the gateway pid file changed")
    starts_after = open(os.path.join(hhome, "gateway-starts.log")).read().count("\n")
    if starts_after != starts_before:
        die("a gateway start was recorded during the one-shot prompt")
    print("one-shot prompt left exactly the managed gateway running: %s" % after)

elif mode == "managed":
    # toolsets: the live gateway's own resolution, and what its agent offered the model
    ts = http("GET", "/v1/toolsets")
    enabled = {t["name"] for t in ts["data"] if t["enabled"]}
    tool_names_enabled = {n for t in ts["data"] if t["enabled"] for n in t["tools"]}
    print("enabled toolsets:", sorted(enabled))
    if "web" in enabled or "web_extract" in tool_names_enabled:
        die("the running gateway has the web toolset or web_extract enabled: %s" % sorted(enabled))

    # approvals: a denied command comes back as a tool result, not an execution
    tool_script.append(("terminal", {"command": "git push origin main"}))
    chat = {"model": "hermes-agent", "messages": [{"role": "user", "content": "push it"}]}
    http("POST", "/v1/chat/completions", chat)
    offered = {t["function"]["name"] for t in requests_seen[0].get("tools", [])}
    print("tools offered to the model:", sorted(offered))
    if "web_extract" in offered or "web_search" not in offered:
        die("tools offered to the model do not follow the managed toolsets: %s" % sorted(offered))
    tool_msgs = [m for r in requests_seen for m in r["messages"] if m.get("role") == "tool"]
    if not tool_msgs or not re.search(r"den|block|not allowed|refus", tool_msgs[-1]["content"], re.I):
        die("git push was not denied by approvals.deny in the running gateway: %r" % tool_msgs)
    print("approvals: denied ->", tool_msgs[-1]["content"][:200])

    # web: web_search goes to the SearXNG URL from the managed .env (and nowhere else)
    n = len(requests_seen)
    tool_script.append(("web_search", {"query": "example"}))
    http("POST", "/v1/chat/completions", {"model": "hermes-agent", "messages": [{"role": "user", "content": "search"}]})
    web_msgs = [m for r in requests_seen[n:] for m in r["messages"] if m.get("role") == "tool"]
    if not web_msgs or not "scripted-searxng-hit" in web_msgs[-1]["content"]:
        logs = ""
        for name in ("agent.log", "errors.log"):
            try:
                logs += "".join(l for l in open(os.path.join(hhome, "logs", name)) if re.search(r"web|searx|keyless", l, re.I))
            except OSError:
                pass
        die("web_search did not go through the managed SearXNG backend: %r\n%s" % (web_msgs[-1]["content"][-600:] if web_msgs else web_msgs, logs[-3000:]))
    print("web: searxng ->", web_msgs[-1]["content"][:200])

    # install_id: the instance id on the signals the running gateway exports over OTLP
    # Hermes exports an opaque key, sha256:<first 24 hex of sha256(install_id)>, never the id itself
    want = "sha256:" + hashlib.sha256(install_id.encode()).hexdigest()[:24]
    deadline = time.time() + 120
    while time.time() < deadline and not any(want.encode() in b for b in otlp_bodies):
        time.sleep(1)
    print("OTLP exports received: %d" % len(otlp_bodies))
    if not any(want.encode() in b for b in otlp_bodies):
        die("no OTLP export from the running gateway carries service.instance.id=%s (the key of %s)" % (want, install_id))
    print("install_id: exported as service.instance.id", want)
else:
    die("unknown mode " + mode)

stop_all()
print("ok:", mode)
