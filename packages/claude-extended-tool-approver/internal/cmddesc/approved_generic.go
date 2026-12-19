package cmddesc

import (
	"fmt"
	"strings"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmdparse"
)

// ApprovedProgramEffects derives the effects of a program the operator listed
// in the user-layer approvedCommands but for which no command schema exists
// (operator ruling D5: "approvedCommands = trusted exec identity with effects
// still judged"). The identity is trusted; the arguments are not: every
// operand is turned into an effect the generic path, network and secret
// policies judge, and anything whose effect cannot be derived makes the
// interpretation insufficient (NoOpinion) rather than approving by name.
//
//   - a URL operand (contains "://") is an OUTBOUND network effect (the
//     program's direction is unknown, so the stricter one is assumed);
//   - any other operand is a path the program may modify (the strictest path
//     access, so read-only, secret and zone policies all apply);
//   - --help/-h/--version/-V are inert;
//   - every other flag is insufficient: its arity and meaning are unknown;
//   - a runtime expansion is insufficient.
//
// The caller MUST have established the executable's identity (the P4 check)
// and that the basename is on the approved list; this function does neither.
func ApprovedProgramEffects(leaf cmdparse.ParsedCommand) (effects []Effect, insufficiency string) {
	endOfOptions := false
	for i, tok := range leaf.Args {
		source := fmt.Sprintf("arg %d", i)
		if leaf.ArgIsLiveExpansion(i) {
			return effects, fmt.Sprintf("approved program %s has a runtime expansion at %s", leaf.Executable, source)
		}
		if !endOfOptions {
			if tok == "--" {
				endOfOptions = true
				continue
			}
			switch tok {
			case "--help", "-h", "--version", "-V":
				continue
			}
			if strings.HasPrefix(tok, "-") && tok != "-" {
				return effects, fmt.Sprintf("approved program %s has no spec for flag %s", leaf.Executable, tok)
			}
		}
		if strings.Contains(tok, "://") {
			host, ok := urlHost(tok)
			if !ok {
				return effects, fmt.Sprintf("cannot determine the host of URL %q at %s", tok, source)
			}
			effects = append(effects, Effect{Kind: EffectNet, Direction: NetOutbound, Host: host, Source: source})
			continue
		}
		effects = append(effects, Effect{Kind: EffectPath, Path: tok, Access: AccessModify, Source: source, FromPositional: true})
	}
	return effects, ""
}
