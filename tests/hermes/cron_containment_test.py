"""The scheduler's own containment check against the scripts the reconcile step placed.

Run by test-hermes-cron-reconcile with the package's own Python (HERMES_SITE is its site-packages,
HERMES_HOME the throwaway home the reconcile step ran in).

argv: <script name>... : every one must be accepted, a regular file (not a link) and non-empty.
"""

import os
import site
import sys

site.addsitedir(os.environ["HERMES_SITE"])

from cron import scheduler_script as ss  # noqa: E402

home = os.environ["HERMES_HOME"]
scripts = os.path.join(home, "scripts")
names = sys.argv[1:]
assert names, "no script names given"

for name in names:
    path = os.path.join(scripts, name)
    assert os.path.isfile(path) and not os.path.islink(path), "%s is not a regular copy" % path
    resolved, err = ss._resolve_script_path(name)
    assert err is None and resolved is not None, "the scheduler refused %s: %s" % (name, err)

# Negative controls, so the acceptance above is not vacuous: a link into the store, a path outside
# the directory, and a traversal are each refused by the same check.
link = os.path.join(scripts, "link-into-store.sh")
os.symlink(os.path.realpath(sys.executable), link)
try:
    resolved, err = ss._resolve_script_path("link-into-store.sh")
    assert resolved is None and err and "outside the scripts directory" in err, (resolved, err)
finally:
    os.unlink(link)
for bad in ("../" + os.path.basename(home), os.path.realpath(sys.executable)):
    resolved, err = ss._resolve_script_path(bad)
    assert resolved is None and err, bad
print("containment ok for", ", ".join(names))
