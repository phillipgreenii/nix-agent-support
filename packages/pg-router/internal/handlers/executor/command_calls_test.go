package executor

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/phillipgreenii/pg-router/api/participant"
	"github.com/phillipgreenii/pg-router/internal/handlers/item"
)

func dispatchOut(t *testing.T, out string) participant.Report {
	t.Helper()
	d := DispatchContext{Role: commandRole(), Item: item.Item{ID: "b1"}}
	res, err := commandExecutor{}.Dispatch(context.Background(), d, Deps{Cmd: fakeOutCmd{out: out}})
	if err != nil {
		t.Fatalf("Dispatch: %v", err)
	}
	return res
}

// A calls trailer becomes Report.Calls, alone or next to actions (DEC-OBS-16).
func TestCommandDispatch_CallsTrailerBecomesReportCalls(t *testing.T) {
	res := dispatchOut(t, "text\n"+`{"calls":[{"site":"pr-sweep.announce","callee":"pg-router","reason":"not_found","n":3}]}`+"\n")
	want := []participant.Call{{Site: "pr-sweep.announce", Callee: "pg-router", Reason: "not_found", N: 3}}
	if fmt.Sprint(res.Calls) != fmt.Sprint(want) || len(res.Actions) != 0 || res.CallRejects != 0 {
		t.Fatalf("got calls=%v actions=%v rejects=%d, want %v only", res.Calls, res.Actions, res.CallRejects, want)
	}
	res = dispatchOut(t, `{"actions":[{"verb":"x"}],"calls":[{"site":"s","callee":"c","reason":"ok","n":1}]}`)
	if len(res.Actions) != 1 || len(res.Calls) != 1 {
		t.Fatalf("actions and calls together: %+v", res)
	}
}

// Negative: an actions-only trailer behaves as before, with no calls.
func TestCommandDispatch_ActionsOnlyTrailerHasNoCalls(t *testing.T) {
	res := dispatchOut(t, `{"actions":[{"verb":"review-pr"}]}`)
	if len(res.Actions) != 1 || res.Calls != nil || res.CallRejects != 0 {
		t.Fatalf("got %+v", res)
	}
}

func TestParseCalls_Validation(t *testing.T) {
	cases := []struct {
		name        string
		in          string
		want        []participant.Call
		wantRejects int
	}{
		{"unknown reason becomes other", `[{"site":"a","callee":"b","reason":"weird","n":2}]`, []participant.Call{{Site: "a", Callee: "b", Reason: "other", N: 2}}, 0},
		{"every closed reason is kept", `[{"site":"a","callee":"b","reason":"refused","n":1}]`, []participant.Call{{Site: "a", Callee: "b", Reason: "refused", N: 1}}, 0},
		{"n zero dropped and counted", `[{"site":"a","callee":"b","reason":"ok","n":0}]`, nil, 1},
		{"n negative dropped and counted", `[{"site":"a","callee":"b","reason":"ok","n":-2}]`, nil, 1},
		{"n missing dropped and counted", `[{"site":"a","callee":"b","reason":"ok"}]`, nil, 1},
		{"n fractional dropped and counted", `[{"site":"a","callee":"b","reason":"ok","n":1.5}]`, nil, 1},
		{"n not a number dropped and counted", `[{"site":"a","callee":"b","reason":"ok","n":"x"}]`, nil, 1},
		{"site uppercase dropped and counted", `[{"site":"Bad","callee":"b","reason":"ok","n":1}]`, nil, 1},
		{"site starting with dot dropped and counted", `[{"site":".a","callee":"b","reason":"ok","n":1}]`, nil, 1},
		{"site too long dropped and counted", `[{"site":"` + strings.Repeat("a", 49) + `","callee":"b","reason":"ok","n":1}]`, nil, 1},
		{"site of 48 characters kept", `[{"site":"` + strings.Repeat("a", 48) + `","callee":"b","reason":"ok","n":1}]`, []participant.Call{{Site: strings.Repeat("a", 48), Callee: "b", Reason: "ok", N: 1}}, 0},
		{"missing site dropped and counted", `[{"callee":"b","reason":"ok","n":1}]`, nil, 1},
		{"malformed callee dropped and counted", `[{"site":"a","callee":"B b","reason":"ok","n":1}]`, nil, 1},
		{"missing reason dropped and counted", `[{"site":"a","callee":"b","n":1}]`, nil, 1},
		{"entry that is not an object dropped and counted", `[3]`, nil, 1},
		{"calls that is not an array counts one reject", `{"a":1}`, nil, 1},
		{"null calls is nothing", `null`, nil, 0},
		{"same triple is summed", `[{"site":"a","callee":"b","reason":"ok","n":1},{"site":"a","callee":"b","reason":"ok","n":4}]`, []participant.Call{{Site: "a", Callee: "b", Reason: "ok", N: 5}}, 0},
		{"a good entry survives a bad neighbour", `[{"site":"BAD","callee":"b","reason":"ok","n":1},{"site":"a","callee":"b","reason":"ok","n":1}]`, []participant.Call{{Site: "a", Callee: "b", Reason: "ok", N: 1}}, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, rejects := parseCalls([]byte(tc.in))
			if fmt.Sprint(got) != fmt.Sprint(tc.want) || rejects != tc.wantRejects {
				t.Fatalf("got %v rejects=%d, want %v rejects=%d", got, rejects, tc.want, tc.wantRejects)
			}
		})
	}
}

// More than 16 distinct (site, callee) pairs: the first 16 keep their labels, the
// rest report as site and callee "overflow", summed per reason; a known pair keeps
// its own series after the cap.
func TestParseCalls_PairCapGoesToOverflow(t *testing.T) {
	var parts []string
	for i := 0; i < 20; i++ {
		parts = append(parts, fmt.Sprintf(`{"site":"s%d","callee":"c","reason":"timeout","n":1}`, i))
	}
	parts = append(parts, `{"site":"s0","callee":"c","reason":"ok","n":7}`)
	got, rejects := parseCalls([]byte("[" + strings.Join(parts, ",") + "]"))
	if rejects != 0 {
		t.Fatalf("rejects = %d", rejects)
	}
	own, overflow := 0, int64(0)
	var s0ok int64
	for _, c := range got {
		switch {
		case c.Site == participant.CallOverflow && c.Callee == participant.CallOverflow:
			overflow += c.N
		case c.Site == "s0" && c.Reason == "ok":
			s0ok = c.N
			own++
		default:
			own++
		}
	}
	if overflow != 4 {
		t.Errorf("overflow n = %d, want 4 (pairs 17 to 20)", overflow)
	}
	if own != 17 { // 16 timeout series plus the s0 ok series
		t.Errorf("own series = %d, want 17: %v", own, got)
	}
	if s0ok != 7 {
		t.Errorf("a known pair must keep its own series past the cap, s0 ok n = %d", s0ok)
	}
}
