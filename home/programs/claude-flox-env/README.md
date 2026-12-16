# claude-flox-env

Runs every Claude Code Bash command inside the flox environment of the checkout
the command runs in, and fails the command loudly when activation fails.

## Rulings

Operator rulings (Phillip, 2026-12-15, verbatim):

- "i agree that interactive agents should enable flox if it is there."
- "any agent working againt the monorepo should activate flox for the worktree for
  which they are working. direnv is setup for humans to always use it. i'm not
  sure if using it or some other solution is best for agents, but we need to
  ensure the proper envar and tooling is configured and flox does that for most
  everything."
- "if flox fails, then that should be a large and loud failure. not having flox
  isn't a good state to be in."

## Interactive sessions

This module covers interactive Claude Code sessions. Autonomous roles get the same
activation from the pg-router role path; this module only registers the
interactive one.

## How it works

```mermaid
flowchart TD
  S["SessionStart hook"] -->|"writes one line"| E["the hook's own CLAUDE_ENV_FILE: . prelude"]
  E --> P["prelude, sourced before every Bash command"]
  P --> H["claude-flox-env helper for the command's PWD"]
  H -->|"no .flox, SKIP_ZR_FLOX=1, or already active"| N["prints nothing"]
  H -->|"cache hit"| C["print cached export lines"]
  H -->|"cache miss"| A["flox -q activate -d top -- env -0"]
  A -->|"ok"| W["write cache atomically, print"]
  A -->|"fails"| F["stderr: zr-flox: flox activate failed; shell exits non-zero"]
```

- The helper finds the git top level of the directory, and acts only when
  `.flox/env/manifest.toml` exists there.
- The export lines are cached per top level and the hash of `manifest.lock`
  (`${XDG_CACHE_HOME:-~/.cache}/claude-flox-env`, override with
  `CLAUDE_FLOX_ENV_CACHE_DIR`), so returning to a worktree is a cache read and a
  lock change reactivates.
- The environment is computed from a base with any inherited flox activation
  removed (`FLOX_*`, `_FLOX_*`, flox `PATH` entries); `PWD`, `OLDPWD`, `SHLVL` and
  `_` are skipped.
- Nothing is applied outside a flox checkout, so a `cd` out of one leaves no
  sticky environment behind.
- `SKIP_ZR_FLOX=1` bypasses it (the monorepo's own `.envrc` honors the same
  switch).

## Registration

The hook is a standalone `hooks.SessionStart` entry in `~/.claude/settings.json`
(written by a home-manager activation step, removed when the module is disabled),
not a claude-hook-router delegate: the router strips `CLAUDE_ENV_FILE` from
delegates and handles no SessionStart event. Claude Code gives each hook its own
env file, so the entry does not collide with other SessionStart hooks.

```nix
phillipgreenii.programs.claude-flox-env.enable = true;
```

Tests: `checks.<system>.test-claude-flox-env` (bats, fake flox, fixture checkouts,
the prelude under bash and zsh).
