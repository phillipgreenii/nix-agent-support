package wire

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/phillipgreenii/pg-router/internal/handlers/eventlog"
	"github.com/phillipgreenii/pg-router/internal/handlers/executor"
	"github.com/phillipgreenii/pg-router/internal/handlers/roles"
	"github.com/phillipgreenii/pg-router/schemas"
)

// The failure-reason strings, the decline kinds and the busy exit code are a
// handler-to-alert contract: pin every one byte for byte.
func TestBusyDeclineFor_mapsEverySentinel(t *testing.T) {
	cases := []struct {
		err          error
		reason, kind string
	}{
		{executor.ErrPoolCapacityUnknown, "capacity-unknown", "fault"},
		{executor.ErrPoolAtCapacity, "at-capacity", "busy"},
		{executor.ErrUsageLimited, "usage-limit", "busy"},
		{executor.ErrLowDisk, "low-disk", "fault"},
		{executor.ErrBusy, "command-busy", "busy"},
		{executor.ErrSessionInFlight, "session-in-flight", "busy"},
		{executor.ErrPoolUnreadable, "pool-unreadable", "fault"},
		{executor.ErrLaunchFailed, "launch-failed", "fault"},
		{executor.ErrFloxUnavailable, "flox-unavailable", "fault"},
	}
	for _, tc := range cases {
		d, ok := BusyDeclineFor(fmt.Errorf("wrapped: %w", tc.err))
		if !ok || d.Reason != tc.reason || d.Kind != tc.kind {
			t.Errorf("BusyDeclineFor(%v) = %+v, %v; want reason %q kind %q", tc.err, d, ok, tc.reason, tc.kind)
		}
	}
	for _, err := range []error{nil, errors.New("other")} {
		if d, ok := BusyDeclineFor(err); ok || d != (BusyDecline{}) {
			t.Errorf("BusyDeclineFor(%v) = %+v, %v; want no match", err, d, ok)
		}
	}
	if DeclineKindNeutral != "neutral" {
		t.Errorf("DeclineKindNeutral = %q", DeclineKindNeutral)
	}
}

func TestBusyDeclineFor_launchFailedCarriesTailDetail(t *testing.T) {
	tail := strings.Repeat("argv word ", schemas.DeclineDetailMaxLen/10+5) + "DIAGNOSIS"
	err := fmt.Errorf("w: %w", &executor.LaunchFailedError{Tail: tail, Err: executor.ErrLaunchFailed})
	d, ok := BusyDeclineFor(err)
	if !ok || d.Reason != BusyReasonLaunchFailed {
		t.Fatalf("BusyDeclineFor = %+v, %v", d, ok)
	}
	if len(d.Detail) != schemas.DeclineDetailMaxLen || !strings.HasSuffix(d.Detail, "DIAGNOSIS") {
		t.Errorf("detail must keep the END of the text within the bound; got %d bytes %q", len(d.Detail), d.Detail)
	}
}

func TestBusyDeclineFor_floxUnavailableCarriesTailDetailAndIsNotLaunchFailed(t *testing.T) {
	tail := strings.Repeat("argv word ", schemas.DeclineDetailMaxLen/10+5) + "pg-wrap[flox]: DIAGNOSIS"
	err := fmt.Errorf("w: %w", &executor.FloxUnavailableError{Tail: tail, Err: executor.ErrFloxUnavailable})
	d, ok := BusyDeclineFor(err)
	if !ok || d.Reason != BusyReasonFloxUnavailable || d.Kind != DeclineKindFault {
		t.Fatalf("BusyDeclineFor = %+v, %v", d, ok)
	}
	if len(d.Detail) != schemas.DeclineDetailMaxLen || !strings.HasSuffix(d.Detail, "DIAGNOSIS") {
		t.Errorf("detail must keep the END of the text within the bound; got %d bytes %q", len(d.Detail), d.Detail)
	}
	if d, ok := BusyDeclineFor(&executor.LaunchFailedError{Tail: tail, Err: executor.ErrLaunchFailed}); !ok || d.Reason != BusyReasonLaunchFailed {
		t.Errorf("a launch failure without the marker must stay launch-failed: %+v, %v", d, ok)
	}
}

func TestBoundedDetail_keepsHeadAtRuneBoundary(t *testing.T) {
	text := strings.Repeat("é", schemas.DeclineDetailMaxLen) // 2 bytes per rune
	got := BoundedDetail(text)
	if len(got) > schemas.DeclineDetailMaxLen || !utf8.ValidString(got) || !strings.HasPrefix(text, got) {
		t.Errorf("BoundedDetail: len %d valid %v", len(got), utf8.ValidString(got))
	}
	tail := BoundedTailDetail(text)
	if len(tail) > schemas.DeclineDetailMaxLen || !utf8.ValidString(tail) || !strings.HasSuffix(text, tail) {
		t.Errorf("BoundedTailDetail: len %d valid %v", len(tail), utf8.ValidString(tail))
	}
}

func TestWriteBusyReply_omitsEmptyDetail(t *testing.T) {
	var b bytes.Buffer
	WriteBusyReply(&b, NeutralDecline("skipped-bead-closed", ""))
	var got map[string]any
	if err := json.Unmarshal(b.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got["reason"] != "skipped-bead-closed" || got["kind"] != "neutral" || got["schemaVersion"] != schemas.SchemaVersion {
		t.Errorf("reply = %v", got)
	}
	if _, has := got["detail"]; has {
		t.Errorf("an empty detail must be omitted: %v", got)
	}
}

func TestOutcomeReply_startedAtOnlyWhenSet(t *testing.T) {
	if _, has := wireMap(t, OutcomeReply("r", "o", time.Time{}))["startedAt"]; has {
		t.Error("zero startedAt must be omitted")
	}
	r := wireMap(t, OutcomeReply("r", "o", time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)))
	if r["id"] != "r" || r["outcome"] != "o" || r["startedAt"] == nil {
		t.Errorf("reply = %v", r)
	}
}

// A moot precheck outcome is completed as skipped (bead pg2-6t91v7): an ordinary
// inline-outcome reply plus the optional skipped reason, valid against the
// handler.dispatch-reply schema, and carrying none of the decline body's fields.
func TestSkippedReply_isAnOutcomeReplyWithTheReason(t *testing.T) {
	reply := wireMap(t, SkippedReply("dsp-1", "skipped-bead-closed", "pg2-x"))
	if err := schemas.Validate("handler.dispatch-reply", reply); err != nil {
		t.Fatalf("the skipped reply does not validate: %v", err)
	}
	if reply["skipped"] != "skipped-bead-closed" || reply["id"] != "dsp-1" || reply["schemaVersion"] != schemas.SchemaVersion {
		t.Fatalf("reply = %v", reply)
	}
	for _, decline := range []string{"reason", "kind", "detail", "deferred", "startedAt"} {
		if _, has := reply[decline]; has {
			t.Errorf("a skipped completion must not carry %q: %v", decline, reply)
		}
	}
	out, _ := reply["outcome"].(string)
	var fields struct {
		Actions []struct {
			Verb string `json:"verb"`
			Refs []struct{ Type, ID string }
		} `json:"actions"`
	}
	if err := json.Unmarshal([]byte(out), &fields); err != nil || len(fields.Actions) != 1 ||
		fields.Actions[0].Verb != "skipped" || len(fields.Actions[0].Refs) != 1 || fields.Actions[0].Refs[0].ID != "pg2-x" {
		t.Fatalf("outcome = %q (%v), want the one skipped action for pg2-x", out, err)
	}
}

// A pre-creation free-space refusal maps to the same low-disk fault decline as
// a worktree add that ran out of room, and carries the measured numbers.
func TestBusyDeclineFor_lowFreeSpaceCarriesDetail(t *testing.T) {
	err := fmt.Errorf("isolation zr-w: %w", &executor.LowFreeSpaceError{Path: "/wt", Free: 20 << 30, Floor: 25 << 30})
	d, ok := BusyDeclineFor(err)
	if !ok || d.Reason != BusyReasonLowDisk || d.Kind != DeclineKindFault {
		t.Fatalf("BusyDeclineFor = %+v, %v; want low-disk fault", d, ok)
	}
	if !strings.Contains(d.Detail, "below the floor of 26843545600 bytes") {
		t.Errorf("detail must name the floor; got %q", d.Detail)
	}
}

func TestEmitDispatchDecline_carriesEventAndDispatchID(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.jsonl")
	log, err := eventlog.New(path)
	if err != nil {
		t.Fatal(err)
	}
	EmitDispatchDecline(log, roles.Role{Name: "r"}, "b-1", NeutralDecline("command-busy", ""), "ev-3", "dsp-cccccccccccc")
	EmitDispatchDecline(log, roles.Role{Name: "r"}, "b-1", NeutralDecline("command-busy", ""), "", "")
	b, _ := os.ReadFile(path)
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 2 {
		t.Fatalf("lines = %q", lines)
	}
	var a, e map[string]any
	_ = json.Unmarshal([]byte(lines[0]), &a)
	_ = json.Unmarshal([]byte(lines[1]), &e)
	if a["event_id"] != "ev-3" || a["dispatch_id"] != "dsp-cccccccccccc" {
		t.Errorf("ids = %v", a)
	}
	if _, ok := e["event_id"]; ok {
		t.Errorf("empty ids must be omitted: %v", e)
	}
	if _, ok := e["dispatch_id"]; ok {
		t.Errorf("empty ids must be omitted: %v", e)
	}
}

// The takeover's session and supervisor count ride the outcome reply as two
// optional properties added together; the reply stays schema-valid with or
// without them, and a half or out-of-range pair adds nothing.
func TestWithSupervision_addsBothOrNeither(t *testing.T) {
	r := wireMap(t, WithSupervision(OutcomeReply("r", "o", time.Time{}), "sess-1", 2))
	if err := schemas.Validate("handler.dispatch-reply", r); err != nil {
		t.Fatalf("reply with supervision does not validate: %v", err)
	}
	if r["session"] != "sess-1" || r["supervisors"] != float64(2) {
		t.Fatalf("reply = %v", r)
	}
	for _, c := range []struct {
		session string
		n       int
	}{{"", 2}, {"s", 0}, {"s", -1}, {"", 0}} {
		got := wireMap(t, WithSupervision(OutcomeReply("r", "o", time.Time{}), c.session, c.n))
		if _, has := got["session"]; has {
			t.Errorf("(%q,%d) must add nothing: %v", c.session, c.n, got)
		}
		if _, has := got["supervisors"]; has {
			t.Errorf("(%q,%d) must add nothing: %v", c.session, c.n, got)
		}
		if err := schemas.Validate("handler.dispatch-reply", got); err != nil {
			t.Errorf("plain reply invalid: %v", err)
		}
	}
	bad := wireMap(t, OutcomeReply("r", "o", time.Time{}))
	bad["session"], bad["supervisors"] = "s", 0
	if err := schemas.Validate("handler.dispatch-reply", bad); err == nil {
		t.Error("supervisors 0 must fail the schema")
	}
}

// wireMap renders a typed reply as the generic JSON object that goes on the
// wire, for the assertions below that read it by property name.
func wireMap(t *testing.T, v any) map[string]any {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}
