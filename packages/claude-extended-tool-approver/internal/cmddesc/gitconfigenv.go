package cmddesc

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmdparse"
)

// git reads GIT_CONFIG_COUNT with GIT_CONFIG_KEY_<n>/GIT_CONFIG_VALUE_<n>, and
// the older GIT_CONFIG_PARAMETERS, as command-line-equivalent configuration
// (git help git, ENVIRONMENT VARIABLES): `git -c k=v` spelled through the
// environment. ADR 0050 and P16 class core.fsmonitor=<program> and the rest of
// the exec-sink / interlock-disable / push-fetch-redirect / trust-widening
// table as Reject, so the environment spelling is judged per key by the same
// table as `-c`. The lowercase and prefixed spellings (git_config_count,
// MY_GIT_CONFIG_COUNT) are ordinary variables, not git config, and are not
// matched here.
var (
	gitConfigEnvKeyName   = regexp.MustCompile(`^GIT_CONFIG_KEY_([0-9]+)$`)
	gitConfigEnvValueName = regexp.MustCompile(`^GIT_CONFIG_VALUE_([0-9]+)$`)
	gitConfigParamEntry   = regexp.MustCompile(`'([^']*)'(?:='([^']*)')?`)
)

// GitConfigEnvEffects turns the git-config environment injections among vars
// into EffectConfigKey effects (and the hidden-shell children an `alias.x=!cmd`
// pair carries), mirroring gitConfigPair. Only a key the P16 table lists, or an
// alias, yields an effect: an unlisted key stays out so an ordinary inert key
// such as user.name keeps its current verdict. A key or value that is a runtime
// expansion, or a GIT_CONFIG_PARAMETERS value the parser cannot read, yields a
// Dynamic effect (never judged).
func GitConfigEnvEffects(vars []cmdparse.EnvAssignment) ([]Effect, []ChildInvocation) {
	keys := map[string]cmdparse.EnvAssignment{}
	values := map[string]cmdparse.EnvAssignment{}
	var order []string
	var effects []Effect
	var children []ChildInvocation
	for _, v := range vars {
		if m := gitConfigEnvKeyName.FindStringSubmatch(v.Name); m != nil {
			if _, dup := keys[m[1]]; !dup {
				order = append(order, m[1])
			}
			keys[m[1]] = v
		} else if m := gitConfigEnvValueName.FindStringSubmatch(v.Name); m != nil {
			values[m[1]] = v
		} else if v.Name == "GIT_CONFIG_PARAMETERS" {
			e, c := gitConfigParameterEffects(v)
			effects, children = append(effects, e...), append(children, c...)
		}
	}
	for _, n := range order {
		k, v := keys[n], values[n]
		source := "env GIT_CONFIG_KEY_" + n
		key, kok := literalEnvValue(k)
		val, vok := literalEnvValue(v)
		if !kok || !vok {
			effects = append(effects, Effect{Kind: EffectConfigKey, ConfigKey: k.Name, Dynamic: true, Source: source, Detail: "git config env injection"})
			continue
		}
		e, c := envConfigPair(key, val, source)
		effects, children = append(effects, e...), append(children, c...)
	}
	return effects, children
}

// literalEnvValue unquotes an assignment's value; ok is false when it is a
// runtime expansion or not statically known. A missing assignment is "".
func literalEnvValue(a cmdparse.EnvAssignment) (string, bool) {
	if a.Name == "" {
		return "", true
	}
	if a.Expansion != cmdparse.ExpansionNone {
		return "", false
	}
	return cmdparse.LiteralAssignmentValueText(a.Value)
}

func envConfigPair(key, val, source string) ([]Effect, []ChildInvocation) {
	class := LookupGitConfigKey(key, val, GitConfigScopeLocal)
	if class == GitConfigUnlisted && !strings.HasPrefix(strings.ToLower(key), "alias.") {
		return nil, nil
	}
	e := Effect{
		Kind: EffectConfigKey, ConfigKey: key, ConfigValue: val,
		ConfigClass: class, ConfigScope: GitConfigScopeLocal,
		Source: source, Detail: "git config env injection",
	}
	var children []ChildInvocation
	if class == GitConfigAliasShell {
		children = append(children, ChildInvocation{
			Dialect: "shell", Program: strings.TrimPrefix(val, "!"),
			Source: fmt.Sprintf("git config env %s", key),
		})
	}
	return []Effect{e}, children
}

// gitConfigParameterEffects reads GIT_CONFIG_PARAMETERS' `'key=value'` (current)
// and `'key'='value'` (legacy) entries. Anything that is not wholly such
// entries is unjudgeable and yields one Dynamic effect.
func gitConfigParameterEffects(a cmdparse.EnvAssignment) ([]Effect, []ChildInvocation) {
	source := "env GIT_CONFIG_PARAMETERS"
	dynamic := []Effect{{Kind: EffectConfigKey, ConfigKey: a.Name, Dynamic: true, Source: source, Detail: "git config env injection"}}
	text, ok := literalEnvValue(a)
	if !ok {
		return dynamic, nil
	}
	rest := strings.TrimSpace(text)
	var effects []Effect
	var children []ChildInvocation
	for rest != "" {
		loc := gitConfigParamEntry.FindStringSubmatchIndex(rest)
		if loc == nil || loc[0] != 0 {
			return dynamic, nil
		}
		key := rest[loc[2]:loc[3]]
		val := ""
		if loc[4] >= 0 {
			val = rest[loc[4]:loc[5]]
		} else if i := strings.IndexByte(key, '='); i >= 0 {
			key, val = key[:i], key[i+1:]
		}
		e, c := envConfigPair(key, val, source)
		effects, children = append(effects, e...), append(children, c...)
		rest = strings.TrimSpace(rest[loc[1]:])
	}
	return effects, children
}
