# pgd alert row

The alert row (`alerts.ts`) is the status-line row the engine prefixes with the plugin name,
`pgd`. `fitAlerts` fits it to the width itself and drops the lowest-priority items first.

- Width source: a pass-through `ui.render` hook on `PromptHint` records `e.viewport.columns`,
  then sets the row with `$.ui.status`. The band hook is not used, because the engine may
  collapse the band. That `PromptHint` keeps drawing while the band is collapsed is UNVERIFIED
  until the live collapse check; if it does not, the site is the one line to change in
  `registerAlertHooks`. With no width read the row is unfitted and the engine's own ellipsis
  applies.
- Items, highest priority first: wrapping up 100, dolt unavailable 80, rate limit near cap 70,
  dolt slow 65, `context N%` 60 (percent at or above `contextAlert`), `context over 200k` 55 (the context holds
  200_000 tokens or more, the same condition as the band's `(!)` marker), login expired 50. The
  items state only true conditions; an unknown token count never raises `context over 200k`.
- Dolt probe: `bd -C <session directory> dolt test` with a 5 second timeout, at most every 30
  seconds, defined only while `components.beads` is on. Each run is classified by exit code and
  output text: ok, refused ("Connection failed"), timeout (the run was rejected for time), none (no
  beads workspace for the directory: no alert, not a sample) and unknown (any other result: logged
  and counted in `pgd_fetch_errors_total`, never a sample). The row shows `dolt unavailable` after
  two refused runs in a row (a success clears it) and `dolt slow` when at least three of the last
  six samples, no older than five minutes, are timeouts; one timeout never alerts, and unavailable
  hides slow. The window is per session and in memory; the cached value is only the derived state
  (`ok`, `unavailable`, `slow` or `none`), shared across sessions in the same directory. The probe
  never rejects, so the source layer's failure backoff does not stretch the 30 second sampling.

## Components

`components.ts` registers a component only when its flag is true: `beads`, `prStatus`,
`sessionMode`, `modelEffort`, `focus`, `sessionName`, `assume` and `links`. The Info and Context
modals and the Wrap up button have no flag and follow `enable` alone. The Home Manager module
(`home/programs/pgd/default.nix`) exposes the same eight flags under
`phillipgreenii.programs.pgd.components`.

## The `pgd.put` contract

`pgd-noun.ts` adds the `pgd` noun to `$` (data in, Promise out, no callback).

- `put({ id, surface, priority, text, color?, ttlMs?, url? })`: `id` is a non-empty string,
  `surface` MUST be `alert` or `focus`, `priority` a finite number, `text` a string, `ttlMs` a
  positive number. Only a `focus` contribution MAY carry a `url`. An invalid field rejects with
  `pgd.put: invalid <field>: <why>`.
- `remove({ id })` drops the contribution.
- A put with an existing `id` replaces it. `ttlMs` expires the item and the display redraws.
  `contributions.ts` lists a surface by larger `priority` first, then earlier put first.
- With `enable` false, or a `focus` put while `components.focus` is false, the call resolves and
  stores nothing.
