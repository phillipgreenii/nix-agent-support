package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/schema"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"
	"github.com/phillipgreenii/x/exitcode"
)

const depWriteResponse = `{"protocolVersion":1,"schemaVersion":13,"result":{"id":"bd-2","to":"bd-1","type":"blocks","changed":true}}`

// holdingBackend registers a fake backend that holds exactly the given issues:
// show answers an entity for them and not_found otherwise, and every other op
// is logged and answered with a successful dependency write. The returned path
// is the request log.
func holdingBackend(t *testing.T, name string, held ...string) string {
	t.Helper()
	logPath := filepath.Join(t.TempDir(), name+".log")
	registerFake(t, name, func(req string) string {
		req = strings.TrimRight(req, "\n")
		appendLine(t, logPath, req)
		if strings.Contains(req, `"op":"show"`) {
			for _, id := range held {
				if strings.Contains(req, `"id":"`+id+`"`) {
					return `{"protocolVersion":1,"schemaVersion":13,"result":{"id":"` + id + `","title":"t","state":"open","as_of":"2026-01-01T00:00:00Z"}}` + "\n"
				}
			}
			return notFoundResponse + "\n"
		}
		return depWriteResponse + "\n"
	})
	return logPath
}

func requestsOf(t *testing.T, logPath, op string) []string {
	t.Helper()
	data, err := os.ReadFile(logPath)
	if err != nil {
		return nil
	}
	var out []string
	for _, line := range strings.Split(string(data), "\n") {
		if strings.Contains(line, `"op":"`+op+`"`) {
			out = append(out, line)
		}
	}
	return out
}

func TestRun_IssueDepAdd_DefaultsTypeToBlocks(t *testing.T) {
	logPath := holdingBackend(t, "backend-dep-default", "bd-1", "bd-2")
	writeIssueConfigFor(t, "backend-dep-default")

	stdout, _, code := executePr(t, []string{"issue", "dep", "add", "bd-2", "--blocked-by", "bd-1"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stdout=%s", code, stdout)
	}
	reqs := requestsOf(t, logPath, "dep_add")
	if len(reqs) != 1 {
		t.Fatalf("dep_add requests = %v, want exactly one", reqs)
	}
	for _, want := range []string{`"id":"bd-2"`, `"to":"bd-1"`, `"type":"blocks"`} {
		if !strings.Contains(reqs[0], want) {
			t.Fatalf("dep_add request %s lacks %s", reqs[0], want)
		}
	}
	var resp scriptout.Response
	if err := json.Unmarshal([]byte(stdout), &resp); err != nil {
		t.Fatalf("decode: %v (%s)", err, stdout)
	}
	var res schema.IssueDepWriteResult
	if err := scriptout.Decode(resp.Result, &res); err != nil || !res.Changed || res.To != "bd-1" {
		t.Fatalf("result = %+v (err %v)", res, err)
	}
}

func TestRun_IssueDepRemove_TypeAndToFlag(t *testing.T) {
	logPath := holdingBackend(t, "backend-dep-remove", "bd-1", "bd-2")
	writeIssueConfigFor(t, "backend-dep-remove")

	if _, _, code := executePr(t, []string{"issue", "dep", "remove", "bd-2", "--type", "related", "--to", "bd-1"}); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	reqs := requestsOf(t, logPath, "dep_remove")
	if len(reqs) != 1 || !strings.Contains(reqs[0], `"type":"related"`) || !strings.Contains(reqs[0], `"to":"bd-1"`) {
		t.Fatalf("dep_remove requests = %v", reqs)
	}
}

func TestRun_IssueDep_RequiresATarget(t *testing.T) {
	logPath := holdingBackend(t, "backend-dep-notarget", "bd-1", "bd-2")
	writeIssueConfigFor(t, "backend-dep-notarget")

	_, _, code := executePr(t, []string{"issue", "dep", "add", "bd-2"})
	if code != exitcode.Usage {
		t.Fatalf("exit code = %d, want %d (usage)", code, exitcode.Usage)
	}
	if reqs := requestsOf(t, logPath, "dep_add"); len(reqs) != 0 {
		t.Fatalf("a call without a target reached the backend: %v", reqs)
	}
}

// An edge whose end belongs to another backend is invalid_argument and nothing
// is written to either backend.
func TestRun_IssueDepAdd_AcrossBackendsIsRefusedAndWritesNothing(t *testing.T) {
	logA := holdingBackend(t, "backend-dep-a", "bd-2")
	logB := holdingBackend(t, "backend-dep-b", "EX-9")
	writeIssueConfigForBackends(t, "backend-dep-a", "backend-dep-b")

	stdout, _, code := executePr(t, []string{"issue", "dep", "add", "bd-2", "--blocked-by", "EX-9"})
	if code != exitcode.Usage {
		t.Fatalf("exit code = %d, want %d (invalid_argument); stdout=%s", code, exitcode.Usage, stdout)
	}
	for name, p := range map[string]string{"a": logA, "b": logB} {
		if reqs := requestsOf(t, p, "dep_add"); len(reqs) != 0 {
			t.Fatalf("backend %s was written to: %v", name, reqs)
		}
	}
}

func TestRun_IssueDepAdd_SameBackendAmongSeveralIsWritten(t *testing.T) {
	logA := holdingBackend(t, "backend-dep-sa", "bd-9")
	logB := holdingBackend(t, "backend-dep-sb", "bd-1", "bd-2")
	writeIssueConfigForBackends(t, "backend-dep-sa", "backend-dep-sb")

	if _, _, code := executePr(t, []string{"issue", "dep", "add", "bd-2", "--blocked-by", "bd-1"}); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if reqs := requestsOf(t, logB, "dep_add"); len(reqs) != 1 {
		t.Fatalf("owner backend dep_add requests = %v, want one", reqs)
	}
	if reqs := requestsOf(t, logA, "dep_add"); len(reqs) != 0 {
		t.Fatalf("a backend that holds neither end was written to: %v", reqs)
	}
}

func TestRun_IssueDepAdd_UnknownEndIsNotFound(t *testing.T) {
	logA := holdingBackend(t, "backend-dep-nfa", "bd-2")
	holdingBackend(t, "backend-dep-nfb")
	writeIssueConfigForBackends(t, "backend-dep-nfa", "backend-dep-nfb")

	_, _, code := executePr(t, []string{"issue", "dep", "add", "bd-2", "--blocked-by", "bd-404"})
	if code != exitcode.NotFound {
		t.Fatalf("exit code = %d, want %d (not_found)", code, exitcode.NotFound)
	}
	if reqs := requestsOf(t, logA, "dep_add"); len(reqs) != 0 {
		t.Fatalf("dep_add reached the backend for an unknown end: %v", reqs)
	}
}

// A successful dependency write drops the cached entry of each end.
func TestRun_IssueDep_WritesInvalidateBothEnds(t *testing.T) {
	for _, verb := range []string{"add", "remove"} {
		t.Run(verb, func(t *testing.T) {
			b := writeEnv(t, "backend-dep-inv-"+verb, "W-1")
			b.setEntity(t, "W-3", "other", time.Now())

			for _, id := range []string{"W-1", "W-3"} {
				if _, from := showTitle(t, "issue", id); from != "origin" {
					t.Fatalf("first show of %s from %q, want origin", id, from)
				}
				if _, from := showTitle(t, "issue", id); from != "cache" {
					t.Fatalf("second show of %s from %q, want cache", id, from)
				}
			}
			if stdout, stderr, code := executePr(t, []string{"issue", "dep", verb, "W-1", "--blocked-by", "W-3"}); code != 0 {
				t.Fatalf("dep %s exit = %d; stdout=%s stderr=%s", verb, code, stdout, stderr)
			}
			for _, id := range []string{"W-1", "W-3"} {
				if _, from := showTitle(t, "issue", id); from != "origin" {
					t.Fatalf("show of %s after dep %s from %q, want origin (its cache entry must be dropped)", id, verb, from)
				}
			}
		})
	}
}

func TestRun_IssueDep_FailedWriteLeavesTheCacheAlone(t *testing.T) {
	b := writeEnv(t, "backend-dep-fail", "W-1")
	b.setEntity(t, "W-3", "other", time.Now())
	b.set(t, "write-error", "invalid_argument")
	for _, id := range []string{"W-1", "W-3"} {
		showTitle(t, "issue", id)
	}
	if _, _, code := executePr(t, []string{"issue", "dep", "add", "W-1", "--blocked-by", "W-3"}); code == 0 {
		t.Fatalf("dep add exit = 0, want the scripted failure to surface")
	}
	for _, id := range []string{"W-1", "W-3"} {
		if _, from := showTitle(t, "issue", id); from != "cache" {
			t.Fatalf("show of %s after a failed dep add from %q, want cache", id, from)
		}
	}
}
