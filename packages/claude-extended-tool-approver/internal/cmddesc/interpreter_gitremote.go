package cmddesc

import (
	"fmt"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmdparse"
)

// gitRemoteInterpreter is `git remote`'s own dispatch. The listing form
// (`git remote [-v]`) has no subcommand word and is scanned like any
// flag-and-operand command; a modeled verb (show, get-url, add, set-url) is
// handed to interpretSubcommand, which hands it to that verb's own schema; any
// other word (remove, rename, update, prune, set-head, ...) is an unmodeled
// operand and abstains.
type gitRemoteInterpreter struct{}

// Interpret implements Interpreter.
func (gitRemoteInterpreter) Interpret(leaf cmdparse.ParsedCommand, schema CommandSchema, ctx Context) Interpretation {
	for i, tok := range leaf.Args {
		if tok == "" || tok[0] == '-' {
			continue
		}
		if _, ok := schema.Subcommands[tok]; ok && !leaf.ArgIsLiveExpansion(i) {
			return interpretSubcommand(leaf, schema, ctx)
		}
		break
	}
	st := scan(leaf, schema, ctx)
	st.finish()
	return st.result()
}

// gitRemoteURLWriteInterpreter interprets `git remote add <name> <url>` and
// `git remote set-url [--push|--add] <name> <url>`. Both write
// remote.<name>.url (or remote.<name>.pushurl under --push) into the
// repository config, so each is emitted as the same config-key effect `git
// config remote.<name>.url <url>` produces and judged by
// effectpolicy.GitConfigKeyPolicy (P16 classes these keys as the
// push-fetch-redirect fact, Forbidden; ADR 0053 section 3 records the
// exfiltration rationale). Nothing here carries a verdict.
type gitRemoteURLWriteInterpreter struct{}

// Interpret implements Interpreter.
func (gitRemoteURLWriteInterpreter) Interpret(leaf cmdparse.ParsedCommand, schema CommandSchema, ctx Context) Interpretation {
	st := scan(leaf, schema, ctx)
	st.finish()
	if !st.scanned {
		return st.result()
	}
	pos := st.positionals()
	if len(pos) != 2 {
		st.fail("git remote %s takes exactly <name> <url>, got %d operands", schema.Name, len(pos))
		return st.result()
	}
	name, url := pos[0], pos[1]
	if leaf.ArgIsLiveExpansion(name.idx) || leaf.ArgIsLiveExpansion(url.idx) {
		st.fail("git remote %s name or url is a runtime expansion", schema.Name)
		return st.result()
	}
	if !plainRemoteConfigName(name.tok) {
		st.fail("git remote %s name %q is not a plain remote name", schema.Name, name.tok)
		return st.result()
	}
	variable := "url"
	if st.anyFlagSeen("--push") {
		variable = "pushurl"
	}
	key := "remote." + name.tok + "." + variable
	st.effects = append(st.effects, Effect{
		Kind:        EffectConfigKey,
		ConfigKey:   key,
		ConfigValue: url.tok,
		ConfigClass: LookupGitConfigKey(key, url.tok, GitConfigScopeLocal),
		ConfigScope: GitConfigScopeLocal,
		Source:      fmt.Sprintf("arg %d", name.idx),
	})
	return st.result()
}

// plainRemoteConfigName reports whether s is safe to splice into a
// remote.<name>.<variable> config key unchanged: letters, digits, `_`, `-`
// and inner `.`, never starting with `-` or `.`.
func plainRemoteConfigName(s string) bool {
	if s == "" || s[0] == '-' || s[0] == '.' {
		return false
	}
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
		default:
			return false
		}
	}
	return true
}

// gitReflogInterpreter is `git reflog`'s dispatch: the default `show` form,
// `show` and `list` only read the reflog; `expire` and `delete` rewrite it
// and `exists` is not needed, so those verbs (as the first operand) are an
// unmodeled form and abstain.
type gitReflogInterpreter struct{}

// Interpret implements Interpreter.
func (gitReflogInterpreter) Interpret(leaf cmdparse.ParsedCommand, schema CommandSchema, ctx Context) Interpretation {
	st := scan(leaf, schema, ctx)
	st.finish()
	if st.scanned {
		if pos := st.positionals(); len(pos) > 0 {
			switch pos[0].tok {
			case "expire", "delete", "exists":
				st.fail("git reflog %s is not modeled", pos[0].tok)
			}
		}
	}
	return st.result()
}

// gitRemoteConfigMutateInterpreter interprets `git remote remove|rm|rename|
// set-head|set-branches <name> ...`. Each rewrites or deletes the named
// remote's section of the repository config, so it is emitted as the same
// remote.<name>.url config-key effect `git remote set-url` produces and judged
// by effectpolicy.GitConfigKeyPolicy (push-fetch-redirect class, Forbidden):
// the legacy chain rejected every one of them as a remote-config mutation.
// Nothing here carries a verdict.
type gitRemoteConfigMutateInterpreter struct{}

// Interpret implements Interpreter.
func (gitRemoteConfigMutateInterpreter) Interpret(leaf cmdparse.ParsedCommand, schema CommandSchema, ctx Context) Interpretation {
	st := scan(leaf, schema, ctx)
	st.finish()
	if !st.scanned {
		return st.result()
	}
	pos := st.positionals()
	if len(pos) == 0 {
		st.fail("git remote %s needs a remote name", schema.Name)
		return st.result()
	}
	name := pos[0]
	if leaf.ArgIsLiveExpansion(name.idx) {
		st.fail("git remote %s name is a runtime expansion", schema.Name)
		return st.result()
	}
	if !plainRemoteConfigName(name.tok) {
		st.fail("git remote %s name %q is not a plain remote name", schema.Name, name.tok)
		return st.result()
	}
	key := "remote." + name.tok + ".url"
	st.effects = append(st.effects, Effect{
		Kind:        EffectConfigKey,
		ConfigKey:   key,
		ConfigClass: LookupGitConfigKey(key, "", GitConfigScopeLocal),
		ConfigScope: GitConfigScopeLocal,
		Source:      fmt.Sprintf("arg %d", name.idx),
	})
	return st.result()
}
