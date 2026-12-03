"""Opt-in integration scenario against a REAL running Hermes dashboard (not a unit test).

Run by integration-checks.hermes-dashboard-login inside a sandboxed derivation. The module's own
launchd wrapper (dashboard-start.sh) is run with the module's own dashboard environment, except
that HOME, HERMES_HOME, the managed directory, the port and the credential-file paths point into
a temp dir. The credential files are made by the module's one-time command with a throwaway
password. The managed directory is the module's, with a non-loopback dashboard.public_url (the
login gate engages) and the bundled password login. Every process started here is stopped before
the script exits.

argv: <wrapper.sh> <hermes-bin> <managed-dir> <init-command> <memory-wiki-src> <public-url> <env-json> [chat-probe]

With `chat-probe` the scenario ends with an exploratory, never-failing look at the dashboard's Chat
tab (the embedded TUI behind /api/pty), against a scripted OpenAI-compatible endpoint; it prints
what it saw. It needs the hermes package's own Python (the `websockets` library).
"""

import http.client
import json
import os
import shutil
import signal
import socket
import subprocess
import sys
import tempfile
import time
import urllib.parse

wrapper, hermes, managed_src, init_cmd, wiki_src, public_url, env_json = sys.argv[1:8]
chat_probe = len(sys.argv) > 8 and sys.argv[8] == "chat-probe"
public_host = urllib.parse.urlparse(public_url).hostname
root = tempfile.mkdtemp(prefix="hermes-dash-it-")
home, hhome = os.path.join(root, "home"), os.path.join(root, "hermes")
os.makedirs(home)
os.makedirs(hhome)
open(os.path.join(hhome, ".no-bundled-skills"), "w").close()
PASSWORD = "example-integration-password"


def free_port():
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


# the managed directory the module renders, writable (the check copies it out of the store)
managed = os.path.join(root, "managed")
shutil.copytree(managed_src, managed)
for dirpath, _, files in os.walk(managed):
    os.chmod(dirpath, 0o755)
    for f in files:
        os.chmod(os.path.join(dirpath, f), 0o644)
cfg = json.load(open(os.path.join(managed, "config.yaml")))
if cfg.get("dashboard", {}).get("public_url") != public_url:
    print("FAIL: the managed scope does not carry dashboard.public_url=%s: %r" % (public_url, cfg.get("dashboard")), file=sys.stderr)
    sys.exit(1)

# memory-wiki as the activation script places it: a writable copy under HERMES_HOME/plugins
shutil.copytree(wiki_src, os.path.join(hhome, "plugins", "memory-wiki"))
for dirpath, _, files in os.walk(os.path.join(hhome, "plugins")):
    os.chmod(dirpath, 0o755)
    for f in files:
        os.chmod(os.path.join(dirpath, f), 0o644)

if chat_probe:
    import threading
    from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

    tool_script = []
    seen = []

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
            seen.append(req)
            last = req["messages"][-1]
            if last.get("role") != "tool" and tool_script:
                name, args = tool_script.pop(0)
                msg = {"role": "assistant", "content": None, "tool_calls": [
                    {"id": "call_1", "type": "function", "function": {"name": name, "arguments": json.dumps(args)}}]}
                finish = "tool_calls"
            else:
                msg = {"role": "assistant", "content": "scripted reply"}
                finish = "stop"
            if req.get("stream"):
                delta = dict(msg, **({"tool_calls": [dict(t, index=0) for t in msg["tool_calls"]]} if "tool_calls" in msg else {}))
                chunks = [{"id": "c", "object": "chat.completion.chunk", "created": 0, "model": "scripted",
                           "choices": [{"index": 0, "delta": delta, "finish_reason": None}]},
                          {"id": "c", "object": "chat.completion.chunk", "created": 0, "model": "scripted",
                           "choices": [{"index": 0, "delta": {}, "finish_reason": finish}]}]
                body, ctype = "".join("data: %s\n\n" % json.dumps(c) for c in chunks) + "data: [DONE]\n\n", "text/event-stream"
            else:
                body, ctype = json.dumps({"id": "c", "object": "chat.completion", "created": 0, "model": "scripted",
                                          "choices": [{"index": 0, "message": msg, "finish_reason": finish}],
                                          "usage": {"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2}}), "application/json"
            self.send_response(200)
            self.send_header("content-type", ctype)
            self.end_headers()
            self.wfile.write(body.encode())

    up_port = free_port()
    upstream = ThreadingHTTPServer(("127.0.0.1", up_port), Upstream)
    threading.Thread(target=upstream.serve_forever, daemon=True).start()
    cfg["model"] = {"provider": "custom", "default": "scripted", "base_url": "http://127.0.0.1:%d/v1" % up_port,
                    "api_key": "unused", "context_length": 100000}
    json.dump(cfg, open(os.path.join(managed, "config.yaml"), "w"))

port = free_port()
hash_file = os.path.join(root, "creds", "password-hash")
secret_file = os.path.join(root, "creds", "session-secret")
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


def die(msg):
    print("FAIL: " + msg, file=sys.stderr)
    try:
        print("---- dashboard.out\n%s" % open(os.path.join(root, "dashboard.out")).read()[-4000:], file=sys.stderr)
    except OSError:
        pass
    for dirpath, _, files in os.walk(os.path.join(hhome, "logs")):
        for f in files:
            print("---- %s\n%s" % (f, open(os.path.join(dirpath, f), errors="replace").read()[-3000:]), file=sys.stderr)
    stop_all()
    sys.exit(1)


# the one-time command: a later --hash-file/--secret-file wins over its baked-in paths
r = subprocess.run([init_cmd, "--password-stdin", "--hash-file", hash_file, "--secret-file", secret_file],
                   input=PASSWORD + "\n", capture_output=True, text=True)
if r.returncode != 0:
    die("the init command failed: %s" % r.stderr)

env = dict(json.loads(env_json))
env.update({
    "HOME": home, "HERMES_HOME": hhome, "HERMES_MANAGED_DIR": managed, "TMPDIR": root,
    "HERMES_DASHBOARD_BIN": hermes, "HERMES_DASHBOARD_PORT": str(port),
    "HERMES_DASHBOARD_PASSWORD_FILE": hash_file, "HERMES_DASHBOARD_SECRET_FILE": secret_file,
    "PATH": "/usr/bin:/bin",
})
out = open(os.path.join(root, "dashboard.out"), "w")
dash = subprocess.Popen(["bash", wrapper], env=env, stdout=out, stderr=subprocess.STDOUT, cwd=hhome)
procs.append(dash)


def req(method, path, body=None, cookie=None, host=public_host):
    c = http.client.HTTPConnection("127.0.0.1", port, timeout=30)
    headers = {"Host": host, "X-Forwarded-Proto": "https"}
    if cookie:
        headers["Cookie"] = cookie
    data = None
    if body is not None:
        data = json.dumps(body)
        headers["Content-Type"] = "application/json"
    c.request(method, path, body=data, headers=headers)
    resp = c.getresponse()
    payload = resp.read()
    result = (resp.status, resp.getheaders(), payload)
    c.close()
    return result


deadline = time.time() + 180
while True:
    if dash.poll() is not None:
        die("the dashboard exited early with %s" % dash.returncode)
    try:
        if req("GET", "/api/status")[0] == 200:
            break
    except Exception:
        pass
    if time.time() > deadline:
        die("the dashboard did not answer /api/status")
    time.sleep(1)
print("dashboard up on 127.0.0.1:%d, public host %s" % (port, public_host))

# the login gate: an API call without a session is refused with the login address, a page is
# redirected to /login, and the login page is served
st, hdrs, body = req("GET", "/api/sessions")
if st != 401:
    die("an unauthenticated API call was not refused: %s %r" % (st, body[:200]))
if "login" not in body.decode(errors="replace"):
    die("the 401 does not carry the login address: %r" % body[:200])
st, hdrs, body = req("GET", "/")
loc = dict((k.lower(), v) for k, v in hdrs).get("location", "")
if st not in (302, 303, 307) or "/login" not in loc:
    die("an unauthenticated page request was not sent to /login: %s %r" % (st, loc))
st, hdrs, body = req("GET", "/login")
if st != 200 or b"assword" not in body:
    die("the login page was not served: %s %r" % (st, body[:200]))
st, _, body = req("GET", "/api/auth/providers")
if st != 200 or b"basic" not in body:
    die("the basic password provider is not registered: %s %r" % (st, body[:300]))
print("login gate engaged; basic provider registered")

# a wrong password is refused, the right one accepted and yields a working session
st, _, body = req("POST", "/auth/password-login", {"provider": "basic", "username": cfg["dashboard"]["basic_auth"]["username"], "password": PASSWORD + "x"})
if st != 401:
    die("a wrong password was not refused: %s %r" % (st, body[:200]))
st, _, body = req("POST", "/auth/password-login", {"provider": "basic", "username": "someone-else", "password": PASSWORD})
if st != 401:
    die("a wrong username was not refused: %s %r" % (st, body[:200]))
st, hdrs, body = req("POST", "/auth/password-login", {"provider": "basic", "username": cfg["dashboard"]["basic_auth"]["username"], "password": PASSWORD})
if st != 200:
    die("the right password was not accepted: %s %r" % (st, body[:200]))
cookies = "; ".join(v.split(";")[0] for k, v in hdrs if k.lower() == "set-cookie")
if not cookies:
    die("login set no session cookie")
st, _, body = req("GET", "/api/auth/me", cookie=cookies)
if st != 200:
    die("the session cookie does not authenticate: %s %r" % (st, body[:200]))
print("login: wrong password refused, right password accepted, session works")

# memory-wiki is a dashboard tab (listed before and after login)
for label, ck in (("gate", None), ("session", cookies)):
    st, _, body = req("GET", "/api/dashboard/plugins", cookie=ck)
    if st != 200:
        die("/api/dashboard/plugins (%s): %s %r" % (label, st, body[:200]))
    names = [p.get("name") for p in json.loads(body)]
    if "memory-wiki" not in names:
        die("memory-wiki is not a dashboard tab (%s): %s" % (label, names))
print("memory-wiki listed as a dashboard tab")

if chat_probe:
    import asyncio
    import re

    import websockets

    ANSI = re.compile(r"\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07]*\x07|\x1b[()][0-9A-B]|\x1b[=>]")

    async def drain(ws, seconds, until=None):
        buf = ""
        end = time.time() + seconds
        while time.time() < end:
            try:
                chunk = await asyncio.wait_for(ws.recv(), timeout=1)
            except asyncio.TimeoutError:
                continue
            except websockets.ConnectionClosed as e:
                buf += "\n[closed %s %s]" % (e.rcvd.code if e.rcvd else None, e.rcvd.reason if e.rcvd else None)
                break
            buf += chunk if isinstance(chunk, str) else chunk.decode(errors="replace")
            if until and re.search(until, ANSI.sub("", buf), re.I):
                break
        return ANSI.sub("", buf)

    async def chat():
        st, _, body = req("POST", "/api/auth/ws-ticket", cookie=cookies)
        print("ws-ticket:", st, body[:120])
        ticket = json.loads(body)["ticket"]
        url = "ws://127.0.0.1:%d/api/pty?ticket=%s" % (port, ticket)
        frames = []

        async def pump(ws):
            try:
                async for m in ws:
                    frames.append(m if isinstance(m, str) else m.decode(errors="replace"))
            except websockets.ConnectionClosed:
                frames.append("[closed]")

        async def wait_for(cond, seconds):
            end = time.time() + seconds
            while time.time() < end:
                if cond():
                    return True
                await asyncio.sleep(1)
            return False

        async with websockets.connect(url, origin=public_url, additional_headers={"Host": public_host}, max_size=None, open_timeout=60) as ws:
            task = asyncio.ensure_future(pump(ws))
            await ws.send("\x1b[RESIZE:120;40]")
            ready = await wait_for(lambda: len("".join(frames)) > 2000, 60)
            raw = "".join(frames)
            print("---- chat: PTY output: %d frames, %d chars, ready=%s; text after stripping escapes:\n%s" % (len(frames), len(raw), ready, re.sub(r"\s+", " ", ANSI.sub("", raw))[-800:]))
            n0 = len(seen)
            await ws.send("hello there")
            await asyncio.sleep(1)
            await ws.send("\r")
            got = await wait_for(lambda: len(seen) > n0, 90)
            print("CHAT-MODEL-REQUESTS-AFTER-PROMPT:", len(seen) - n0, "reached=%s" % got)
            await wait_for(lambda: "scripted reply" in ANSI.sub("", "".join(frames)), 30)
            print("CHAT-REPLY-IN-PTY-OUTPUT:", "scripted reply" in ANSI.sub("", "".join(frames)))
            # a command the approval policy asks about (not on the deny list)
            tool_script.append(("terminal", {"command": "rm -rf ./probe-dir"}))
            n1 = len(seen)
            await ws.send("please clean up")
            await asyncio.sleep(1)
            await ws.send("\r")
            await wait_for(lambda: len(seen) > n1, 90)
            await asyncio.sleep(8)
            text = re.sub(r"\s+", " ", ANSI.sub("", "".join(frames)))
            print("APPROVAL-WORDS-IN-PTY-OUTPUT:", bool(re.search(r"approv|allow once|dangerous|deny", text, re.I)))
            print("---- chat: PTY text tail\n" + text[-1200:])
            tools = [m["content"][:300] for r in seen[n1:] for m in r["messages"] if m.get("role") == "tool"]
            print("TOOL-RESULTS-SEEN-BY-MODEL:", tools[-2:])
            await ws.send("y")
            await asyncio.sleep(1)
            await ws.send("\r")
            await asyncio.sleep(10)
            tools = [m["content"][:300] for r in seen[n1:] for m in r["messages"] if m.get("role") == "tool"]
            print("TOOL-RESULTS-AFTER-ANSWER:", tools[-2:])
            task.cancel()

    try:
        asyncio.run(asyncio.wait_for(chat(), timeout=420))
    except BaseException as e:  # exploratory: report, never fail
        print("CHAT-PROBE-ERROR: %r" % (e,))
    upstream.shutdown()
    for dirpath, _, files in os.walk(os.path.join(hhome, "logs")):
        for f in files:
            lines = [l for l in open(os.path.join(dirpath, f), errors="replace") if re.search(r"pty|tui|chat|node|gateway|error|warn", l, re.I)]
            print("---- log %s (filtered)\n%s" % (f, "".join(lines[-40:])))
    print("---- dashboard.out tail\n%s" % open(os.path.join(root, "dashboard.out")).read()[-2500:])

stop_all()
print("ok: dashboard-login")
