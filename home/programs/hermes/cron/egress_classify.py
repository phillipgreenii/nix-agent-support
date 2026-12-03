"""Classifier for the egress check: flags non-loopback connections of the Hermes processes.

    python3 -I egress_classify.py --ps FILE --lsof FILE --allow HOST [--allow HOST ...]
                                  [--resolve-map FILE] [--list]

  --ps     `ps -axo pid=,ppid=,command=` output. The Hermes processes are the ones whose command
           line is `hermes gateway ...` or `hermes dashboard ...`, plus every descendant (the
           `claude` children the DirectSDK plugin spawns).
  --lsof   `lsof -nP -iTCP -sTCP:ESTABLISHED -F pcn` output (p = pid, c = command, n = name,
           `local->remote`).
  --allow  an expected host name (or address); repeatable. A connection is allowed when its remote
           address is one of the addresses the name resolves to, or when the address's reverse name
           is the host or a subdomain of it, or when the remote is that name itself.
  --resolve-map  a JSON file {"forward": {host: [address]}, "reverse": {address: host}} used instead
           of live name resolution (the unit test supplies it; nothing in it is queried live).
  --list   also print the allowed non-loopback connections (as `ALLOWED ...` lines).

Output: one `FLAGGED pid=<pid> cmd=<command> remote=<host>:<port>` line per connection outside the
expected set. Loopback connections are ignored. Always exits 0 on well-formed input.
"""

import argparse
import ipaddress
import json
import re
import socket
import sys

ROOT_RE = re.compile(r"\bhermes\S*\s+(gateway|dashboard)\b")


def hermes_pids(ps_text):
    children = {}
    roots = set()
    for line in ps_text.splitlines():
        parts = line.split(None, 2)
        if len(parts) < 2 or not (parts[0].isdigit() and parts[1].isdigit()):
            continue
        pid, ppid = int(parts[0]), int(parts[1])
        children.setdefault(ppid, []).append(pid)
        if len(parts) == 3 and ROOT_RE.search(parts[2]):
            roots.add(pid)
    found = set()
    stack = list(roots)
    while stack:
        pid = stack.pop()
        if pid in found:
            continue
        found.add(pid)
        stack.extend(children.get(pid, []))
    return found


def connections(lsof_text):
    """(pid, command, remote host, remote port) for every established connection."""
    pid = None
    cmd = ""
    for line in lsof_text.splitlines():
        if not line:
            continue
        tag, value = line[0], line[1:]
        if tag == "p":
            pid = int(value) if value.isdigit() else None
            cmd = ""
        elif tag == "c":
            cmd = value
        elif tag == "n" and pid is not None and "->" in value:
            remote = value.split("->", 1)[1]
            remote = re.sub(r"\s*\(.*\)$", "", remote)
            host, _, port = remote.rpartition(":")
            yield pid, cmd, host.strip("[]"), port


def is_loopback(host):
    if host == "localhost":
        return True
    try:
        addr = ipaddress.ip_address(host)
    except ValueError:
        return False
    if addr.version == 6 and addr.ipv4_mapped is not None:
        addr = addr.ipv4_mapped
    return addr.is_loopback


class Resolver:
    def __init__(self, resolve_map=None):
        self.map = resolve_map

    def forward(self, host):
        if self.map is not None:
            return set(self.map.get("forward", {}).get(host, []))
        try:
            return {i[4][0] for i in socket.getaddrinfo(host, None)}
        except OSError:
            return set()

    def reverse(self, address):
        if self.map is not None:
            return self.map.get("reverse", {}).get(address)
        try:
            return socket.gethostbyaddr(address)[0]
        except OSError:
            return None


def allowed(host, allow, resolver):
    for name in allow:
        if host == name:
            return True
        if host in resolver.forward(name):
            return True
        rev = resolver.reverse(host)
        if rev and (rev == name or rev.endswith("." + name)):
            return True
    return False


def classify(ps_text, lsof_text, allow, resolver):
    """Returns (flagged, allowed_list), each a list of (pid, command, host, port)."""
    pids = hermes_pids(ps_text)
    flagged, ok = [], []
    for pid, cmd, host, port in connections(lsof_text):
        if pid not in pids or is_loopback(host):
            continue
        (ok if allowed(host, allow, resolver) else flagged).append((pid, cmd, host, port))
    return flagged, ok


def main(argv):
    ap = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    ap.add_argument("--ps", required=True)
    ap.add_argument("--lsof", required=True)
    ap.add_argument("--allow", action="append", default=[])
    ap.add_argument("--resolve-map")
    ap.add_argument("--list", action="store_true")
    args = ap.parse_args(argv)
    resolve_map = None
    if args.resolve_map:
        with open(args.resolve_map) as f:
            resolve_map = json.load(f)
    with open(args.ps) as f:
        ps_text = f.read()
    with open(args.lsof) as f:
        lsof_text = f.read()
    flagged, ok = classify(ps_text, lsof_text, args.allow, Resolver(resolve_map))
    for pid, cmd, host, port in flagged:
        print("FLAGGED pid=%d cmd=%s remote=%s:%s" % (pid, cmd, host, port))
    if args.list:
        for pid, cmd, host, port in ok:
            print("ALLOWED pid=%d cmd=%s remote=%s:%s" % (pid, cmd, host, port))
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
