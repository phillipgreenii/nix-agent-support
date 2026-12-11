# bd-reconcile-types

> Register declared custom bead types in one tracker by reconciling its `types.custom` value. Writes only when a declared type is missing; every failure is a warning with exit 0.
> More information: <https://github.com/phillipgreenii/phillipgreenii-nix-agent-support>.

- Declare one type for a tracker:

`bd-reconcile-types --bd-dir {{/path/to/tracker/root}} --type {{support-request}}`

- Declare several types at once:

`bd-reconcile-types --bd-dir {{/path/to/tracker/root}} --type {{handoff}} --type {{support-request}}`

- Run a specific bd executable instead of the one on PATH:

`bd-reconcile-types --bd-dir {{/path/to/tracker/root}} --type {{handoff}} --bd {{/path/to/bd}}`

- First stdout line, one of three outcomes with exit 0 (`outcome=usage` with exit 2 is a bad invocation only):

`outcome=unchanged types=<csv>` nothing to write; `outcome=written types=<csv> added=<csv>` the union was written; `outcome=warned reason=<word>` it could not reconcile (`bd-missing`, `root-missing`, `read-failed`, `write-failed`, `type-lost`), with a warning on stderr
