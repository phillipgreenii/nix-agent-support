package drain

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phillipgreenii/x/cmdrun"
	"github.com/phillipgreenii/x/cmdruntest"
)

func realDeps() Deps { return Deps{Run: cmdrun.Exec} }

func TestVerifyLanded_ancestorOnMain(t *testing.T) {
	repo := newRepo(t)
	sha := strings.TrimSpace(gitTest(t, repo, "rev-parse", "HEAD"))
	res, err := VerifyLanded(context.Background(), realDeps(), VerifyLandedParams{Repo: repo, SHA: sha[:10]})
	if err != nil || res.Verified != VerifiedLanded || res.SHA != sha || res.Primary != "main" {
		t.Fatalf("res = %+v err = %v", res, err)
	}
}

func TestVerifyLanded_notAncestorAndPatchIDTwin(t *testing.T) {
	repo := newRepo(t)
	gitTest(t, repo, "checkout", "-q", "-b", "work")
	writeFile(t, repo, "w.txt", "w\n")
	gitTest(t, repo, "add", "w.txt")
	gitTest(t, repo, "commit", "-q", "-m", "work change")
	work := strings.TrimSpace(gitTest(t, repo, "rev-parse", "HEAD"))
	gitTest(t, repo, "checkout", "-q", "main")
	res, err := VerifyLanded(context.Background(), realDeps(), VerifyLandedParams{Repo: repo, SHA: work})
	if !errors.Is(err, ErrNotVerified) || res.Verified != VerifiedNo || res.Reason != ReasonNotAncestor {
		t.Fatalf("not an ancestor: res = %+v err = %v", res, err)
	}
	// A cherry-pick lands the same patch under a new SHA: the original is still not an ancestor.
	writeFile(t, repo, "m.txt", "m\n")
	gitTest(t, repo, "add", "m.txt")
	gitTest(t, repo, "commit", "-q", "-m", "main moves on")
	gitTest(t, repo, "cherry-pick", work)
	res, err = VerifyLanded(context.Background(), realDeps(), VerifyLandedParams{Repo: repo, SHA: work})
	if !errors.Is(err, ErrNotVerified) || res.Reason != ReasonNotAncestor {
		t.Fatalf("patch-id twin must not verify: res = %+v err = %v", res, err)
	}
}

func TestVerifyLanded_unknownSHA(t *testing.T) {
	repo := newRepo(t)
	res, err := VerifyLanded(context.Background(), realDeps(), VerifyLandedParams{Repo: repo, SHA: "deadbeefdeadbeef"})
	if !errors.Is(err, ErrNotVerified) || res.Reason != ReasonUnknownSHA {
		t.Fatalf("res = %+v err = %v", res, err)
	}
}

func TestVerifyLanded_primaryResolvedThreeWays(t *testing.T) {
	// 1: config key wins.
	repo := newRepo(t)
	gitTest(t, repo, "branch", "trunk")
	gitTest(t, repo, "config", "pgii-integrate-branch.primaryBranch", "trunk")
	gitTest(t, repo, "checkout", "-q", "trunk")
	gitTest(t, repo, "commit", "-q", "--allow-empty", "-m", "only on trunk")
	sha := strings.TrimSpace(gitTest(t, repo, "rev-parse", "HEAD"))
	res, err := VerifyLanded(context.Background(), realDeps(), VerifyLandedParams{Repo: repo, SHA: sha})
	if err != nil || res.Primary != "trunk" {
		t.Fatalf("config key: res = %+v err = %v", res, err)
	}
	// 2: origin/HEAD when no key.
	repo2 := newRepo(t)
	gitTest(t, repo2, "checkout", "-q", "-b", "develop")
	gitTest(t, repo2, "commit", "-q", "--allow-empty", "-m", "dev")
	dev := strings.TrimSpace(gitTest(t, repo2, "rev-parse", "HEAD"))
	gitTest(t, repo2, "update-ref", "refs/remotes/origin/develop", dev)
	gitTest(t, repo2, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/develop")
	res, err = VerifyLanded(context.Background(), realDeps(), VerifyLandedParams{Repo: repo2, SHA: dev})
	if err != nil || res.Primary != "develop" {
		t.Fatalf("origin/HEAD: res = %+v err = %v", res, err)
	}
	// 3: main by default (TestVerifyLanded_ancestorOnMain).
}

func ghView(t *testing.T, body string, code int) Deps {
	f := cmdruntest.New(t)
	res := cmdruntest.Out(body)
	if code != 0 {
		res = cmdruntest.Fail(code, "gh: boom")
	}
	f.On(cmdruntest.Match("gh", "pr", "view", "7", "-R", "example/repo", "--json", "state,isDraft,headRefOid")).Return(res)
	return Deps{Run: f.Runner()}
}

func TestVerifyLanded_prModes(t *testing.T) {
	p := VerifyLandedParams{PR: 7, Slug: "example/repo"}
	res, err := VerifyLanded(context.Background(), ghView(t, `{"state":"OPEN","isDraft":true,"headRefOid":"abc123"}`, 0), p)
	if err != nil || res.Verified != VerifiedPR || res.Head != "abc123" || !res.Draft {
		t.Errorf("open draft: res = %+v err = %v", res, err)
	}
	res, err = VerifyLanded(context.Background(), ghView(t, `{"state":"OPEN","isDraft":false,"headRefOid":"abc123"}`, 0), p)
	if !errors.Is(err, ErrPRNotDraft) || res.Reason != ReasonPRNotDraft || res.Next != "convert-to-draft" {
		t.Errorf("open non-draft: res = %+v err = %v", res, err)
	}
	res, err = VerifyLanded(context.Background(), ghView(t, `{"state":"CLOSED","isDraft":true,"headRefOid":"abc123"}`, 0), p)
	if !errors.Is(err, ErrNotVerified) || res.Reason != ReasonPRNotOpen {
		t.Errorf("closed: res = %+v err = %v", res, err)
	}
	if _, err = VerifyLanded(context.Background(), ghView(t, ``, 1), p); err == nil || errors.Is(err, ErrNotVerified) {
		t.Errorf("a gh failure is not a verdict: %v", err)
	}
}

func TestVerifyLanded_prReportsLocalBranchHead(t *testing.T) {
	repo := newRepo(t)
	head := strings.TrimSpace(gitTest(t, repo, "rev-parse", "HEAD"))
	gitTest(t, repo, "branch", "work")
	f := cmdruntest.New(t)
	f.On(cmdruntest.MatchName("gh")).Return(cmdruntest.Out(`{"state":"OPEN","isDraft":true,"headRefOid":"abc"}`))
	f.On(cmdruntest.MatchName("git")).Respond(func(c cmdrun.Call) cmdrun.Result { return cmdrun.Result{Stdout: []byte(head + "\n")} })
	res, err := VerifyLanded(context.Background(), Deps{Run: f.Runner()},
		VerifyLandedParams{PR: 7, Slug: "example/repo", Repo: repo, Branch: "work"})
	if err != nil || res.BranchHead != head {
		t.Fatalf("res = %+v err = %v", res, err)
	}
}

func TestValidators(t *testing.T) {
	for _, s := range []string{"abc1234", strings.Repeat("a", 64)} {
		if !ValidSHA(s) {
			t.Errorf("ValidSHA(%q) = false", s)
		}
	}
	for _, s := range []string{"abc123", "ABCDEF1", "--help", "abc1234;", strings.Repeat("a", 65)} {
		if ValidSHA(s) {
			t.Errorf("ValidSHA(%q) = true", s)
		}
	}
	if !ValidSlug("owner/re.po-x") || ValidSlug("owner") || ValidSlug("-a/b c") {
		t.Error("ValidSlug")
	}
	if !ValidBranchShape("drain/example-1") || ValidBranchShape("-x") || ValidBranchShape("a b") || ValidBranchShape("") {
		t.Error("ValidBranchShape")
	}
}

func writeFile(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}
