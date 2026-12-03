package sessionregistry

import (
	"os"
	"strings"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-claude-code-recorder/internal/source"
)

func parse(t *testing.T, name string) map[string]source.Field {
	t.Helper()
	raw, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	recs, err := New().Parse(source.Captures{"pid": "73291"}, raw)
	if err != nil || len(recs) != 1 {
		t.Fatalf("parse: %v, %d records", err, len(recs))
	}
	got := map[string]source.Field{}
	for _, f := range recs[0].Fields {
		got[f.Name] = f
	}
	return got
}

func TestJobIDIndexed(t *testing.T) {
	got := parse(t, "with-jobid.json")
	if got["job_id"].S != "d503eec4" {
		t.Fatalf("job_id = %+v", got["job_id"])
	}
	if got["name"].S != "conversation-timestamp-check" {
		t.Fatalf("name = %+v", got["name"])
	}
}

func TestOldFixtureWithoutJobIDStillParses(t *testing.T) {
	got := parse(t, "without-jobid.json")
	if _, ok := got["job_id"]; ok {
		t.Fatal("job_id produced for a file without jobId")
	}
	if got["session_id"].S == "" || got["name"].S == "" {
		t.Fatalf("fields %v", got)
	}
}

func TestCatalogListsJobID(t *testing.T) {
	if New().Catalog()["job_id"] != source.KindKeyword {
		t.Fatal("job_id missing from the catalog")
	}
}

func TestParserVersionIs4(t *testing.T) {
	if New().Version() != 4 {
		t.Fatalf("version %d", New().Version())
	}
}

func TestCatalogListsFormerNames(t *testing.T) {
	if New().Catalog()["former_names"] != source.KindOpaque {
		t.Fatal("former_names missing from the catalog")
	}
}

// Two renames leave only the first former name: the intermediate name is not
// appended, so the parser must not assume one entry per rename.
func TestFormerNamesTwoRenames(t *testing.T) {
	got := parse(t, "with-former-names-two-renames.json")
	if got["name"].S != "pgd-live-renamed-2" {
		t.Fatalf("name = %+v", got["name"])
	}
	fn := got["former_names"].S
	if !strings.Contains(fn, "pgd-live-a") || strings.Contains(fn, "pgd-live-renamed\"") {
		t.Fatalf("former_names = %q", fn)
	}
	if strings.Count(fn, `"name"`) != 1 {
		t.Fatalf("expected one former name, got %q", fn)
	}
}

// After /clear the file's sessionId changes while formerNames still names the
// older session.
func TestFormerNamesNameOlderSessionAfterClear(t *testing.T) {
	got := parse(t, "with-former-names-after-clear.json")
	if got["session_id"].S != "bab858fa-e77e-4e0d-b998-0542d1f1729c" {
		t.Fatalf("session_id = %+v", got["session_id"])
	}
	if !strings.Contains(got["former_names"].S, "ebccfac5-31f6-4c51-87ed-e2b64cf24db6") {
		t.Fatalf("former_names = %q", got["former_names"].S)
	}
}

// A resume into a renamed session is recorded as a former name carrying the
// pre-resume session id.
func TestFormerNamesResume(t *testing.T) {
	got := parse(t, "with-former-names-resumed.json")
	fn := got["former_names"].S
	if !strings.Contains(fn, "pgd-live-b") || !strings.Contains(fn, "029084e4-a937-4490-9833-ff072c35d88a") {
		t.Fatalf("former_names = %q", fn)
	}
	if got["session_id"].S != "ebccfac5-31f6-4c51-87ed-e2b64cf24db6" {
		t.Fatalf("session_id = %+v", got["session_id"])
	}
}

func TestFormerNamesAbsentWhenNotRenamed(t *testing.T) {
	if _, ok := parse(t, "without-jobid.json")["former_names"]; ok {
		t.Fatal("former_names produced for a file without formerNames")
	}
}
