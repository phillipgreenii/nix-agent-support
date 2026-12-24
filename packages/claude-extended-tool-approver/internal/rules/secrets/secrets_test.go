package secrets

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmdparse"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/hookio"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/patheval"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/secretpath"
)

func bashInput(cmd string) *hookio.HookInput {
	ti, _ := json.Marshal(hookio.BashToolInput{Command: cmd})
	return &hookio.HookInput{ToolName: "Bash", ToolInput: ti}
}

func fileInput(tool, path string) *hookio.HookInput {
	ti, _ := json.Marshal(hookio.FileToolInput{FilePath: path})
	return &hookio.HookInput{ToolName: tool, ToolInput: ti}
}

func searchInput(tool, pattern, path string) *hookio.HookInput {
	ti, _ := json.Marshal(hookio.SearchToolInput{Pattern: pattern, Path: path})
	return &hookio.HookInput{ToolName: tool, ToolInput: ti}
}

func TestRule(t *testing.T) {
	// No sandbox deny config → a secret path is Ask (not Reject).
	r := New(patheval.NewWithCWD("/project", "/project"))
	tests := []struct {
		name  string
		input *hookio.HookInput
		want  hookio.Decision
	}{
		// Bash reads of secrets → Ask
		{"cat claude credentials", bashInput("cat ~/.claude/.credentials"), hookio.Ask},
		{"cat linux credentials json", bashInput("cat ~/.claude/.credentials.json"), hookio.Ask},
		{"cat bare dotenv", bashInput("cat .env"), hookio.Ask},
		{"cat a real secret json under secrets/", bashInput("cat secrets/svc/prod-token.json"), hookio.Ask},
		{"head ssh config", bashInput("head -n 5 ~/.ssh/config"), hookio.Ask},
		// grep whose FILE arg is a secret (pattern is not) → Ask
		{"grep into ssh config", bashInput("grep Host ~/.ssh/config"), hookio.Ask},

		// False-positive avoidance (pg2-ia640.2): the grep/rg positional PATTERN,
		// grep -e pattern values, rg value-flag values, and the jq value
		// flags + bare filter are NOT secret file paths — must Abstain, not Ask.
		{"grep pattern .env is not a file", bashInput("grep .env file.log"), hookio.NoOpinion},
		{"rg pattern .env is not a file", bashInput("rg .env somefile.log"), hookio.NoOpinion},
		{"grep -e .env pattern value is not a file", bashInput("grep -e .env file.log"), hookio.NoOpinion},
		{"rg -g glob value is not a file", bashInput("rg -g '*.env' pattern file.log"), hookio.NoOpinion},

		// `-f`/`--file` IS A READ, and this row asserted the opposite until pg2-ygjs5.
		// It is the one pg2-ia640.2 row that changed verdict, deliberately: `-f FILE` is
		// grep's PATTERN FILE, so grep OPENS it and its contents become the patterns.
		// Grouping it with `-e` was the mistake — `-e`'s operand is the pattern ITSELF
		// and is never opened, while `-f`'s operand is a file — and treating the two
		// alike is what made `grep -f ~/.ssh/id_rsa x.log` auto-approve while the
		// positional control `grep pat ~/.ssh/id_rsa` rejected. Unlike its siblings
		// above, this row was synthetic table coverage rather than an observed asklog
		// invocation, so no measured false positive is reintroduced by flipping it.
		{"grep -f .env READS .env as the pattern file", bashInput("grep -f .env file.log"), hookio.Ask},
		{"jq --arg value .env is not a file", bashInput("jq --arg x .env '.'"), hookio.NoOpinion},
		{"jq bare filter .credentials is not a file", bashInput("jq '.credentials' data.json"), hookio.NoOpinion},

		// pg2-ia640.1: M4's unconditional "*.pem"/"*.key" suffix arm makes the
		// yq FILTER SYNTAX token ".key" itself look like a secret basename
		// unless yq gets jq's carve-out too — this is that gap, closed by
		// adding "yq" to secretCandidateArgs' "jq" case. Without the fix this
		// row Asks; the file it operates on is an ordinary, non-secret path.
		{"yq bare filter .key is not a file (pg2-ia640.1 M4 gap)", bashInput("yq '.key' file.yaml"), hookio.NoOpinion},

		// Regression — a real secret FILE arg still Asks (pattern/filter exemption
		// must not suppress the actual secret file reference).
		{"grep password into dotenv FILE", bashInput("grep password .env"), hookio.Ask},
		{"jq token filter over auth.json FILE", bashInput("jq '.token' auth.json"), hookio.Ask},
		// The yq carve-out drops the FILTER positional only — a real secret FILE
		// argument (here a pg2-ia640.1 M4 "*.pem" match) must still Ask.
		{"yq filter over a real secret FILE (M4 pem) still Asks", bashInput("yq '.key' server.pem"), hookio.Ask},
		// stdin redirect read of a secret must not bypass the check
		{"cat stdin-redirect from a real secret under secrets/", bashInput("cat < secrets/svc/prod-token.json"), hookio.Ask},
		// sh/bash -c '<inner>' must not bypass the check
		{"bash -c cat dotenv", bashInput("bash -c 'cat .env'"), hookio.Ask},
		{"sh -c cat credentials", bashInput("sh -c \"cat ~/.claude/.credentials\""), hookio.Ask},
		// Combined single-dash short-flag groups ending in `c` (bash -lc, sh -ilc)
		// are also `-c` wrappers — the inner command is the NEXT token and must be
		// scanned (pg2-ia640.4).
		{"bash -lc cat dotenv", bashInput("bash -lc 'cat .env'"), hookio.Ask},
		{"bash -ilc cat credentials", bashInput("bash -ilc 'cat ~/.claude/.credentials'"), hookio.Ask},
		{"sh -ilc cat a real secret json under secrets/", bashInput("sh -ilc 'cat secrets/svc/prod-token.json'"), hookio.Ask},
		// env exec-prefix is unwrapped by cmdparse, so the combined-flag wrapper
		// inside it is still scanned (regression guard for the env path).
		{"env bash -lc cat dotenv", bashInput("env bash -lc 'cat .env'"), hookio.Ask},
		// Nested combined-flag wrappers recurse within the maxShellUnwrap cap.
		{"nested bash -lc sh -lc cat dotenv", bashInput("bash -lc 'sh -lc \"cat .env\"'"), hookio.Ask},
		// OVER-MATCH GUARD: a `--` long option that merely contains `c` must NOT be
		// treated as a `-c` wrapper (else its following token — the rcfile path — is
		// wrongly scanned as an inner command).
		{"bash --rcfile not a wrapper", bashInput("bash --rcfile ~/.bashrc"), hookio.NoOpinion},
		// A combined-flag wrapper whose inner command reads no secret must not
		// over-fire.
		{"bash -lc echo hi", bashInput("bash -lc 'echo hi'"), hookio.NoOpinion},

		// False-positive avoidance (pg2-ia640.5): a FREE-TEXT MESSAGE value is
		// stored as text, never opened, so a credential path merely NAMED inside
		// one is not a reference — must Abstain, so the safe-command approval of
		// `bd` (safecmds' "bd": true) is reached instead of a prompt.
		{"bd close --reason prose", bashInput(`bd close pg2-x --reason "cert probe via ~/.ssh/agent glob"`), hookio.NoOpinion},
		{"bd close --reason=prose (equals spelling)", bashInput(`bd close pg2-x --reason="cert probe via ~/.ssh/agent glob"`), hookio.NoOpinion},
		{"bd create --title prose", bashInput(`bd create --title "SECURITY: ~/.ssh/agent glob probe"`), hookio.NoOpinion},
		{"bd create --description prose", bashInput(`bd create --description "names a/secrets/prod.yaml"`), hookio.NoOpinion},
		{"bd update --append-notes prose", bashInput(`bd update pg2-x --append-notes "cert probe via ~/.ssh/agent glob"`), hookio.NoOpinion},
		{"bd comment body positional prose", bashInput(`bd comment pg2-x "cert probe via ~/.ssh/agent glob"`), hookio.NoOpinion},

		// tc-3bmy: bb has the SAME false-positive class as bd, but its prose is
		// a bare positional or a --set/--set-json VALUE rather than a named
		// flag's value (bb has no --description/--notes/--reason/--title
		// flags at all).
		{"bb note positional prose", bashInput(`bb note task-abc "see ~/.ssh/id_rsa for details"`), hookio.NoOpinion},
		{"bb comment add positional prose", bashInput(`bb comment add task-abc "cert probe via ~/.ssh/agent glob"`), hookio.NoOpinion},
		{"bb add positional title prose", bashInput(`bb add "SECURITY note about ~/.ssh/agent"`), hookio.NoOpinion},
		{"bb task create positional title prose", bashInput(`bb task create "SECURITY note about ~/.ssh/agent"`), hookio.NoOpinion},
		{"bb put --set body.description prose", bashInput(`bb put --id task-abc --set "body.description=names a/secrets/prod.yaml"`), hookio.NoOpinion},
		{"bb put --set body.title prose", bashInput(`bb put --id task-abc --set "body.title=SECURITY ~/.ssh/agent"`), hookio.NoOpinion},
		{"bb task update --set body.title prose", bashInput(`bb task update task-abc --set "body.title=cert probe via ~/.ssh/agent glob"`), hookio.NoOpinion},
		{"bb --set-json body.description prose", bashInput(`bb put --id task-abc --set-json 'body.description="names a/secrets/prod.yaml"'`), hookio.NoOpinion},
		{"bb --set equals-glued spelling", bashInput(`bb put --id task-abc --set="body.description=names a/secrets/prod.yaml"`), hookio.NoOpinion},
		{"git commit -m prose", bashInput(`git commit -m "drop the docs/secrets/prod.yaml example"`), hookio.NoOpinion},
		{"git commit --message prose", bashInput(`git commit --message "cert probe via ~/.ssh/agent glob"`), hookio.NoOpinion},
		{"git -C dir commit -m prose", bashInput(`git -C /repo commit -m "cert probe via ~/.ssh/agent glob"`), hookio.NoOpinion},
		{"gh pr comment --body prose", bashInput(`gh pr comment 1 --body "cert probe via ~/.ssh/agent glob"`), hookio.NoOpinion},
		{"gh issue create -t/-b prose", bashInput(`gh issue create -t "fix ~/.ssh/agent glob" -b "body a/secrets/x"`), hookio.NoOpinion},

		// pg2-e1163: `git grep`'s positional search PATTERN is not itself a
		// file any more than bare grep/rg's is (pg2-ia640.2's carve-out above),
		// but before this fix `secretCandidateArgs` keyed the carve-out on
		// filepath.Base(pc.Executable) == "grep"/"rg", which is "git" for
		// `git grep`, so it fell into the message-arg branch instead — one
		// with no concept of a search pattern — and the regex reached
		// secretpath.IsSecret unfiltered. These three are the EXACT reproducers
		// measured in the production asklog (rows 327331/327334/368333/359192)
		// that pg2-ia640.1's own runtime audit surfaced when it added M4's
		// unconditional "*.pem"/"*.key" suffix rule: the pattern's alternation
		// ends in ".pem"/".key", which is precisely what M4 now matches.
		{"git grep -n pattern ending .pem|.key is not a file", bashInput(`git grep -n -E '\.pem|\.key' main -- some/path`), hookio.NoOpinion},
		{"git grep -l pattern ending .pem|.key is not a file", bashInput(`git grep -l -E '\.pem|\.key' main -- some/path`), hookio.NoOpinion},
		{"git grep -c pattern ending .pem|.key is not a file", bashInput(`git grep -c -E '\.pem|\.key' main -- some/path`), hookio.NoOpinion},
		// The bare grep/rg carve-out is keyed on the literal "grep" token
		// appearing right after any leading `git -C <dir>` pairs (gitGrepArgs)
		// — the same "-C is the one global flag recognized" imprecision
		// gitTakesMessage's own doc accepts for the message-flag case.
		{"git -C dir grep pattern ending .pem is not a file", bashInput(`git -C /repo grep -E '\.pem|\.key' main -- some/path`), hookio.NoOpinion},
		// A plain, non-M4-shaped pattern must abstain too — mirrors the bare
		// "grep pattern .env is not a file" control above.
		{"git grep pattern .env is not a file", bashInput("git grep .env file.log"), hookio.NoOpinion},
		// `git grep -f FILE` reads FILE as the pattern SOURCE (grep's own -f
		// semantics, unaffected by which binary is invoked) — mirrors the bare
		// "grep -f .env READS .env as the pattern file" control above.
		{"git grep -f .env READS .env as the pattern file", bashInput("git grep -f .env file.log"), hookio.Ask},
		// REGRESSION GUARDS: the pattern-exemption must not suppress a REAL
		// secret FILE argument to `git grep` — mirrors the bare-grep regression
		// controls above (M1 `.ssh` component and M4 `.pem` suffix).
		{"git grep into a secrets/ FILE still Asks", bashInput("git grep TODO secrets/.ssh/id_rsa"), hookio.Ask},
		{"git grep into a .pem FILE (M4) still Asks", bashInput("git grep foo server.pem"), hookio.Ask},
		{"git -C dir grep into a secrets/ FILE still Asks", bashInput("git -C /repo grep TODO secrets/.ssh/id_rsa"), hookio.Ask},
		// SCOPE BOUNDARY: a git subcommand other than "grep" must be completely
		// unaffected by gitGrepArgs — the carve-out is scoped to the literal
		// "grep" token, deliberately NOT generalized to git's OTHER
		// pattern-taking flags (the bead's own caution against widening
		// gitTakesMessage-style recognition beyond grep itself). `git log
		// --grep=<pattern>` is a DIFFERENT subcommand than `git grep`, so its
		// value is not exempted and reaches secretpath.IsSecret exactly as it
		// did before this fix — this pins that pg2-e1163 does not leak into it.
		{"git log --grep is a different subcommand, unaffected by the fix", bashInput(`git log --grep='\.pem|\.key'`), hookio.Ask},

		// pg2-zybju: `git ls-files` only LISTS tracked names, so its pathspec
		// operands are not files being read. The first row is the EXACT command a
		// real review worker ran (an existence check whose output was empty); before
		// this fix its `.env.yarn` pathspecs made the rule ask, which in an
		// unattended session became a denial of a benign command.
		{"git ls-files -- .env.yarn pathspecs are not a read", bashInput("git ls-files -- .env.yarn */.env.yarn"), hookio.NoOpinion},
		{"git ls-files .envrc pathspec is not a read", bashInput("git ls-files .envrc"), hookio.NoOpinion},
		{"git ls-files -o with a secret pathspec is not a read", bashInput("git ls-files -o -- secrets/.ssh/id_rsa"), hookio.NoOpinion},
		{"git -C dir ls-files pathspec is not a read", bashInput("git -C /repo ls-files -- .env"), hookio.NoOpinion},
		// What stays screened. The -C operand: git enters that directory.
		{"git -C <secret dir> ls-files still Asks about the directory", bashInput("git -C ~/.ssh ls-files"), hookio.Ask},
		// Options that make git OPEN a named file keep every operand screened, in
		// every spelling git accepts, including unambiguous abbreviations.
		{"git ls-files -X reads the file as exclude patterns", bashInput("git ls-files -X .envrc"), hookio.Ask},
		// The glued short-flag spelling is ONE argv token (`-X.envrc`), which the
		// operand loop used to skip as a flag; it must get the SAME verdict as the
		// separated form, in a cluster too (`-oX.envrc`, and `-oX .envrc` whose file
		// operand is the next token), and with its shell quoting resolved.
		{"git ls-files -X<file> glued reads the file", bashInput("git ls-files -X.envrc"), hookio.Ask},
		{"git ls-files -X<file> glued after -C reads the file", bashInput("git -C /repo ls-files -X.envrc"), hookio.Ask},
		{"git ls-files -oX<file> cluster reads the file", bashInput("git ls-files -oX.envrc"), hookio.Ask},
		{"git ls-files -oX <file> cluster reads the next operand", bashInput("git ls-files -oX .envrc"), hookio.Ask},
		{"git ls-files -X'<file>' glued and quoted reads the file", bashInput("git ls-files -X'.envrc'"), hookio.Ask},
		{"git ls-files -X<secret path> glued reads the file", bashInput("git ls-files -X$HOME/.ssh/id_rsa"), hookio.Ask},
		// Control: a glued -X file that is NOT secret stays unscreened, so the fix does
		// not turn every -X into a prompt.
		{"git ls-files -X<non-secret file> glued is not a secret read", bashInput("git ls-files -X.gitignore"), hookio.NoOpinion},
		{"git ls-files --exclude-from reads the file", bashInput("git ls-files --exclude-from=.envrc"), hookio.Ask},
		{"git ls-files abbreviated --exclude-fr reads the file", bashInput("git ls-files --exclude-fr .envrc"), hookio.Ask},
		{"git ls-files --exclude-per-directory reads files by name", bashInput("git ls-files --exclude-per-directory=.envrc"), hookio.Ask},
		// Fail-safe: ANY --e... long option disables the carve-out (an extra prompt
		// for the harmless --exclude-standard, never a missed read).
		{"git ls-files --exclude-standard falls back to screening operands", bashInput("git ls-files -o --exclude-standard -- .env"), hookio.Ask},
		// SCOPE BOUNDARY: subcommands that PRINT or STAGE content keep screening
		// their operands, and so do name-only siblings with no measured false
		// positive.
		{"git diff -- .env prints content, still Asks", bashInput("git diff -- .env"), hookio.Ask},
		{"git add .env stages content, still Asks", bashInput("git add .env"), hookio.Ask},
		{"git log -p -- .env prints content, still Asks", bashInput("git log -p -- .env"), hookio.Ask},
		{"git status -- .env is not covered by the ls-files carve-out", bashInput("git status -- .env"), hookio.Ask},

		// ANTI-BYPASS GUARDS for the same carve-out. Each of these Asks TODAY and
		// must keep Asking; between them they pin every boundary the carve-out
		// claims (see cmdparse.SkipMessageArgs and secretCandidateArgs).
		//
		// The skip is keyed on an ENUMERATED set of executables, so a command that
		// OPENS its arguments is unaffected even with a message-shaped flag.
		{"cp is not in the skip table", bashInput("cp ~/.ssh/id_rsa /tmp"), hookio.Ask},
		{"unlisted command with a --reason flag", bashInput(`notes-tool --reason ~/.ssh/id_rsa`), hookio.Ask},
		// The file-taking flags read the message FROM a path, so their VALUE stays
		// a candidate. `git commit -F` is the most important of these: it passes
		// only because -F is absent from the message table — a "drop the token
		// after any listed flag" implementation breaks it silently.
		{"git commit -F path still Asks", bashInput("git commit -F ~/.ssh/id_rsa"), hookio.Ask},
		{"git commit --file path still Asks", bashInput("git commit --file ~/.ssh/id_rsa"), hookio.Ask},
		{"gh pr create --body-file path still Asks", bashInput("gh pr create --body-file ~/.ssh/id_rsa"), hookio.Ask},
		{"bd comment --file path still Asks", bashInput("bd comment x --file secrets/id_rsa.pem"), hookio.Ask},
		// `-m` is BOOLEAN outside gitMessageSubcommands, so the token after it is a
		// real pathspec there (git checkout -m = --merge).
		{"git checkout -m pathspec still Asks", bashInput("git checkout -m ~/.ssh/config"), hookio.Ask},
		// After a bare `--` a token is an operand, not a flag, so a path cannot be
		// hidden by prefixing it with a message flag name.
		{"git commit -- -m path still Asks", bashInput("git commit -- -m ~/.ssh/id_rsa"), hookio.Ask},
		// Only the BODY positional of `bd comment <id> <body>` is dropped.
		{"bd comment id positional still Asks", bashInput("bd comment ~/.ssh/id_rsa body"), hookio.Ask},
		{"bd -C dir value still Asks", bashInput("bd -C secrets/.ssh comment x body"), hookio.Ask},
		// Getting the FILE'S CONTENT into a message is a different construct, and
		// each is still checked: a redirection, and a shell -c wrapper.
		{"bd comment with stdin redirect still Asks", bashInput("bd comment x body < secrets/id_rsa.pem"), hookio.Ask},

		// tc-3bmy: bb ANTI-BYPASS guards. bb genuinely has NO path-taking
		// argument anywhere in its CLI (verified against bb --help, bb help -a,
		// bb agent-prime, bb info, bb types -- no attachment/file/body-file/
		// graph-style flag exists), so there is no "real secret path passed to
		// a bb path-taking arg" case to pin the way bd's -F/--file/--body-file
		// rows do. These negative controls instead pin the boundaries
		// SkipBBProseArgs DOES have: only the enumerated positional/field slot
		// is dropped, and a path-shaped value in every OTHER position still
		// Asks.
		{"bb non-prose subcommand keeps a path argument", bashInput("bb show task-abc secrets/id_rsa.pem"), hookio.Ask},
		{"bb note id positional still Asks", bashInput("bb note ~/.ssh/id_rsa body"), hookio.Ask},
		{"bb comment add with a flag before target-id keeps every positional", bashInput("bb comment add --author a ~/.ssh/id_rsa body"), hookio.Ask},
		{"bb --set on a non-prose field still Asks", bashInput("bb task update task-abc --set body.owner=~/.ssh/id_rsa"), hookio.Ask},
		{"bb put -- --set body.title=path still Asks", bashInput("bb put -- --set body.title=~/.ssh/id_rsa"), hookio.Ask},
		{"bb note with stdin redirect still Asks", bashInput("bb note x body < secrets/id_rsa.pem"), hookio.Ask},
		{"bash -lc inside a bd comment body still Asks", bashInput(`bd comment x "$(echo hi)" && bash -lc 'cat ~/.ssh/id_rsa'`), hookio.Ask},

		// Bash without a secret path → Abstain (defer to rest of chain)
		{"cat readme", bashInput("cat README.md"), hookio.NoOpinion},
		{"echo hello", bashInput("echo hello"), hookio.NoOpinion},
		{"ls tmp", bashInput("ls /tmp"), hookio.NoOpinion},
		// bare "secrets" word (kubectl subcommand) must NOT be flagged
		{"kubectl get secrets not flagged", bashInput("kubectl get secrets"), hookio.NoOpinion},

		// File tools
		{"Read credentials", fileInput("Read", "~/.claude/.credentials"), hookio.Ask},
		{"Read normal file", fileInput("Read", "internal/main.go"), hookio.NoOpinion},
		{"Write to secret", fileInput("Write", "~/.ssh/authorized_keys"), hookio.Ask},
		{"Edit normal file", fileInput("Edit", "src/app.go"), hookio.NoOpinion},

		// Search tools
		{"Grep in a WellKnownSecret dir", searchInput("Grep", "password", "secrets/.ssh/"), hookio.Ask},
		{"Grep normal dir", searchInput("Grep", "TODO", "internal/"), hookio.NoOpinion},
		{"Glob no path", searchInput("Glob", "**/*.go", ""), hookio.NoOpinion},

		// Unrelated tools → Abstain
		{"WebFetch", &hookio.HookInput{ToolName: "WebFetch"}, hookio.NoOpinion},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := hookio.Verdict(r.Evaluate(tt.input))
			if got.Decision != tt.want {
				t.Errorf("Evaluate(%s) decision = %v, want %v (reason %q)", tt.name, got.Decision, tt.want, got.Reason)
			}
			if got.Decision != hookio.NoOpinion && got.Module != r.Name() {
				t.Errorf("Evaluate(%s) module = %q, want %q", tt.name, got.Module, r.Name())
			}
		})
	}
}

// TestRule_DenyListedSecretRejects verifies that when a secret path is ALSO
// deny-listed the rule returns Reject (preserving the hard block path-safety
// would give, since this rule runs before path-safety) rather than downgrading
// it to Ask.
func TestRule_DenyListedSecretRejects(t *testing.T) {
	pe := patheval.NewWithCWD("/project", "/project")
	pe.SetSandboxConfig(&patheval.SandboxFilesystemConfig{
		DenyRead: []string{"/Users/testuser/.ssh"},
	})
	r := New(pe)
	tests := []struct {
		name  string
		input *hookio.HookInput
		want  hookio.Decision
	}{
		{"Read deny-listed ssh key", fileInput("Read", "/Users/testuser/.ssh/id_rsa"), hookio.Reject},
		{"cat deny-listed ssh key", bashInput("cat /Users/testuser/.ssh/id_rsa"), hookio.Reject},
		// A secret NOT under the deny path still only prompts.
		{"Read non-denied secret", fileInput("Read", "/Users/testuser/.claude/.credentials"), hookio.Ask},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := hookio.Verdict(r.Evaluate(tt.input)); got.Decision != tt.want {
				t.Errorf("Evaluate(%s) = %v, want %v (reason %q)", tt.name, got.Decision, tt.want, got.Reason)
			}
		})
	}
}

// TestRule_GluedQuoteParity is pg2-6f2gu's relation-fixture requirement, the
// secrets-rule analog of gh's TestGH_Api_GluedQuoteParity (pg2-9zgso): a value
// GLUED to an unquoted flag name AND quoted (`--file='X'`) must reach the SAME
// verdict as the unquoted glued spelling (`--file=X`) and the space-separated
// spelling (`--file X`) — all three are identical to the shell, and pg2-cu3ro's
// own acceptance criteria already pinned the first two as a relation; this adds
// the third spelling cmdparse.GluedFlagValue never stripped quotes from.
//
// It runs with a DenyRead sandbox config so the ssh-key row exercises the Reject
// branch (configRef/denyListed), not just Ask — the branch the audit's own
// example (`cat --file='~/.ssh/id_rsa'`) singled out, and MEASURED to regress to
// Ask pre-fix once the path is actually deny-listed (an unconfigured `~/.ssh/…`
// happens to still classify correctly even quoted, because its secret-directory
// match lands on a MIDDLE path segment the quotes never touch — see the decision
// comment at firstSecretRef's GluedFlagValue call for why that one example is not
// a reliable witness on its own).
func TestRule_GluedQuoteParity(t *testing.T) {
	pe := patheval.NewWithCWD("/project", "/project")
	pe.SetSandboxConfig(&patheval.SandboxFilesystemConfig{
		DenyRead: []string{"/Users/testuser/.ssh"},
	})
	r := New(pe)

	cases := []struct {
		prefix, flag, path string
		want               hookio.Decision
	}{
		// Deny-listed: the basename/prefix comparison this fix repairs.
		{"cat", "--file", "/Users/testuser/.ssh/id_rsa", hookio.Reject},
		{"git commit", "--file", "/Users/testuser/.ssh/id_rsa", hookio.Reject},
		// Secret-shaped but not deny-listed: classification hinges on the LAST
		// segment (basename) or the WHOLE string (no "/" at all) — exactly the
		// arms a boundary quote corrupts.
		{"cat", "--file", ".ssh/notes.txt", hookio.Ask},
		{"cat", "--file", ".env", hookio.Ask},
		{"cat", "--file", "auth.json", hookio.Ask},
	}
	for _, c := range cases {
		spaced := c.prefix + " " + c.flag + " " + c.path
		gluedPlain := c.prefix + " " + c.flag + "=" + c.path
		gluedQuoted := c.prefix + " " + c.flag + "='" + c.path + "'"

		sv := hookio.Verdict(r.Evaluate(bashInput(spaced)))
		gv := hookio.Verdict(r.Evaluate(bashInput(gluedPlain)))
		qv := hookio.Verdict(r.Evaluate(bashInput(gluedQuoted)))

		if gv.Decision != sv.Decision {
			t.Errorf("GLUED-SPELLING DISAGREEMENT: %q is %s but %q is %s (pg2-cu3ro)",
				gluedPlain, gv.Decision, spaced, sv.Decision)
		}
		if qv.Decision != sv.Decision {
			t.Errorf("GLUED-QUOTE DISAGREEMENT: %q is %s (%s) but %q is %s (%s) — both are identical to the shell and MUST reach the same verdict (pg2-6f2gu)",
				gluedQuoted, qv.Decision, qv.Reason, spaced, sv.Decision, sv.Reason)
		}
		// Pin the DIRECTION too, not just the relation — all three spellings must
		// agree by both reaching the CORRECT verdict, not by all three regressing.
		for _, tt := range []struct {
			cmd string
			got hookio.Decision
		}{
			{spaced, sv.Decision}, {gluedPlain, gv.Decision}, {gluedQuoted, qv.Decision},
		} {
			if tt.got != c.want {
				t.Errorf("cmd %q: got %s, want %s", tt.cmd, tt.got, c.want)
			}
		}
	}
}

// TestRule_MalformedGluedQuotingAsks supersedes pg2-6f2gu's
// TestRule_MalformedGluedQuotingDoesNotRegress: a glued value whose quoting is
// malformed — an interior wrapper character (multi-segment concatenation) or a
// double-wrapped value — is NOT a clean unwrap, so cmdparse.UnwrapGluedQuotes
// declines (its own documented residual-case behavior, pg2-9zgso). pg2-6f2gu's
// version of this test pinned Abstain for that case, reasoning that "a value
// that fails to unwrap cleanly is never a clean match either" for its two
// fixtures — TRUE of secretpath.IsSecret's literal-string match, but NOT a
// security argument: it only showed the OLD unwrap call was a no-op on THESE
// bytes, never that leaving the malformed subset unclassified was safe in
// general. pg2-52eod treats it as the SAME "cannot classify" signal
// GluedFlagValue reports for every other caller (see its doc) and asks rather
// than silently falling through — closing exactly the gap a path-shaped
// secret would otherwise still have: this rule is the ONLY one that can catch
// a BARENAME secret like ".env" at all (safe-commands' zone check never
// considers it, since it carries no "/"/"./"/"../"/"~" prefix — see
// pathCandidate's doc in internal/rules/safecmds), so falling through here
// would leave `cat --file=”.env”`-shaped commands with NO rule flagging them.
//
// Each fixture uses ".env" — a basename-only secret with no "/" at all —
// specifically so there is no directory-component coincidence to muddy the
// read (contrast the GluedQuoteParity fixtures above, whose ssh-key row is a
// "/"-separated path).
func TestRule_MalformedGluedQuotingAsks(t *testing.T) {
	pe := patheval.NewWithCWD("/project", "/project")
	r := New(pe)

	tests := []struct {
		name string
		cmd  string
	}{
		{
			"interior contains the wrapper character (multi-segment concatenation)",
			"cat --file='.env'x'.env'",
		},
		{
			"double-wrapped: outer pair around an already-quoted inner value",
			"cat --file=''.env''",
		},
		// pg2-e1163: git grep now routes through the SAME SkipGrepPattern call
		// as bare grep/rg, so it must fail closed on the same malformed glued
		// file-flag value bare `grep` does — proving the malformed signal
		// actually propagates out of the new gitGrepArgs branch rather than
		// being silently dropped (secretCandidateArgs' malformed return).
		{
			"git grep --file glued value has interior wrapper character",
			"git grep --file='.env'x'.env' file.log",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := hookio.Verdict(r.Evaluate(bashInput(tt.cmd)))
			if got.Decision != hookio.Ask {
				t.Errorf("cmd %q: got %s (%s), want ask — malformed glued quoting cannot be classified and must fail closed (pg2-52eod)", tt.cmd, got.Decision, got.Reason)
			}
		})
	}
}

// TestRule_SpuriousEqualsInsideQuotedGluedValueDoesNotAsk is pg2-su2eh's
// regression guard, and the deliberate MIRROR of TestRule_MalformedGluedQuotingAsks
// above: that test pins genuinely unresolvable quoting (an interior wrapper
// character, a double-wrapped value) correctly asking; this one pins that a
// token which was NEVER a `--flag=value` pair in the first place must not be
// dragged into the same "cannot classify" bucket just because it happens to
// contain a literal "=" inside its quoting.
//
// pg2-52eod centralized cmdparse.GluedFlagValue to split on the FIRST "=" in a
// token via a quote-blind strings.Cut. For a short flag with no "="-flag
// convention of its own (awk's `-F`, git log's `-S`) whose glued, quoted value
// happens to contain a literal "=", that first "=" lands INSIDE the quoted
// region rather than at any real flag/value boundary — the fragment after it
// opens with a stray quote UnwrapGluedQuotes cannot resolve, so the (fixed)
// primitive used to report malformed on a token that was never a candidate at
// all. Measured on main @07b9600b (360,523-row corpus replay): ~21 rows here,
// mostly `bd ... --acceptance="<prose containing an example like this>"`
// shapes, got an unnecessary Ask ("shell quoting this rule cannot resolve").
//
// The `bd --acceptance=` fixture below is this bead-CHAIN's own bd usage,
// literally: an acceptance-criteria value that mentions the git-log pickaxe
// example as unquoted prose splits, at the shell level, into separate argv
// tokens — one of which is `-S'plan_count{query_name="x"}'` on its own,
// reproducing the identical mechanism inside a `bd update` command. Each
// fixture is confirmed, by temporarily reverting internal/cmdparse/argflags.go
// and re-running this exact table, to Ask before this bead's fix and to
// Abstain after it.
func TestRule_SpuriousEqualsInsideQuotedGluedValueDoesNotAsk(t *testing.T) {
	pe := patheval.NewWithCWD("/project", "/project")
	r := New(pe)

	tests := []struct {
		name string
		cmd  string
	}{
		{
			"awk field separator, double-quoted, value is \"=\"",
			`awk -F"=" '{print $1}' file.txt`,
		},
		{
			"git log pickaxe search string containing a literal = inside single quotes",
			`git log -S'plan_count{query_name="x"}'`,
		},
		{
			"bd acceptance value, unquoted, embeds the pickaxe example verbatim",
			`bd update pg2-x --acceptance=Add tests for awk -F"=" and git log -S'plan_count{query_name="x"}' shapes`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := hookio.Verdict(r.Evaluate(bashInput(tt.cmd)))
			if got.Decision == hookio.Ask {
				t.Errorf("cmd %q: got ask (%s), want NOT ask — this token was never a `--flag=value` pair; the \"=\" it contains is inside quoting, not a real flag/value boundary (pg2-su2eh)", tt.cmd, got.Reason)
			}
		})
	}
}

// TestRule_UnterminatedGluedQuoteStillAbstains is the ONE case
// TestRule_MalformedGluedQuotingAsks does not cover: a quote that never
// closes ANYWHERE in the rest of the command text is not a "declined unwrap"
// at all — it makes the WHOLE command unparseable, so cmdparse.Parse returns
// zero leaves and this rule's own loop body never runs (there is no argument
// to test, malformed or otherwise). That is a DIFFERENT floor entirely (an
// unparseable command is Abstain from every rule, not a decision this rule
// makes), so it is pinned separately rather than folded into the ask-case
// fixtures above.
func TestRule_UnterminatedGluedQuoteStillAbstains(t *testing.T) {
	r := New(patheval.NewWithCWD("/project", "/project"))
	got := hookio.Verdict(r.Evaluate(bashInput("cat --file='.env")))
	if got.Decision != hookio.NoOpinion {
		t.Errorf("cmd %q: got %s (%s), want abstain — an unterminated top-level quote fails cmdparse.Parse, so this rule never even sees an argument to classify", "cat --file='.env", got.Decision, got.Reason)
	}
}

// asklogRow returns the VERBATIM command text of an observed asklog row, held in
// testdata so the fixture is byte-exact rather than a Go-escaped paraphrase (the
// bodies are multi-line and contain quotes, backticks and the `'"'"'` shell
// idiom, none of which survive retyping). Only the trailing newline the export
// added is removed.
func asklogRow(t *testing.T, id string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "asklog-row-"+id+".cmd"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSuffix(string(b), "\n")
}

// unfilteredArgsHaveSecret reports whether any argument of any leaf of cmd is
// lexically secret — i.e. exactly what the PRE-carve-out candidate set (an
// unfiltered pc.Args, minus the `-`-prefixed tokens firstSecretRef skips) handed
// to secretpath.IsSecret.
//
// It is the PRECONDITION of every fixture below, and it is what stops those
// fixtures from passing for the wrong reason: a command whose prose no longer
// names a credential path would Abstain with or without the carve-out, so the
// test would keep passing while testing nothing.
func unfilteredArgsHaveSecret(cmd string) bool {
	for _, pc := range cmdparse.Parse(cmd) {
		for _, a := range pc.Args {
			if strings.HasPrefix(a, "-") {
				continue
			}
			if secretpath.IsSecret(a) {
				return true
			}
		}
	}
	return false
}

// The four observed asklog rows of pg2-ia640.5, replayed VERBATIM: a `bd` command
// whose free-text body/reason/title/description merely MENTIONS a `.ssh/` or
// `secrets/` path reads, writes and executes nothing, so this rule must Abstain
// and let the chain reach safecmds, where `bd` is allow-listed.
func TestRule_ObservedAsklogRows_MessageProseAbstains(t *testing.T) {
	r := New(patheval.NewWithCWD("/project", "/project"))
	for _, tt := range []struct {
		row  string
		what string
	}{
		{"313634", "bd close --reason (the close of pg2-ia640.2, the bead that fixed the PREVIOUS instance)"},
		{"325419", "bd comment <id> <~40-line body naming ~/.ssh/agent>"},
		{"325591", "bd create --title/--description (multi-line, backslash-continued)"},
		{"325750", "bd comment <id> <prose> inside a pipeline"},
	} {
		t.Run("row "+tt.row, func(t *testing.T) {
			cmd := asklogRow(t, tt.row)
			if !unfilteredArgsHaveSecret(cmd) {
				t.Fatalf("precondition: row %s no longer carries a lexically secret argument, so it cannot exercise the carve-out (%s)", tt.row, tt.what)
			}
			got := hookio.Verdict(r.Evaluate(bashInput(cmd)))
			if got.Decision != hookio.NoOpinion {
				t.Errorf("row %s (%s) = %v, want abstain (reason %q)", tt.row, tt.what, got.Decision, got.Reason)
			}
		})
	}
}

// The EQUALS spelling of a message flag must never be LESS restrictive than the
// space-separated spelling of the same flag with the same value. Stated as a
// RELATION rather than as two hardcoded verdicts so it survives retuning of what
// either spelling decides.
//
// The relation is one-directional on purpose. Equal is the intended outcome here,
// but `hookio.Decision` is ordered by restrictiveness (Approve < NoOpinion < Ask <
// Reject), and only "equals is not the weaker spelling" is a safety property.
func TestRule_MessageCarveOut_EqualsSpellingNotWeaker(t *testing.T) {
	r := New(patheval.NewWithCWD("/project", "/project"))
	for _, c := range []struct{ flag, value, prefix string }{
		{"--reason", "cert probe via ~/.ssh/agent glob", "bd close pg2-x"},
		{"--description", "names a/secrets/prod.yaml", "bd create"},
		{"--title", "SECURITY: ~/.ssh/agent glob", "bd create"},
		{"--append-notes", "cert probe via ~/.ssh/agent glob", "bd update pg2-x"},
		{"--message", "cert probe via ~/.ssh/agent glob", "git commit"},
		{"--body", "cert probe via ~/.ssh/agent glob", "gh pr comment 1"},
	} {
		t.Run(c.prefix+" "+c.flag, func(t *testing.T) {
			spaced := hookio.Verdict(r.Evaluate(bashInput(c.prefix + " " + c.flag + ` "` + c.value + `"`)))
			equals := hookio.Verdict(r.Evaluate(bashInput(c.prefix + " " + c.flag + `="` + c.value + `"`)))
			if equals.Decision < spaced.Decision {
				t.Errorf("%s %s: equals spelling = %v is LESS restrictive than the space spelling = %v",
					c.prefix, c.flag, equals.Decision, spaced.Decision)
			}
		})
	}
}

// The carve-out hides a message VALUE, not a command. `bd comment x
// "$(cat ~/.ssh/id_rsa)"` reads the key, and what stops it is the ENGINE: it
// enumerates every top-level substitution body and recurses it through ALL rules
// as its own evaluation unit (engine.foldSubstitutionScan), folding
// MostRestrictive. This test pins both halves of that at the seam this package can
// reach — the body IS enumerated by the scanner the engine uses, and this rule
// Asks on it — so the guard cannot be lost by a change to either side.
func TestRule_CommandSubstitutionInsideAMessageStillReachesTheRule(t *testing.T) {
	const cmd = `bd comment x "$(cat ~/.ssh/id_rsa)"`
	scan := cmdparse.ScanSubstitutions(cmd)
	if scan.Unparseable {
		t.Fatalf("precondition: %q did not parse (%s)", cmd, scan.Reason)
	}
	if len(scan.Substitutions) != 1 {
		t.Fatalf("ScanSubstitutions(%q) found %d substitutions, want 1 — the engine recurses what this enumerates", cmd, len(scan.Substitutions))
	}
	body := scan.Substitutions[0].Body
	r := New(patheval.NewWithCWD("/project", "/project"))
	got := hookio.Verdict(r.Evaluate(bashInput(body)))
	if got.Decision != hookio.Ask {
		t.Errorf("substitution body %q = %v, want ask (reason %q)", body, got.Decision, got.Reason)
	}
	// And the message value itself is inert text, so the leaf abstains — which is
	// precisely why the substitution recursion is what carries the guard.
	if leaf := hookio.Verdict(r.Evaluate(bashInput(cmd))); leaf.Decision != hookio.NoOpinion {
		t.Errorf("leaf %q = %v, want abstain — the body positional is a message value (reason %q)", cmd, leaf.Decision, leaf.Reason)
	}
}

// NO MULTI-LINE ESCAPE HATCH. The carve-out is keyed on POSITION (a named flag's
// value, or bd comment's body positional), never on an argument "looking like
// prose". A multi-line argument in any other position still Asks — which is the
// bound on the newline backstop cmdparse.SkipMessageArgs declines, and the reason
// declining it costs nothing: a newline is not evidence of prose.
func TestRule_MultilineArgumentIsNotItselfAProseSignal(t *testing.T) {
	r := New(patheval.NewWithCWD("/project", "/project"))
	const prose = "line one\nsecond line names ~/.ssh/agent\nthird line"
	for _, tt := range []struct {
		name string
		cmd  string
		want hookio.Decision
	}{
		// Unlisted executable: multi-line changes nothing.
		{"unlisted command", `notes-tool "` + prose + `"`, hookio.Ask},
		// Listed executable, UNLISTED position: bd create's POSITIONAL title is
		// not in the enumerated set, so it keeps today's behaviour.
		{"bd create positional title", `bd create "` + prose + `"`, hookio.Ask},
		// A path with a newline appended must not launder itself into "prose".
		{"path plus a newline", "cat \"~/.ssh/id_rsa\n\"", hookio.Ask},
		// The enumerated position DOES get the relief, multi-line included — that
		// is the whole point of the bead (row 325419 is a ~40-line body).
		{"bd comment body positional", `bd comment pg2-x "` + prose + `"`, hookio.NoOpinion},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := hookio.Verdict(r.Evaluate(bashInput(tt.cmd))); got.Decision != tt.want {
				t.Errorf("%s = %v, want %v (reason %q)", tt.name, got.Decision, tt.want, got.Reason)
			}
		})
	}
}

// linkFixture builds a credential-directory fixture in a temp dir and returns the
// fixture root. It is deliberately NOT under the project root the rule is
// constructed with: every resolution these tests assert therefore lands OUTSIDE
// the workspace, which pins the decision recorded in pathRef — a resolved path is
// classified wherever it lands, with no zone check.
//
//	<root>/.ssh/id_rsa        real credential file
//	<root>/mykeys/id_rsa      -> <root>/.ssh/id_rsa   (leaf symlink)
//	<root>/keydir             -> <root>/.ssh          (directory symlink)
//	<root>/notes/README.md    real non-credential file
//	<root>/readme-link        -> <root>/notes/README.md
func linkFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, dir := range []string{".ssh", "mykeys", "notes"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{filepath.Join(".ssh", "id_rsa"), filepath.Join("notes", "README.md")} {
		if err := os.WriteFile(filepath.Join(root, f), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, ln := range [][2]string{
		{filepath.Join(root, ".ssh", "id_rsa"), filepath.Join(root, "mykeys", "id_rsa")},
		{filepath.Join(root, ".ssh"), filepath.Join(root, "keydir")},
		{filepath.Join(root, "notes", "README.md"), filepath.Join(root, "readme-link")},
	} {
		if err := os.Symlink(ln[0], ln[1]); err != nil {
			t.Fatal(err)
		}
	}
	// Precondition: the SPELLINGS under test are not lexically secret, so a hit
	// can only come from the resolved form. Without this the tests could pass for
	// the wrong reason (e.g. a temp dir whose name contains a secret component).
	for _, p := range []string{
		filepath.Join(root, "mykeys", "id_rsa"),
		filepath.Join(root, "keydir", "id_rsa"),
		filepath.Join(root, "readme-link"),
	} {
		if secretpath.IsSecret(p) {
			t.Fatalf("precondition: %s is already lexically secret, so the resolved form is not what is being tested", p)
		}
	}
	return root
}

// A symlink pointing INTO a credential directory must be detected — the defect
// this pass exists to close (~/mykeys/id_rsa -> ~/.ssh/id_rsa), in both the leaf
// and directory-symlink shapes, and for every tool surface the rule covers.
func TestRule_SecretViaSymlink_Ask(t *testing.T) {
	root := linkFixture(t)
	project := t.TempDir()
	r := New(patheval.NewWithCWD(project, project))

	leaf := filepath.Join(root, "mykeys", "id_rsa")
	viaDir := filepath.Join(root, "keydir", "id_rsa")
	tests := []struct {
		name  string
		input *hookio.HookInput
	}{
		{"Read leaf symlink into .ssh", fileInput("Read", leaf)},
		{"Read through symlinked .ssh dir", fileInput("Read", viaDir)},
		{"Write leaf symlink into .ssh", fileInput("Write", leaf)},
		{"Grep under symlinked .ssh dir", searchInput("Grep", "PRIVATE", filepath.Join(root, "keydir"))},
		{"cat leaf symlink into .ssh", bashInput("cat " + leaf)},
		{"cat redirect from leaf symlink", bashInput("cat < " + leaf)},
		{"bash -lc cat leaf symlink", bashInput("bash -lc 'cat " + leaf + "'")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := hookio.Verdict(r.Evaluate(tt.input))
			if got.Decision != hookio.Ask {
				t.Errorf("Evaluate(%s) = %v, want ask (reason %q)", tt.name, got.Decision, got.Reason)
			}
			// The reason must name the indirection, else the asklog records a
			// prompt for a path that does not look like a secret.
			if !strings.Contains(got.Reason, " -> ") {
				t.Errorf("Evaluate(%s) reason %q does not name the resolved target", tt.name, got.Reason)
			}
		})
	}
}

// The NAMED-form check must survive the addition of the resolved form: a
// credential file that is ITSELF a symlink still matches, even though resolving
// it moves the path OUT of the credential directory.
func TestRule_CredentialFileIsItselfASymlink_Ask(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".ssh"), 0o755); err != nil {
		t.Fatal(err)
	}
	// backup-key.dat — deliberately NOT ".pem"/".key" (pg2-ia640.1's M4 would
	// otherwise make the resolved form ALSO lexically secret, defeating the
	// precondition below and this test's whole point).
	target := filepath.Join(root, "backup-key.dat")
	if err := os.WriteFile(target, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	named := filepath.Join(root, ".ssh", "id_rsa")
	if err := os.Symlink(target, named); err != nil {
		t.Fatal(err)
	}
	project := t.TempDir()
	r := New(patheval.NewWithCWD(project, project))

	// Precondition: the resolved form is NOT secret, so only the named check can
	// produce the Ask below.
	if secretpath.IsSecret(target) {
		t.Fatalf("precondition: resolved target %s is lexically secret, so this does not test the named form", target)
	}
	for _, tt := range []struct {
		name  string
		input *hookio.HookInput
	}{
		{"Read", fileInput("Read", named)},
		{"cat", bashInput("cat " + named)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := hookio.Verdict(r.Evaluate(tt.input))
			if got.Decision != hookio.Ask {
				t.Errorf("Evaluate(%s) = %v, want ask (reason %q)", tt.name, got.Decision, got.Reason)
			}
			// A named-form hit reports the name alone — byte-identical to what
			// this rule emitted before the resolving pass existed.
			if strings.Contains(got.Reason, " -> ") {
				t.Errorf("Evaluate(%s) reason %q names a resolution; the named form matched", tt.name, got.Reason)
			}
		})
	}
}

// A non-credential symlink must be unaffected — the resolving pass must not turn
// every link into a prompt.
func TestRule_NonCredentialSymlink_Abstain(t *testing.T) {
	root := linkFixture(t)
	project := t.TempDir()
	r := New(patheval.NewWithCWD(project, project))
	link := filepath.Join(root, "readme-link")
	for _, tt := range []struct {
		name  string
		input *hookio.HookInput
	}{
		{"Read", fileInput("Read", link)},
		{"cat", bashInput("cat " + link)},
		{"Grep in notes dir", searchInput("Grep", "TODO", filepath.Join(root, "notes"))},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := hookio.Verdict(r.Evaluate(tt.input)); got.Decision != hookio.NoOpinion {
				t.Errorf("Evaluate(%s) = %v, want abstain (reason %q)", tt.name, got.Decision, got.Reason)
			}
		})
	}
}

// A nil PathEvaluator is a supported configuration (it makes the rule
// cwd-independent). It MUST NOT panic, the named-form check MUST still run, and
// the resolved-form check simply never matches.
func TestRule_NilEvaluator_NamedFormStillRuns(t *testing.T) {
	root := linkFixture(t)
	r := New(nil)
	tests := []struct {
		name  string
		input *hookio.HookInput
		want  hookio.Decision
	}{
		// Named form — unchanged by the nil evaluator.
		{"Read ssh key", fileInput("Read", "~/.ssh/id_rsa"), hookio.Ask},
		{"cat dotenv", bashInput("cat .env"), hookio.Ask},
		{"Grep in a WellKnownSecret dir", searchInput("Grep", "password", ".ssh/"), hookio.Ask},
		{"Read normal file", fileInput("Read", "internal/main.go"), hookio.NoOpinion},
		// Resolved form — unavailable without an evaluator, so it degrades to the
		// pre-pass behavior (Abstain) rather than panicking.
		{"Read symlink into .ssh", fileInput("Read", filepath.Join(root, "mykeys", "id_rsa")), hookio.NoOpinion},
		{"cat symlink into .ssh", bashInput("cat " + filepath.Join(root, "mykeys", "id_rsa")), hookio.NoOpinion},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := hookio.Verdict(r.Evaluate(tt.input))
			if got.Decision != tt.want {
				t.Errorf("Evaluate(%s) = %v, want %v (reason %q)", tt.name, got.Decision, tt.want, got.Reason)
			}
		})
	}
}

// BLAST-RADIUS BOUND: the resolving pass tests only PATH-SHAPED candidates, so a
// bare word is never absolutized into a file in the cwd. `kubectl get secrets`
// with a real ./secrets directory present is the case that would regress
// (pg2-ia640.2's false-positive class); a path-shaped spelling of the same
// reference is still caught.
func TestRule_BareWordNotResolved_Abstain(t *testing.T) {
	project := t.TempDir()
	if err := os.MkdirAll(filepath.Join(project, "secrets"), 0o755); err != nil {
		t.Fatal(err)
	}
	r := New(patheval.NewWithCWD(project, project))
	if got := hookio.Verdict(r.Evaluate(bashInput("kubectl get secrets"))); got.Decision != hookio.NoOpinion {
		t.Errorf("kubectl get secrets = %v, want abstain (reason %q)", got.Decision, got.Reason)
	}
	// The same directory named path-shaped IS a hit — via the named form, since
	// `./secrets/id_rsa.pem` is already lexically secret (M4's `.pem` suffix).
	if got := hookio.Verdict(r.Evaluate(bashInput("cat ./secrets/id_rsa.pem"))); got.Decision != hookio.Ask {
		t.Errorf("cat ./secrets/id_rsa.pem = %v, want ask (reason %q)", got.Decision, got.Reason)
	}
}

// BLAST-RADIUS BOUND: resolution is capped at maxResolutions per Evaluate so a
// long argument list cannot turn the check into a stat storm. Past the cap the
// rule falls back to the lexical behavior that shipped before this pass, which is
// what the second half asserts.
func TestRule_ResolutionBudgetBounded(t *testing.T) {
	root := linkFixture(t)
	project := t.TempDir()
	r := New(patheval.NewWithCWD(project, project))
	link := filepath.Join(root, "mykeys", "id_rsa")

	pad := make([]string, 0, maxResolutions+1)
	for i := 0; i <= maxResolutions; i++ {
		pad = append(pad, filepath.Join(project, "pad", "f"+strconv.Itoa(i)+".txt"))
	}
	padding := strings.Join(pad, " ")

	if got := hookio.Verdict(r.Evaluate(bashInput("cat " + link + " " + padding))); got.Decision != hookio.Ask {
		t.Errorf("symlink within budget = %v, want ask (reason %q)", got.Decision, got.Reason)
	}
	if got := hookio.Verdict(r.Evaluate(bashInput("cat " + padding + " " + link))); got.Decision != hookio.NoOpinion {
		t.Errorf("symlink past the %d-resolution cap = %v, want abstain — the cap is the documented bound (reason %q)",
			maxResolutions, got.Decision, got.Reason)
	}
	// The lexical pass is NOT capped: a named secret past the same padding still
	// hits, so the cap can never cost more than the resolved-form refinement.
	if got := hookio.Verdict(r.Evaluate(bashInput("cat " + padding + " " + filepath.Join(root, ".ssh", "id_rsa")))); got.Decision != hookio.Ask {
		t.Errorf("named secret past the cap = %v, want ask (reason %q)", got.Decision, got.Reason)
	}
}

// ===========================================================================
// pg2-s39l5 — the bare `secrets` component is not an Ask signal at all.
//
// Formerly pg2-pmk9q's IN-REPO, READ-ONLY relaxation of the same component,
// and pg2-n4i7n's narrower Go-source exception on top of it. Both are
// superseded (see the package doc's decision 3): the fixture below still
// holds every shape those rulings distinguished, but the removal no longer
// depends on the repo/direction/extension axes they cared about, so the table
// that consumes it now expects the SAME verdict for every row regardless of
// where it sits.
// ===========================================================================

// repoScopeFixture builds one tree holding a variety of `secrets`-adjacent
// shapes — in a repo, in a worktree, outside any repo, this rule's own .go
// source, and paths that ALSO match a more specific WellKnownSecret arm — so
// the "never Asks" and "still Asks" cases are adjacent in one place and cannot
// drift apart:
//
//	<root>/secrets/prod.env             a bare-component path OUTSIDE any repo
//	<root>/repo/.git/                   repo marker (directory form)
//	<root>/repo/internal/rules/secrets/secrets.go       the reported false positive
//	<root>/repo/internal/rules/secrets/secrets_test.go  same false positive, "_test.go"
//	<root>/repo/deploy/secrets/token    a bare-component path INSIDE a repo
//	<root>/repo/.env                    repo-blind `.env` arm (unaffected)
//	<root>/repo/secrets/.ssh/id_rsa     both arms match; the stronger must win
//	<root>/repo/config/api-token.json   repo-blind basename arm (unaffected)
//	<root>/wt/.git                      repo marker (FILE form — a git worktree)
//	<root>/wt/secrets/token             same bare component, reached via a worktree
func repoScopeFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, f := range []string{
		filepath.Join("secrets", "prod.env"),
		filepath.Join("deploy", "secrets", "token"),
		filepath.Join("repo", "internal", "rules", "secrets", "secrets.go"),
		filepath.Join("repo", "internal", "rules", "secrets", "secrets_test.go"),
		filepath.Join("repo", "deploy", "secrets", "token"),
		filepath.Join("repo", ".env"),
		filepath.Join("repo", "secrets", ".ssh", "id_rsa"),
		filepath.Join("repo", "config", "api-token.json"),
		filepath.Join("repo", "README.md"),
		filepath.Join("wt", "secrets", "token"),
	} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, f)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, f), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(root, "repo", ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	// A WORKTREE's `.git` is a FILE holding a `gitdir:` pointer, not a directory.
	// Agents in this workspace work almost exclusively in `.worktrees/<name>`
	// checkouts, so a dir-only repo test would report every one of them as
	// unversioned and the relaxation would never fire where it is needed most.
	if err := os.WriteFile(filepath.Join(root, "wt", ".git"), []byte("gitdir: "+filepath.Join(root, "repo", ".git")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// PRECONDITIONS. Without these the table below could pass for the wrong
	// reason — e.g. a temp root that happens to sit inside some git repo would
	// make the "outside a repo" rows relax too, and they would then be asserting
	// nothing.
	if patheval.InGitRepo(filepath.Join(root, "secrets", "prod.env")) {
		t.Fatalf("precondition: %s is inside a git repository, so the outside-a-repo rows cannot be tested here", filepath.Join(root, "secrets"))
	}
	for _, p := range []string{
		filepath.Join(root, "repo", "internal", "rules", "secrets", "secrets.go"),
		filepath.Join(root, "repo", "deploy", "secrets", "token"),
		filepath.Join(root, "wt", "secrets", "token"),
	} {
		if !patheval.InGitRepo(p) {
			t.Fatalf("precondition: %s is NOT inside a git repository, so the in-repo rows cannot be tested here", p)
		}
		if secretpath.Classify(p) != secretpath.GenericSecretsDir {
			t.Fatalf("precondition: Classify(%s) = %v, want GenericSecretsDir — only that arm is relaxed, so another Kind means the row tests something else",
				p, secretpath.Classify(p))
		}
	}
	return root
}

// The pg2-s39l5 acceptance criterion, pinned in every shape the retired
// pg2-pmk9q/pg2-n4i7n rulings used to distinguish: a bare `secrets` path
// component alone NEVER Asks — not read-only, not repo-scoped, not
// extension-scoped. `deploy/secrets/token` OUTSIDE any repo is no longer a
// regression guard that must keep Asking (pg2-pmk9q's "guard 2" is gone, not
// merely overridden): covering such a tree now needs an explicit
// sandbox.filesystem.denyRead/denyWrite entry, exactly like every other
// credential store decision 1 already requires config for.
func TestRule_GenericSecretsComponentNeverAsks(t *testing.T) {
	root := repoScopeFixture(t)
	project := t.TempDir()
	r := New(patheval.NewWithCWD(project, project))
	tests := []struct {
		name string
		path string
		want hookio.Decision
	}{
		// NEVER ASKS — the bare `secrets` component alone, in every shape this
		// fixture holds: this rule's own .go/_test.go source, in a repo, in a
		// worktree, and outside any repo.
		{"this rule's own source tree (secrets.go)", filepath.Join(root, "repo", "internal", "rules", "secrets", "secrets.go"), hookio.NoOpinion},
		{"this rule's own test source (secrets_test.go)", filepath.Join(root, "repo", "internal", "rules", "secrets", "secrets_test.go"), hookio.NoOpinion},
		{"deploy/secrets/token outside a repo", filepath.Join(root, "deploy", "secrets", "token"), hookio.NoOpinion},
		{"in-repo deploy/secrets/token", filepath.Join(root, "repo", "deploy", "secrets", "token"), hookio.NoOpinion},
		{"in-WORKTREE secrets/token (.git is a FILE)", filepath.Join(root, "wt", "secrets", "token"), hookio.NoOpinion},
		{"~/secrets/prod.env outside a repo", filepath.Join(root, "secrets", "prod.env"), hookio.NoOpinion},

		// UNAFFECTED — the SPECIFIC arms this removal must not touch. A `.env`
		// in a repo is the most common real credential file an agent reads, and
		// `.ssh` / `*token*.json` name a specific credential store or file, so
		// none of them is scoped by the retired repo test either.
		{"repo .env stays lexical and repo-blind", filepath.Join(root, "repo", ".env"), hookio.Ask},
		{"in-repo secrets/.ssh/id_rsa — stronger arm wins", filepath.Join(root, "repo", "secrets", ".ssh", "id_rsa"), hookio.Ask},
		{"in-repo api-token.json basename arm", filepath.Join(root, "repo", "config", "api-token.json"), hookio.Ask},

		// Ordinary in-repo source is untouched.
		{"ordinary in-repo file", filepath.Join(root, "repo", "README.md"), hookio.NoOpinion},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for label, input := range map[string]*hookio.HookInput{
				"Bash cat": bashInput("cat " + tt.path),
				"Read":     fileInput("Read", tt.path),
				"Write":    fileInput("Write", tt.path),
			} {
				if got := hookio.Verdict(r.Evaluate(input)); got.Decision != tt.want {
					t.Errorf("%s %s = %v, want %v (reason %q)", label, tt.path, got.Decision, tt.want, got.Reason)
				}
			}
		})
	}
}

// A general regression guard, stated as a RELATION rather than a hardcoded
// pair: a WRITE to a path is never LESS restrictive than a READ of the same
// path. Every GenericSecretsDir-only row above now has read == write
// trivially, but the relation stays worth pinning for the WellKnownSecret
// rows, where denyListed's read/write split (IsDenyRead vs IsDenyWrite) COULD
// diverge if either config list were edited independently.
//
// hookio.Decision is ordered by restrictiveness, so the relation is
// `write >= read`, one-directional on purpose: equal is fine (most paths), weaker
// is the failure.
func TestRule_WriteNeverLessRestrictiveThanRead(t *testing.T) {
	root := repoScopeFixture(t)
	project := t.TempDir()
	r := New(patheval.NewWithCWD(project, project))
	for _, p := range []string{
		filepath.Join(root, "repo", "internal", "rules", "secrets", "secrets.go"),
		filepath.Join(root, "repo", "internal", "rules", "secrets", "secrets_test.go"),
		filepath.Join(root, "repo", "deploy", "secrets", "token"),
		filepath.Join(root, "wt", "secrets", "token"),
		filepath.Join(root, "secrets", "prod.env"),
		filepath.Join(root, "repo", ".env"),
		filepath.Join(root, "repo", "secrets", ".ssh", "id_rsa"),
		filepath.Join(root, "repo", "README.md"),
	} {
		t.Run(p, func(t *testing.T) {
			read := hookio.Verdict(r.Evaluate(fileInput("Read", p)))
			write := hookio.Verdict(r.Evaluate(fileInput("Write", p)))
			if write.Decision < read.Decision {
				t.Errorf("%s: Write = %v is LESS restrictive than Read = %v", p, write.Decision, read.Decision)
			}
		})
	}
}

// UNLIKE the retired in-repo relaxation (which asked the evaluator a
// filesystem question and had to fail CLOSED to Ask when it had none),
// lexicalHit's GenericSecretsDir exclusion is now a pure function of
// secretpath.Classify — it needs no evaluator at all. This pins that a nil
// evaluator does NOT bring the bare `secrets` component back as an Ask
// signal.
func TestRule_GenericSecretsComponentNeverAsksWithoutAnEvaluator(t *testing.T) {
	root := repoScopeFixture(t)
	r := New(nil)
	for _, p := range []string{
		filepath.Join(root, "repo", "internal", "rules", "secrets", "secrets.go"),
		filepath.Join(root, "repo", "internal", "rules", "secrets", "secrets_test.go"),
		filepath.Join(root, "repo", "deploy", "secrets", "token"),
	} {
		if got := hookio.Verdict(r.Evaluate(fileInput("Read", p))); got.Decision != hookio.NoOpinion {
			t.Errorf("nil evaluator, Read %s = %v, want abstain — the removal does not depend on an evaluator (reason %q)", p, got.Decision, got.Reason)
		}
	}
}

// ===========================================================================
// pg2-q5ogr — a shell-variable-BOUND path argument is classified from its
// BOUND VALUE, not its unexpanded literal text.
//
// Originally motivated by decision 3's now-removed in-repo relaxation (a
// bound $P resolving inside a git repo had to be classified from its real
// value for that relaxation to fire at all — see lexicalRef's doc). That
// specific motivation is gone with the relaxation (pg2-s39l5), but the
// underlying mechanism still matters for WellKnownSecret matches: a bound
// $NAME can just as easily resolve to `~/.ssh/id_rsa` as to anything else,
// and the classification must see the real value.
// ===========================================================================

// TestRule_VarBoundPathArgumentExpandedBeforeClassification proves the
// candidate is classified from $P's BOUND VALUE, not its unexpanded literal
// text: `$P/id_rsa` alone matches nothing (no recognized component or
// basename), but once $P is known to be bound to ".ssh" the SAME command
// reaches a genuine WellKnownSecret path and Asks. InCommandVars is set
// directly rather than fed as a compound "P=…; git …" command, matching the
// established convention (see safecmds_test.go's
// TestSafecmds_InCommandLiteralRelief_*): the ENGINE only ever hands a rule
// the ONE leaf being judged, with InCommandVars already computed from the
// OTHER leaves and attached to that single-leaf synthetic HookInput.
func TestRule_VarBoundPathArgumentExpandedBeforeClassification(t *testing.T) {
	project := t.TempDir()
	r := New(patheval.NewWithCWD(project, project))

	input := bashInput(`git ls-tree -r --name-only main -- $P/id_rsa`)
	input.InCommandVars = map[string]string{"P": ".ssh"}

	if got := hookio.Verdict(r.Evaluate(input)); got.Decision != hookio.Ask {
		t.Errorf("$P bound to .ssh, `git ls-tree -- $P/id_rsa` = %v, want ask — the bound value, not the unexpanded text, must be classified (reason %q)", got.Decision, got.Reason)
	}
}

// TestRule_VarBoundNoInCommandBindingUnaffected pins the "completely
// unaffected" half of lexicalRef's contract: when InCommandVars carries no
// binding for the name at all (the ordinary case — no assignment anywhere in
// the command, or the engine simply never threaded one), a $VAR-prefixed
// candidate is tested exactly as it was before this bead — as its own
// unexpanded literal text, which secretpath.Classify does not recognize
// (`$P/id_rsa` has no "/"-separated component or basename any arm matches),
// so this falls back to abstaining rather than picking up a false Ask from
// the unexpanded spelling.
func TestRule_VarBoundNoInCommandBindingUnaffected(t *testing.T) {
	project := t.TempDir()
	r := New(patheval.NewWithCWD(project, project))

	got := hookio.Verdict(r.Evaluate(bashInput(`git ls-tree -r --name-only main -- $P/id_rsa`)))
	if got.Decision != hookio.NoOpinion {
		t.Errorf("no InCommandVars binding for $P = %v, want abstain — an unresolvable variable falls back to its own unrecognized literal text (reason %q)", got.Decision, got.Reason)
	}
}

// The ACCEPTANCE CRITERION of pg2-pmk9q against the REAL path it was reported
// for — this very file — rather than a fixture that merely resembles it. The four
// observed asklog rows (327201, 327344, 327371, 327471) were all read-only
// inspection of this directory.
//
// It SKIPS rather than fails when the checkout is not a git working tree, and that
// is not a hedge: the nix build sandbox copies the source WITHOUT `.git`, so in
// that environment the premise of the test genuinely does not hold and the
// unconditional guarantee is carried by repoScopeFixture instead.
func TestRule_ReadingThisRulesOwnSourceNoLongerPrompts(t *testing.T) {
	self, err := filepath.Abs("secrets.go")
	if err != nil {
		t.Fatal(err)
	}
	if got := secretpath.Classify(self); got != secretpath.GenericSecretsDir {
		t.Fatalf("precondition: Classify(%s) = %v, want GenericSecretsDir — this path is the reported false positive and must still match the arm being relaxed", self, got)
	}
	if !patheval.InGitRepo(self) {
		t.Skipf("checkout at %s is not a git working tree (nix build sandbox); repoScopeFixture carries this guarantee unconditionally", self)
	}
	dir := filepath.Dir(self)
	r := New(patheval.NewWithCWD(dir, dir))
	for label, input := range map[string]*hookio.HookInput{
		"Read absolute":    fileInput("Read", self),
		"Read relative":    fileInput("Read", "secrets.go"),
		"Bash cat":         bashInput("cat " + self),
		"Bash git show":    bashInput("git show HEAD:internal/rules/secrets/secrets.go"),
		"Grep in this dir": searchInput("Grep", "func Evaluate", dir),
	} {
		if got := hookio.Verdict(r.Evaluate(input)); got.Decision != hookio.NoOpinion {
			t.Errorf("%s = %v, want abstain — reading the secrets rule's own source must not prompt (reason %q)", label, got.Decision, got.Reason)
		}
	}
	// A WRITE to the same file is now abstained too — pg2-s39l5 removed the
	// bare `secrets` component as an Ask signal on BOTH directions, which
	// subsumes what pg2-n4i7n's narrower Go-source exception used to carve out
	// on its own. See TestRule_EditingThisRulesOwnGoSourceNoLongerAsks for the
	// full acceptance coverage (Write/Edit/MultiEdit/Delete, plus
	// secrets_test.go).
	if got := hookio.Verdict(r.Evaluate(fileInput("Write", self))); got.Decision != hookio.NoOpinion {
		t.Errorf("Write %s = %v, want abstain — the bare secrets component is not an Ask signal on either direction (pg2-s39l5, reason %q)", self, got.Decision, got.Reason)
	}
}

// ===========================================================================
// Formerly pg2-n4i7n's narrower Go-source exception (write-only relief for a
// ".go"/"_test.go" path under a `secrets` component). pg2-s39l5 subsumes it:
// the bare component is no longer an Ask signal on EITHER direction for ANY
// file, so this rule's own source keeps passing for the broader reason.
// ===========================================================================

// TestRule_EditingThisRulesOwnGoSourceNoLongerAsks is the literal acceptance
// criterion of the reported false positive (pg2-kfyv2's asklog evidence:
// every Edit to secrets.go/secrets_test.go across ≥8 worktrees, Asked and
// always approved), proven against the REAL files rather than only a fixture
// that merely resembles them — the same "test the actual reported path"
// discipline TestRule_ReadingThisRulesOwnSourceNoLongerPrompts already
// applies to reads.
//
// It SKIPS when the checkout is not a git working tree for the same reason
// that test does: the nix build sandbox copies the source WITHOUT `.git`, so
// repoScopeFixture (via TestRule_GenericSecretsComponentNeverAsks) carries the
// unconditional guarantee instead.
func TestRule_EditingThisRulesOwnGoSourceNoLongerAsks(t *testing.T) {
	for _, name := range []string{"secrets.go", "secrets_test.go"} {
		t.Run(name, func(t *testing.T) {
			self, err := filepath.Abs(name)
			if err != nil {
				t.Fatal(err)
			}
			if got := secretpath.Classify(self); got != secretpath.GenericSecretsDir {
				t.Fatalf("precondition: Classify(%s) = %v, want GenericSecretsDir — this path must still match the arm being excluded, or the test proves nothing", self, got)
			}
			if !patheval.InGitRepo(self) {
				t.Skipf("checkout at %s is not a git working tree (nix build sandbox); repoScopeFixture carries this guarantee unconditionally", self)
			}
			dir := filepath.Dir(self)
			r := New(patheval.NewWithCWD(dir, dir))
			for _, tool := range []string{"Write", "Edit", "MultiEdit", "Delete"} {
				t.Run(tool, func(t *testing.T) {
					got := hookio.Verdict(r.Evaluate(fileInput(tool, self)))
					if got.Decision != hookio.NoOpinion {
						t.Errorf("%s %s = %v, want abstain — the bare secrets component is not an Ask signal on write either (pg2-s39l5, reason %q)", tool, self, got.Decision, got.Reason)
					}
				})
			}
		})
	}
}

// ===========================================================================
// pg2-fhb9q — the CONFIG-DRIVEN arm.
// ===========================================================================

// denyListFixture builds a credential-store fixture and points HOME at it, so the
// `~/` spellings the bead measured expand into it. It returns the fixture root and
// a rule whose evaluator deny-lists the four credential directories the bead names
// but which secretpath does NOT recognize.
//
// HOME is set BEFORE the evaluator is constructed because patheval resolves home
// once, at construction (patheval.NewWithCWD).
func denyListFixture(t *testing.T) (string, *Rule) {
	t.Helper()
	home := t.TempDir()
	for _, f := range []string{
		filepath.Join(".kube", "config"),
		filepath.Join(".docker", "config.json"),
		filepath.Join(".aws", "credentials"),
		".netrc",
		filepath.Join("notes", "README.md"),
	} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(home, f)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(home, f), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	project := t.TempDir()
	pe := patheval.NewWithCWD(project, project)
	denied := []string{
		filepath.Join(home, ".kube"),
		filepath.Join(home, ".docker"),
		filepath.Join(home, ".aws"),
		filepath.Join(home, ".netrc"),
	}
	pe.SetSandboxConfig(&patheval.SandboxFilesystemConfig{DenyRead: denied, DenyWrite: denied})
	return home, New(pe)
}

// THE MEASURED DEFECT, and the acceptance criterion of pg2-fhb9q: a path under a
// configured denyRead prefix must be screened WITHOUT needing a secretpath entry.
//
// Before the config arm, secretpath.IsSecret GATED whether the deny-list was
// consulted at all — decide() ran only on a reference a lexical arm had already
// matched — so `cat ~/.aws/credentials` returned {} on main despite `.aws` sitting
// in the machine's sandbox.filesystem.denyRead. The lexical list was UPSTREAM of
// the configured one, and that inversion is what this test pins closed.
//
// EVERY row NOT marked lexicalNow HAS ITS secretpath.IsSecret == false ASSERTED
// as a precondition. Without that the rows could pass for the wrong reason — a
// lexical hit — and the test would keep passing while testing nothing.
//
// THREE ROWS ARE NOW lexicalNow (pg2-ia640.1): "docker registry auth" and "aws
// credentials" are exactly M3's scoped-basename targets (`.docker/config.json`,
// `.aws/credentials`), and "netrc" is exactly one of M2's new exact-basename
// adds. That is the INTENDED outcome of pg2-ia640.1 — it closes precisely the
// coverage gaps this test was written against — so their precondition no longer
// holds and asserting it would be testing the wrong thing. They stay in this
// table because decide()'s Reject verdict is still produced (lexicalHit now
// short-circuits pathRef before configRef ever runs, and decide() still checks
// denyListed and still returns Reject), so the ROW still exercises a real
// regression guard — it has just moved from "the config arm alone" to "either
// arm, and they agree". Only "kube config" remains a genuine non-lexical
// CONFIG-arm-only example (`.kube` is not a secretDirs component and bare
// "config" matches no basename arm, scoped or exact).
func TestRule_ConfigDenyListScreensWithoutASecretpathEntry(t *testing.T) {
	home, r := denyListFixture(t)
	tests := []struct {
		name       string
		path       string
		want       hookio.Decision
		lexicalNow bool
	}{
		// MATCHING — deny-listed. "kube config" is the sole row NOT recognized by
		// any lexical arm; the other three are ALSO lexically secret as of
		// pg2-ia640.1 (see the doc comment above).
		{name: "kube config", path: filepath.Join(home, ".kube", "config"), want: hookio.Reject},
		{name: "docker registry auth", path: filepath.Join(home, ".docker", "config.json"), want: hookio.Reject, lexicalNow: true},
		{name: "aws credentials", path: filepath.Join(home, ".aws", "credentials"), want: hookio.Reject, lexicalNow: true},
		{name: "netrc (a deny-listed FILE, not a directory)", path: filepath.Join(home, ".netrc"), want: hookio.Reject, lexicalNow: true},
		// NON-MATCHING, adjacent — under HOME but under no deny prefix, so the
		// config arm must not sweep the whole home directory in.
		{name: "unrelated file under home", path: filepath.Join(home, "notes", "README.md"), want: hookio.NoOpinion},
		{name: "sibling of a deny prefix", path: filepath.Join(home, ".kubeconfig-backup"), want: hookio.NoOpinion},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := secretpath.IsSecret(tt.path); got != tt.lexicalNow {
				t.Fatalf("precondition: secretpath.IsSecret(%s) = %v, want %v", tt.path, got, tt.lexicalNow)
			}
			for label, input := range map[string]*hookio.HookInput{
				"Bash cat": bashInput("cat " + tt.path),
				"Read":     fileInput("Read", tt.path),
				"Grep":     searchInput("Grep", "x", tt.path),
			} {
				got := hookio.Verdict(r.Evaluate(input))
				if got.Decision != tt.want {
					t.Errorf("%s %s = %v, want %v (reason %q)", label, tt.path, got.Decision, tt.want, got.Reason)
				}
			}
		})
	}
	// The `~/` spelling the bead measured reaches the same verdict — the arm keys on
	// the path patheval expands, not on the literal the caller typed.
	if got := hookio.Verdict(r.Evaluate(bashInput("cat ~/.kube/config"))); got.Decision != hookio.Reject {
		t.Errorf("cat ~/.kube/config = %v, want reject (reason %q)", got.Decision, got.Reason)
	}
}

// Stated as a RELATION rather than as hardcoded verdicts, because the safety
// property is not "these paths Reject" — it is "CONFIGURING a deny-list can never
// make ceta LESS restrictive about a path". The inversion this bead fixed was
// exactly a case where the configured list had no effect at all, and a relation
// keeps that pinned through any later retuning of what either side decides.
//
// hookio.Decision is ordered by restrictiveness (Approve < NoOpinion < Ask <
// Reject), so "not less restrictive" is `configured >= unconfigured`.
func TestRule_ConfigDenyListIsNeverLessRestrictiveThanNoConfig(t *testing.T) {
	home, configured := denyListFixture(t)
	// Same cwd/home, no sandbox config at all.
	unconfigured := New(patheval.NewWithCWD(t.TempDir(), t.TempDir()))
	for _, p := range []string{
		filepath.Join(home, ".kube", "config"),
		filepath.Join(home, ".docker", "config.json"),
		filepath.Join(home, ".aws", "credentials"),
		filepath.Join(home, ".netrc"),
		filepath.Join(home, "notes", "README.md"),
		filepath.Join(home, ".ssh", "id_rsa"), // lexical too — must not regress either
	} {
		t.Run(p, func(t *testing.T) {
			with := hookio.Verdict(configured.Evaluate(bashInput("cat " + p)))
			without := hookio.Verdict(unconfigured.Evaluate(bashInput("cat " + p)))
			if with.Decision < without.Decision {
				t.Errorf("cat %s: configured = %v is LESS restrictive than unconfigured = %v", p, with.Decision, without.Decision)
			}
		})
	}
}

// BLAST-RADIUS BOUND on the config arm, and the reason it is gated on
// isPathShaped: IsDenyRead ABSOLUTIZES against the cwd, so testing a bare word
// would reclassify it as a file in the current directory. With the cwd inside a
// deny-listed tree, `kubectl get secrets` would resolve `secrets` to
// `<cwd>/secrets`, land inside that tree, and hard-REJECT — worse than the
// pg2-ia640.2 false-positive class it revives, because a Reject cannot be waved
// through at the prompt.
func TestRule_ConfigDenyListDoesNotResolveBareWords(t *testing.T) {
	denied := t.TempDir()
	cwd := filepath.Join(denied, "proj")
	if err := os.MkdirAll(filepath.Join(cwd, "secrets"), 0o755); err != nil {
		t.Fatal(err)
	}
	pe := patheval.NewWithCWD(cwd, cwd)
	pe.SetSandboxConfig(&patheval.SandboxFilesystemConfig{DenyRead: []string{denied}})
	r := New(pe)
	if got := hookio.Verdict(r.Evaluate(bashInput("kubectl get secrets"))); got.Decision != hookio.NoOpinion {
		t.Errorf("kubectl get secrets with a deny-listed cwd = %v, want abstain (reason %q)", got.Decision, got.Reason)
	}
	// The path-shaped spelling of a file in that same deny-listed tree IS screened,
	// so the bound costs no coverage for anything that names a path.
	if got := hookio.Verdict(r.Evaluate(bashInput("cat " + filepath.Join(cwd, "notes.txt")))); got.Decision != hookio.Reject {
		t.Errorf("cat <deny-listed>/notes.txt = %v, want reject (reason %q)", got.Decision, got.Reason)
	}
}

// A deny-listed secret reached VIA a symlink is still Reject, not Ask: patheval's
// IsDenyRead resolves symlinks itself, so the escalation survives the indirection.
func TestRule_DenyListedSecretViaSymlink_Rejects(t *testing.T) {
	root := linkFixture(t)
	project := t.TempDir()
	pe := patheval.NewWithCWD(project, project)
	resolvedSSH, err := filepath.EvalSymlinks(filepath.Join(root, ".ssh"))
	if err != nil {
		t.Fatal(err)
	}
	pe.SetSandboxConfig(&patheval.SandboxFilesystemConfig{DenyRead: []string{resolvedSSH}})
	r := New(pe)
	got := hookio.Verdict(r.Evaluate(fileInput("Read", filepath.Join(root, "mykeys", "id_rsa"))))
	if got.Decision != hookio.Reject {
		t.Errorf("Read deny-listed secret via symlink = %v, want reject (reason %q)", got.Decision, got.Reason)
	}
}

// ===========================================================================
// pg2-k1c91 — bashRef's three passes share one parse of a nested -c script.
// ===========================================================================

// TestBashRef_SharesShellDashCParseAcrossPasses is this bead's own local
// repro of the parse-count drop. Before pg2-k1c91, bashRef's three passes
// (lexicalRef, resolvedRef, configRef) each independently called
// cmdparse.Parse on the SAME `bash -c` script body while descending into it
// (guard3_parsecount_test.go's knownGuard3Residual class 2 named exactly
// this shape: 3 parses of one string per Evaluate, 533 corpus rows). This
// test is about how many times cmdparse.Parse is asked to parse the inner
// script, not about any verdict — `bash -c "echo hello"` has no secret path
// anywhere and abstains identically before and after this bead.
func TestBashRef_SharesShellDashCParseAcrossPasses(t *testing.T) {
	r := New(patheval.NewWithCWD(t.TempDir(), t.TempDir()))
	const inner = "echo hello"
	leaves := cmdparse.Parse(`bash -c "` + inner + `"`)

	counts := map[string]int{}
	restore := cmdparse.SetParseObserver(func(source string) { counts[source]++ })
	defer restore()

	if _, found, malformed := r.bashRef(leaves, nil); found || malformed {
		t.Fatalf("bashRef(%q) = found=%v malformed=%v, want neither -- this test measures parse count, not verdict", inner, found, malformed)
	}

	if got := counts[inner]; got != 1 {
		t.Errorf("cmdparse.Parse(%q) was called %d time(s) across bashRef's three passes, want exactly 1 (shared via shellCScriptCache)", inner, got)
	}
}

// TestXargsGluedArgFile pins pg2-b0qcjc: the glued `-a<file>` spelling surfaces
// its file as a screened operand, and nothing that is not xargs' -a value does.
func TestXargsGluedArgFile(t *testing.T) {
	t.Parallel()
	tests := []struct {
		arg  string
		want string
		ok   bool
	}{
		{"-a.env", ".env", true},
		{"-a~/.ssh/config", "~/.ssh/config", true},
		{"-0a.env", ".env", true},
		{"-0rta.env", ".env", true},
		{"-a", "", false},
		{"-0a", "", false},
		{"--arg-file=.env", "", false},
		{"-n1", "", false},
		{"-Ia.env", "", false},
		{"-na.env", "", false},
		{"cat", "", false},
		{"-", "", false},
	}
	for _, tt := range tests {
		got, ok := xargsGluedArgFile(tt.arg)
		if got != tt.want || ok != tt.ok {
			t.Errorf("xargsGluedArgFile(%q) = %q, %v; want %q, %v", tt.arg, got, ok, tt.want, tt.ok)
		}
	}
}

// A mixed-quoted word keeps its quote characters through the lowering; the rule
// must judge it as the shell resolves it, like the plain spelling.
func TestRule_MixedQuotedSecretWord(t *testing.T) {
	r := New(patheval.NewWithCWD("/project", "/project"))
	cases := []struct {
		cmd  string
		want hookio.Decision
	}{
		{"cat .env", hookio.Ask},
		{"cat ''.env", hookio.Ask},
		{"cat '.e'nv", hookio.Ask},
		{"cat --file=''.env", hookio.Ask},
		{"cat ''README.md", hookio.NoOpinion},
	}
	for _, c := range cases {
		if got := hookio.Verdict(r.Evaluate(bashInput(c.cmd))).Decision; got != c.want {
			t.Errorf("%q: got %v, want %v", c.cmd, got, c.want)
		}
	}
}
