package cmddesc

import (
	"fmt"
	"strings"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmdparse"
)

// gitConfigInterpreter is `git config`'s own interpretation (P16, packet
// tc-o14i5.3.9). The generic scan collects flags and defers operands; this
// interpreter then reads the positional COUNT, which decides the form (git
// config -h; git help config, DEPRECATED MODES):
//
//   - read forms (a --get*/--list flag, or a single bare <name>): no effect
//     beyond the metadata stdout the schema declares;
//   - the write form `<name> <value> [<value-pattern>]`: one EffectConfigKey
//     carrying the key, value, scope and the FACT class
//     LookupGitConfigKey assigns - never a verdict (P14);
//   - anything else (more than three operands): insufficient.
//
// An `alias.<name>` whose value begins with `!` is additionally handed to
// the graph builder as a shell-dialect child so the hidden command line is
// classified by ITS effects, not as a bare key lookup (P16). A key or value
// that is a runtime expansion is insufficient (fail-closed).
type gitConfigInterpreter struct{}

// gitConfigVerbs are the git 2.46+ subcommand spellings. set, unset, get and
// list are modeled (the KEY operand is classified exactly as in the legacy
// spelling); edit opens an editor and rename-section/remove-section rewrite
// whole sections, so they stay unmodeled and abstain.
var gitConfigVerbs = map[string]bool{
	"set": true, "unset": true, "get": true, "list": true,
	"edit": true, "rename-section": true, "remove-section": true,
}

// gitConfigGlobalReadFiles are the files a --global read consults (git help
// config, FILES: $HOME/.gitconfig and $XDG_CONFIG_HOME/git/config); the
// --system file is /etc/gitconfig. Each is emitted as a path READ so the path
// policy decides whether the read is allowed.
var gitConfigGlobalReadFiles = []string{"~/.gitconfig", "~/.config/git/config"}

const gitConfigSystemReadFile = "/etc/gitconfig"

// downgradeConfigFileToRead: --file/-f emits a PathModify in the generic
// scan; a read form only reads the file.
func downgradeConfigFileToRead(effects []Effect) {
	for i := range effects {
		if effects[i].Kind == EffectPath && effects[i].Access == AccessModify {
			effects[i].Access = AccessRead
		}
	}
}

// Interpret implements Interpreter.
func (gitConfigInterpreter) Interpret(leaf cmdparse.ParsedCommand, schema CommandSchema, ctx Context) Interpretation {
	st := scan(leaf, schema, ctx)
	st.finish()
	if !st.scanned {
		return st.result()
	}
	pos := st.positionals()
	readFlag := st.anyFlagSeen("--get", "--get-all", "--get-regexp", "-l", "--list")
	unsetFlag := st.anyFlagSeen("--unset", "--unset-all")
	addFlag := st.anyFlagSeen("--add")
	replaceFlag := st.anyFlagSeen("--replace-all")
	writeFlag := unsetFlag || addFlag || replaceFlag
	if readFlag && writeFlag {
		st.fail("git config read flag combined with a write flag")
		return st.result()
	}

	// The git 2.46+ verb spelling: only when no legacy action flag is present
	// (a legacy flag selects the legacy mode, where a first operand named
	// `set` is just a key without a section, which git refuses).
	verb := ""
	if !readFlag && !writeFlag && len(pos) > 0 && gitConfigVerbs[pos[0].tok] && !leaf.ArgIsLiveExpansion(pos[0].idx) {
		verb = pos[0].tok
		pos = pos[1:]
		switch verb {
		case "edit", "rename-section", "remove-section":
			st.fail("git config %s is unmodeled", verb)
			return st.result()
		}
	}

	scope := GitConfigScopeLocal
	switch {
	case st.anyFlagSeen("--system"):
		scope = GitConfigScopeSystem
	case st.anyFlagSeen("--global"):
		scope = GitConfigScopeGlobal
	case st.anyFlagSeen("--file", "-f"):
		scope = GitConfigScopeFile
	}

	isRead := readFlag || verb == "get" || verb == "list" || (verb == "" && !writeFlag && len(pos) <= 1)
	if isRead {
		limit := 1
		if verb == "list" {
			limit = 0
		}
		if len(pos) > limit {
			st.fail("git config read form takes at most %d operand(s), got %d", limit, len(pos))
			return st.result()
		}
		downgradeConfigFileToRead(st.effects)
		switch scope {
		case GitConfigScopeGlobal:
			for _, f := range gitConfigGlobalReadFiles {
				st.effects = append(st.effects, Effect{Kind: EffectPath, Path: f, Access: AccessRead, Source: "git config --global read"})
			}
		case GitConfigScopeSystem:
			st.effects = append(st.effects, Effect{Kind: EffectPath, Path: gitConfigSystemReadFile, Access: AccessRead, Source: "git config --system read"})
		}
		return st.result()
	}

	// Write forms. max/min operand counts per spelling.
	unset := unsetFlag || verb == "unset"
	minOps, maxOps := 2, 3
	switch {
	case unset:
		minOps, maxOps = 1, 2
		if verb == "unset" {
			maxOps = 1
		}
	case verb == "set" || addFlag:
		maxOps = 2
	}
	if len(pos) < minOps || len(pos) > maxOps {
		st.fail("git config write form takes %d to %d operands, got %d", minOps, maxOps, len(pos))
		return st.result()
	}
	key := pos[0]
	value := pendingOp{}
	if !unset {
		value = pos[1]
	}
	if leaf.ArgIsLiveExpansion(key.idx) || (!unset && leaf.ArgIsLiveExpansion(value.idx)) {
		st.fail("git config key or value is a runtime expansion")
		return st.result()
	}
	var class GitConfigClass
	if unset {
		class = LookupGitConfigKeyUnset(key.tok)
	} else {
		class = LookupGitConfigKey(key.tok, value.tok, scope)
		if class == GitConfigUnlisted && scope == GitConfigScopeLocal && IsGitSharedIdentityKey(key.tok) {
			class = GitConfigSharedIdentity
		}
	}
	st.effects = append(st.effects, Effect{
		Kind:        EffectConfigKey,
		ConfigKey:   key.tok,
		ConfigValue: value.tok,
		ConfigClass: class,
		ConfigScope: scope,
		ConfigUnset: unset,
		Source:      fmt.Sprintf("arg %d", key.idx),
	})
	if class == GitConfigAliasShell {
		st.children = append(st.children, ChildInvocation{
			Dialect: "shell",
			Program: strings.TrimPrefix(value.tok, "!"),
			Source:  "git config " + key.tok,
		})
	}
	return st.result()
}
