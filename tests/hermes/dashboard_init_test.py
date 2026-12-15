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

# ---- --check, --unattended, --rotate -------------------------------------------------------
pw_file = os.path.join(os.path.dirname(hash_file), "dashboard-password")


def snapshot():
    out = {}
    for d, _, fs in os.walk(os.path.dirname(hash_file)):
        for f in fs:
            p = os.path.join(d, f)
            out[p] = (open(p).read(), os.stat(p).st_mtime_ns, stat.S_IMODE(os.stat(p).st_mode))
    return out


def mode(p):
    return stat.S_IMODE(os.stat(p).st_mode)


def no_leak(r, *secrets_):
    for s in secrets_:
        assert s not in r.stdout + r.stderr, "a password reached stdout or stderr"


def runf(*flags):
    return subprocess.run([cmd, *flags], capture_output=True, text=True, stdin=subprocess.DEVNULL)


# --check on an empty state: exit 3, names both files, creates nothing
snap = snapshot()
r = runf("--check")
assert r.returncode == 3 and "missing:hash-file" in r.stdout and "missing:secret-file" in r.stdout, (r.returncode, r.stdout)
assert snap == snapshot() == {}, "--check created something"

# --unattended creates all three files 0600, reports the path, never prints the password
r = runf("--unattended")
assert r.returncode == 0, r.stderr
assert pw_file in r.stdout, "the password file path is not reported"
for p in (hash_file, secret_file, pw_file):
    assert mode(p) == 0o600, "%s has mode %o" % (p, mode(p))
gen = open(pw_file).read().strip()
assert len(gen) >= 24 and gen not in ("admin", "password", "hermes"), "weak or fixed password"
no_leak(r, gen)
assert _verify_password(gen, open(hash_file).read().strip()), "the plugin does not accept the generated password"

# --check is read-only and reports success
snap = snapshot()
r = runf("--check")
assert r.returncode == 0, (r.returncode, r.stdout)
no_leak(r, gen)
assert snap == snapshot(), "--check changed a file"

# --unattended never overwrites: with everything present it is a no-op (exit 0); partial state refuses
r = runf("--unattended")
assert r.returncode == 0 and snap == snapshot(), "--unattended touched existing files"
no_leak(r, gen)
os.remove(secret_file)
snap = snapshot()
r = runf("--unattended")
assert r.returncode != 0 and "refusing to overwrite" in r.stderr and snap == snapshot(), (r.returncode, r.stderr)
no_leak(r, gen)
r = runf("--check")
assert r.returncode == 3 and "missing:secret-file" in r.stdout

# --rotate replaces the password and the hash, keeps 0600, recreates the missing secret, never prints it
r = runf("--rotate")
assert r.returncode == 0, r.stderr
new = open(pw_file).read().strip()
assert new != gen and len(new) >= 24, "the password was not replaced"
no_leak(r, gen, new)
assert pw_file in r.stdout
h = open(hash_file).read().strip()
assert _verify_password(new, h) and not _verify_password(gen, h), "the hash does not match the new password only"
for p in (hash_file, secret_file, pw_file):
    assert mode(p) == 0o600, "%s has mode %o after --rotate" % (p, mode(p))
leftovers = [f for f in os.listdir(os.path.dirname(hash_file)) if f.endswith(".tmp")]
assert not leftovers, leftovers
secret_before = open(secret_file).read()
assert runf("--rotate").returncode == 0 and open(secret_file).read() == secret_before, "--rotate changed the session secret"

# the password never appears in the argument list of the command: flags carry no value
assert "--password" not in " ".join(sys.argv), "a password was passed in argv"

# --rotate with no credentials at all refuses
for p in (hash_file, secret_file, pw_file):
    os.remove(p)
r = runf("--rotate")
assert r.returncode != 0 and not os.path.exists(hash_file), (r.returncode, r.stderr)
print("dashboard login files ok")
