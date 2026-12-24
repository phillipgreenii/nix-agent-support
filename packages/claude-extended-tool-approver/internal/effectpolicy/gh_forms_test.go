package effectpolicy

import (
	"testing"

	"github.com/phillipgreenii/claude-extended-tool-approver/internal/cmddesc"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/evalcontract"
)

// ghForms inventories the gh read and draft-create forms the old gh rule
// approved (gh api read requests in every flag spelling, GraphQL read queries,
// gh run list|view|rerun, gh repo view|list, gh status, gh issue status, the
// browser/dry-run/editor spellings of gh pr create, boolean flags with an
// explicit =value, and a global -R/--repo anywhere), plus the negative
// controls that MUST NOT approve: every gh api write (an explicit non-GET
// method, a body field or --input without an explicit GET, a GraphQL mutation
// in any spelling), a non-draft create, and a cancelled boolean flag.
var ghForms = []pluginForm{
	// gh api: reads.
	{"gh", "gh api repos/o/r/pulls", evalcontract.Approve, ""},
	{"gh", "gh api -X GET repos/o/r/pulls", evalcontract.Approve, ""},
	{"gh", "gh api -XGET repos/o/r/pulls", evalcontract.Approve, ""},
	{"gh", "gh api -X get repos/o/r/pulls", evalcontract.Approve, ""},
	{"gh", "gh api --method GET repos/o/r/pulls", evalcontract.Approve, ""},
	{"gh", "gh api --method=GET repos/o/r/pulls", evalcontract.Approve, ""},
	{"gh", "gh api --method='GET' repos/o/r/pulls", evalcontract.Approve, ""},
	{"gh", "gh api -X='GET' repos/o/r/pulls", evalcontract.Approve, ""},
	{"gh", "gh api -X HEAD repos/o/r", evalcontract.Approve, ""},
	{"gh", "gh api -X GET search/issues -f q=repo:cli/cli", evalcontract.Approve, ""},
	{"gh", "gh api --hostname github.com repos/o/r", evalcontract.Approve, ""},
	{"gh", "gh api -i repos/o/r", evalcontract.Approve, ""},
	{"gh", "gh api --paginate=true repos/o/r/pulls", evalcontract.Approve, ""},
	// gh api graphql: read queries (the word "mutation" outside an operation
	// keyword position is not a write).
	{"gh", "gh api graphql -f query='{ viewer { login } }'", evalcontract.Approve, ""},
	{"gh", `gh api graphql -f query="{ viewer { login } }"`, evalcontract.Approve, ""},
	{"gh", "gh api graphql -f 'query=query Me { viewer { login } }'", evalcontract.Approve, ""},
	{"gh", "gh api graphql -f 'query=# mutation { viewer { login } }\n{ viewer { login } }'", evalcontract.Approve, ""},
	{"gh", "gh api graphql -f 'query={ repository(owner:\"o\",name:\"r\") { mutation } }'", evalcontract.Approve, ""},
	{"gh", "gh api graphql -f 'query=query mutation { viewer { login } }'", evalcontract.Approve, ""},
	{"gh", "gh api graphql -f 'query=query($mutation: String) { search(query: $mutation, type: ISSUE) { issueCount } }'", evalcontract.Approve, ""},
	{"gh", "gh api graphql -f 'query={ search(query: \"mutation { x }\", type: ISSUE) { issueCount } }'", evalcontract.Approve, ""},
	{"gh", "gh api graphql -f 'query=query { a } fragment F on T { b }'", evalcontract.Approve, ""},
	{"gh", "gh api graphql -f 'query={ viewer { login } }' -F n=5", evalcontract.Approve, ""},
	// gh api: writes must NOT approve.
	{"gh", "gh api -X POST repos/o/r/pulls -f draft=true", evalcontract.Abstain, "an explicit POST is a write (draft PR creation through the API is a separate policy decision)"},
	{"gh", "gh api -X PATCH repos/o/r/pulls/5 -f title=x", evalcontract.Abstain, "PATCH is a write"},
	{"gh", "gh api -XPUT repos/o/r/pulls/5/merge", evalcontract.Reject, "PUT is a write (the merge endpoint)"},
	{"gh", "gh api --method=DELETE repos/o/r/git/refs/heads/x", evalcontract.Abstain, "DELETE is a write"},
	{"gh", "gh api -X post repos/o/r/pulls", evalcontract.Reject, "the method is case-insensitive"},
	{"gh", "gh api -X TEAPOT repos/o/r", evalcontract.Abstain, "an unknown method is not a read"},
	{"gh", "gh api -X", evalcontract.Abstain, "a missing method value is insufficient"},
	{"gh", "gh api repos/o/r/pulls -f title=x", evalcontract.Reject, "a field without an explicit GET makes the request a POST"},
	{"gh", "gh api repos/o/r/pulls -F draft=true", evalcontract.Abstain, "a typed field without an explicit GET makes the request a POST"},
	{"gh", "gh api repos/o/r/pulls --raw-field a=b", evalcontract.Reject, "a raw field without an explicit GET makes the request a POST"},
	{"gh", "gh api repos/o/r/pulls --field=a=b", evalcontract.Reject, "a field without an explicit GET makes the request a POST"},
	{"gh", "gh api -fa=b repos/o/r/pulls", evalcontract.Reject, "a glued field without an explicit GET makes the request a POST"},
	{"gh", "gh api repos/o/r --input body.json", evalcontract.Abstain, "a request body file is a POST"},
	{"gh", "gh api -X GET repos/o/r --input body.json", evalcontract.Abstain, "a body on a GET is not a plain read"},
	{"gh", "gh api repos/o/r/pulls", evalcontract.Approve, ""},
	{"gh", "gh api repos/o/r/pulls repos/o/r/issues", evalcontract.Abstain, "gh api takes exactly one endpoint"},
	{"gh", "gh api -X $M repos/o/r", evalcontract.Abstain, "the method is a runtime expansion"},
	{"gh", "gh api graphql -f query='mutation { x }'", evalcontract.Abstain, "a GraphQL mutation is a write"},
	{"gh", "gh api graphql -f query='mutation M { addStar(input: {starrableId: \"x\"}) { clientMutationId } }'", evalcontract.Abstain, "a GraphQL mutation is a write"},
	{"gh", "gh api graphql -f 'query=query { a } mutation { b }'", evalcontract.Abstain, "any mutation in the document makes it a write"},
	{"gh", "gh api graphql -f 'query=subscription { a }'", evalcontract.Abstain, "a subscription is grouped with the writes"},
	{"gh", "gh api graphql -f 'query=type T { a: Int }'", evalcontract.Abstain, "a type-system definition is not an executable query"},
	{"gh", "gh api graphql -f 'query={ viewer { login }'", evalcontract.Abstain, "an unbalanced document does not scan"},
	{"gh", "gh api graphql -F query=@q.graphql", evalcontract.Abstain, "a query read from a file cannot be inspected"},
	{"gh", "gh api graphql -F query=@-", evalcontract.Abstain, "a query read from stdin cannot be inspected"},
	{"gh", "gh api graphql", evalcontract.Abstain, "no query field"},
	{"gh", "gh api graphql -f a=b", evalcontract.Abstain, "no query field"},
	{"gh", "gh api graphql -f 'query={ a }' -f 'query={ b }'", evalcontract.Abstain, "two query fields"},
	{"gh", "gh api graphql --input q.json", evalcontract.Abstain, "a body file cannot be inspected"},
	{"gh", "gh api -X DELETE graphql -f 'query={ a }'", evalcontract.Abstain, "a non-POST/GET method on graphql"},
	{"gh", "gh api graphql -f query=$Q", evalcontract.Abstain, "the query is a runtime expansion"},
	{"gh", "gh api graphql -f query=\"{ a $X }\"", evalcontract.Abstain, "the query holds a runtime expansion"},
	// gh run.
	{"gh", "gh run list", evalcontract.Approve, ""},
	{"gh", "gh run list --json status --limit 5 -b main", evalcontract.Approve, ""},
	{"gh", "gh run view", evalcontract.Approve, ""},
	{"gh", "gh run view 12345 --log-failed", evalcontract.Approve, ""},
	{"gh", "gh run rerun 12345", evalcontract.Abstain, "rerun needs a live current-branch check the engine cannot make; no ruling widens it"},
	{"gh", "gh run rerun 12345 --failed", evalcontract.Abstain, "rerun needs a live current-branch check the engine cannot make; no ruling widens it"},
	{"gh", "gh run rerun --failed 12345", evalcontract.Abstain, "rerun needs a live current-branch check the engine cannot make; no ruling widens it"},
	{"gh", "gh run -R o/r rerun 12345", evalcontract.Abstain, "rerun needs a live current-branch check the engine cannot make; no ruling widens it"},
	{"gh", "gh --repo o/r run rerun 12345", evalcontract.Abstain, "rerun needs a live current-branch check the engine cannot make; no ruling widens it"},
	{"gh", "gh run rerun", evalcontract.Abstain, "no run id prompts interactively"},
	{"gh", "gh run rerun not-a-number", evalcontract.Abstain, "a non-numeric operand is not a run id"},
	{"gh", "gh run rerun 1 2", evalcontract.Abstain, "exactly one run id"},
	{"gh", "gh run rerun $ID", evalcontract.Abstain, "the run id is a runtime expansion"},
	{"gh", "gh api graphql -f 'query={ createPullRequest { number } }'", evalcontract.Abstain, "a pull-request mutation root field is a write even in query shape"},
	{"gh", "gh run cancel 12345", evalcontract.Abstain, "cancel is not modeled"},
	{"gh", "gh run delete 12345", evalcontract.Abstain, "delete is not modeled"},
	{"gh", "gh run rerun 12345 --bogus", evalcontract.Abstain, "an unknown flag is insufficient"},
	{"gh", "gh run view 12345 --web", evalcontract.Abstain, "the browser flag is not modeled"},
	// gh status, issue status, repo.
	{"gh", "gh status", evalcontract.Approve, ""},
	{"gh", "gh status -o cli", evalcontract.Approve, ""},
	{"gh", "gh issue status", evalcontract.Approve, ""},
	{"gh", "gh repo view", evalcontract.Approve, ""},
	{"gh", "gh repo view cli/cli --json name", evalcontract.Approve, ""},
	{"gh", "gh repo list", evalcontract.Approve, ""},
	{"gh", "gh repo list cli --limit 5 --no-archived", evalcontract.Approve, ""},
	{"gh", "gh repo delete o/r", evalcontract.Abstain, "delete is not modeled"},
	{"gh", "gh repo view --web", evalcontract.Abstain, "the browser flag is not modeled"},
	// gh pr create/new.
	{"gh", "gh pr create --web", evalcontract.Approve, ""},
	{"gh", "gh pr create -w", evalcontract.Approve, ""},
	{"gh", "gh pr create -dw", evalcontract.Approve, ""},
	{"gh", "gh pr create -wd", evalcontract.Approve, ""},
	{"gh", "gh pr create --draft --reviewer me --label bug -dw", evalcontract.Approve, ""},
	{"gh", "gh pr create --web --draft=false", evalcontract.Approve, ""},
	{"gh", "gh pr create --draft=true", evalcontract.Approve, ""},
	{"gh", "gh pr create --draft=1", evalcontract.Approve, ""},
	{"gh", "gh pr create --dry-run -d", evalcontract.Approve, ""},
	{"gh", "gh pr create --editor -d", evalcontract.Approve, ""},
	{"gh", "gh pr new -d", evalcontract.Approve, ""},
	{"gh", "gh pr new --draft", evalcontract.Approve, ""},
	{"gh", "gh pr new -w", evalcontract.Approve, ""},
	{"gh", "gh pr create", evalcontract.Reject, "a non-draft create stays rejected"},
	{"gh", "gh pr create --title x", evalcontract.Reject, "a non-draft create stays rejected"},
	{"gh", "gh pr new", evalcontract.Reject, "the new alias is a non-draft create"},
	{"gh", "gh pr create --draft=false", evalcontract.Reject, "--draft=false is a non-draft create"},
	{"gh", "gh pr create --draft=0", evalcontract.Reject, "--draft=0 is a non-draft create"},
	{"gh", "gh pr create -d --draft=false", evalcontract.Reject, "a later =false cancels the short spelling"},
	{"gh", "gh pr create -dw --draft=false --web=false", evalcontract.Reject, "both cancelled inside a bundle leaves a non-draft create"},
	{"gh", "gh pr create --web=false", evalcontract.Reject, "--web=false is a plain non-draft create"},
	{"gh", "gh pr create --dry-run", evalcontract.Reject, "a non-draft dry run is still a non-draft create form"},
	{"gh", "gh pr create --draft=maybe", evalcontract.Abstain, "a non-boolean value is insufficient"},
	{"gh", "gh pr create --draft=$D", evalcontract.Abstain, "a runtime expansion value is insufficient"},
	{"gh", "gh pr new --draft --bogus", evalcontract.Abstain, "an unknown flag is insufficient"},
	// gh pr ready --undo.
	{"gh", "gh pr ready --undo=true", evalcontract.Approve, ""},
	{"gh", "gh pr ready --undo=false --undo", evalcontract.Approve, ""},
	{"gh", "gh pr ready --undo 12", evalcontract.Approve, ""},
	{"gh", "gh pr ready", evalcontract.Abstain, "plain gh pr ready marks a PR ready for review"},
	{"gh", "gh pr ready --undo=false", evalcontract.Abstain, "--undo=false is plain gh pr ready"},
	{"gh", "gh pr ready --undo --undo=false", evalcontract.Abstain, "a later =false cancels the earlier --undo"},
	{"gh", "gh pr ready --undo=0", evalcontract.Abstain, "--undo=0 is plain gh pr ready"},
	// gh stack.
	{"gh", "gh --repo o/r stack view", evalcontract.Approve, ""},
	{"gh", "gh stack --repo o/r view", evalcontract.Approve, ""},
	{"gh", "gh stack view --short", evalcontract.Approve, ""},
	{"gh", "gh stack unstack --local=true", evalcontract.Approve, ""},
	{"gh", "gh stack unstack --local=false --local", evalcontract.Approve, ""},
	{"gh", "gh stack unstack --local", evalcontract.Approve, ""},
	{"gh", "gh stack merge", evalcontract.Reject, "an immediate stack merge is rejected"},
	{"gh", "gh --repo o/r stack merge", evalcontract.Reject, "rejected behind a global repo flag too"},
	{"gh", "gh stack merge --yes --merge-method squash", evalcontract.Reject, "every merge flag only chooses how"},
	{"gh", "gh stack merge --squash 12", evalcontract.Reject, "scoped to a stack number is still a merge"},
	{"gh", "gh stack merge --bogus", evalcontract.Abstain, "an unknown flag is insufficient"},
	// gh pr merge: rejected in every modeled spelling.
	{"gh", "gh pr merge", evalcontract.Reject, "gh pr merge bypasses the draft-first landing flow"},
	{"gh", "gh pr merge 12 --squash --delete-branch", evalcontract.Reject, "an immediate merge"},
	{"gh", "gh pr merge --auto 12", evalcontract.Reject, "even a deferred merge is a human step"},
	{"gh", "gh pr merge -R o/r 12 -m", evalcontract.Reject, "a repo-scoped merge"},
	{"gh", "gh -R o/r pr merge 12", evalcontract.Reject, "a global repo flag before the command path"},
	{"gh", "gh pr merge 12 --admin", evalcontract.Reject, "an admin merge"},
	{"gh", "gh pr merge 12 --bogus", evalcontract.Abstain, "an unknown flag is insufficient"},
	{"gh", "gh pr view 12", evalcontract.Approve, "negative control: a read next to merge still approves"},
	// gh pr create spellings that took a value and used to hit an unknown flag.
	{"gh", "gh pr create --template -d --fill", evalcontract.Reject, "--template consumes -d as its file, so the create is non-draft"},
	{"gh", "gh pr create --recover -d --fill", evalcontract.Reject, "--recover consumes -d as its value, so the create is non-draft"},
	{"gh", "gh pr create --template t.md", evalcontract.Reject, "a non-draft create with a template"},
	{"gh", "gh pr create -T t.md --recover k", evalcontract.Reject, "a non-draft create with -T and --recover"},
	{"gh", "gh pr create -d --template t.md", evalcontract.Approve, ""},
	{"gh", "gh pr create -d --recover k", evalcontract.Approve, ""},
	// gh api: the merge and pull-request create endpoints.
	{"gh", "gh api -X PUT repos/o/r/pulls/5/merge", evalcontract.Reject, "the REST merge endpoint is the same merge"},
	{"gh", "gh api repos/o/r/pulls/5/merge -f merge_method=squash", evalcontract.Reject, "a field makes the merge request a write"},
	{"gh", "gh api --method=PUT /repos/o/r/pulls/5/merge?x=1", evalcontract.Reject, "a leading slash and a query string"},
	{"gh", "gh api -X GET repos/o/r/pulls/5/merge", evalcontract.Approve, "negative control: GET only checks whether the PR was merged"},
	{"gh", "gh api repos/o/r/pulls/5/merge", evalcontract.Approve, "negative control: a bare request is a read"},
	{"gh", "gh api -X POST repos/o/r/pulls -f title=x -f head=a -f base=b", evalcontract.Reject, "a pull-request create without draft=true"},
	{"gh", "gh api repos/o/r/pulls -f title=x -f head=a -f base=b", evalcontract.Reject, "a field makes the create a POST"},
	{"gh", "gh api -X POST repos/o/r/pulls -F draft=false -f title=x", evalcontract.Reject, "draft=false is not draft=true"},
	{"gh", "gh api -X POST repos/o/r/pulls -F draft=true -f title=x", evalcontract.Abstain, "a draft create through the API stays abstain"},
	{"gh", "gh api -X POST repos/o/r/pulls --input body.json", evalcontract.Abstain, "a body file cannot be inspected, so no reject either"},
	{"gh", "gh api -X PATCH repos/o/r/pulls/5 -f title=x", evalcontract.Abstain, "other api writes stay abstain"},
	{"gh", "gh api -X POST repos/o/r/issues -f title=x", evalcontract.Abstain, "other api writes stay abstain"},
	{"gh", "gh api -X POST repos/o/r/pulls/5/comments -f body=x", evalcontract.Abstain, "other api writes stay abstain"},
}

// TestGhForms runs every inventoried gh form through the full effect engine.
func TestGhForms(t *testing.T) {
	root, _ := fixture(t)
	reg := cmddesc.DefaultRegistry()
	for _, f := range ghForms {
		resp := Evaluate(evalcontract.Request{Command: f.command, CWD: root, ProjectRoot: root}, reg, DefaultPolicies(), DefaultGraphPolicies())
		if resp.Decision != f.want {
			t.Errorf("%s\n  decision = %s, want %s (%s)\n  reason: %s", f.command, resp.Decision, f.want, f.note, resp.Reason)
		}
		if f.want != evalcontract.Approve && f.note == "" {
			t.Errorf("%s: a non-Approve inventory row must record why it is a deliberate exception", f.command)
		}
	}
}
