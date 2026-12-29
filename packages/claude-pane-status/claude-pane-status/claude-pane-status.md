# claude-pane-status

> Print a tmux status label for the Claude Code sessions in a tmux window: red when a session waits on you, yellow when idle, green when working.
> More information: <https://github.com/phillipgreenii/phillipgreenii-nix-agent-support>.

- Print the label for one tmux window (empty when it has no Claude session):

`claude-pane-status --window {{@3}}`

- Use it in a tmux window-list entry:

`#(claude-pane-status --window #{window_id})`

- Read a different registry directory and cache the scan for 10 seconds:

`claude-pane-status --window {{@3}} --registry-dir {{path/to/sessions}} --ttl {{10}}`

- Override a colour or glyph:

`CPS_COLOR_WAITING={{#ff0000}} CPS_GLYPH_WAITING={{!}} claude-pane-status --window {{@3}}`
