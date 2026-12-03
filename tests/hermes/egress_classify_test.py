"""The egress classifier against fixtures: an allowed host, a disallowed host, a loopback
connection (ignored), a child process, a process outside the Hermes tree, a listening socket.

Run by test-hermes-cron-scripts with a plain Python; the classifier module path is argv[1].
"""

import importlib.util
import json
import os
import sys
import tempfile

spec = importlib.util.spec_from_file_location("egress_classify", sys.argv[1])
ec = importlib.util.module_from_spec(spec)
spec.loader.exec_module(ec)

PS = """\
    1     0 /sbin/launchd
  100     1 /example/bin/python /example/bin/hermes gateway run
  101   100 /example/bin/claude --print
  102   101 /example/bin/node child-of-claude
  200     1 /example/bin/python /example/bin/hermes dashboard --port 9119
  300     1 /example/bin/other-service
  400     1 /usr/bin/hermesctl status
"""

# p = pid, c = command, n = local->remote
LSOF = """\
p100
chermes
n127.0.0.1:51000->127.0.0.1:9119
n10.0.0.5:51001->203.0.113.10:443
n10.0.0.5:51002->203.0.113.99:443
n*:9119
p101
cclaude
n10.0.0.5:51003->203.0.113.10:443
n[::1]:51004->[::1]:8889
n10.0.0.5:51005->198.51.100.7:443
p102
cnode
n10.0.0.5:51006->198.51.100.7:8080
p200
chermes
n[::ffff:127.0.0.1]:1->[::ffff:127.0.0.1]:2
n10.0.0.5:51007->203.0.113.20:443
p300
cother
n10.0.0.5:51008->198.51.100.200:443
p400
chermesctl
n10.0.0.5:51009->198.51.100.201:443
"""

RESOLVE = {
    "forward": {
        "api.example.test": ["203.0.113.10"],
        "models.example.test": ["203.0.113.20"],
    },
    # 198.51.100.7 reverses into a subdomain of an expected host; 203.0.113.99 reverses elsewhere
    "reverse": {
        "198.51.100.7": "edge-1.api.example.test",
        "203.0.113.99": "somewhere.other.test",
    },
}
ALLOW = ["api.example.test", "models.example.test"]

pids = ec.hermes_pids(PS)
assert pids == {100, 101, 102, 200}, pids  # the tree: gateway, claude, its node child, dashboard

flagged, ok = ec.classify(PS, LSOF, ALLOW, ec.Resolver(RESOLVE))
flagged_set = {(p, h) for p, _c, h, _port in flagged}
ok_set = {(p, h) for p, _c, h, _port in ok}

# flagged: a disallowed address with an unrelated reverse name
assert (100, "203.0.113.99") in flagged_set, flagged
# allowed: forward-resolved address, reverse-name subdomain (also for a child of claude), second host
assert (100, "203.0.113.10") in ok_set, ok
assert (101, "203.0.113.10") in ok_set, ok
assert (101, "198.51.100.7") in ok_set, ok
assert (102, "198.51.100.7") in ok_set, ok
assert (200, "203.0.113.20") in ok_set, ok
# nothing else is flagged: loopback (v4, v6, v4-mapped), listeners, and processes outside the tree
assert flagged_set == {(100, "203.0.113.99")}, flagged_set
for p, h in list(flagged_set) + list(ok_set):
    assert p in {100, 101, 102, 200}, (p, h)
    assert not h.startswith("127.") and h != "::1", h

# the command line: one FLAGGED line, exit 0
with tempfile.TemporaryDirectory() as d:
    for name, text in (("ps", PS), ("lsof", LSOF)):
        open(os.path.join(d, name), "w").write(text)
    mp = os.path.join(d, "map.json")
    json.dump(RESOLVE, open(mp, "w"))
    import io, contextlib

    buf = io.StringIO()
    with contextlib.redirect_stdout(buf):
        rc = ec.main(["--ps", d + "/ps", "--lsof", d + "/lsof", "--resolve-map", mp, "--list",
                      "--allow", "api.example.test", "--allow", "models.example.test"])
    assert rc == 0
    lines = buf.getvalue().splitlines()
    assert [l for l in lines if l.startswith("FLAGGED")] == [
        "FLAGGED pid=100 cmd=hermes remote=203.0.113.99:443"
    ], lines
    assert sum(l.startswith("ALLOWED") for l in lines) == 5, lines

# with no allowed host everything non-loopback in the tree is flagged
flagged, ok = ec.classify(PS, LSOF, [], ec.Resolver(RESOLVE))
assert not ok and len(flagged) == 6, (flagged, ok)
print("egress classifier ok")
