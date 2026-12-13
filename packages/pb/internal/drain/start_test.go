package drain

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/phillipgreenii/pb/internal/bd"
	"github.com/phillipgreenii/x/cmdrun"
	"github.com/phillipgreenii/x/cmdruntest"
)

const (
	sidEnv  = "11111111-1111-4111-8111-111111111111"
	sidPath = "22222222-2222-4222-8222-222222222222"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

// pad makes <tmp>/<comp>/drain and returns it.
func pad(t *testing.T, comp string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "claude-501", "proj", comp, "drain")
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCheckScratchpad(t *testing.T) {
	ok := pad(t, sidEnv)
	cases := []struct {
		name string
		path string
		env  map[string]string
		ok   bool
	}{
		{"env id is a component", ok, map[string]string{"CLAUDE_SESSION_ID": sidEnv}, true},
		{"second env name", ok, map[string]string{"CLAUDE_CODE_SESSION_ID": sidEnv}, true},
		{"uuid component, no env", ok, nil, true},
		{"env id absent from the path", ok, map[string]string{"CLAUDE_SESSION_ID": "other-session"}, false},
		{"no env and no uuid component", pad(t, "not-a-uuid"), nil, false},
		{"relative", "relative/dir", nil, false},
		{"missing directory", filepath.Join(t.TempDir(), sidEnv, "drain"), nil, false},
	}
	for _, c := range cases {
		err := CheckScratchpad(c.path, env(c.env))
		if (err == nil) != c.ok {
			t.Errorf("%s: err = %v, want ok=%v", c.name, err, c.ok)
		}
		if err != nil && !errors.Is(err, ErrScratchpad) {
			t.Errorf("%s: err %v is not ErrScratchpad", c.name, err)
		}
	}
	// A path under a shared $CLAUDE_CODE_TMPDIR that lacks the session id is refused.
	shared := filepath.Join(t.TempDir(), "drain-scratch")
	if err := os.MkdirAll(shared, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := CheckScratchpad(shared, env(nil)); err == nil {
		t.Error("a shared scratchpad without the session id must be refused")
	}
	// A symlink is refused.
	link := filepath.Join(t.TempDir(), sidEnv)
	if err := os.Symlink(ok, link); err != nil {
		t.Fatal(err)
	}
	if err := CheckScratchpad(link, env(nil)); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Errorf("symlink: err = %v", err)
	}
}

func listJSON(rows string) cmdrun.Result {
	return cmdruntest.Out(`{"data":` + rows + `}`)
}

func matchList(parent bool) func(cmdrun.Call) bool {
	return func(c cmdrun.Call) bool {
		if c.Name != "bd" || len(c.Args) == 0 || c.Args[0] != "list" {
			return false
		}
		has := strings.Contains(strings.Join(c.Args, " "), "--parent")
		return has == parent
	}
}

func TestStart_envIdWinsOverPathUUIDAndListsResume(t *testing.T) {
	// The path also carries a UUID component; the environment id still wins.
	sp := filepath.Join(pad(t, "sess-env-1"), sidPath)
	if err := os.MkdirAll(sp, 0o755); err != nil {
		t.Fatal(err)
	}
	f := cmdruntest.New(t)
	f.On(cmdruntest.Match("session-mode", "start", "drain-beads", "--force", "--detail", "P1,db")).Return(cmdrun.Result{})
	f.On(matchList(false)).Return(listJSON(`[{"id":"example-1","issue_type":"task","priority":1,"title":"first"},{"id":"example-2","issue_type":"bug","priority":2,"title":"second"}]`))
	res, err := Start(context.Background(), Deps{Run: f.Runner()}, StartParams{
		Scratchpad: sp, Detail: "P1,db", Getenv: env(map[string]string{"CLAUDE_SESSION_ID": "sess-env-1"}),
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Actor != "sess-env-1-drain" || res.Source != "env" || res.Mode != ModeSet || res.Resume != "example-1" || len(res.Beads) != 2 {
		t.Errorf("res = %+v", res)
	}
	if _, err := os.Stat(filepath.Join(sp, "drain-actor.sess-env-1-drain")); err != nil {
		t.Errorf("actor record not written: %v", err)
	}
	if got := strings.Join(f.Calls()[1].Args, " "); !strings.Contains(got, "--assignee sess-env-1-drain") {
		t.Errorf("list args = %s", got)
	}
}

func TestStart_pathUUIDUsedWhenEnvUnset(t *testing.T) {
	sp := pad(t, sidPath)
	f := cmdruntest.New(t)
	f.On(cmdruntest.MatchName("session-mode")).Return(cmdrun.Result{})
	f.On(matchList(false)).Return(listJSON(`[]`))
	res, err := Start(context.Background(), Deps{Run: f.Runner()}, StartParams{Scratchpad: sp, Getenv: env(nil)})
	if err != nil {
		t.Fatal(err)
	}
	if res.Actor != sidPath+"-drain" || res.Source != "scratchpad" || res.Resume != "none" {
		t.Errorf("res = %+v", res)
	}
	// No --detail was given, so none is passed.
	if got := strings.Join(f.Calls()[0].Args, " "); strings.Contains(got, "--detail") {
		t.Errorf("session-mode args = %s", got)
	}
}

func TestStart_scratchpadWithoutSessionIDIsRefusedBeforeAnyCall(t *testing.T) {
	f := cmdruntest.New(t) // no rules: any call fails the test
	_, err := Start(context.Background(), Deps{Run: f.Runner()}, StartParams{Scratchpad: pad(t, "no-uuid"), Getenv: env(nil)})
	if !errors.Is(err, ErrScratchpad) {
		t.Fatalf("err = %v, want ErrScratchpad", err)
	}
	if len(f.Calls()) != 0 {
		t.Errorf("calls made: %v", f.Calls())
	}
}

func TestStart_otherActorRecordChangesNothing(t *testing.T) {
	sp := pad(t, sidPath)
	if err := os.WriteFile(filepath.Join(sp, "drain-actor.someone-else-drain"), []byte("someone-else-drain\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f := cmdruntest.New(t)
	f.On(cmdruntest.MatchName("session-mode")).Return(cmdrun.Result{})
	f.On(matchList(false)).Return(listJSON(`[]`))
	res, err := Start(context.Background(), Deps{Run: f.Runner()}, StartParams{Scratchpad: sp, Getenv: env(nil)})
	if err != nil {
		t.Fatal(err)
	}
	if res.Actor != sidPath+"-drain" {
		t.Errorf("a pre-existing drain-actor.<other> file must not change the actor: %+v", res)
	}
}

func TestStart_detailTokenValidated(t *testing.T) {
	for _, bad := range []string{"two words", "a;b", "-x y", strings.Repeat("a", 25), "q\"x"} {
		f := cmdruntest.New(t)
		_, err := Start(context.Background(), Deps{Run: f.Runner()}, StartParams{Scratchpad: pad(t, sidPath), Detail: bad, Getenv: env(nil)})
		if err == nil {
			t.Errorf("detail %q accepted", bad)
		}
	}
	for _, good := range []string{"P1,db", "a", "x=1:2+3.4-5"} {
		if !ValidDetail(good) {
			t.Errorf("detail %q rejected", good)
		}
	}
}

func TestStart_modeFailureAndSkipNeverFailTheVerb(t *testing.T) {
	for name, r := range map[string]cmdrun.Result{
		"failed":  cmdruntest.Fail(3, "conflict"),
		"skipped": {Code: -1, StartErr: errors.New("not found")},
	} {
		f := cmdruntest.New(t)
		f.On(cmdruntest.MatchName("session-mode")).Return(r)
		f.On(matchList(false)).Return(listJSON(`[]`))
		res, err := Start(context.Background(), Deps{Run: f.Runner()}, StartParams{Scratchpad: pad(t, sidPath), Getenv: env(nil)})
		if err != nil || res.Mode != name {
			t.Errorf("%s: res = %+v err = %v", name, res, err)
		}
	}
}

func TestStart_primeOnlyWhenAsked(t *testing.T) {
	for _, prime := range []bool{false, true} {
		f := cmdruntest.New(t)
		f.On(cmdruntest.MatchName("session-mode")).Return(cmdrun.Result{})
		f.On(cmdruntest.Match("bd", "prime")).Return(cmdruntest.Out("PRIME TEXT\n"))
		f.On(matchList(false)).Return(listJSON(`[]`))
		res, err := Start(context.Background(), Deps{Run: f.Runner()}, StartParams{Scratchpad: pad(t, sidPath), Prime: prime, Getenv: env(nil)})
		if err != nil {
			t.Fatal(err)
		}
		primed := false
		for _, c := range f.Calls() {
			if c.Name == "bd" && len(c.Args) > 0 && c.Args[0] == "prime" {
				primed = true
			}
		}
		if primed != prime || (res.Prime != "") != prime {
			t.Errorf("prime=%v: primed=%v res.Prime=%q", prime, primed, res.Prime)
		}
	}
}

func TestStart_bothEnvelopeShapesParse(t *testing.T) {
	for name, body := range map[string]string{
		"enveloped": `{"data":[{"id":"example-1","issue_type":"task","priority":2,"title":"t"}],"schema_version":1}`,
		"bare":      `[{"id":"example-1","issue_type":"task","priority":2,"title":"t"}]`,
	} {
		f := cmdruntest.New(t)
		f.On(cmdruntest.MatchName("session-mode")).Return(cmdrun.Result{})
		f.On(matchList(false)).Return(cmdruntest.Out(body))
		res, err := Start(context.Background(), Deps{Run: f.Runner()}, StartParams{Scratchpad: pad(t, sidPath), Getenv: env(nil)})
		if err != nil || res.Resume != "example-1" {
			t.Errorf("%s: res = %+v err = %v", name, res, err)
		}
	}
}

func TestStart_epicWithResumedDescendantIsReleasedWithIfAssignee(t *testing.T) {
	f := cmdruntest.New(t)
	f.On(cmdruntest.MatchName("session-mode")).Return(cmdrun.Result{})
	f.On(matchList(false)).Return(listJSON(`[{"id":"example-epic","issue_type":"epic","priority":1,"title":"E"},{"id":"example-kid","issue_type":"task","priority":2,"title":"K","parent":"example-epic"}]`))
	f.On(matchList(true)).Return(listJSON(`[{"id":"example-kid","issue_type":"task","priority":2,"title":"K"}]`))
	f.On(func(c cmdrun.Call) bool { return c.Name == "bd" && len(c.Args) > 0 && c.Args[0] == "update" }).Return(cmdruntest.Out(`{}`))
	res, err := Start(context.Background(), Deps{Run: f.Runner()}, StartParams{Scratchpad: pad(t, sidPath), Getenv: env(nil)})
	if err != nil {
		t.Fatal(err)
	}
	if res.ReleasedEpic != "example-epic" || res.Resume != "example-kid" || len(res.Beads) != 1 {
		t.Errorf("res = %+v", res)
	}
	var upd string
	for _, c := range f.Calls() {
		if c.Name == "bd" && c.Args[0] == "update" {
			upd = strings.Join(c.Args, " ")
		}
	}
	want := "--status open --assignee  --if-assignee " + sidPath + "-drain"
	if !strings.Contains(upd, want) || !strings.Contains(upd, "update example-epic") {
		t.Errorf("update args = %q, want it to contain %q", upd, want)
	}
}

func TestStart_epicWithoutDescendantIsResumedItself(t *testing.T) {
	f := cmdruntest.New(t)
	f.On(cmdruntest.MatchName("session-mode")).Return(cmdrun.Result{})
	f.On(matchList(false)).Return(listJSON(`[{"id":"example-epic","issue_type":"epic","priority":1,"title":"E"}]`))
	f.On(matchList(true)).Return(listJSON(`[]`))
	res, err := Start(context.Background(), Deps{Run: f.Runner()}, StartParams{Scratchpad: pad(t, sidPath), Getenv: env(nil)})
	if err != nil || res.ReleasedEpic != "" || res.Resume != "example-epic" {
		t.Errorf("res = %+v err = %v", res, err)
	}
}

func TestStart_epicReleaseLostRaceIsDropped(t *testing.T) {
	f := cmdruntest.New(t)
	f.On(cmdruntest.MatchName("session-mode")).Return(cmdrun.Result{})
	f.On(matchList(false)).Return(listJSON(`[{"id":"example-epic","issue_type":"epic","priority":1,"title":"E"}]`))
	f.On(matchList(true)).Return(listJSON(`[{"id":"example-kid","issue_type":"task","priority":2,"title":"K"}]`))
	f.On(func(c cmdrun.Call) bool { return c.Name == "bd" && c.Args[0] == "update" }).Return(cmdruntest.Fail(13, "if-assignee mismatch"))
	res, err := Start(context.Background(), Deps{Run: f.Runner()}, StartParams{Scratchpad: pad(t, sidPath), Getenv: env(nil)})
	if err != nil || res.ReleasedEpic != "" || res.Resume != "none" {
		t.Errorf("res = %+v err = %v", res, err)
	}
	_ = bd.ErrPrecondition
}

func TestStart_resumeQueryFailingTwiceIsUnavailable(t *testing.T) {
	f := cmdruntest.New(t)
	f.On(cmdruntest.MatchName("session-mode")).Return(cmdrun.Result{})
	f.On(matchList(false)).Return(cmdruntest.Fail(1, "boom")).Times(2)
	_, err := Start(context.Background(), Deps{Run: f.Runner()}, StartParams{Scratchpad: pad(t, sidPath), Getenv: env(nil)})
	if !errors.Is(err, ErrBDUnavailable) {
		t.Fatalf("err = %v", err)
	}
	// One failure then success is fine.
	f2 := cmdruntest.New(t)
	f2.On(cmdruntest.MatchName("session-mode")).Return(cmdrun.Result{})
	f2.On(matchList(false)).Seq(cmdruntest.Fail(1, "boom"), listJSON(`[]`))
	if _, err := Start(context.Background(), Deps{Run: f2.Runner()}, StartParams{Scratchpad: pad(t, sidPath), Getenv: env(nil)}); err != nil {
		t.Errorf("retry should recover: %v", err)
	}
}

func TestStart_missingScratchpadIsCreatedPrivate(t *testing.T) {
	sp := filepath.Join(t.TempDir(), "claude-501", "proj", sidPath, "drain")
	f := cmdruntest.New(t)
	f.On(cmdruntest.MatchName("session-mode")).Return(cmdrun.Result{})
	f.On(matchList(false)).Return(listJSON(`[]`))
	res, err := Start(context.Background(), Deps{Run: f.Runner()}, StartParams{Scratchpad: sp, Getenv: env(nil)})
	if err != nil {
		t.Fatal(err)
	}
	if res.Actor != sidPath+"-drain" {
		t.Errorf("actor = %q", res.Actor)
	}
	st, err := os.Stat(sp)
	if err != nil || !st.IsDir() {
		t.Fatalf("scratchpad not created: %v", err)
	}
	if st.Mode().Perm() != 0o700 {
		t.Errorf("mode = %v, want 0700", st.Mode().Perm())
	}
}

func TestStart_missingScratchpadWithoutSessionIDIsNotCreated(t *testing.T) {
	sp := filepath.Join(t.TempDir(), "drain-scratch")
	f := cmdruntest.New(t)
	_, err := Start(context.Background(), Deps{Run: f.Runner()}, StartParams{Scratchpad: sp, Getenv: env(nil)})
	if !errors.Is(err, ErrScratchpad) {
		t.Fatalf("err = %v, want ErrScratchpad", err)
	}
	if _, serr := os.Lstat(sp); !os.IsNotExist(serr) {
		t.Errorf("directory must not be created: %v", serr)
	}
}

func TestStart_missingScratchpadLackingEnvSessionIDIsNotCreated(t *testing.T) {
	sp := filepath.Join(t.TempDir(), sidPath, "drain")
	f := cmdruntest.New(t)
	_, err := Start(context.Background(), Deps{Run: f.Runner()}, StartParams{Scratchpad: sp, Getenv: env(map[string]string{"CLAUDE_SESSION_ID": "other"})})
	if !errors.Is(err, ErrScratchpad) {
		t.Fatalf("err = %v", err)
	}
	if _, serr := os.Lstat(sp); !os.IsNotExist(serr) {
		t.Errorf("directory must not be created: %v", serr)
	}
}
