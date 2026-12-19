"""The live plugin-catalog fetch makes no network call (home/programs/hermes/package.nix).

Run by checks.<system>.test-hermes-no-live-catalog with the package's own Python and HERMES_SITE
pointing at a site-packages: the patched package's (must pass) and the unpatched one's (the
negative control: must fail). HERMES_HOME is a throwaway home with no catalog cache.

Every way the module could reach the network is recorded and refused: httpx's top-level get,
stream and client entry points, its transports, the module's own download helper, and socket connect/getaddrinfo. Each public entry point that reaches
fetch_live_catalog is called, with and without force, and the result must be the no-live-data
answer (None, or an empty removed list) with nothing recorded.

argv: (none)
"""

import os
import site
import socket
import sys

site.addsitedir(os.environ["HERMES_SITE"])

attempts = []


def refuse(what):
    def _refuse(*args, **kwargs):
        attempts.append(what)
        raise OSError("network refused by the test: %s" % what)

    return _refuse


socket.socket.connect = refuse("socket.connect")
socket.socket.connect_ex = refuse("socket.connect_ex")
socket.create_connection = refuse("socket.create_connection")
socket.getaddrinfo = refuse("socket.getaddrinfo")

import httpx  # noqa: E402

httpx.get = refuse("httpx.get")
httpx.request = refuse("httpx.request")
# The fetch streams its body (httpx.stream, the download helper), so the client-level entry points
# are recorded too: a client built before any transport is reached is already an attempt.
httpx.stream = refuse("httpx.stream")
httpx.Client.send = refuse("httpx.Client.send")
httpx.Client.stream = refuse("httpx.Client.stream")
httpx.HTTPTransport.handle_request = refuse("httpx.HTTPTransport")
httpx.AsyncHTTPTransport.handle_async_request = refuse("httpx.AsyncHTTPTransport")

from hermes_cli import plugin_catalog  # noqa: E402

plugin_catalog._download_live_catalog = refuse("plugin_catalog._download_live_catalog")

cache = plugin_catalog._live_cache_path()
assert not cache.exists(), "fixture home already holds a catalog cache: %s" % cache

failures = []
for label, call, want in [
    ("fetch_live_catalog()", lambda: plugin_catalog.fetch_live_catalog(), None),
    ("fetch_live_catalog(force=True)", lambda: plugin_catalog.fetch_live_catalog(force=True), None),
    ("live_removed_list()", plugin_catalog.live_removed_list, []),
]:
    before = len(attempts)
    try:
        got = call()
    except Exception as exc:  # the real function swallows every error, so any raise is a finding
        failures.append("%s raised %r" % (label, exc))
        continue
    if got != want:
        failures.append("%s returned %r, want %r" % (label, got, want))
    if len(attempts) != before:
        failures.append("%s attempted the network: %s" % (label, attempts[before:]))

# the dashboard's own path into the catalog: it must answer, from the shipped catalog only
before = len(attempts)
try:
    plugin_catalog.resolved_removed_entries()
    plugin_catalog.load_catalog_live()
except Exception as exc:
    failures.append("dashboard catalog path raised %r" % (exc,))
if len(attempts) != before:
    failures.append("dashboard catalog path attempted the network: %s" % attempts[before:])

if cache.exists():
    failures.append("a live catalog cache was written: %s" % cache)

if failures:
    print("live plugin catalog reaches the network:\n  " + "\n  ".join(failures), file=sys.stderr)
    sys.exit(1)
print("live plugin catalog: no network attempt from %d entry points" % 5)
