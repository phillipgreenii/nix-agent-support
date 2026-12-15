"""Create the Hermes dashboard's login files: the password hash and the session secret.

The hash is computed with the dashboard plugin's own `hash_password`, so the plugin verifies it.
Every file is created with mode 0600 (and a 0700 parent directory when it has to be made).

Modes:
  (default)     ask for the password twice (or read it with --password-stdin); never overwrites:
                an existing file stops the command before anything is asked or written.
  --check       read-only report of which credential files exist; exit 0 when both the hash and
                the session-secret file exist, 3 otherwise (one `missing:<name>` line per file).
  --unattended  generate a random password (CSPRNG), write the hash, the session secret and the
                plaintext to the 0600 password file (default: `dashboard-password` next to the hash
                file) and print only that file's path, never the password. Never overwrites: with
                both credential files present it does nothing (exit 0); with only some present or
                the password file present it refuses (exit 1).
  --rotate      generate a new random password and replace the hash and the password file
                atomically (the session secret is kept; it is created when missing). Prints only
                the password file's path. The dashboard reads the hash at start, so restart it.

Run by `hermes-dashboard-init-auth` with the hermes package's own Python (HERMES_SITE is the
site-packages that holds `plugins/`).

usage: dashboard_auth_init.py --hash-file PATH --secret-file PATH [--password-file PATH]
       [--password-stdin | --check | --unattended | --rotate]
"""

import argparse
import base64
import getpass
import os
import secrets
import site
import sys

site.addsitedir(os.environ["HERMES_SITE"])


def write_new(path, value):
    """Create `path` with mode 0600; fails when it exists."""
    os.makedirs(os.path.dirname(os.path.abspath(path)), mode=0o700, exist_ok=True)
    fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    with os.fdopen(fd, "w") as f:
        f.write(value + "\n")
    print("created %s (mode 0600)" % path)


def replace_atomic(path, value):
    """Replace `path` (or create it) with mode 0600 through a temp file in the same directory."""
    parent = os.path.dirname(os.path.abspath(path))
    os.makedirs(parent, mode=0o700, exist_ok=True)
    tmp = os.path.join(parent, ".%s.%d.tmp" % (os.path.basename(path), os.getpid()))
    fd = os.open(tmp, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    try:
        with os.fdopen(fd, "w") as f:
            f.write(value + "\n")
        os.replace(tmp, path)
    except BaseException:
        if os.path.lexists(tmp):
            os.remove(tmp)
        raise
    os.chmod(path, 0o600)


def new_secret():
    return base64.b64encode(secrets.token_bytes(32)).decode()


def main(argv):
    ap = argparse.ArgumentParser()
    ap.add_argument("--hash-file", required=True)
    ap.add_argument("--secret-file", required=True)
    ap.add_argument("--password-file", help="plaintext file for --unattended/--rotate (default: dashboard-password next to the hash file)")
    mode = ap.add_mutually_exclusive_group()
    mode.add_argument("--password-stdin", action="store_true", help="read the password from the first line of stdin")
    mode.add_argument("--check", action="store_true", help="report whether the hash and secret files exist; exit 0 or 3")
    mode.add_argument("--unattended", action="store_true", help="generate a random password into a 0600 file; never overwrite")
    mode.add_argument("--rotate", action="store_true", help="replace the password and hash with a new random password")
    args = ap.parse_args(argv)
    password_file = args.password_file or os.path.join(os.path.dirname(os.path.abspath(args.hash_file)), "dashboard-password")

    if args.check:
        missing = [(n, p) for n, p in (("hash-file", args.hash_file), ("secret-file", args.secret_file)) if not os.path.lexists(p)]
        for n, p in missing:
            print("missing:%s %s" % (n, p))
        if not missing:
            print("present: hash-file and secret-file")
        return 3 if missing else 0

    if args.unattended or args.rotate:
        from plugins.dashboard_auth.basic import hash_password

        if args.unattended:
            existing = [p for p in (args.hash_file, args.secret_file, password_file) if os.path.lexists(p)]
            if os.path.lexists(args.hash_file) and os.path.lexists(args.secret_file):
                print("already present: %s and %s; nothing to do" % (args.hash_file, args.secret_file))
                return 0
            if existing:
                print("refusing to overwrite: %s already exists (use --rotate to replace the password)" % ", ".join(existing), file=sys.stderr)
                return 1
        elif not (os.path.lexists(args.hash_file) or os.path.lexists(password_file)) and not os.path.lexists(args.secret_file):
            print("nothing to rotate: no credential files exist (run with --unattended first)", file=sys.stderr)
            return 1
        password = secrets.token_urlsafe(24)
        if args.unattended:
            write_new(args.hash_file, hash_password(password))
            write_new(args.secret_file, new_secret())
            write_new(password_file, password)
        else:
            replace_atomic(password_file, password)
            replace_atomic(args.hash_file, hash_password(password))
            if not os.path.lexists(args.secret_file):
                write_new(args.secret_file, new_secret())
            print("rotated: new password in %s (mode 0600)" % password_file)
        print("password file: %s" % password_file)
        return 0

    existing = [p for p in (args.hash_file, args.secret_file) if os.path.lexists(p)]
    if existing:
        print("refusing to overwrite: %s already exists (use --rotate to replace the password)" % ", ".join(existing), file=sys.stderr)
        return 1

    if args.password_stdin:
        password = sys.stdin.readline().rstrip("\n")
    else:
        password = getpass.getpass("Dashboard password: ")
        if getpass.getpass("Repeat: ") != password:
            print("the two passwords differ", file=sys.stderr)
            return 1
    if not password:
        print("the password is empty", file=sys.stderr)
        return 1

    from plugins.dashboard_auth.basic import hash_password

    write_new(args.hash_file, hash_password(password))
    write_new(args.secret_file, new_secret())
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
