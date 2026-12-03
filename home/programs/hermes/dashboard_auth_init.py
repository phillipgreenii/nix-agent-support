"""Create the Hermes dashboard's login files: the password hash and the session secret.

The hash is computed with the dashboard plugin's own `hash_password`, so the plugin verifies it.
Both files are created with mode 0600 (and a 0700 parent directory when it has to be made);
neither is ever overwritten: an existing file stops the command before anything is asked or written.

Run by `hermes-dashboard-init-auth` with the hermes package's own Python (HERMES_SITE is the
site-packages that holds `plugins/`).

usage: dashboard_auth_init.py --hash-file PATH --secret-file PATH [--password-stdin]
"""

import argparse
import base64
import getpass
import os
import secrets
import site
import sys

site.addsitedir(os.environ["HERMES_SITE"])


def main(argv):
    ap = argparse.ArgumentParser()
    ap.add_argument("--hash-file", required=True)
    ap.add_argument("--secret-file", required=True)
    ap.add_argument("--password-stdin", action="store_true", help="read the password from the first line of stdin")
    args = ap.parse_args(argv)

    existing = [p for p in (args.hash_file, args.secret_file) if os.path.lexists(p)]
    if existing:
        print("refusing to overwrite: %s already exists (remove it yourself to rotate)" % ", ".join(existing), file=sys.stderr)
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

    values = {
        args.hash_file: hash_password(password),
        args.secret_file: base64.b64encode(secrets.token_bytes(32)).decode(),
    }
    for path, value in values.items():
        parent = os.path.dirname(os.path.abspath(path))
        os.makedirs(parent, mode=0o700, exist_ok=True)
        fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
        with os.fdopen(fd, "w") as f:
            f.write(value + "\n")
        print("created %s (mode 0600)" % path)
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
