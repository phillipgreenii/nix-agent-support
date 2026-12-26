package effectpolicy

import (
	"path"
	"strings"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/fixturerepo"
)

// GitConfigKeyPolicy is P16's POLICY half (docket tc-o14i5.3, packet
// tc-o14i5.3.9): it maps the FACT class cmddesc.LookupGitConfigKey assigned
// a `git config` write (Effect.ConfigClass) onto a verdict. Per P14 the
// verdict comes only from here, never from the table.
//
//   - exec-sink / interlock-disable / push-fetch-redirect / trust-widening
//     => Forbidden (Reject);
//   - inert-metadata => Permitted (Approve) - EXCEPT that --global/--system
//     scope turns that Approve into Unknown (Abstain): the write affects
//     every repository, not just this one;
//   - alias-shell (`alias.<n>` = `!cmd`) => Permitted at repo scope, because
//     the hidden command line is judged as its own child (cmddesc emits it),
//     and Unknown at --global/--system like any other approve;
//   - unlisted key (including `alias.*` without `!`: an alias can hide a
//     forbidden verb) => Unknown (Abstain).
//
// `git config --file PATH` is additionally a path WRITE judged by P5
// (the schema gives --file's operand the PathModify role), so this policy
// does not itself need to judge the path.
type GitConfigKeyPolicy struct{}

// Name implements Policy.
func (GitConfigKeyPolicy) Name() string { return "git-config-key" }

// Judge implements Policy.
func (GitConfigKeyPolicy) Judge(e cmddesc.Effect, pc PolicyContext) (Finding, bool) {
	if e.Kind != cmddesc.EffectConfigKey {
		return Finding{}, false
	}
	if e.Dynamic {
		return Finding{Verdict: Unknown, Reason: "git config key or value is a runtime expansion"}, true
	}
	key := e.ConfigKey
	switch e.ConfigClass {
	case cmddesc.GitConfigExecSink, cmddesc.GitConfigInterlockDisable, cmddesc.GitConfigPushFetchRedirect, cmddesc.GitConfigTrustWidening:
		return Finding{Verdict: Forbidden, Reason: "git config " + key + " is " + string(e.ConfigClass) + " (P16)"}, true
	case cmddesc.GitConfigSharedIdentity:
		return judgeSharedIdentity(e, pc), true
	case cmddesc.GitConfigInertMetadata, cmddesc.GitConfigAliasShell:
		switch e.ConfigScope {
		case cmddesc.GitConfigScopeGlobal, cmddesc.GitConfigScopeSystem:
			return Finding{Verdict: Unknown, Reason: "git config " + key + " at " + string(e.ConfigScope) + " scope affects every repository"}, true
		}
		return Finding{Verdict: Permitted, Reason: "git config " + key + " is " + string(e.ConfigClass) + " (P16)"}, true
	default:
		return Finding{Verdict: Unknown, Reason: "git config key " + key + " has no class (P16)"}, true
	}
}

// judgeSharedIdentity: a repo-local write of user.name / user.email rejects
// unless the repository is PROVABLY temporary, because every worktree shares
// .git/config (incident 2026-10-07: a fixture's failed cd made the write land
// in the real repository and replaced the operator's commit identity for every
// worktree). The repository is the `git -C` directory when given, else the
// session working directory; a preceding `cd` is not proof (it may have
// failed), so a shifted working directory with no absolute `git -C` is never
// proven temporary. A temporary repository is Unknown (abstain), not Permitted:
// the identity keys are not inert metadata.
func judgeSharedIdentity(e cmddesc.Effect, pc PolicyContext) Finding {
	key := e.ConfigKey
	dir := e.ConfigRepoDir
	switch {
	case e.ConfigRepoDirDynamic:
		return Finding{Verdict: Unknown, Reason: "git config " + key + ": the git -C directory is a runtime value"}
	case dir == "":
		if e.ConfigCWDShifted {
			return Finding{Verdict: Forbidden, Reason: sharedIdentityReason(key, "a preceding cd does not prove which repository the write lands in")}
		}
		dir = pc.CWD
	case strings.HasPrefix(dir, "~"):
		return Finding{Verdict: Forbidden, Reason: sharedIdentityReason(key, "the git -C directory is not a literal temporary path")}
	case !path.IsAbs(dir):
		if e.ConfigCWDShifted {
			return Finding{Verdict: Forbidden, Reason: sharedIdentityReason(key, "a relative git -C after a cd does not prove the repository")}
		}
		dir = path.Join(pc.CWD, dir)
	}
	if dir != "" && path.IsAbs(dir) && fixturerepo.AwareTemp(path.Clean(dir)) {
		return Finding{Verdict: Unknown, Reason: "git config " + key + " in a temporary repository has no verdict of its own (P16)"}
	}
	return Finding{Verdict: Forbidden, Reason: sharedIdentityReason(key, "the repository is not provably temporary")}
}

func sharedIdentityReason(key, why string) string {
	return "git config " + key + " at repo-local scope is refused: " + why + ". A linked worktree shares its common .git/config, so a write in the wrong directory lands in every worktree of the real repository (incident 2026-10-07: a failed cd made `git config user.email` replace the operator's identity for every session). Address a temporary fixture explicitly with `git -C <temp repo> config " + key + " <value>`. Unsetting is not refused"
}
