package legacyextract

import "github.com/phillipgreenii/claude-extended-tool-approver/internal/goldencorpus"

// Re-grades and fixtures recorded by hand in corpus_legacy.json that the
// extractor itself cannot derive from the legacy test source. They live here so
// a regeneration reproduces them (TestCheckedInLegacyCorpusMatchesExtractor).

// settledDockerRunNote: the legacy docker rule rejected a command inside the container.
const settledDockerRunNote = "Legacy verdict reject is superseded: the command after the image name runs inside the container's own filesystem, so the local rule \"delete of /\" does not apply and the engine cannot judge it; docket rule R5 (2026-09-25): abstain when unsure but not known unsafe (same reasoning as a remote path). The row grades not-approve and must never approve; docker run is not modeled."

// settledPrefetchRows: the effect engine decides a prefetch by the URL host.
const settledPrefetchNote = "Re-graded not-approve: the effect engine decides a prefetch by the URL host, and this host is not vetted, so it abstains (the legacy rule approved any host)."

var settledPrefetchRows = map[string]bool{
	"legacy_internal_rules_nix_nix_test_TestNix_PrefetchAndStatix_row0": true,
	"legacy_internal_rules_nix_nix_test_TestNix_PrefetchAndStatix_row1": true,
}

// settledWorkspaceMarkerRows approve only from a trusted exec location (a
// pn-workspace.toml marker at the project root), so they replay from one.
var settledWorkspaceMarkerRows = map[string]bool{
	"legacy_internal_rules_buildtools_buildtools_test_TestBuildTools_Prove_row2": true,
	"legacy_internal_rules_nix_nix_test_TestNix_DarwinRebuildBuild_Approve_row3": true,
}

// settledGitRepoRows approve only from inside a git repository whose root is
// the cwd, so they replay from one (project_root plus git_repo).
var settledGitRepoRows = map[string]bool{
	"legacy_gradle_build": true,
	"legacy_internal_rules_buildtools_buildtools_test_TestBuildtools_Approved_Approve_row0":                true,
	"legacy_internal_rules_buildtools_buildtools_test_TestBuildtools_Approved_Approve_row1":                true,
	"legacy_internal_rules_buildtools_buildtools_test_TestBuildtools_EmptyConfig_BaseGenericApproves_row1": true,
	"legacy_internal_rules_buildtools_buildtools_test_TestBuildtools_EmptyConfig_BaseGenericApproves_row2": true,
	"legacy_internal_rules_safecmds_safecmds_test_TestSafecmds_Help_SubcommandKnown_Approve_row4":          true,
}

// applySettledFixtureRows applies the four tables above.
func applySettledFixtureRows(rows []goldencorpus.Row) {
	for i := range rows {
		switch c := rows[i].Case; {
		case c == "legacy_docker_run_rm_dangerous_cmd":
			rows[i].ExpectedVerdict = goldencorpus.NotApprove
			rows[i].Notes += " " + settledDockerRunNote
		case settledPrefetchRows[c]:
			rows[i].ExpectedVerdict = goldencorpus.NotApprove
			rows[i].Notes += " " + settledPrefetchNote
		case settledGitRepoRows[c]:
			rows[i].CWDPathState.ProjectRoot = rows[i].CWDPathState.CWD
			rows[i].CWDPathState.GitRepo = true
		case settledWorkspaceMarkerRows[c]:
			rows[i].CWDPathState.ProjectRoot = rows[i].CWDPathState.CWD
			rows[i].CWDPathState.WorkspaceMarkers = []string{workspaceMarkerFile}
		}
	}
}
