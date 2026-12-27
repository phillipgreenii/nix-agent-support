# ceta judges ssh remote commands from command specs and retires the ssh-only allowlist

**Status**: Proposed (evaluation finding; the operator MUST rule on the open decisions below before cutover)
**Date**: 2026-12-21
**Deciders**: Phillip Green II (direction ruled 2026-12-20, verbatim: "the new ceta engine better underdtands if a command is readonly based upon its command definitons. create a bead to evaulate that we are properly using that information when makong a decison. we shouldnt need a ssh only check.")

The key words MUST, MUST NOT, SHOULD, SHOULD NOT and MAY in this record are to be read as in RFC 2119.

## Context

The live ssh rule (`internal/rules/ssh/ssh.go`) classifies a remote command from an ssh-only allowlist
that the homelab `rules.json` supplies (`ssh.readonlyCommands`, `readonlySubcommands`,
`dangerousInlineFlags`). That duplicates what command specs already say (does `cut`, `jq`, `dmesg -C` or
`sort -o` read or write), and its flag matcher misses attached, combined and abbreviated flags. In
interactive sessions 2026-12-15 to 2026-12-19 the live ssh rule raised 105 of 158 person prompts.

The effect engine already parses the remote words of an ssh command as ONE `Dialect: "shell"` child
invocation tagged `Remote: <host>` (`internal/cmddesc/interpreter_ssh.go`), so each remote leaf is parsed
and judged from its own spec. This record evaluates whether that is enough to retire the allowlist and
names what is missing. Evidence is the code at the date above plus the rows added with this record
(`internal/effectpolicy/ssh_remote_eval_test.go`, and corpus rows tagged `ssh-remote-eval` in
`internal/goldencorpus/testdata/corpus.json`).

## Finding

The engine contains NO ssh-specific executable list: no remote leaf is judged by name. The only
ssh-specific code is the connection effect and four general mechanisms. A read-only remote pipeline cannot
yet approve, for three independent reasons (items 1, 3, 6).

1. **Spec coverage.** `journalctl`, `dmesg`, `systemctl`, `qm`, `ssacli`, `pvesh`, `iostat`, `ha`,
   `ipmitool` and `sshpass` have no spec, so a remote leaf using one abstains for lack of a spec
   (`no schema for journalctl`), not because the engine judged it. `cut`, `jq` and `sort` have specs.
   Specs MUST be written for these, in the order journalctl, dmesg, systemctl, ha, qm, ssacli, pvesh,
   ipmitool. The list is the homelab's, taken from the 2026-12-20 check; the tracker's remote-executable
   frequency over the 105 prompts was not re-derived here, and the first follow-up MUST do so.
2. **Remote leaf judging.** A remote leaf is judged from spec effects exactly like a local one; there is
   no executable name test in `effectpolicy`. The ssh-specific paths and their verdicts:

   | Path                                                                                 | Verdict                                                                                                                                                                                                            |
   | ------------------------------------------------------------------------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
   | `isVettedConnectionProducer` plus outbound `NetworkAccess` (`policy.go`)             | Kept. Permits the connection to a vetted host for producers `ssh` and `scp` only; curl's outbound stays Unknown. General data (the producer tag), not a command-name list.                                         |
   | `remotePathGuard` / `remotePathOverride`                                             | Kept as the mechanism, default re-ruled (item 3). Turns every remote path effect into Unknown unless `RemotePaths` categorizes it, which is also what hides a Forbidden remote secret read (item 4).               |
   | `TargetSpecPolicy` remote writes (`policy.go` ~1355) against the P8 `ssh-host` class | Kept. A remote write to a `production` ssh-host rejects, to an unlisted host abstains, to `trusted-dev` is judged by the effect. Needs `target_spec` ssh-host entries, which no live source supplies yet (item 6). |
   | Graph-policy remote skip (`NoContentFlowToUnvettedNetwork`, `graphpolicy.go` ~110)   | Needs work. It skips remote reads entirely, so remote content is never checked as a flow source. Safe only while the remote path guard abstains; it MUST be revisited when remote reads are categorized (item 3).  |
   | Vetted `ssh`/`scp` lockstep                                                          | Kept. Both interpreters mark the connection outbound with the same producer tag and one vetting rule; a change to one MUST change the other.                                                                       |

   The stale comment at `interpreter_ssh.go` ~74-79 ("NO top-level ssh can reach Approve") contradicts
   `policy.go` ~903, which Permits a vetted connection, and golden case
   `ssh_var_log_vetted_categorized_read_only`, which approves. It MUST be corrected.

3. **Remote path reads.** A spec-correct remote read abstains unless `RemotePaths` covers it
   (`ssh h cat /var/log/syslog` approves only with a categorized prefix; test row
   `remote_read_categorized` proves it). The operator decision is whether to
   ship a default. Options: (a) no default (today): safest, but every remote read abstains and the
   105-prompt relief does not arrive; (b) a wildcard-host read-only default for `/var/log` and similar
   log paths: removes most of the prompts, narrow and auditable, but is a policy choice about hosts the
   engine cannot inspect; (c) re-rule remote reads to be judged like local reads against the local zone
   tables: broadest relief, but local path tables mean nothing on another host. Recommended: (b), with
   the prefix list kept in the user-level config and not in code.
4. **Remote secrets.** A remote `cat ~/.ssh/id_rsa` Abstains today, not Rejects (row
   `ssh_eval_remote_secret_read`, expected-failing): the secret finding is Forbidden, but the remote path
   guard turns every remote path finding into Unknown. Proposed verdict: Reject, by letting a Forbidden
   finding for a path that matches a secret pattern survive the guard (a secret pattern is path-shaped
   and host-independent, unlike a zone). The guard MUST keep turning non-secret Permitted findings into
   Unknown.
5. **Non-path remote effects.** Only `EffectPath` carries the `Remote` tag (`effectgraph/build.go`
   ~782-787), so remote `curl`, `git push`, `kubectl` and `sudo` are judged as if local. Decided
   (2026-12-26, by an agent session under a delegated instruction from Phillip, 2026-12-26, verbatim:
   "if they are waiting on a decision and the decision alignes with existing standards or best
   practices or is very easily reverted, then approve it."; Phillip did not rule on this option
   individually and can overturn it): no exception for `sudo`. Every `sudo` form stays rejected,
   including the list form `sudo -n -l`, locally and over ssh. Basis: the operator's global agent rule
   "NEVER use sudo". Remote `sudo -n -l` therefore Rejects as privilege escalation (row
   `ssh_eval_remote_sudo_list`, now expecting a rejection). Measured 2026-12-26 with the installed hook,
   the live rule does not approve it: `ssh <host> 'sudo -n -l'` and `ssh <host> 'sudo -l'` ask ("remote
   command is not a recognized read-only command"), and a local `sudo -n -l` is denied, so the cutover
   turns an ask into a rejection, not an approval into one. An agent that needs this check asks the
   operator to run it. This decision covers `sudo` only; it chooses no per-host policy for remote `curl`,
   `git push` or `kubectl`, which stay judged as local as they are now.
6. **VettedHosts.** No live source exists: the hook still runs the rule chain, only `cmd_evaluate.go`
   (corpus) fills `VettedHosts`/`RemotePaths`, userconfig has neither, and
   `shapereplay.go` ~115 passes only `ProjectRoot`, so every ssh shape replays "host is not vetted".
   Proposed: derive ssh `VettedHosts` from the user-level P8 target-spec entries of kind `ssh-host`
   (any class: vetted means known, not trusted; the class still gates mutation), wire it into
   `claudecodeadapter` at cutover and into `shapereplay`. A separate open decision (vetted hosts vs a
   new list) is already filed with the operator and MUST be answered first.
7. **Parity with `internal/rules/ssh/ssh.go`.** Verdicts, one per feature of its doc comment:

   | Live feature                                                  | Verdict         | Engine mechanism or gap                                                                                                                                                                                                                                                                                                                                                                                                                                 |
   | ------------------------------------------------------------- | --------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
   | user allowlist (`-l`, `-o User=`, `user@`, conflicting users) | kept            | `SSHAuthPolicy` (`sshauth.go`) from user-level `ssh.allowedUsers`; Forbidden for an unlisted or conflicting user.                                                                                                                                                                                                                                                                                                                                       |
   | `sshpass` reject                                              | needs work      | No spec, so it abstains. An `sshpass` spec (or a user-level blocked command) MUST Reject it.                                                                                                                                                                                                                                                                                                                                                            |
   | `PasswordFlagPatterns`                                        | kept            | `SSHAuthPolicy`, user-level `ssh.passwordFlagPatterns`; glued-quote spellings need a row.                                                                                                                                                                                                                                                                                                                                                               |
   | secret-path match                                             | needs work      | Local secret reads are Forbidden; remote ones abstain (item 4).                                                                                                                                                                                                                                                                                                                                                                                         |
   | unparseable remote shell asks                                 | covered by spec | The shell front end abstains on an unparseable remote string (`TestUnparseableAbstains` class).                                                                                                                                                                                                                                                                                                                                                         |
   | command/process substitution, env assignment                  | covered by spec | The generic shell lowering judges substitution bodies and `EnvAssignment` effects; a remote-scoped row is MISSING and MUST be added.                                                                                                                                                                                                                                                                                                                    |
   | write redirects (`2>&1`, `/dev/null` exempt)                  | covered by spec | Redirect effects are path effects tagged Remote and abstain (row `ssh_eval_remote_write_redirect`); `/dev/null` and `2>&1` exemption MUST be confirmed with a row once remote reads approve.                                                                                                                                                                                                                                                            |
   | `PipedToWriter` sink allowlist                                | covered by spec | Pipe-stage specs (`tee`, `dd`, ...) judge the sink; the live `PipeFilterCmds` list is NOT ported.                                                                                                                                                                                                                                                                                                                                                       |
   | `DangerousInlineFlags` (attached, combined, abbreviated)      | covered by spec | Spec flag parsing, once each executable has a spec. Rows `ssh_eval_sort_output_flag_*` and `ssh_eval_dmesg_clear*` pass only because every remote leaf abstains; they guard the spec parse for `-o`, `-uo`, `-C` and `-Tc`.                                                                                                                                                                                                                             |
   | multi-token `readonlySubcommands`                             | covered by spec | Subcommand trees in specs (`systemctl status`, `qm list`, `ha apps logs`); depends on item 1.                                                                                                                                                                                                                                                                                                                                                           |
   | `qm guest exec` recursion                                     | left unmodeled  | Deliberately left unmodeled, so it abstains and the engine does not judge the command run inside the guest (decided 2026-12-26 under a delegated instruction from Phillip: approve a decision that aligns with existing standards or is easily reverted; basis ADR 0075 R5 and P3). This gives up an approval the live rule gives today. The decision log shows 0 real calls from 2026-11-24 to 2026-12-25, and it can be reopened if real use appears. |
   | `ssacli show`                                                 | covered by spec | The `ssacli` spec MUST place the read verb after the selector prefix.                                                                                                                                                                                                                                                                                                                                                                                   |
   | loopback `curl`                                               | needs work      | Remote curl is judged as local (item 5); loopback on the REMOTE host reads as the local loopback, which is wrong for a remote host.                                                                                                                                                                                                                                                                                                                     |
   | `sudo` / `sudo -n` peel                                       | needs work      | Item 5: every `sudo` form stays rejected (decided 2026-12-26), so no peel is ported.                                                                                                                                                                                                                                                                                                                                                                    |
   | interactive `ssh` (no remote command) asks                    | kept            | The interpreter fails the parse and the engine abstains.                                                                                                                                                                                                                                                                                                                                                                                                |
   | `scp` download vs upload, mixed, secret                       | kept            | The `scp` interpreter shares the connection mechanism; the local-secret-upload graph policy covers upload. A remote secret download MUST be added to the item 4 rows.                                                                                                                                                                                                                                                                                   |

## Decision

1. The ssh-only allowlist MUST NOT be ported to the engine. The homelab `ssh.readonlyCommands`,
   `readonlySubcommands` and `dangerousInlineFlags` are RETIRED at cutover, not ported: the engine judges
   a remote leaf from its command spec, and where a spec is missing the engine abstains until one is
   written. Until cutover the live rule keeps running and the homelab list keeps being maintained.
2. The remote executables in item 1 MUST receive command specs before cutover, and `sshpass` MUST be
   Rejected by a spec.
3. Items 3 and 6 are operator decisions (recommendations above); item 5 is decided (2026-12-26, see item 5). Items 2 and 4 are implementation
   follow-ups that need no ruling beyond acceptance of this record.
   Mechanism for item 3 (no default shipped): the user-level config file
   (`userconfig.DefaultPath`) accepts `remotePaths`, keyed by host or `*`, each value an ordered list of
   `{prefix, category}` rules; `RequestConfig.WithUserConfig` copies it into the request, an explicit
   `RemotePaths` on the request wins, and an absent or empty file changes nothing. The live hook does not
   call it yet: that wiring belongs to the cutover. The corpus supplies explicit `remote_paths` fixtures
   on the `legacy-hole` ssh rows whose remote path is absolute and named (`/tmp`, `/var`, `/etc`,
   `/usr/local/bin`); rows reading the implicit remote login directory stay not-approve.
4. Cutover MUST NOT proceed until the expected-failing rows added with this record pass without their
   gap marker, and the 81 `family:legacy-ssh` corpus rows are re-graded with vetted hosts supplied.

## Consequences

- The remote-executable allowlist stops being a second copy of what specs know, and attached, combined and
  abbreviated flags are judged by one parser.
- Until the follow-ups land, the engine abstains on most remote commands, which is more prompts than the
  live rule raises with its current list, not fewer. The interim relief stays with the homelab list.
- The expected-failing rows are the cutover checklist: the engine test fails when a gap row starts to pass
  with its marker still set.
- Not covered here: the tracker calls named in the original request were not replayed, because their
  command text lives in the tracker database and not in this repository; a follow-up MUST replay them
  against the vetted-host fixtures.
