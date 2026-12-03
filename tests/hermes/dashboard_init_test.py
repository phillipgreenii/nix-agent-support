"""The dashboard login-file command, run for real in a temp dir against the real hermes plugin.

argv: <init-command>   (the `hermes-dashboard-init-auth` script, whose paths are in the
                        environment variables HASH_FILE and SECRET_FILE it was built with)
Run by checks.<system>.test-hermes-dashboard-init with the package's own Python; HERMES_SITE is
its site-packages.
"""

import os
import site
import stat
import subprocess
import sys

site.addsitedir(os.environ["HERMES_SITE"])
from plugins.dashboard_auth.basic import _verify_password  # noqa: E402

cmd = sys.argv[1]
hash_file, secret_file = os.environ["HASH_FILE"], os.environ["SECRET_FILE"]
pw = "example-password-1"


def run(stdin):
    return subprocess.run([cmd, "--password-stdin"], input=stdin, capture_output=True, text=True)


r = run(pw + "\n")
assert r.returncode == 0, r.stderr
for p in (hash_file, secret_file):
    mode = stat.S_IMODE(os.stat(p).st_mode)
    assert mode == 0o600, "%s has mode %o" % (p, mode)
assert stat.S_IMODE(os.stat(os.path.dirname(hash_file)).st_mode) == 0o700, "parent directory is not 0700"
h = open(hash_file).read().strip()
assert _verify_password(pw, h), "the plugin does not accept the password against the stored hash"
assert not _verify_password(pw + "x", h), "the plugin accepts a wrong password"
assert len(open(secret_file).read().strip()) >= 32, "secret too short"
assert pw not in open(hash_file).read() + open(secret_file).read(), "the plaintext was stored"

before = (open(hash_file).read(), open(secret_file).read())
r = run("another-password\n")
assert r.returncode != 0 and "refusing to overwrite" in r.stderr, (r.returncode, r.stderr)
assert before == (open(hash_file).read(), open(secret_file).read()), "an existing file was overwritten"

# one file present, one missing: still refuses, and creates nothing
os.remove(secret_file)
r = run("another-password\n")
assert r.returncode != 0 and not os.path.exists(secret_file), "created a file next to an existing one"
os.remove(hash_file)
assert run("\n").returncode != 0, "accepted an empty password"
assert not os.path.exists(hash_file) and not os.path.exists(secret_file)
print("dashboard login files ok")
