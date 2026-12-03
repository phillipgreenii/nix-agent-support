# Claude Code mods: findings guide

The key words MUST, MUST NOT, SHOULD, SHOULD NOT and MAY in this page are to be read as in RFC 2119.

This guide records what the display-layer spikes learned about Claude Code mods (a mod is a plugin
that draws or extends the Claude Code interface through the `$` host facade), so a later agent does
not repeat the spike. The `claude-code-mods` skill points here.

- Claude Code version the findings were observed on: 2.1.314.
- Date of this guide: 2026-11-06 (the spike observations are dated 2026-11-05 unless a finding says
  otherwise).
- Each finding is marked **verified live** (observed on Claude Code 2.1.314) or **docs only** (taken
  from the documentation and the shipped type definitions, not observed). Where a finding mixes the
  two, the sentence that is docs only says so.
- This guide MUST be updated whenever a later phase learns something new. New spike results go under
  "Spike results" at the end.

## F1: the mod status line

Verified live. A mod's `$.ui.status` is one plain-text row per plugin, prefixed by the engine with a
warning glyph and the plugin's manifest `name`. Newlines draw as a replacement glyph; ANSI escapes
show literally; long text is cut with an ellipsis; there is no ordering control; an updated line
moves to the bottom of the mod lines. The `displayName` and `title` manifest keys are ignored.

An empty string does not clear the row: the prefix still draws, a bare "⚠ pgd:". The documented
clear is `$.ui.status(undefined)` (the typings declare `status: (text: string | undefined) => void`
and say `undefined` removes the row). **Verified live 2026-12-03**: the row is removed.

Consequence: the status line is for short, focused alerts only, and one plugin SHOULD own all of
them as one line it fits itself.

## F2: the shell statusLine setting

Verified live. The shell `statusLine` setting accepts only `{ type: "command", command: <string> }`;
`null`, `""` and `{}` are rejected. Corrected on Claude Code 2.1.318: an empty `command` string loads
but still reserves a blank footer row between the input box and the mode line, because the engine
reserves the row whenever `statusLine` is defined at all. The key MUST be absent from
`~/.claude/settings.json` for no shell row to be drawn.

Consequence: the shell line is retired by DELETING the key. The `statusLine` option of the
claude-settings module is tri-state:

| Value                | Effect on `~/.claude/settings.json`                                                                                       |
| -------------------- | ------------------------------------------------------------------------------------------------------------------------- |
| `"remove"` (default) | emits `del(.statusLine)`, so any existing value is removed                                                                |
| an attribute set     | sets `.statusLine` to it                                                                                                  |
| `null`               | no-op: a value already present is left alone (`/statusline` writes the key at runtime, so a scrub-on-null would fight it) |

The shell part scripts and their module are removed. The earlier guidance (set the empty command, no
delete filter needed) is obsolete.

## F3: the band above the prompt

Verified live. The band above the prompt is one site. Two plugins returning their own trees do not
both draw: the first answering plugin wins. A plugin that awaits `next(e)` and nests the result
composes (two stacked rows, both buttons worked). The band supports color, background color, bold,
dim, emoji and Nerd Font glyphs, several rows, and re-wraps with width. The band hook sees the live
width.

Consequence: one plugin owns the band and draws other bundles' rows from pushed data; it also nests
`next(e)` so a band from another plugin is not lost.

## F4: collapsing the band

Verified live. The engine's own collapse control hides the whole band; a plugin's toggle cannot undo
it.

Consequence: an alert MUST NOT live only in the band.

## F5: panes, tabs and modals

Verified live, except where noted. Several panes can be open at once; they become tabs; the last
opened is active. A pane opened `holdToasts` holds every toast until it closes. A modal pane takes
focus; Tab and arrows walk its buttons; Esc and a dismiss button close it. Tabs were tested with two
panes from one plugin; behavior across plugins, and a modal beside the Focus pane, is untested.

Consequence: modals and the Focus pane are panes.

## F6: config, prompt fill and submit

Verified live. `$.config.set({ key: "model", value })` switches the model and the display follows.
There is no effort row. `$.prompt.fill` puts text in the prompt box without sending.
`$.prompt.submit` from a command does not start a turn until the next user input.

Consequence: the model button applies directly; the effort and wrap-up buttons pre-fill the prompt.

## F7: environment variables

Partly verified live. `$.env.set` on fixed string-literal names is visible to later child processes
and to `!` shell commands; a headless run set and unset both a made-up name and `AWS_PROFILE` with
no denial, and an interactive `!` command saw a made-up name. `AWS_PROFILE` was not tried
interactively. A model-run Bash call seeing it was confirmed live 2026-12-03.

Consequence: an assume action can set a fixed list of variables.

## F8: render hook and links

Verified live. A render hook can rewrite assistant-message markdown so ids become links; a click
opened them.

Consequence: transcript links are feasible.

## F9: session usage, measure events and repo

Partly verified live. `$.session.usage()` gives context window at start and, after the first model
response, tokens and percent; it gives rate limits and cost. Only the five-hour limit was seen live;
the seven-day kind and "a whole-point move" are docs only, and the list was empty in one session. A
`session.measure` event fires at start and after each turn and names what changed (verified for
context, rate limits and cost). Effort is readable from the `turn.step` event after the first model
request. `$.session.repo()` gives root, remote and `internal`, plus a `name` that was null in every
run; no branch. `$.session.messages()` entries carry only role, text and tool uses.

Consequence: context, limits, cost, model and effort need no external collector. Session name has no
documented mod source (see F13 for the session registry).

## F10: streaming hooks and plugin-added nouns

Partly verified live. A hook on a streaming event (`turn.step`) MUST be an async generator
delegating with `yield* next(e)`. A method on a plugin-added noun takes exactly one object argument
and returns a Promise (verified live). That only plain data crosses plugin boundaries is docs only,
and a callback across the boundary was not tried. A hook that throws is skipped alone; a failed hot
reload keeps the previous version loaded.

Consequence: the `pgd` noun is data in, Promise out, one object per call. Contributions are data,
not callbacks.

## F11: the recorder and session titles

Verified live (2026-11-05). The recorder (`pg-claude-code-recorder`) indexes transcript
`custom-title` records by session; its `query` command returned them with the session id and time.
The field that holds the title text was not found: `customTitle` was rejected as an unknown field.

Consequence: superseded by F13: session name is read from the session registry, not the recorder.

## F13: the session registry

Observed on Claude Code 2.1.314 (2026-11-06). Undocumented Claude Code state; it MAY change in any
release, so this entry MUST be re-checked on an upgrade. Claude Code keeps one file per running
session, `~/.claude/sessions/<pid>.json`, for headless and interactive sessions alike. Fields:
`sessionId`, `name`, `nameSource` and `nameSince`; a name change rewrites the entry (`name`,
`nameSource`, `formerNames`, `nameSince`). `nameSource` takes `derived` (the name comes from the
working directory), `auto`, `user` (`-n <name>` or a rename) or `collision`. A live `/rename` was not
run. `$.fs.list(dir)` answers the entries of a directory (`name`, `kind`, `size`, `mtimeMs`,
`isLink`).

Consequence: session name is read from the registry entry whose `sessionId` equals `$.session.id()`,
shown when `nameSource` is not `derived`, with no recorder, no `ps` and no transcript read.

## F12: processes, files and invalidation

Partly docs only. `$.process.run` runs a command without a shell (verified live). `$.fs` reads files
(docs only). `$.ui.invalidate` redraws, capped at 10 per second (docs only).

Consequence: file reads and the recorder CLI are the data paths; invalidation is cheap but MUST
still be coalesced.

## F14: the blank line above the input box

### Observation

Verified live on Claude Code 2.1.318 (2026-11-15). A blank line draws between the band and the input
box.

### How it was isolated

The line stays when the band is collapsed with the engine's own `[-]` control. It also stays in a
session started with pgd disabled: `claude --settings '{"enabledPlugins":{"<plugin>@<marketplace>":false}}'`
(the plugin key is the one under `enabledPlugins` in `~/.claude/settings.json`). In that session the
band is gone and the line remains, so no pgd render hook draws it. The band hook adds only label rows
(it adds no spacer, margin or padding), and the alert hook returns `next(e)` untouched.

### Consequence

The engine draws the line. A mod MUST NOT try to remove it, and a later session SHOULD NOT look for
it in `bandHook`. To tell an engine-drawn layout element from a mod-drawn one, start a session with
the plugin disabled as above and compare.

## Open items

These are carried forward from the design and MUST stay here until a spike or a later phase answers
them.

- Whether `$.fs` reads `.git/HEAD` and the `.git` worktree pointer file as expected.
- Whether a contributed button press can run an action (data cannot carry a callback; a command name
  or event may be needed).
- Whether the plugin store is safe under concurrent writers from many sessions, and how fresh one
  session's write is for another.
- What first-class mod telemetry would take. (OTLP over `$.http.fetch` to a non-loopback endpoint is
  allowed under the managed web policy: observed 2026-12-03.)
- Whether a rename can be detected by hooking the built-in `/rename` command, which would let the
  name refresh on demand and not on a timer.
- Whether the `PromptHint` or `SessionMode` sites accept a colored multi-row tree (not needed for
  this design).
- The assume expiry source and whether the four variables suffice, the wrap-up command text, and the
  alert thresholds. The plugin name `pgd` (operator ruling 2026-11-06) is accepted for now and MAY
  change later; bead links are deferred until a target exists.

Verified live on 2026-12-03 (Claude Code 2.1.333, scratch interactive sessions in a private tmux):
`$.ui.status(undefined)` removes the row, a model-run Bash call sees a variable set by `$.env.set`,
cross-plugin pane tabs share one tab strip, OTLP over `$.http.fetch` to a non-loopback https
endpoint is allowed, `reviewDecision` reads `APPROVED` and `REVIEW_REQUIRED` on real PRs, and the
session-mode button draws for drain-beads and wrap-up records.

Still open and needing real use: the 200k marker and limit colors at a real reading of 80 percent or
more (a session over that size). Whether the 5 s session-mode poll redraws in the middle of a long
turn was not isolated.

## Spike results

Entries from the spikes (the OTLP route and the recorder title field) and from later phases are
appended below, newest last. Each entry names the Claude Code version it was observed on and the
date.

### OTLP over http fetch

- result: allowed. A headless run (`claude --plugin-dir <throwaway mod dir> -p "..."`) with a throwaway
  mod whose `session.start` hook called `$.http.fetch` (POST, `content-type: application/json`, a
  minimal OTLP/HTTP JSON body with one gauge) to a loopback-only listener at
  `http://127.0.0.1:<port>/v1/metrics`. The listener received the POST with a parseable JSON body and
  the fetch returned status 200. No policy error was raised.
- version: 2.1.314
- date: 2026-11-06
- consequence: the exporter's `exportMetrics()` MAY post OTLP over `$.http.fetch` to the configured
  `metrics.endpoint`; no emitter command is needed. Only loopback was tested; a non-loopback endpoint
  is still subject to the organization's web policy.

### Clearing the status row

- result: verified live 2026-12-03 on 2.1.333: `undefined` removes the row with no bare prefix
  left. The typings declare `$.ui.status` as
  `(text: string | undefined) => void` and say `undefined` removes the row. An empty string sets an
  empty row, so the engine still draws the prefix: a bare "⚠ pgd:".
- version: typings bundled with 2.1.318
- date: 2026-11-09
- consequence: the `pgd` alert hook calls `$.ui.status(undefined)` when no alert is true, and always
  sends one call on the first render after a load.

### Render hook: strings, images and mermaid fences

Observed 2026-11-10 on Claude Code 2.1.318 (tmux 3.7b). Full note:
`docs/investigations/2026-11-10-mod-render-hook-mermaid-and-images.md`.

- An assistant-message render hook receives the raw markdown as a string (`e.props.text`) and hands
  `next()` a rewritten copy: docs only (read from the mod source). The band hook returns element
  trees (`Box`, `Text`, `Button`); no image or raw-escape component is known from the typings.
  Whether the engine passes a terminal graphics sequence from a render hook through its markdown and
  Ink layers: not observed (a headless `-p` run draws no transcript, so the documented isolated
  mechanism cannot test it).
- tmux and graphics sequences: verified live (tmux 3.7b, private socket, recorded client bytes). A raw
  kitty APC or iTerm2 OSC is never forwarded, with or without `allow-passthrough`; a raw kitty APC
  leaks into the status bar as the pane title. Only a `ESC P tmux; ... ESC \` wrapped sequence (inner
  ESC doubled) is forwarded, and only with `allow-passthrough on`. tmux does not track the image.
  Whether Ghostty (through cmux) draws it: not observed.
- A fence labelled `mermaid` is already protected from link rules by the fence regex (closed, open,
  and tilde fences): verified live through the pgd mod's `rewriteLinks`. A claimer MUST require a
  closed fence before replacing anything, so a half-written fence is not replaced while streaming;
  how often the engine calls the hook mid-stream: not observed.
- nixpkgs `mermaid-cli` builds for darwin but bundles no browser there (`chromium` is Linux only):
  verified live by `nix eval`; render cost not observed.
- A hook can be run in isolation only through `--plugin-dir` headless, or the node harness of
  `test-pgd-mod` (a scratch copy with `.ts` import suffixes and a testing shim), which was used to
  call `rewriteLinks` directly. No documented isolated interactive mechanism exists.

### Driving the real binary against a stub server (transcript links end-to-end)

- result: works. `ANTHROPIC_BASE_URL=http://127.0.0.1:<port>` points the interactive binary at a local
  stub; it sends `HEAD /api/hello` and a streaming `POST /v1/messages?beta=true`, and the stub's fixed
  reply is drawn. Authentication is not an account login: a throwaway `ANTHROPIC_API_KEY` is enough
  when the scratch `CLAUDE_CONFIG_DIR` holds a pre-seeded `.claude.json` (`hasCompletedOnboarding`,
  `theme`, the last 20 characters of the key under `customApiKeyResponses.approved`, and
  `hasTrustDialogAccepted` for the project directory keyed by its real path, `/private/tmp/...` on
  macOS). Without the seed the binary stops at the theme, API-key and trust dialogs. Headless
  `claude -p` needs none of it.
- hyperlinks: under tmux the binary draws `text (url)` unless `FORCE_HYPERLINK=1` is set; with it the
  pane holds `ESC ] 8 ; id=<id> ; <url> ESC \ <text> ESC ] 8 ; ; ESC \` (terminator ESC `\`), which
  `tmux capture-pane -p -e -J` keeps.
- side effects to avoid: the binary starts cloning its official plugin marketplace into the config
  dir in the background (set `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1` and
  `CLAUDE_CODE_DISABLE_OFFICIAL_MARKETPLACE_AUTOINSTALL=1`), and it writes a `tsconfig.json` into a
  plugin directory given to `--plugin-dir` (load a scratch copy).
- version: 2.1.318 (tmux 3.7b)
- date: 2026-11-10
- consequence: the opt-in script `scripts/run-pgd-links-e2e.sh` (`PGD_E2E=1`) asserts the OSC 8 urls
  of the github-pr, jira, file-ref and regex kinds and that code spans carry none. It is not a flake
  check and no hook runs it.

### Telling engine layout from mod layout

- result: a session started with one plugin disabled through `--settings` shows what the engine draws
  alone. Disabling pgd removed the band and left the blank line above the input box (F14), and the
  blank footer row between the input box and the mode line was already gone after the `statusLine`
  key was deleted (F2).
- version: 2.1.318
- date: 2026-11-15
- consequence: before changing a mod to remove a layout gap, reproduce the gap with the mod disabled;
  if it stays, the engine draws it.
