"""The effective monitoring.install_id after activation, read through Hermes's own loader.

Run by checks.<system>.test-hermes-activation with the package's own Python (HERMES_SITE is its
site-packages). The activation script ran twice and the real `hermes` ran in between; the user
config Hermes owns must not have grown an install id, and the loader must still return the
configured one.

argv: <configured-install-id>
"""

import os
import site
import sys

site.addsitedir(os.environ["HERMES_SITE"])

want = sys.argv[1]

from hermes_cli.config import load_config  # noqa: E402

for attempt in (1, 2):
    got = load_config()["monitoring"]["install_id"]
    assert got == want, "load %d: install_id %r, want %r" % (attempt, got, want)

user = open(os.path.join(os.environ["HERMES_HOME"], "config.yaml")).read()
assert "install_id" not in user, "the user config grew an install_id:\n" + user
print("install_id stable:", want)
