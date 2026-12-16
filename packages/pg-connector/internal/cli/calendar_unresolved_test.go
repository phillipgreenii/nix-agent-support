package cli

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// writeCalendarConfigFor writes a connector.calendar registry listing
// backends (in order) and points $PG_PR_CONFIG at it, isolating state under
// the test's own temp dir.
func writeCalendarConfigFor(t *testing.T, backends ...string) {
	t.Helper()
	dir := t.TempDir()
	cfg := dir + "/config.yaml"
	var sb strings.Builder
	sb.WriteString("connector:\n  calendar:\n")
	for _, b := range backends {
		sb.WriteString("    - " + b + "\n")
	}
	if err := os.WriteFile(cfg, []byte(sb.String()), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	t.Setenv("PG_PR_CONFIG", cfg)
	t.Setenv("XDG_STATE_HOME", dir)
}

const calendarEmptyResult = `{"protocolVersion":1,"schemaVersion":2,"result":{"entities":[],"present_ids":[],"cursor":null,"truncated":false}}`

// A backend that resolved only some of its configured calendars reports its
// events and the unresolved names; the umbrella reports that source degraded
// (exit 5, with the other source healthy) and names them in the reason.
func TestRun_CalendarList_UnresolvedCalendars_SourceDegraded(t *testing.T) {
	writeOpAwareFakeBackend(t, "backend-cal-ok", map[string]string{"list_events": calendarEmptyResult}, `{}`)
	writeOpAwareFakeBackend(t, "backend-cal-partial", map[string]string{
		"list_events": `{"protocolVersion":1,"schemaVersion":2,"result":{"entities":[],"present_ids":[],"cursor":null,"truncated":false,"unresolved_calendars":["Ghost","Gone"]}}`,
	}, `{}`)
	writeCalendarConfigFor(t, "backend-cal-ok", "backend-cal-partial")

	stdout, _, code := executePr(t, []string{"calendar", "list"})
	if code != 5 {
		t.Fatalf("exit code = %d, want 5 (degraded); stdout=%s", code, stdout)
	}
	var outcome calendarListOutcome
	if err := json.Unmarshal([]byte(stdout), &outcome); err != nil {
		t.Fatalf("decode: %v (stdout=%s)", err, stdout)
	}
	var got *SourceResult
	for i := range outcome.Sources {
		if outcome.Sources[i].Source == "backend-cal-partial" {
			got = &outcome.Sources[i]
		}
	}
	if got == nil || got.Status != SourceDegraded || !strings.Contains(got.Reason, "Ghost, Gone") {
		t.Fatalf("partial source = %+v, want degraded naming Ghost, Gone", got)
	}
}

// A backend failing because no configured calendar resolved is a failed
// source: the sole backend makes the whole call exit 3.
func TestRun_CalendarList_NoCalendarResolved_Exit3(t *testing.T) {
	writeOpAwareFakeBackend(t, "backend-cal-none", map[string]string{
		"list_events": `{"protocolVersion":1,"error":{"code":"unavailable","message":"calendar: no configured calendar resolved; unresolved: Ghost"}}`,
	}, `{}`)
	writeCalendarConfigFor(t, "backend-cal-none")

	stdout, _, code := executePr(t, []string{"calendar", "list"})
	if code != 3 {
		t.Fatalf("exit code = %d, want 3; stdout=%s", code, stdout)
	}
	if !strings.Contains(stdout, "Ghost") {
		t.Fatalf("stdout does not name the unresolved calendar: %s", stdout)
	}
}

// All names resolved: healthy, exit 0.
func TestRun_CalendarList_AllResolved_Exit0(t *testing.T) {
	writeOpAwareFakeBackend(t, "backend-cal-ok", map[string]string{"list_events": calendarEmptyResult}, `{}`)
	writeCalendarConfigFor(t, "backend-cal-ok")

	stdout, _, code := executePr(t, []string{"calendar", "list"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stdout=%s", code, stdout)
	}
}
