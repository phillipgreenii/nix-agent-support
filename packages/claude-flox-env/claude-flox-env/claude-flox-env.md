# claude-flox-env

> Print `export` lines for the flox environment of a checkout, cached per checkout and `manifest.lock`.
> More information: <https://github.com/phillipgreenii/phillipgreenii-nix-agent-support>.

- Print the export lines for the checkout containing the current directory:

`claude-flox-env`

- Print them for another directory:

`claude-flox-env {{/path/to/checkout}}`

- Apply them to the current shell:

`eval "$(claude-flox-env)"`

- Bypass activation (the monorepo's own escape hatch):

`SKIP_ZR_FLOX=1 claude-flox-env`
