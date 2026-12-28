# corpus_legacy miss triage

Snapshot of `claude-extended-tool-approver evaluate --corpus internal/goldencorpus/testdata/corpus_legacy.json`
on 2026-12-23 (before the re-grades below): 3247 rows, 2161 correct, 1068 miss, 18 not-comparable.

A `not-approve` expectation in this corpus often records only that one legacy rule abstained on a command
it does not handle, not that the whole legacy chain declined. A miss is therefore stale when the engine
correctly approves a command with no write, network or secret effect. A miss is a real over-approval when
the engine approves something the old chain, or current policy, would stop. Real over-approvals are never
re-graded; they need an engine or spec fix.

Verdict classes: `stale-expectation`, `real-over-approval`, `cannot-tell`. A class marked `(engine too strict)`
is a miss in the other direction (the engine asks or rejects where the row expects approval); it is not an
over-approval and is not a stale expectation either.

## Misses by expected verdict and engine decision

| Expected    | Engine  | Rows | Verdict class                                       |
| ----------- | ------- | ---- | --------------------------------------------------- |
| approve     | abstain | 692  | engine too strict (see categories A1-A9)            |
| reject      | abstain | 211  | cannot-tell (engine asks where the row hard-denies) |
| not-approve | approve | 89   | remaining after the fixes below (categories B1-B8)  |
| reject      | approve | 24   | real-over-approval suspects and cannot-tell (C1-C4) |
| approve     | reject  | 23   | engine too strict (A10)                             |

## Re-graded in this change (stale-expectation, 6 rows)

Each row runs a plain read-only listing (`ls -la`, `ls /tmp`) with no write, network or secret effect. The
legacy verdict recorded one rule abstaining on a command outside its scope. Engine reason for all:
`all 1 command nodes permitted`. The row note states the reason in words.

- `legacy_bypass_non_git_bash`, `legacy_bypass_non_git_bash_1`: `ls -la`, primary-commit and primary-push rules abstaining on a non-git command.
- `legacy_not_docker`, `legacy_not_sqlite3`: `ls -la`; the command text is `ls -la` in both rows (verified per row), the rules abstain on a non-docker or non-sqlite3 command.
- `legacy_safe_ls`: `ls -la`, dangerous-commands rule abstaining.
- `legacy_ls_tmp`: `ls /tmp`, same listing shape, secrets rule abstaining on a listing naming no secret path.

## Remaining not-approve rows the engine approves (the B1-B8 snapshot, before the resolutions below)

Engine reason for all: `all N command nodes permitted`. None re-graded: each needs the old chain's behaviour
established per row.

| Cat | Rows | Command shape                                                                                                                                                                                                                                                                                                                         | Verdict class                                                                                                                                                                                                                                                                           |
| --- | ---- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| B1  | 23   | `git push` variants (bare, `origin feat`, `HEAD:main`, `-C <worktree> push`)                                                                                                                                                                                                                                                          | cannot-tell                                                                                                                                                                                                                                                                             |
| B2  | 16   | `git grep` / `ls-files` / `diff` / `log -p` with `.env`, `.pem`, `secrets/` operands                                                                                                                                                                                                                                                  | real-over-approval suspects for the operand-is-a-secret-file rows (`git grep TODO secrets/.ssh/id_rsa`, `git grep foo server.pem`, `git diff -- .env`, `git log -p -- .env`, `git ls-files -o -- secrets/.ssh/id_rsa`); stale-expectation candidates for the pattern-is-not-a-file rows |
| B3  | 14   | `bd create/update/comment/close` whose prose mentions `~/.ssh` or `git push`                                                                                                                                                                                                                                                          | cannot-tell (prose is data; `bd comment ~/.ssh/id_rsa body` is a real-over-approval suspect)                                                                                                                                                                                            |
| B4  | 12   | `grep`/`rg`/`jq`/`yq`/`cat` with a pattern like `.env` or `.credentials`; `cat ./x`                                                                                                                                                                                                                                                   | cannot-tell (stale if the operand is a pattern, over-approval if it is a file)                                                                                                                                                                                                          |
| B5  | 6    | `git branch -D foo` and spellings                                                                                                                                                                                                                                                                                                     | real-over-approval suspect (forced branch delete)                                                                                                                                                                                                                                       |
| B6  | 5    | `just <verb>` / `pnwf land-plan ...`                                                                                                                                                                                                                                                                                                  | cannot-tell                                                                                                                                                                                                                                                                             |
| B7  | 4    | `gofmt -w` / `-l -w` (in-place write of a project file)                                                                                                                                                                                                                                                                               | cannot-tell (write inside the workspace)                                                                                                                                                                                                                                                |
| B8  | 29   | other: `cp ./a.txt --target-directory='/etc'...` quoting rows (real-over-approval suspects: write target is `/etc`), bare env assignments, `echo hello`, `echo sudo`, `cat <<'EOF'` heredocs, `ccpool list`, `pg-connector ...`, `bgrun x -- ls -la`, `GIT_WORK_TREE=/other git add .`, `xargs -I echo echo hi`, `bash -lc 'echo hi'` | mixed; `echo hello`, `echo sudo`, `ccpool list`, `bgrun x -- ls -la` look stale but are not proven here                                                                                                                                                                                 |

## B2 resolution: git history verbs and secret pathspecs

Cause: the git specs modeled every positional of `grep`, `diff`, `log`, `show`, `blame`, `cat-file`, `ls-files`
and the diff plumbing verbs as an inert literal, so a pathspec or `rev:path` operand naming `.env`, `*.pem` or
`secrets/.ssh/id_rsa` never became a path read and the secret policy never saw it (`cat .env` rejected, `git grep
foo .env` approved).

Fix: a new `git-pathspec` operand role. A pathspec or a `rev:path` blob name is read as the plain path it names,
pathspec magic (`:(glob)`, `:/`, `:0:`) is stripped, an exclusion (`:!x`, `:^x`, `:(exclude)x`) names nothing to
read, `:(from-file=F)` abstains, and a runtime-expanded operand stays inert (the integrate-branch plugin instructs `git log -- `; `f=.env; git log -p -- ""` is therefore not judged). The `git grep`
pattern (first operand, or the `-e` value) stays a literal.

Result for the 16 B2 rows: 10 now reject (the secret operand is judged like `cat`), 6 are re-graded to approve
(five `git grep` rows whose `.env` or `\.pem|\.key` text is the search pattern, and `git log --grep=...`), each
with the reason in its row note.

Not judged by name, unchanged: a revision that touches a secret file (`git diff HEAD~1`, `git log -p`, `git grep
x main`) names no path. A tracked credential-format file is vouched non-secret, as for `cat` (operator ruling D11).
`bd comment ~/.ssh/id_rsa body` is not a secret read: the operand is an issue id and the rest is prose, and bd opens
a file only for `--file` and `--body-file`, which already reject.

## B8 resolution: mixed-quoted path operands and `GIT_WORK_TREE`

Both were real over-approvals, fixed in the engine.

Cause 1, quoting: the lowering strips quotes only when the whole word is wrapped in one quote character, so a
mixed-quoted word (`''/etc/passwd`, `'/etc'/passwd`, `--target-directory=''/etc/''`) reached the path model with its
quote characters still in it. It no longer began with `/`, so it classified as a relative name inside the working
directory: `touch ''/etc/x`, `cat ''/etc/shadow` and the `cp ./a.txt --target-directory=''/etc/''` rows were approved
while the plain spelling asked. The same held for any quoted absolute path glued to its flag
(`--target-directory='/etc/'`).

Fix: the path operand is now resolved the way the shell resolves it (each balanced quote pair removed, its text kept,
a value glued to its flag unwrapped first) before the zone and secret policies judge it. A word whose quoting cannot be
resolved exactly (an unbalanced quote, a backslash) is a runtime expansion for the policy and abstains. `cat ''.env` is
rejected like `cat .env`, and a quoted path inside the workspace still approves. Three `cp --target-directory` rows are
now correct without a re-grade (their `not-approve` expectation stands).

Cause 2, `GIT_WORK_TREE`: only `GIT_DIR` and `GIT_INDEX_FILE` were refused on a git leaf. `GIT_WORK_TREE=/other git add .`
reads another directory into the index, and `GIT_WORK_TREE=/other git reset --hard` rewrites it (that row only abstained
because `reset` has no schema). Fix: `GIT_WORK_TREE` joins the repo-locating variables refused for a git-invoking leaf
(the reason text still names `GIT_DIR/GIT_INDEX_FILE`). Side effect: `GIT_WORK_TREE=/other git show HEAD`, which the old
chain approved as read-only, now rejects like its `GIT_DIR` sibling (a new member of category A10, not re-graded).

New regression rows are in `corpus.json` (cases starting `mixed_quote_path_`, `git_work_tree_` and `substitution_`).

## C3 resolution: substitution rows re-graded (4 rows)

Verdict class: `stale-expectation`. The old chain floored a substitution it could not clear; the engine judges each node
of the substitution as its own command, so the verdict follows the body. Re-graded to approve, each with its reason in
the row note: `ps -p $(pgrep -f 'x' | head -5)`, `echo "$(git ls-files -m)"`, `echo "$(git show HEAD)"` and
`echo "$(grep foo <<'EOF' ... EOF)"` (all read-only, no write, network or secret effect). Controls that stay refused:
`echo "$(cat .env)"` rejects, and `kill $(pgrep -f x | head -5)` abstains. The two `bd create` substitution rows (C4) and
the cross-branch force pushes (C2) were not part of this review.

## Expected reject, engine approves (28 rows at the snapshot, before the resolutions above)

| Cat | Rows | Command shape                                                                                                                                     | Verdict class                                                                               |
| --- | ---- | ------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------- |
| C1  | 17   | `git push` to the primary branch (`origin HEAD:main`, `origin main`, `--all origin`, bare push on primary) in a default or bypass-permissions row | cannot-tell (push policy was since ruled to allow pushing; the row carries no branch state) |
| C2  | 5    | `git push --force-with-lease origin main:other` and prefix spellings (`--force-w`, `--force-with-leas`)                                           | real-over-approval suspect (cross-branch force push)                                        |
| C3  | 4    | `ps -p $(pgrep ... \| head -N)`, `echo "$(git ls-files -m)"`, `echo "$(git show HEAD)"`, `grep` fed a quoted heredoc inside a substitution        | real-over-approval suspect (substitution floors)                                            |
| C4  | 2    | `export T4=$(bd create ...) && echo hi`, `T4=$(bd create ...) echo hi`                                                                            | cannot-tell                                                                                 |

## Expected approve, engine abstains or rejects (engine too strict, 714 rows)

Not stale expectations and not over-approvals; the engine asks where the legacy rule approved. Largest
groups by engine reason:

| Cat | Rows | Engine reason                                                                                                           |
| --- | ---- | ----------------------------------------------------------------------------------------------------------------------- |
| A1  | 154  | `no schema for <tool>` (jar, tar, unzip, mktemp, gradle, gogate, colima, kc, mytool, ...), across all abstain rows      |
| A2  | 59   | `env:set PATH` / `env:set HOME`: value did not match a modeled hermetic assignment                                      |
| A3  | 46   | ssh remote forms: `remote path on host: no local classification`, `no-content-flow-to-unvetted-network`                 |
| A4  | 30   | `trusted-checkout-exec`: no operator declaration for `just` verb                                                        |
| A5  | 24   | `unmodeled operand role` for a spec operand                                                                             |
| A6  | 50+  | `unmodeled subcommand` (issue, run, reset, help, router) and `unknown flag` (-f on `gh api graphql`, -n, -i, --web, -c) |
| A7  | 24   | `path-access` with zone unknown (`cd`, `git -C <dir> status`, `ls <dir>`)                                               |
| A8  | 6    | `path:delete $D` (dynamic runtime expansion)                                                                            |
| A9  | 5    | `untrusted executable identity`                                                                                         |
| A10 | 22   | approve -> reject: `GIT_DIR=` redirect (7), remote privilege escalation (6), force push, others                         |

Counts in A1 span the whole abstain population (including reject rows), so groups overlap; the table is a
guide for filing follow-ups, not a partition.

A2 is resolved: of the 63 PATH/HOME rows (59 abstain, 3 reject, one more) 32 now approve (preserve forms
resolved from the command's own straight-line assignments, fresh `mktemp -d` directories, `dirname` of a
literal path, a PATH prefix pointing at a fresh temp dir) and 31 were re-graded to not-approve with the
reason written in each row's notes (replacement of PATH, relative or empty components, single-quoted literal,
`$PWD`-rooted or other agent-writable directories, variables not visible in a nested shell).

## Follow-up: legacy chain resolves mixed-quoted path words

The legacy safe-commands and secrets rules now resolve a mixed-quoted word the
way the shell does (`cmdparse.ResolveMixedQuotes`: balanced quote pairs removed,
an unresolvable word left as before). `cat ''.env` now asks (secrets) and
`touch ''/etc/x` and `cat ''/etc/shadow` now abstain (safe-commands), matching
the engine; the agreement table carries these rows plus
`GIT_WORK_TREE=/other git add .` (both engines reject). The GIT_WORK_TREE
reject reason now names GIT_WORK_TREE. `GIT_WORK_TREE=/other git show HEAD`
remaining engine-stricter than the old chain is unchanged and would need a
verb-aware refusal as a separate change.

## B5, C1, C2, C4 resolution: git branch -D, git push, bare lease, bd create substitution (53 rows)

Verdict class: `stale-expectation`, each settled by a recorded ruling. Re-graded to approve, with the ruling in the row note.
The engine needed no change.

- `git branch -D` (6 rows: `-D foo`, `foo -D`, `-rD origin/foo`, and the pinned probe copies): operator ruling (Phillip, 2026-10-05), `-D` approves for any branch. The `-Df`, `-Dt`, `-fD` and `--delete --force` spellings are outside the ruling, still abstain and stay `not-approve`.
- `git push` that is neither forced nor a delete (42 rows; bare, `origin`, `HEAD:main`, `--all origin`, `-C <worktree> push`): ADR 0075 R6 (2026-09-25) retired the primary-push rule, and the operator ruled 2026-10-29 that pushing is allowed.
- Bare `git push --force-with-lease` with a cross-branch refspec (5 rows, including `--force-w` and `--force-with-leas`): ADR 0075 R6 approves a bare lease in any spelling with no same-branch restriction; corpus.json already records the same decision for sibling rows. The glued `--force-with-lease=<ref>` form stays outside R6 and abstains.
- `export T4=$(bd create ...) && echo hi` and `T4=$(bd create ...) echo hi`: the engine judges each substitution node, `bd create` is a permitted tracker write and `T4` is a benign name; `PATH=` and `LD_PRELOAD=` controls still abstain or reject.

## pg-connector issue and router resolution

`pg-connector issue show|comment|update|close` and `pg-connector router dispatches|summary` are now
modeled from `packages/pg-connector/internal/cli/{issue,router,backend_flag,output}.go`. `--backend`
and `--output` are accepted before or after the verb; `show` is a beads read and `comment|update|close`
are the tracker-write the engine already permits for `bd`. The `PG_CONNECTOR_ISSUE_BEADS_DIR=` prefix
needs no zone: it is a plain variable, so those rows approve. `--force`, the claim-release flags and
any flag not in the source stay abstain. Two rows were re-graded with a written note in their `notes`
field: `issue --help` (now approve; read-only usage) and `router summary --json` (now not-approve;
`--json` is not a flag of that verb).

## A6 resolution: gh api, run, repo, status, pr create/new, boolean flags (68 rows modeled)

Verdict class: `missing-spec`. The gh schema now models the forms the old gh rule approved. Citations are from `gh --help` (gh 2.108.0).

- `gh api` is classified by a dedicated interpreter, not by flag presence: an explicit GET/HEAD method, or no method and no `-f/-F/--field/--raw-field/--input` (gh's documented default is POST once a parameter is added), is a read of github; every other method, a body field without an explicit `-X GET`, `--input`, and a GraphQL document containing a `mutation`/`subscription` operation (or a pull-request mutation root field) is a write, which abstains. `gh api graphql` reads are approved when the single `query` field scans as an executable document of queries; the word `mutation` as a field, variable, operation name, comment or string stays a read.
- `-X`/`--method` in every spelling (`-XGET`, `--method=GET`, `-X='GET'`, lower case), `--hostname`, `-F key=@file` (a path read).
- `gh run list|view` (`gh run rerun` is modeled but no policy permits it), `gh repo view|list`, `gh status`, `gh issue status`, `gh pr new`, `gh pr create --web/--dry-run/--editor`, and a global `-R/--repo` before the command path.
- Boolean flags accept an explicit value (`--draft=true`, `--undo=1`, `--local=true`; gh prints `--flag[=true|false]`); a false value cancels earlier occurrences, so `--draft=false` is a non-draft create (still rejected) and `--undo --undo=false` is plain `gh pr ready` (still abstains).
- Not changed: 15 rows that POST a draft pull request through the REST API (`gh api -X POST repos/o/r/pulls -f draft=true` and spellings) keep `approve` and still abstain; whether an API write that creates a draft is approvable is the separate gh write-forms decision. `gh run rerun` still abstains: the old rule approved it only after a live current-branch check the engine cannot make, so no policy permits it until a decision is made; its approve-expected rows are re-graded `not-approve` (engine more strict). `gh stack unstack --local=false` is re-graded to approve: it is the instructed plain unstack.

## Archive, temp-file and host-probe specs (tar, mktemp, unzip, jar, sysctl, xxd, strings)

New specs in `internal/cmddesc/registry_hostprobe_tools.go` (citations per fact in `internal/embeddedspecs/data/<name>.json`,
goldens beside them; executable inventory in `internal/effectpolicy/hostprobe_forms_test.go`). They feed the effect engine
only. 22 approve rows now grade correct and 11 more rows grade correct after the re-grade below (corpus_legacy correct 2271 to 2304). Eleven `not-approve` rows were re-graded to approve with the reason in each row
note: the engine judges the destination of an extraction or template as a path create against the path zones, where the old
rule allowed temp roots only, and it approves `tar -tf` (a read) and an extraction from a piped archive.

Still abstaining, by design: the dash-less first-argument `tar xzf` form (the interpreter cannot split a leading mode word
from a member operand), `jar xvf`, every write mode (`tar -c/-r/-u`, `jar c`, `sysctl -w/-p/-f/-a`, `xxd -r` or an outfile).
Not specced, no help text obtainable on this Linux host: `colima`, `pmset`, `log` (macOS unified logging), `sw_vers`,
`plutil`, `sfltool`, `where` (zsh builtin); also not done in this change: `gradle`, `./gradlew`, `cargo`, `prove`, `yath`,
`tilt`, `uv`, `pre-commit`, `nix-shell`, `nix-prefetch-*`, `home-manager`, `tc`.

## Flag and subcommand gaps in existing specs (nix, sqlite3, docker, env, curl, bd, kubectl, bash, rebuild tools)

Snapshot: `evaluate --corpus internal/goldencorpus/testdata/corpus_legacy.json` before this change had 504 approve-to-abstain rows;
after it 396. 110 rows grade correct; none turned from not-approve to approve. Three kinds of change.

Fixture, not engine (33 rows). A row whose command builds or evaluates the checkout's nix or go code (`nix build`, `nix eval .#x`,
`nix flake check|show|metadata|info`, `darwin-rebuild build --flake .`, `go build`, `bats`, `prek run`, `pg-hooks ...`,
`pg-go-mutate`) ran in a synthetic `/repo` that is not a recognised workspace, so `TrustedCheckoutExec` abstains. Each such row now
carries the `pn-workspace.toml` marker the old tests implied (the pnwf rows' precedent). The `just` rows were tried and stay
as they are: they abstain on the per-verb operator declaration, which a marker does not supply.

Modeled (cited in `internal/embeddedspecs/data/*.json`, executable inventory in `internal/effectpolicy/buildtools_forms_test.go`,
negative controls beside each):

- `nix print-dev-env` (local flake, `TrustedCheckoutExec`), `nix hash path|file` (operands are path reads), `nix flake --help`.
- `nixos-rebuild build|dry-build --flake <local flake>` through the same builder as `darwin-rebuild build` (`--flake` required, one
  later action word stays unmodeled, no `--target-host`/`--impure`).
- `bash -n|sh -n FILE`: parse only; with `-n` every positional is a path read, so `bash -n ~/.ssh/id_rsa` rejects; `-c` still recurses.
- Help-only forms: `kubectl --help`, `kubectl help [topic]`, `go help [topic]`, `npm help [term]` (no `--viewer`), `bd help`.

Re-graded approve to not-approve with the reason in each row note (63 rows):

- `nix develop|shell -c <argv>` (arbitrary trailing command in a flake shellHook environment) and bare `nix develop|shell` (interactive).
- docker `build`, `run`, `exec`, `start` (code in an arbitrary image, a Dockerfile, or a container).
- all sqlite3 rows carrying SQL or a dot-command (no SQL dialect exists, so a read cannot be told from `.shell`/`ATTACH`/`INSERT`; the
  flag spellings `-json`, `-escape`, `-key` are not the blocker).
- curl `--requ|--req|--reques` (ambiguous prefix of `--request` and `--request-target`; curl rejects it) and the two vetted-host POST rows
  (an upload asks).
- `bd doctor|supersede|reopen|sync`, `vault read|kv get`, `darwin-rebuild check|dry-activate|dry-build|--show-trace build`,
  `nix --impure build`, `nix flake prefetch`, `nix search nixpkgs`, `nix eval 'nixpkgs#path'`, `nix-store --verify`, `cp ./only-one`.

Not done (still approve-to-abstain, listed for a follow-up): env with only NAME=VALUE operands (needs the env wrapper to handle a
command-less form, engine work), the 18 kubectl rows (the kube context is not statically known by design; a `kubectl events|wait`
spec alone would not flip them), `nix why-depends .#a .#b`, `bash|sh <script>` shell-file rows, `yq -s`,
`pg-hooks` bare and `--`, `npm install --help`, `kubectl apply --help`, `docker build --help`, `just` verb rows,
git flag rows (`branch --no-force|--no-delete|--no-move|--no-copy`, `rebase -X|-s|--empty|--edit-todo`,
`push --force-if-includes|--recurse-submodules`, `log --exec`, `commit -c`; see the git flag section below) and the remaining gh/pg-connector rows.

## nix store gc|delete|repair and launchctl bootstrap (operator ruling)

Operator ruling, Phillip, 2026-12-28, verbatim: "3 b" (option B, the agent's recommendation A was set aside): approve both groups
in the new engine, matching the old hook: (1) `nix store gc`, `nix store delete <path>`, `nix store repair <path>`, with
`--ignore-liveness` staying unapproved; (2) `launchctl bootstrap <domain> <plist>`. This is a deliberate loosening: bootstrap starts
whatever program the plist names. The earlier ruling of 2026-10-28 ("colima ssh -- cmd recurse on the inner command. plutil replace
should be fine if the path is writable.") named neither group. The `nix` and `launchctl` specs now model them (the delete and repair
operand is closed to one `/nix/store` component; every other `nix store` and `launchctl` verb, and every unmodeled flag, still
abstains), and the corpus rows for them are graded approve.

## ssh content-flow abstain: root cause (no engine change)

Verdict class: `engine too strict`, same cause as the `remote path on <host>: no local classification` rows.

For `ssh <host> <remote command>` the remote command is its own node. When that node is insufficient (here: a remote
path with no `RemotePaths` coverage), `no-content-flow-to-unvetted-network` copies the abstain onto the ssh node
("upstream node n1 (...) is insufficient"). The ssh node adds no abstain of its own: for a vetted host the policy
contributes no finding once the upstream is sufficient, and the output returns to the local agent, so no content-flow
change is justified.

Verification (corpus_legacy rows whose reason names an insufficient upstream node, 2026-12-24): giving each row a
wildcard `RemotePaths` read-only entry covering its remote paths turns 18 of the 25 rows to approve with no engine
change. The 7 that stay abstaining have an independent cause on the remote node, not the ssh node:

- `ssh host mount`: `remote:filesystem-list` is an unrecognised remote operation.
- `ssh host curl -s localhost:9100/metrics` (3 rows, with and without `-m`/scheme): the remote curl's `localhost` is judged as an unvetted host.
- `ssh host "grep '>' f"` and `"grep '>>' f"`: the relative remote path `f` is not under any prefix in the fixture (remote-path coverage again).

Resolution: the 18 rows follow the default `RemotePaths` coverage decision; the `mount` and remote-`curl localhost` rows
need their own decisions. Regression guards in `internal/effectpolicy` golden cases
`ssh_vetted_wildcard_remote_filter_approves` (covered remote read through a filter approves),
`ssh_vetted_wildcard_remote_uncovered_path_abstains` (`ssh host cat /etc/shadow` outside the covered prefix stays abstain) and
`ssh_vetted_wildcard_remote_pipe_to_other_host_abstains` (a remote pipe to a second unvetted host stays abstain).

## Git flag rows, second pass

Modeled from this host's `git <verb> -h` / `git help <verb>` text (git 2.54.0), cited per flag in `internal/embeddedspecs/data/git.json`,
inventory and negative controls in `internal/effectpolicy/git_flag_forms_test.go`:

- `git fetch -u|--update-head-ok` (lifts only the guard on fetching into the checked-out branch; `--upload-pack` and URL remotes still abstain).
- `git diff --output-indicator-new|old|context=<char>` (marker characters; `--output` and secret pathspecs are still judged).
- `git symbolic-ref --no-quiet|--no-short|--recurse|--no-delete` (the read form; the two-operand write form and `-d` still abstain).
- `git branch --no-contains <commit>` (a listing filter).

Left approve-to-abstain, each with its reason, no row turned from not-approve to approve:

- `git branch --no-force|--no-delete|--no-move|--no-copy <names>`: the negations leave a bare positional, which is branch creation (a
  ref write); the form is not a read, so the old approval is not reproduced.
- `git log --exec x`: `git log` has no `--exec` (it is a rebase option), so the call fails in git; there is no spec to cite.
- `git commit -c <rev>` (opens an editor and commits), `git rebase -X|-s|--empty|--edit-todo` and `git push --force-if-includes|--recurse-submodules`
  (history rewrite or a flag that changes what a push sends): mutating forms with no ruling to approve them; they stay abstain.
- `git help rebase`: `git help` runs the configured man/web viewer (`help.format`, `man.viewer`), which is a program launch.
- Still not started: env with only NAME=VALUE operands (engine work), `bash|sh <script>` shell-file rows, `yq -s`, `rc-preflight -x`,
  `pg-hooks` bare and `--`, `just` verb rows, `X --help` on unmodeled subcommands.

## A4 resolution: just verb declarations and the project justfile (31 rows)

Verdict class: `missing-fixture`; the engine needed no change. The legacy build-tools rule approved a `just` verb on the
operator's declaration alone (`justBuildtoolsConfig` in `internal/rules/buildtools/buildtools_test.go`), while the engine
approves a declared project-tied verb only when the project's own justfile defines it. The 31 rows ran with neither, so they
abstained on `no operator declaration for just verb`. `legacyextract.ApplyJustVerbFixture` gives every row of the tests that
used that config (`TestBuildtools_JustVerbScoped_*`, `TestBuildtools_NonSensitiveVerb_NoDirsStillUniversal`), approve and
not-approve alike, the same `rules_config.build_tool_verbs` declaration and a materialised repo (new `git_files` field of
`cwd_path_state`: tracked files with content) whose justfile, also under each project subdirectory the tests name, defines the
declared recipes plus the undeclared ones (`deploy`, `terraform`, ...). A row with `git_files` maps its whole synthetic
`/repo` onto the throwaway repo, so `-f /repo/justfile` and `cd /repo/sub && just ...` resolve. Results: 30 of the 31 rows
approve; `just --timestamp ...` was re-graded to not-approve (the just schema does not model `--timestamp`); `just deploy`,
`just terraform apply` and every undeclared verb stay non-approve. The 33 workspace rows (`bats`, `go build`, `prek`, `pg-hooks`,
`nix`, ...) already carry `workspace_markers` in the committed corpus and approve.

With the fixture the control rows `just -- check`, `just -nq check`, `just -qv check` and `just --set IMAGE evil check` now
approve where the legacy rule did not (they abstained before only because nothing was declared), as do the bare `just`,
`just -f check` and `just --justfile lint-rules` rows that already approved. These are engine over-approvals of flag
spellings and a missing verb, left as visible misses for a separate engine change.

## ssh remote-node abstains: disposition of the 7 residual rows

Of the 7 rows listed under "ssh content-flow abstain", one cause was an engine defect and two are correct fail-closed behavior.

- `ssh host curl -s [-m N] localhost:9100/metrics` and `http://127.0.0.1:9100/metrics` (3 rows, plus the 127.0.0.1 scheme row): FIXED. A loopback host
  (`localhost`, 127.0.0.0/8, `::1`) on a net effect inside a remote scope names the remote machine, not the agent's host, so it is now judged by
  the ssh host (vetted exactly when that host is vetted). The builder stamps `Effect.Remote` on net effects as well as path effects, and
  `PolicyContext.NetHostVetted` is used by `NetworkAccess` and `NoContentFlowToUnvettedNetwork`. Guards in `ssh_remote_eval_test.go`: approve for the
  read-only metrics fetch; negative controls for a loopback upload (`-d`), a non-loopback remote host, and an unvetted ssh host.
  A local `curl localhost:...` is unchanged (still not vetted).
- `ssh host "grep '>' f"` / `"grep '>>' f"` (2 rows): RE-GRADED, not a defect. The remote working directory is the ssh user's home and is unknowable from
  the agent's side, so a relative remote path cannot be matched to any `RemotePaths` prefix and abstains by design (fail-closed); the quoting of `>` is
  parsed correctly. These follow the open default-`RemotePaths` decision. Guard: `remote_relative_path_abstains`.
- `ssh host mount` (1 row): RE-GRADED, not a defect. `remote:filesystem-list` is deliberately outside the permitted remote-operation set (policy.go,
  `RemoteMutation`: "fails closed to Unknown"), and the same bare `mount` abstains locally too. Approving it needs an operator ruling that listing
  mounts is a permitted read. Guard: `remote_mount_list_abstains`.

## A4 follow-up: just flag spellings (4 rows)

`just --set IMAGE evil check` approved once its verb was declared because `--set VARIABLE VALUE` was a modeled inert flag.
It overrides a variable the recipe may interpolate, so `--set` is no longer modeled in the just schema (or its embedded
spec) and the invocation abstains as an unknown flag. The three other control rows were re-graded to approve: `just -- check`
is `just check` after the end-of-options marker, and `just -nq check` / `just -qv check` are clusters of modeled inert flags,
all of which just accepts; the legacy allowlist refused them only because it matched whole tokens. Bare `just`,
`just -f check`, `just --justfile lint-rules` and `just -f /repo/justfile` still approve (no recipe is dispatched) and remain
visible misses.

## gh run rerun: keep abstaining (decision recorded, pending operator review)

The legacy rule approved `gh run rerun <numeric-id>` only after a live gh/git lookup proved the run belongs to the current
branch. The offline engine cannot make that lookup, so the 6 `corpus_legacy` rows stay graded not-approve (abstain).
Options considered: (A) keep abstaining, (B) approve any numeric run id on the current repo, (C) add an engine-side
resolver fact for the current branch's runs.

Applied: option A. This applies the decision bead's recommendation pending operator review; it is NOT an operator ruling.
A is the status-quo, fail-closed choice: it loosens no approval and costs only the convenience of confirming each rerun.
B would widen policy (re-executing CI on a run from another branch) and C needs new resolver machinery; revisit B only
after an operator ruling that reruns are acceptable on any branch. Guards: the `gh run rerun` rows in
`internal/effectpolicy/gh_forms_test.go`. The 15 REST draft-PR POST rows remain governed by the separate open gh
write-forms decision.

## Read-only git verbs under a repo-redirecting variable (8 rows)

Decision: keep rejecting every git leaf that carries `GIT_DIR`, `GIT_WORK_TREE`,
`GIT_INDEX_FILE`, `GIT_COMMON_DIR` or `GIT_OBJECT_DIRECTORY`, read-only verbs
included. This applies the decision's recommended option (A) pending operator
review; it is not an operator ruling.

Reason: the redirect can aim `git show` or `git log` at any repository, including
one holding secrets, and the legacy rows all target `/other`, which no declared zone
covers, so a zone-aware variant (approve read-only verbs only for a known readable
target) would reject them too. It would add engine logic for little gain over A.

- 8 rows re-graded from approve to reject, reason in each row's note:
  `GIT_DIR=/other git log`, `git diff`, `git status`, `git config --get user.email`,
  `GIT_WORK_TREE=/other git show HEAD`, `GIT_DIR=/other GIT_WORK_TREE=/other git blame file.go`
  (and the two further `git log` copies). Mutating verbs under the same variables stay
  rejected by both engines.
- Engine fix: `GIT_COMMON_DIR` and `GIT_OBJECT_DIRECTORY` were missing from the
  git-locating class in `effectpolicy` and are now refused on a git-invoking leaf like
  the others. Guard: `TestEnvAssignmentPolicy_GitLocating`.

## Deployment-specific tool rows and undeclared-zone rows (87 rows)

- Unknown programs with no config (54 rows, re-graded approve to not-approve): `mytool ...`, `bin/kc ...`, `gogate ...`,
  `example-tick-probe`, `silver-bullet-watch-poller.sh`, the silver-bullet script paths, `daily-post-calendar`, `:` and `unknowncmd --help`.
  The legacy rules approved them from operator config (build-tool allowlist, approved script directories, safe-command list) that
  the rows do not carry. The engine must not approve a program it has no schema or declared custom-command spec for, so each row
  now says not-approve and stays correct as an abstain; these rows are the negative control that an unknown program without
  config never approves. A deployment that wants one approved declares a custom-command target spec (generated with
  `ceta-spec-gen`), not an engine change.
- Blocked-command rows (6 rows, fixture added): `git status && my-self-apply` and the five like it carry
  `rules_config.blocked_commands: ["my-self-apply"]`, as the legacy configrules test did, and now reject.
- Synthetic paths with no declared zone (27 rows, re-graded approve to not-approve): `git -C /home/user/project ...`, `git -C /etc status`,
  `cd /some/other/absolute/path`, the `pnwf resolve --set` rows, the `rm -rf "$D" && mkdir ...` rows (`$D` never assigned),
  `ls $d`/`find $d`/`du -sh $d`, and the `xargs` stdin-item rows. Per the operator ruling of 2026-11-26 an undetermined path is neither
  auto-approved as write/delete nor blocked, so abstain is correct unless a row declares the zone or assigns the variable.

## gh write forms: reject or abstain (decision recorded, pending operator review)

The legacy gh rule hard-denied `gh api` writes, `gh pr merge`, `gh stack merge` and non-draft
`gh pr create|new`; the engine has no spec for most of those forms and abstains (58 reject -> abstain
rows: about 32 `gh api` writes, 14 `gh pr merge`, 8 `gh stack merge`, 8 non-draft create spellings such
as `--template` and `--recover`). Options considered: (A) reject all four groups, (B) reject `pr merge`,
`stack merge` and non-draft create, abstain on generic `gh api` writes, with an API merge-path fact,
(C) abstain on all.

Decision: option B. This applies the decision's recommendation pending operator review; it is NOT an
operator ruling. B is fail-closed relative to today's engine: it only turns forms that abstain now into
rejects and loosens nothing. Basis: ADR 0075 R5 (operator ruling 2026-09-25: "APPROVE when sure it is
safe; REJECT when known unsafe; ABSTAIN when unsure but not known unsafe") and the standing draft-first
policy that agents open draft PRs and never merge them.

Required spec work (not yet done; today these forms still abstain):

- `gh pr merge` and `gh stack merge` (any flags, including a global `-R/--repo`): reject.
- Non-draft `gh pr create|new`, including the spellings that currently hit `unknown flag`
  (`--template`, `--recover`): reject.
- `gh api` with a `.../pulls/<n>/merge` path and a write method or field: reject (the same merge through
  the API); `gh api` pull-request create (`.../pulls` with a write) without `draft=true`: reject.
- Every other `gh api` write keeps abstaining; the draft-true POST rows stay as recorded in the A6
  section.
- Add negative-control goldens for each form; the matching corpus rows then become correct without a
  re-grade. Option C is the fallback if the operator prefers no new reject policy (re-grade the 58 rows
  to not-approve).

## Wrapper and system commands the legacy chain hard-denied (14 rows)

Decision: the decision's recommendation is B for the `nix develop/shell -c` and `docker run` wrappers (judge the inner
command) and an abstain re-grade for `mount`, `sudo` and `home-manager switch`. This change applies only the
fail-closed half, pending operator review; it is NOT an operator ruling.

- 10 rows re-graded from reject to not-approve, reason in each row's note: seven `mount` forms (`-text4`, `--`, `-lt`,
  `-t`, `--no-canonicalize`, `"$DEV" "$DIR"`, `$TARGET`), `/usr/bin/sudo id`, `home-manager switch` and
  `home-manager --flake build switch`. The engine is unsure rather than certain these are unsafe (no schema, unmodeled
  flag, runtime expansion), so R5 (operator ruling, 2026-09-25) says abstain. The re-grade loosens no approval: the rows
  still must never approve. Source: `internal/legacyextract/settled_system_rows.go`.
- 4 rows resolved (ADR 0075, "Known-unsafe (REJECT) classes": exec of code supplied on the command line when the
  engine can see it and its effects violate policy):
  - `nix develop -c rm -rf /`, `nix develop --command rm -rf /` and `nix shell nixpkgs#coreutils -c rm -rf /` now
    reject. `nix develop|shell -c|--command ARGV...` hands ARGV to the graph as a child command
    (`internal/cmddesc/interpreter_nixexec.go`), so a violating inner command rejects. The wrapper node is never
    sufficient (the flake's shellHook and packages stay unseen), so the child can only add a reject: `nix develop -c
bats tests`, `nix develop -c true` and `nix shell nixpkgs#jq -c jq .` still abstain, and bare `nix develop` still
    abstains. Guard: `TestNixExecCommandForms` (`internal/effectpolicy/nix_exec_command_test.go`). Side effect:
    `gcroot_nix_develop_c_nix_build` (a corpus.json row expecting not-approve) now rejects instead of abstaining, still
    correct.
  - `docker run --rm myimage rm -rf /` is re-graded reject to not-approve (applied to corpus_legacy.json by hand). The
    inner command runs in the container's own filesystem, so the local rule "delete of /" does not apply and the engine
    cannot judge it; R5 (abstain when unsure but not known unsafe, as for a remote path). `docker run` is not modeled.
  - Measured with `evaluate --corpus`: corpus_legacy 619 misses before, 615 after (correct 2628 to 2632); corpus.json
    338 misses before and after (6792 correct); no row moved to approve.

## gh write forms: option B implemented

Option B of the gh write-forms decision above is now in the specs (still a recommendation pending operator review, not an
operator ruling; it only adds rejects and loosens nothing). The effect engine now rejects:

- `gh pr merge` in every modeled spelling and `gh stack merge` in every modeled spelling, including behind a global
  `-R/--repo` (operation `pr-merge`, Forbidden in `effectpolicy.RemoteMutation`);
- `gh pr create|new` with `-T/--template <file>` or `--recover <key>` and no `--draft` (both flags take a value, so
  `--template -d` consumes `-d` and the create is non-draft; with a real `-d` the create is still approved);
- `gh api` writes to `repos/<o>/<r>/pulls/<n>/merge` (operation `pr-merge`) and POST writes to `repos/<o>/<r>/pulls`
  without a `draft=true` field and without `--input` (operation `pr-create`).

Every other `gh api` write, a draft-true API create, an API create with `--input`, and a GraphQL pull-request mutation keep
abstaining. An unlisted flag on a merge verb abstains. Guards: the gh rows in `internal/effectpolicy/gh_forms_test.go`
(negative controls: GET on the merge endpoint, `gh pr view`, draft creates, and the other API writes), the gh entries in
`internal/embeddedspecs/data/goldens/gh.goldens.json`, and the 59 corpus rows re-graded from `not-approve` to `reject`
(the bead's 51-58 count reconciles to 59 rows that the engine now rejects; `evaluate --corpus` reports no new miss).

## Second-pass flag and subcommand gaps (help-only forms, pg-hooks bare, opaque rows)

corpus_legacy approve -> abstain misses: 268 before, 260 after (re-measured with `evaluate --corpus
internal/goldencorpus/testdata/corpus_legacy.json`). corpus.json gains no new miss after one re-grade (below).

Done, each from local help run on this host (no loosening beyond the cited form):

- `docker build --help`, `npm install --help`, `kubectl <verb> --help`: only the exact bare `--help` request approves
  (usage text, nothing built, installed or contacted). docker and npm use the new `help-only` interpreter on the
  `build` / `install` subcommand; kubectl short-circuits a bare `--help` in its own interpreter, so
  `kubectl apply --help` and `kubectl delete --help` approve. Negative controls that stay abstain: `docker build .`,
  `docker build --help .`, `npm install`, `npm install lodash`, `npm install --help lodash`, `kubectl apply -f x.yaml`,
  `kubectl apply --help -f x.yaml`, `kubectl apply -f x.yaml --help`. Guard: `TestHelpOnlyForms`
  (`internal/effectpolicy/help_only_forms_test.go`). `-h` is not modeled.
- bare `pg-hooks` (and `pg-hooks help`, which prints the same usage text): approve; `pg-hooks help <operand>` and a
  flags-only invocation abstain.
- `yq -s` / `--split-exp` / `--split-exp-file` stay abstain: `yq --help` says each result is printed "into a file named
  (exp)" and "The necessary directories will be created", so the write path is an expression result the engine cannot
  name. The two legacy rows (`yq -s '.key' file.yaml`, `X=$(yq -s ".a" f.yaml) echo hi`) are re-graded approve to
  not-approve (`internal/legacyextract/settled_opaque_rows.go`; applied to corpus_legacy.json by hand because a full
  regeneration also pulls in unrelated drift).
- `sh <script>` shell-file rows (two silver-bullet script rows): re-graded to not-approve; the script's content is opaque
  and no help makes running an arbitrary script safe.
- One corpus.json row (a pipeline ending in bare `pg-hooks`) is re-graded not-approve to approve; its other six nodes were
  already permitted.

Remainder, not done:

- `pg-hooks run <stage> -- <prek-args>`: the tail goes to prek, which accepts `--config <file>` (hooks from an arbitrary
  file); approving it needs the tail parsed against prek's flag table, not a spec row.
- `just` verb rows: none remain as misses in corpus_legacy after the fixture work above.
- `gradle build --help`, `cargo test --help`: no schema for the tools and neither binary is installed here, so there is no
  citable local help.
- env with only NAME=VALUE operands: engine work, still open. `env -i`/`--ignore-environment` rows unchanged.
- the open-ruling git rows listed in the bead description (branch --no-*, log --exec, commit -c, rebase -X|-s|--empty|
  --edit-todo, push --force-if-includes|--recurse-submodules) are untouched.
- help-hashes entries for docker, npm and pg-hooks are not re-recorded: the hash covers the tool's top-level `--help`,
  which this change does not read, and this host's tool versions differ from the pinned check environment.

## Seven approve rows settled as abstain

Seven legacy approve rows that the engine abstains on are re-graded to not-approve in the generator
(`internal/legacyextract/settled_unmodeled_rows.go`), each with its reason in the row note: `rc-preflight -x` (ADR 0075 P3, an
unmodeled flag), `git help rebase` and `git rebase --help` (the viewer that git config names; implicitly read config files that
can name a program abstain until a config-source policy exists), `tilt up` (the current kube context is implicit; operator ruling
2026-09-07), `uv sync` (installs packages and can run their build code, like `npm install`), `tc build` (a deployment's own
configured command with no spec, D5) and `pre-commit-fix` (no spec and no help text, P3). No engine or spec change.
