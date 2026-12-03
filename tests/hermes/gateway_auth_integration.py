"""Opt-in integration scenario: the REAL Hermes gateway under a non-loopback dashboard.public_url.

Run by integration-checks.hermes-gateway-login-present and
integration-checks.hermes-gateway-login-absent inside a sandboxed derivation. The module's own
gateway wrapper (gateway-start.sh) is run with the module's own gateway environment, except that
HOME, HERMES_HOME, the managed directory, the API port and the credential-file paths point into a
temp dir and model.* points at a scripted local endpoint. The managed directory is the module's,
with dashboard.public_url set to a non-loopback URL and the dashboard login username configured:
the gateway process mounts the dashboard app, so the login gate engages inside it and it needs a
login provider. Every process started here is stopped before the script exits.

argv: <present|absent> <wrapper.sh> <hermes-bin> <managed-dir> <init-command> <public-url> <env-json>

present: both credential files exist; the gateway stays up and logs no refusal.
absent:  neither file exists; the gateway stays up, logs one clear line naming the files, and is
         not restarted (one start recorded, one process, same pid after a settle period).
"""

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

mode, wrapper, hermes, managed_src, init_cmd, public_url, env_json = sys.argv[1:8]
root = tempfile.mkdtemp(prefix="hermes-gw-auth-")
home, hhome = os.path.join(root, "home"), os.path.join(root, "hermes")
os.makedirs(home)
os.makedirs(hhome)
open(os.path.join(hhome, ".no-bundled-skills"), "w").close()
SETTLE_SECONDS = 25


def free_port():
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


class Upstream(BaseHTTPRequestHandler):
    """A scripted OpenAI-compatible model endpoint: the sandbox has no model login."""

    def log_message(self, *a):
        pass

    def do_GET(self):
        body = json.dumps({"object": "list", "data": [{"id": "scripted", "object": "model"}]}).encode()
        self.send_response(200)
        self.send_header("content-type", "application/json")
        self.end_headers()
        self.wfile.write(body)


up_port = free_port()
upstream = ThreadingHTTPServer(("127.0.0.1", up_port), Upstream)
threading.Thread(target=upstream.serve_forever, daemon=True).start()

managed = os.path.join(root, "managed")
shutil.copytree(managed_src, managed)
for dirpath, _, files in os.walk(managed):
    os.chmod(dirpath, 0o755)
    for f in files:
        os.chmod(os.path.join(dirpath, f), 0o644)
cfg_path = os.path.join(managed, "config.yaml")
cfg = json.load(open(cfg_path))
dash = cfg.get("dashboard", {})
if dash.get("public_url") != public_url or not dash.get("basic_auth", {}).get("username"):
    print("FAIL: the managed scope does not carry dashboard.public_url=%s and a login username: %r" % (public_url, dash), file=sys.stderr)
    sys.exit(1)
cfg["model"] = {"provider": "custom", "default": "scripted",
                "base_url": "http://127.0.0.1:%d/v1" % up_port, "api_key": "unused", "context_length": 100000}
json.dump(cfg, open(cfg_path, "w"))

hash_file = os.path.join(root, "creds", "password-hash")
secret_file = os.path.join(root, "creds", "session-secret")
api_port = free_port()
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
        print("---- gateway.out\n%s" % open(os.path.join(root, "gateway.out")).read()[-4000:], file=sys.stderr)
    except OSError:
        pass
    for dirpath, _, files in os.walk(os.path.join(hhome, "logs")):
        for f in files:
            print("---- %s\n%s" % (f, open(os.path.join(dirpath, f), errors="replace").read()[-2000:]), file=sys.stderr)
    stop_all()
    sys.exit(1)


if mode == "present":
    r = subprocess.run([init_cmd, "--password-stdin", "--hash-file", hash_file, "--secret-file", secret_file],
                       input="example-integration-password\n", capture_output=True, text=True)
    if r.returncode != 0:
        die("the init command failed: %s" % r.stderr)
elif mode != "absent":
    die("unknown mode %r" % mode)

env = dict(json.loads(env_json))
env.update({
    "HOME": home, "HERMES_HOME": hhome, "HERMES_MANAGED_DIR": managed, "TMPDIR": root,
    "HERMES_DASHBOARD_PASSWORD_FILE": hash_file, "HERMES_DASHBOARD_SECRET_FILE": secret_file,
    "API_SERVER_KEY": "integration-key-" + "x" * 40, "API_SERVER_PORT": str(api_port), "API_SERVER_HOST": "127.0.0.1",
    "PATH": "/usr/bin:/bin:" + os.path.dirname(shutil.which("od") or "/bin/od"),
})
out = open(os.path.join(root, "gateway.out"), "w")
gw = subprocess.Popen(["bash", wrapper], env=env, stdout=out, stderr=subprocess.STDOUT, cwd=hhome)
procs.append(gw)


def health():
    try:
        with urllib.request.urlopen("http://127.0.0.1:%d/health" % api_port, timeout=2) as r:
            return r.status == 200
    except Exception:
        return False


deadline = time.time() + 180
while not health():
    if gw.poll() is not None:
        die("the gateway exited early with %s" % gw.returncode)
    if time.time() > deadline:
        die("the gateway did not answer /health")
    time.sleep(1)
pid = gw.pid
print("gateway up on 127.0.0.1:%d" % api_port)

# no restart loop: it keeps running and answering for a settle period
end = time.time() + SETTLE_SECONDS
while time.time() < end:
    if gw.poll() is not None:
        die("the gateway exited during the settle period with %s" % gw.returncode)
    time.sleep(1)
if not health():
    die("the gateway stopped answering /health after the settle period")
if gw.pid != pid or gw.poll() is not None:
    die("the gateway process changed")
starts = os.path.join(hhome, "gateway-starts.log")
n = len(open(starts).read().splitlines()) if os.path.exists(starts) else 1
if n != 1:
    die("expected exactly one recorded gateway start, saw %d" % n)

text = open(os.path.join(root, "gateway.out"), errors="replace").read()
for dirpath, _, files in os.walk(os.path.join(hhome, "logs")):
    for f in files:
        text += open(os.path.join(dirpath, f), errors="replace").read()
if "Refusing to bind" in text:
    die("the gateway logged the dashboard bind refusal")
notice = [l for l in open(os.path.join(root, "gateway.out"), errors="replace") if "hermes-gateway: the dashboard credential files" in l]
if mode == "absent" and len(notice) != 1:
    die("expected exactly one clear credential-files line, saw %d" % len(notice))
if mode == "present" and notice:
    die("the credential-files line was logged although both files exist")
if mode == "present" and re.search(r"neither password_hash nor password is configured", text):
    die("the gateway's login provider reported no credentials although both files exist")

stop_all()
print("ok: gateway-login-%s" % mode)
