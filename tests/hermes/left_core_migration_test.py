"""The left-core migrator's catalog install makes no network attempt with lazy installs off.

Since hermes-agent 1.0.3 the migrator (hermes_cli.left_core_migration) installs formerly bundled
plugins from the plugin catalog at agent/gateway start and on `hermes send`. The managed scope pins
security.allow_lazy_installs = false, which both entry points check before they install anything.

Run by checks.<system>.test-hermes-left-core-migration with the package's own Python and HERMES_SITE
pointing at a site-packages. HERMES_HOME is a throwaway home whose config.yaml carries the
allow_lazy_installs value named by argv[1] (false: the managed scope; true: the negative control,
which MUST fail here, or the check proves nothing). The home uses Home Assistant (HASS_TOKEN), a
row that left core. Every way to reach the network, and the install function itself, is recorded and
refused; each entry point must record nothing.

argv: <allow_lazy_installs: false|true>
"""

import os
import site
import socket
import sys
from pathlib import Path

site.addsitedir(os.environ["HERMES_SITE"])

lazy = sys.argv[1]
assert lazy in ("false", "true"), lazy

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

for name in ("get", "request", "stream"):
    setattr(httpx, name, refuse("httpx." + name))
httpx.Client.send = refuse("httpx.Client.send")
httpx.HTTPTransport.handle_request = refuse("httpx.HTTPTransport")

home = Path(os.environ["HERMES_HOME"])
(home / "config.yaml").write_text("security:\n  allow_lazy_installs: %s\n" % lazy)
os.environ["HASS_TOKEN"] = "test-token"
os.environ["HASS_URL"] = "http://homeassistant.invalid:8123"

# The install itself (git clone, pip) sits behind this one function: record it and refuse.
from hermes_cli import plugins_cmd  # noqa: E402

plugins_cmd.dashboard_install_plugin = refuse("plugins_cmd.dashboard_install_plugin")

# The shipped catalog (the live fetch is patched out) does not list Home Assistant, so the migrator
# would stop at "not in the catalog" before the lazy-install gate. Answer the catalog lookup as if it
# listed the plugin, so the gate is the only thing between the migrator and an install.
from hermes_cli import memory_provider_migration  # noqa: E402

memory_provider_migration.catalog_source = lambda name: name

from hermes_cli.left_core_migration import recover_at_startup, recover_for_platform  # noqa: E402

said = []
failures = []
for label, call in [
    ("recover_at_startup()", lambda: recover_at_startup(say=said.append)),
    ("recover_at_startup(gateway_start=True)", lambda: recover_at_startup(say=said.append, gateway_start=True)),
    ("recover_for_platform('homeassistant')", lambda: recover_for_platform("homeassistant")),
]:
    before = len(attempts)
    try:
        call()
    except Exception as exc:  # the migrator never raises into agent start
        failures.append("%s raised %r" % (label, exc))
    if len(attempts) != before:
        failures.append("%s attempted the network or an install: %s" % (label, attempts[before:]))

if failures:
    print("left-core migrator reaches the network:\n  " + "\n  ".join(failures), file=sys.stderr)
    sys.exit(1)
print("left-core migrator: no install or network attempt with allow_lazy_installs=%s" % lazy)
