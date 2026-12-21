package effectpolicy

import (
	"strings"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
)

// SSHAuthPolicy is the operator's ssh login-user and password-option policy,
// a general policy over the ssh/scp connection effect (EffectNet with
// NetProducer ssh or scp), not a rule for any command name. It carries the
// legacy rules.json `ssh.allowedUsers` / `ssh.passwordFlagPatterns` lists with
// their legacy reject semantics, from the operator's approved ssh hook design
// ("User must be unspecified or [an allowed user]. Other users must be
// rejected (DENY, not ASK)" and "Password authentication must be rejected
// (DENY)").
//
//   - With PolicyContext.SSHAllowedUsers non-empty, a connection naming a user
//     (from -l, -o User=, or user@host; see cmddesc.Effect.SSHUsers) that is
//     not in the list is Forbidden, and so is one naming two different users.
//     A connection naming no user has no opinion.
//   - With PolicyContext.SSHPasswordFlagPatterns non-empty, a `-o key=value`
//     option whose lower-cased text contains a pattern is Forbidden.
//
// Both lists are user-level only (P7/P17) and empty means no opinion. The
// policy never permits: it only adds a Forbidden finding, so the host/vetting
// verdict of NetworkAccess is otherwise unchanged.
type SSHAuthPolicy struct{}

// Name implements Policy.
func (SSHAuthPolicy) Name() string { return "ssh-auth" }

// Judge implements Policy.
func (SSHAuthPolicy) Judge(e cmddesc.Effect, ctx PolicyContext) (Finding, bool) {
	if e.Kind != cmddesc.EffectNet || (e.NetProducer != "ssh" && e.NetProducer != "scp") {
		return Finding{}, false
	}
	if len(ctx.SSHPasswordFlagPatterns) > 0 {
		for _, opt := range e.SSHOptionList() {
			for _, pat := range ctx.SSHPasswordFlagPatterns {
				if pat = strings.ToLower(strings.TrimSpace(pat)); pat != "" && strings.Contains(opt, pat) {
					return Finding{Verdict: Forbidden, Reason: "password-based ssh auth is forbidden: -o " + opt}, true
				}
			}
		}
	}
	if len(ctx.SSHAllowedUsers) > 0 {
		users := e.SSHUserList()
		if len(users) > 1 {
			return Finding{Verdict: Forbidden, Reason: "conflicting ssh users: " + strings.Join(users, ", ")}, true
		}
		if len(users) == 1 {
			for _, a := range ctx.SSHAllowedUsers {
				if strings.EqualFold(strings.TrimSpace(a), users[0]) {
					return Finding{}, false
				}
			}
			return Finding{Verdict: Forbidden, Reason: "ssh user '" + users[0] + "' is not in the allowed set"}, true
		}
	}
	return Finding{}, false
}
