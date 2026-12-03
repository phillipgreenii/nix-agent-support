"""Print the bundled plugin keys of the installed Hermes, one `<key> <kind>` per line.

Not a check: the generator of the backend disable list in home/programs/hermes/policy.nix and of
tests/hermes/expected_plugins.json. Run it with the package's own Python:

  HERMES_SITE=<unwrapped>/<sitePackages> HERMES_HOME=$(mktemp -d) python3 dump_plugin_keys.py

The keys are the loader's own (hermes_cli.plugins_discovery.manifest_key), the same strings
`plugins.disabled` is matched against. Plugin-category directories the loader scans separately
(memory, context_engine, cron_providers, config_backends, computer_use) and the model-providers
directory are listed by plugins_test.py's set check.
"""

import os
import site

site.addsitedir(os.environ["HERMES_SITE"])

from hermes_cli.plugins_discovery import collect_directory_manifests, manifest_key  # noqa: E402

for manifest in collect_directory_manifests():
    if manifest.source == "bundled":
        print(manifest_key(manifest), manifest.kind)
