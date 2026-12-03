#!/usr/bin/env bash
# Activation of a Hermes home directory (home/programs/hermes). Idempotent.
#
# Environment (all required):
#   HERMES_HOME            the directory Hermes owns; created when missing
#   HERMES_BIN             the hermes executable of the package being activated
#   HERMES_PACKAGE         the package's store path (what "changed" is compared on)
#   HERMES_ACTIVATE_STATE  file recording the last activated package path
#   HERMES_SEED_CONFIG     config.yaml content to seed when the user config is missing
#   HERMES_PLUGINS         one `name=source-directory` per line, copied to HERMES_HOME/plugins
#
# The script creates the directory, seeds config.yaml ONLY when it is missing, and copies the
# plugins into plugins/ (untracked by hermes-home's allow-list `.gitignore`). It never creates,
# overwrites or removes SOUL.md, README.md, .gitignore, .no-bundled-skills, memories/ or
# skills/: those belong to the hermes-home repository.
set -euo pipefail

: "${HERMES_HOME:?}" "${HERMES_BIN:?}" "${HERMES_PACKAGE:?}" "${HERMES_ACTIVATE_STATE:?}"
: "${HERMES_SEED_CONFIG:?}"

existed=0
[ -d "$HERMES_HOME" ] && existed=1
mkdir -p "$HERMES_HOME"

# A changed package path may migrate state.db on its first start, so take a quick backup first.
# An unchanged path skips it. A failed backup keeps the old record so the next activation
# retries, and does not stop the rest of the activation.
recorded=""
[ -f "$HERMES_ACTIVATE_STATE" ] && recorded=$(cat "$HERMES_ACTIVATE_STATE")
if [ "$recorded" != "$HERMES_PACKAGE" ]; then
  backed_up=1
  if [ "$existed" = 1 ] && [ -e "$HERMES_HOME/state.db" ]; then
    if ! HERMES_HOME="$HERMES_HOME" "$HERMES_BIN" backup --quick; then
      echo "hermes: backup --quick failed; will retry on the next activation" >&2
      backed_up=0
    fi
  fi
  if [ "$backed_up" = 1 ]; then
    mkdir -p "$(dirname "$HERMES_ACTIVATE_STATE")"
    printf '%s\n' "$HERMES_PACKAGE" >"$HERMES_ACTIVATE_STATE"
  fi
fi

# User config: seeded once, never overwritten.
if [ ! -e "$HERMES_HOME/config.yaml" ]; then
  cp "$HERMES_SEED_CONFIG" "$HERMES_HOME/config.yaml"
  chmod u+w "$HERMES_HOME/config.yaml"
fi

# Plugins: replaced only when the recorded source differs.
if [ -n "${HERMES_PLUGINS:-}" ]; then
  mkdir -p "$HERMES_HOME/plugins"
  while IFS='=' read -r name src; do
    [ -n "$name" ] || continue
    dest="$HERMES_HOME/plugins/$name"
    if [ -f "$dest/.nix-source" ] && [ "$(cat "$dest/.nix-source")" = "$src" ]; then
      continue
    fi
    tmp="$HERMES_HOME/plugins/.$name.tmp"
    rm -rf "$tmp"
    cp -R "$src" "$tmp"
    chmod -R u+w "$tmp"
    printf '%s\n' "$src" >"$tmp/.nix-source"
    rm -rf "$dest"
    mv "$tmp" "$dest"
  done <<<"$HERMES_PLUGINS"
fi
