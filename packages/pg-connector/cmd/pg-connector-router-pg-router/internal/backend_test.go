package internal

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/provider/router"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-connector/pkg/scriptout"
	"github.com/phillipgreenii/x/cmdrun"
	"github.com/phillipgreenii/x/cmdruntest"
)

const dispatchesReply = `{"records":[{"time":"2026-12-02T10:00:00Z","role":"drain","bead":"b-1","outcome":"failed","error":"x","failureClass":"killed","willRetry":false,"actions":[{"verb":"close","refs":[]}]}]}`

const summaryReply = `{"roles":[{"role":"drain","dispatches":3,"errorCount":2,"errors":{"killed":2},"retries":1,"results":{"close":1}}]}`

func newBackend(t *testing.T) (*Backend, *cmdruntest.Fake) {
	f := cmdruntest.New(t)
	b := New(f.Runner())
	b.now = func() time.Time { return time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC) }
	return b, f
}

func TestDispatchesRunsPgRouterWithTheFilters(t *testing.T) {
	b, f := newBackend(t)
	f.On(cmdruntest.MatchName("pg-router")).Return(cmdruntest.Out(dispatchesReply))
	res, err := b.Dispatches(context.Background(), router.Filter{Roles: []string{"a", "b"}, Since: "2h", Until: "2026-12-03T00:00:00Z", Outcome: "failed"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"dispatches", "--json", "--role", "a", "--role", "b", "--since", "2h", "--until", "2026-12-03T00:00:00Z", "--outcome", "failed"}
	calls := f.Calls()
	if len(calls) != 1 || !reflect.DeepEqual(calls[0].Args, want) {
		t.Fatalf("calls = %+v", calls)
	}
	if len(res.Records) != 1 || res.Records[0].FailureClass != "killed" || res.AsOf != "2026-12-18T09:00:00Z" || res.Stale {
		t.Fatalf("res = %+v", res)
	}
}

func TestSummaryAddsTheSummaryFlag(t *testing.T) {
	b, f := newBackend(t)
	f.On(cmdruntest.MatchName("pg-router")).Return(cmdruntest.Out(summaryReply))
	res, err := b.Summary(context.Background(), router.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if got := f.Calls()[0].Args; !reflect.DeepEqual(got, []string{"dispatches", "--json", "--summary"}) {
		t.Fatalf("args = %v", got)
	}
	if res.Roles[0].Errors["killed"] != 2 {
		t.Fatalf("res = %+v", res)
	}
}

func TestEmptyReplyIsEmptyNotNull(t *testing.T) {
	b, f := newBackend(t)
	f.On(cmdruntest.MatchName("pg-router")).Return(cmdruntest.Out(`{"records":[]}`))
	res, _ := b.Dispatches(context.Background(), router.Filter{})
	raw, _ := json.Marshal(res)
	if !json.Valid(raw) || res.Records == nil {
		t.Fatalf("%s", raw)
	}
}

func TestConfiguredCommandIsUsed(t *testing.T) {
	b, f := newBackend(t)
	f.On(cmdruntest.MatchName("/opt/pg-router")).Return(cmdruntest.Out(`{"records":[]}`))
	ctx := scriptout.WithConfig(context.Background(), json.RawMessage(`{"command":"/opt/pg-router"}`))
	if _, err := b.Dispatches(ctx, router.Filter{}); err != nil {
		t.Fatal(err)
	}
}

func TestFailureMapping(t *testing.T) {
	cases := []struct {
		name string
		res  cmdrun.Result
		want error
	}{
		{"usage exit is invalid_argument", cmdruntest.Fail(2, "dispatches: --since: bad"), scriptout.ErrInvalidArgument},
		{"unreadable log is unavailable", cmdruntest.Fail(3, "cannot read"), scriptout.ErrUnavailable},
		{"missing binary is unavailable", cmdrun.Result{StartErr: errors.New("not found"), Code: -1}, scriptout.ErrUnavailable},
		{"malformed output is unavailable", cmdruntest.Out("not json"), scriptout.ErrUnavailable},
	}
	for _, c := range cases {
		b, f := newBackend(t)
		f.On(cmdruntest.MatchName("pg-router")).Return(c.res)
		if _, err := b.Dispatches(context.Background(), router.Filter{}); !errors.Is(err, c.want) {
			t.Errorf("%s: err = %v", c.name, err)
		}
	}
}

func TestBadConfigIsInvalidArgument(t *testing.T) {
	b, _ := newBackend(t)
	ctx := scriptout.WithConfig(context.Background(), json.RawMessage(`{"command":`))
	if _, err := b.Summary(ctx, router.Filter{}); !errors.Is(err, scriptout.ErrInvalidArgument) {
		t.Fatalf("err = %v", err)
	}
}
