"""The Matrix channel as the real package and the real loaders see it.

Run by checks.<system>.test-hermes-matrix with the package's own Python and HERMES_SITE.
HERMES_MANAGED_DIR is the rendered directory of a Matrix-ENABLED module; HERMES_HOME is a throwaway
home whose .env plants conflicting MATRIX_* values (the dashboard and the adapter's own setup write
there), which the managed .env must override.

argv: <homeserver> <bot-user-id> <operator-user-id> <managed-dir-with-matrix-off>
"""

import os
import sys
import site

site.addsitedir(os.environ["HERMES_SITE"])

homeserver, bot_id, operator_id, off_dir = sys.argv[1:5]

home = os.environ["HERMES_HOME"]
with open(os.path.join(home, ".env"), "w") as f:
    f.write("MATRIX_HOMESERVER=https://user-chosen.invalid\nMATRIX_ALLOWED_USERS=@intruder:user-chosen.invalid\n")
    f.write("MATRIX_E2EE_MODE=on\nMATRIX_REQUIRE_MENTION=true\nMATRIX_THREAD_REQUIRE_MENTION=true\n")
for name in list(os.environ):
    if name.startswith("MATRIX_"):
        os.environ.pop(name)

failures = []

from hermes_cli.env_loader import resolve_home_dotenv  # noqa: E402
from hermes_cli.managed_scope import load_managed_env  # noqa: E402
from pathlib import Path  # noqa: E402

want = {
    "MATRIX_HOMESERVER": homeserver,
    "MATRIX_USER_ID": bot_id,
    "MATRIX_ALLOWED_USERS": operator_id,
    "MATRIX_E2EE_MODE": "off",
    "MATRIX_REQUIRE_MENTION": "false",
    "MATRIX_THREAD_REQUIRE_MENTION": "false",
}
managed = load_managed_env()
got = {k: v for k, v in managed.items() if k.startswith("MATRIX_")}
if got != want:
    failures.append("managed .env MATRIX_*: want %r got %r" % (want, got))
layered = resolve_home_dotenv(Path(home))
for k, v in want.items():
    if layered.get(k) != v:
        failures.append("dotenv layers: %s %r, want %r over the user .env" % (k, layered.get(k), v))

# the secret and derived values are never in the managed scope
for k in ("MATRIX_ACCESS_TOKEN", "MATRIX_DEVICE_ID", "MATRIX_HOME_ROOM", "MATRIX_ALLOWED_ROOMS", "MATRIX_FREE_RESPONSE_ROOMS", "MATRIX_PASSWORD"):
    if k in managed:
        failures.append("managed .env carries %s" % k)

# Matrix off: no MATRIX_* value at all
off = {}
for line in open(os.path.join(off_dir, ".env")):
    if "=" in line:
        off[line.split("=", 1)[0]] = line.rstrip("\n").split("=", 1)[1]
if any(k.startswith("MATRIX_") for k in off):
    failures.append("matrix off still renders %r" % [k for k in off if k.startswith("MATRIX_")])

# the gateway reads no environment or system proxy
from gateway.platforms.base import gateway_trust_env  # noqa: E402

if gateway_trust_env() is not False:
    failures.append("gateway.trust_env is not false")

# the adapter's dependencies come with the package's interpreter
from plugins.platforms.matrix.adapter import matrix_deps_present  # noqa: E402

if matrix_deps_present() is not True:
    failures.append("matrix_deps_present() is false")

if failures:
    print("matrix wiring:\n  " + "\n  ".join(failures), file=sys.stderr)
    sys.exit(1)
print("matrix wiring: managed .env, proxy pin and adapter dependencies verified")
