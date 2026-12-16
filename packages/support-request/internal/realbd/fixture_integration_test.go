//go:build integration

package realbd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// The fixture is a private embedded bd store per tracker, set up like the
// repository's other real-bd suites (their setup lives in another module's
// internal tree, so it is copied, not imported): every BEADS_*, BD_* and GIT_*
// variable of the caller is dropped, BEADS_DOLT_AUTO_START=0 keeps bd from
// starting a dolt server, BD_BACKUP_ENABLED=0 keeps it from writing backups,
// and HOME is a private directory. No test touches the machine's shared
// tracker.

// callDeadline is a hang guard for one command under heavy host load, not a
// performance assertion.
const callDeadline = 5 * time.Minute

// requiredTools are the commands the tests run; the flake's check puts all of
// them on PATH.
var requiredTools = []string{"bd", "support-request", "hand-to-human", "bd-reconcile-types"}

var (
	rootDir string // private parent of every fixture and of HOME
	mainFx  *fixture
	mainMu  sync.Mutex
)

func TestMain(m *testing.M) {
	root, err := os.MkdirTemp("", "support-request-realbd-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "tempdir:", err)
		os.Exit(1)
	}
	rootDir, _ = filepath.EvalSymlinks(root)
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "BEADS_") || strings.HasPrefix(k, "BD_") || strings.HasPrefix(k, "GIT_") {
			_ = os.Unsetenv(k)
		}
	}
	_ = os.Setenv("BEADS_DOLT_AUTO_START", "0")
	_ = os.Setenv("BD_BACKUP_ENABLED", "0")
	_ = os.Setenv("BD_NON_INTERACTIVE", "1")
	_ = os.Setenv("HOME", rootDir)
	code := m.Run()
	// bd's last write can race a bare removal; retry briefly.
	for i := 0; i < 5; i++ {
		if os.RemoveAll(root) == nil {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	os.Exit(code)
}

// needTools skips the test when a tool is missing, and fails it instead when
// SUPPORT_REQUEST_REQUIRE_REAL_TOOLS=1 (the flake's check sets it), so the
// check cannot pass without running.
func needTools(t *testing.T) {
	t.Helper()
	for _, tool := range requiredTools {
		if _, err := exec.LookPath(tool); err != nil {
			if os.Getenv("SUPPORT_REQUEST_REQUIRE_REAL_TOOLS") == "1" {
				t.Fatalf("%s not on PATH", tool)
			}
			t.Skipf("%s not on PATH", tool)
		}
	}
}

// fixture is one throwaway tracker.
type fixture struct {
	dir string
}

type result struct {
	Stdout string
	Stderr string
	Code   int
}

// newFixture creates an embedded tracker; register adds the support-request
// type through the real bd-reconcile-types.
func newFixture(t *testing.T, register bool) *fixture {
	t.Helper()
	needTools(t)
	dir, err := os.MkdirTemp(rootDir, "tracker-")
	if err != nil {
		t.Fatal(err)
	}
	fx := &fixture{dir: dir}
	if r := fx.run(t, nil, nil, "bd", "init", "--prefix", "sx", "--non-interactive", "-q", "--skip-agents", "--skip-hooks"); r.Code != 0 {
		t.Fatalf("bd init: exit %d\n%s%s", r.Code, r.Stdout, r.Stderr)
	}
	meta, err := os.ReadFile(filepath.Join(dir, ".beads", "metadata.json"))
	if err != nil {
		t.Fatalf("read bd metadata: %v", err)
	}
	if !strings.Contains(string(meta), `"dolt_mode": "embedded"`) {
		t.Fatalf("bd init did not produce a private embedded store, refusing to continue:\n%s", meta)
	}
	if register {
		r := fx.run(t, nil, nil, "bd-reconcile-types", "--bd-dir", dir, "--type", "support-request")
		if r.Code != 0 || !strings.HasPrefix(r.Stdout, "outcome=written") {
			t.Fatalf("bd-reconcile-types: exit %d\n%s%s", r.Code, r.Stdout, r.Stderr)
		}
	}
	return fx
}

// sharedFixture returns the registered tracker the tests share: each test
// creates its own beads in it and looks only at those.
func sharedFixture(t *testing.T) *fixture {
	t.Helper()
	mainMu.Lock()
	defer mainMu.Unlock()
	if mainFx == nil {
		mainFx = newFixture(t, true)
	}
	return mainFx
}

// run starts name in the fixture directory, with extraEnv after the process
// environment. A failed start fails the test; a non-zero exit is the result.
func (fx *fixture) run(t *testing.T, stdin []byte, extraEnv []string, name string, args ...string) result {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), callDeadline)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = fx.dir
	cmd.Env = append(os.Environ(), extraEnv...)
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	res := result{Stdout: out.String(), Stderr: errb.String()}
	var ee *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &ee):
		res.Code = ee.ExitCode()
	default:
		t.Fatalf("run %s %v: %v", name, args, err)
	}
	return res
}

// bd runs the real bd against the fixture and fails the test on a non-zero exit.
func (fx *fixture) bd(t *testing.T, args ...string) string {
	t.Helper()
	r := fx.bdRaw(t, nil, args...)
	if r.Code != 0 {
		t.Fatalf("bd %v: exit %d\n%s%s", args, r.Code, r.Stdout, r.Stderr)
	}
	return r.Stdout
}

func (fx *fixture) bdRaw(t *testing.T, stdin []byte, args ...string) result {
	t.Helper()
	return fx.run(t, stdin, nil, "bd", append([]string{"-C", fx.dir}, args...)...)
}

// unwrap returns the payload of a bd --json answer under either envelope.
func unwrap(t *testing.T, out string) json.RawMessage {
	t.Helper()
	var probe map[string]json.RawMessage
	if json.Unmarshal([]byte(out), &probe) == nil {
		if d, ok := probe["data"]; ok {
			return d
		}
	}
	return json.RawMessage(out)
}

// records decodes a bd --json answer into raw objects (one object becomes a
// list of one).
func records(t *testing.T, out string) []map[string]json.RawMessage {
	t.Helper()
	data := unwrap(t, out)
	var many []map[string]json.RawMessage
	if err := json.Unmarshal(data, &many); err == nil {
		return many
	}
	var one map[string]json.RawMessage
	if err := json.Unmarshal(data, &one); err != nil {
		t.Fatalf("not a bd json record list: %v\n%s", err, out)
	}
	return []map[string]json.RawMessage{one}
}

// str reads a record key that is a JSON string.
func str(rec map[string]json.RawMessage, key string) string {
	var s string
	_ = json.Unmarshal(rec[key], &s)
	return s
}

// show returns the one record `bd show <id> --json` gives.
func (fx *fixture) show(t *testing.T, id string) map[string]json.RawMessage {
	t.Helper()
	recs := records(t, fx.bd(t, "show", id, "--json"))
	if len(recs) != 1 {
		t.Fatalf("bd show %s: %d records", id, len(recs))
	}
	return recs[0]
}

// ids returns the ids of a bd list or ready answer.
func (fx *fixture) ids(t *testing.T, args ...string) []string {
	t.Helper()
	var out []string
	for _, rec := range records(t, fx.bd(t, append(args, "--limit", "0", "--json")...)) {
		out = append(out, str(rec, "id"))
	}
	return out
}

func contains(list []string, id string) bool {
	for _, x := range list {
		if x == id {
			return true
		}
	}
	return false
}

// create makes a bead of the type and returns its id.
func (fx *fixture) create(t *testing.T, typ, title string, extra ...string) string {
	t.Helper()
	args := append([]string{"create", "--type", typ, "--title", title, "--silent"}, extra...)
	fields := strings.Fields(fx.bd(t, args...))
	if len(fields) == 0 {
		t.Fatalf("bd create %s printed no id", typ)
	}
	return fields[len(fields)-1]
}

// textFile writes text under the fixture and returns its path.
func (fx *fixture) textFile(t *testing.T, name, text string) string {
	t.Helper()
	p := filepath.Join(fx.dir, "text-"+name)
	if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// helper runs the built support-request against the fixture with --bd-dir,
// and returns the first line's pairs with the raw result.
func (fx *fixture) helper(t *testing.T, args ...string) (map[string]string, result) {
	t.Helper()
	return fx.helperEnv(t, nil, args...)
}

func (fx *fixture) helperEnv(t *testing.T, env []string, args ...string) (map[string]string, result) {
	t.Helper()
	all := append([]string{"--bd-dir", fx.dir, "--actor", "realbd-test"}, args...)
	r := fx.run(t, nil, env, "support-request", all...)
	return firstLine(r.Stdout), r
}

// firstLine splits the first stdout line into its key=value pairs (a quoted
// value keeps its spaces).
func firstLine(out string) map[string]string {
	line, _, _ := strings.Cut(out, "\n")
	pairs := map[string]string{}
	for len(line) > 0 {
		line = strings.TrimLeft(line, " ")
		k, rest, ok := strings.Cut(line, "=")
		if !ok {
			break
		}
		var v string
		if strings.HasPrefix(rest, `"`) {
			end := 1
			for end < len(rest) && (rest[end] != '"' || rest[end-1] == '\\') {
				end++
			}
			if end < len(rest) {
				end++
			}
			v = rest[:end]
			if uq := new(string); json.Unmarshal([]byte(v), uq) == nil {
				v = *uq
			}
			line = rest[end:]
		} else {
			v, line, _ = strings.Cut(rest, " ")
		}
		pairs[k] = v
	}
	return pairs
}

// fileRequest files a question that blocks bead and returns the request id.
func (fx *fixture) fileRequest(t *testing.T, bead string, extra ...string) string {
	t.Helper()
	args := append([]string{
		"file", "--blocks", bead, "--kind", "question",
		"--title-file", fx.textFile(t, "title", "A question"),
		"--ask-file", fx.textFile(t, "ask", "What should happen?"),
		"--context-file", fx.textFile(t, "ctx", "Some context."),
	}, extra...)
	p, r := fx.helper(t, args...)
	if r.Code != 0 || p["outcome"] != "filed" {
		t.Fatalf("file: exit %d\n%s%s", r.Code, r.Stdout, r.Stderr)
	}
	return p["id"]
}

// respond closes a request with an answer.
func (fx *fixture) respond(t *testing.T, request, response string) {
	t.Helper()
	p, r := fx.helper(t, "respond", "--request", request, "--responder", "operator",
		"--resolution", "answered", "--response-file", fx.textFile(t, "resp", response))
	if r.Code != 0 || p["outcome"] != "closed" {
		t.Fatalf("respond: exit %d\n%s%s", r.Code, r.Stdout, r.Stderr)
	}
}
