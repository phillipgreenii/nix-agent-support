# Hermes Agent (`phillipgreenii.programs.hermes`)

The package, its managed-scope policy, the gateway agent and the optional dashboard agent. The
design lives with the deployment; this page covers what an operator of the module needs.

## Dashboard (`dashboard.*`)

`dashboard.enable` registers a second launchd agent, `com.phillipg.hermes-dashboard`, that runs
`hermes dashboard --host 127.0.0.1 --port <dashboard.port> --no-open` with the gateway agent's
environment. `dashboard.publicUrl` (required while enabled; supplied by the deployment) is rendered
as `dashboard.public_url` in the managed scope. A non-loopback public URL engages the dashboard's
login gate, and the dashboard refuses to start without a login provider, so the module configures
the bundled password login: `dashboard.basic_auth.username` comes from `dashboard.username`, and the
password hash and the session secret come from two files, never from the store or a repository.

| Option                        | Default                                     | Meaning                                          |
| ----------------------------- | ------------------------------------------- | ------------------------------------------------ |
| `dashboard.port`              | `9119`                                      | loopback port                                    |
| `dashboard.username`          | `hermes`                                    | login name                                       |
| `dashboard.passwordHashFile`  | `~/.config/hermes-dashboard/password-hash`  | scrypt hash, mode 0600, read at agent start      |
| `dashboard.sessionSecretFile` | `~/.config/hermes-dashboard/session-secret` | session signing secret, mode 0600, read at start |

### One-time setup

`hermes-dashboard-init-auth` is installed with the module. It asks for the password twice (or reads
one line from stdin with `--password-stdin`), computes the hash with the dashboard plugin's own
`hash_password`, and creates both files with mode 0600 (their directory 0700). It never overwrites:
if either file exists it stops before asking anything.

```sh
hermes-dashboard-init-auth
launchctl kickstart gui/$(id -u)/com.phillipg.hermes-dashboard
```

To rotate, remove both files yourself and run the command again.

### While the files are missing

The agent logs one line (in `~/.local/state/hermes-launchd/dashboard-stderr.log`) naming the missing
file and the create command, then exits 0. Its `KeepAlive` is `{ SuccessfulExit = false }`, so
launchd does not restart that exit: no restart loop. Start it again with the `kickstart` above after
creating the files. A real crash (non-zero exit) is restarted.

### Tabs and the Chat page

`memory-wiki` is in `plugins.enabled` (managed scope) and is listed as a dashboard tab. The Chat tab
runs the Hermes terminal UI over a PTY (`/api/pty`) attached to the dashboard's own gateway, so it
is a chat and an approval surface under the same managed policy; its approval panel offers allow
once, allow for the session, always allow, deny, and deny with instructions.

### Checks

`test-hermes-hm-launchd` (eval cases and the wrapper under `env -i` with files absent, one present
and both present), `test-hermes-dashboard-init` (the real plugin verifier accepts the password;
modes; no overwrite). Opt-in, outside `checks`: `nix build --no-link .#integration-checks.hermes-dashboard-login`
boots the real dashboard with a non-loopback public URL and the login, and
`.#integration-checks.hermes-dashboard-chat-probe` additionally drives the Chat tab against a
scripted model and prints what it saw (it never fails).
