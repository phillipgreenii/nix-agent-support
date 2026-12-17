package core

import (
	"testing"

	"github.com/phillipgreenii/pg-router/api/participant"
	"github.com/phillipgreenii/pg-router/conformance"
	"github.com/phillipgreenii/pg-router/internal/eventqueue"
	"github.com/phillipgreenii/pg-router/internal/levels"
)

type idleListener struct{ id string }

func (l idleListener) ID() string                    { return l.id }
func (l idleListener) Matches(eventqueue.Event) bool { return false }
func (l idleListener) Offer(eventqueue.Offering) eventqueue.OfferResult {
	return eventqueue.OfferResult{}
}

// The status reply names every role a level requirement blocks, with the failing
// clause, the level, its source and owner, when the resource entered it, and the
// reading; a role no requirement blocks is absent; the reply still validates.
func TestStatusReply_pausedRolesCarryTheFailingClauses(t *testing.T) {
	svc, f := levelVerbService(t)
	q, err := eventqueue.New(eventqueue.NewMemStore(),
		eventqueue.WithLevelSource(f.p.Snapshot), eventqueue.WithRegistry(map[string]levels.Scale{
			"cpu": {Levels: []string{"LOW", "HIGH"}, Unknown: "LOW"},
		}))
	if err != nil {
		t.Fatal(err)
	}
	svc.q = q
	q.Register(idleListener{"worker"})
	q.Register(idleListener{"free"})
	q.RegisterListener("worker", levels.Requirement{Clauses: []levels.Clause{{Index: 0, Text: "cpu == LOW", Resource: "cpu", Allowed: []string{"LOW"}}}})

	reply, code := serveStatus(t, svc, statusRequest)
	if code != participant.ExitOK {
		t.Fatalf("status exit %d", code)
	}
	if got := reply["pausedRoles"].([]any); len(got) != 0 {
		t.Fatalf("pausedRoles = %v with cpu unknown (best), want none", got)
	}

	serveVerb(t, svc, SubcommandLevelIngest, `{"schemaVersion":"1","resource":"cpu","level":"HIGH","observed_at":"`+
		f.clk.now().UTC().Format("2006-01-02T15:04:05Z")+`","valid_for_s":180,"owner":"host-sensor","reading":{"value":9.5,"unit":"load"}}`)
	reply, _ = serveStatus(t, svc, statusRequest)
	if err := conformance.Check(StatusReplySchema, reply); err != nil {
		t.Fatalf("status reply: %v", err)
	}
	paused := reply["pausedRoles"].([]any)
	if len(paused) != 1 {
		t.Fatalf("pausedRoles = %v, want exactly worker", paused)
	}
	row := paused[0].(map[string]any)
	fail := row["failing"].([]any)[0].(map[string]any)
	if row["role"] != "worker" || fail["clause"] != "cpu == LOW" || fail["level"] != "HIGH" || fail["owner"] != "host-sensor" || fail["since"] == nil {
		t.Fatalf("paused row = %v", row)
	}
	if r := fail["reading"].(map[string]any); r["value"] != 9.5 || r["unit"] != "load" {
		t.Fatalf("reading = %v", r)
	}
}

// A resource with no configured sensor lists no_sensor, and the reply validates.
func TestLevelEntries_noSensorFlag(t *testing.T) {
	svc, f := levelVerbService(t)
	f.p.cfg.Resources["cpu"] = LevelResource{Sensor: "host-sensor", GraceFactor: 2, NoSensor: true}
	list, _ := serveVerb(t, svc, SubcommandLevelList, `{"schemaVersion":"1"}`)
	if err := conformance.Check(LevelListReplySchema, list); err != nil {
		t.Fatal(err)
	}
	if e := entryFor(t, list, "cpu"); e["no_sensor"] != true {
		t.Fatalf("cpu entry = %v, want no_sensor", e)
	}
	if e := entryFor(t, list, "git_auth"); e["no_sensor"] != nil {
		t.Fatalf("git_auth entry = %v, want no no_sensor", e)
	}
}

// registry[] entries of a role with requires clauses carry each clause with its
// current verdict and the level it was judged against; an entry without clauses
// carries none, and the reply validates.
func TestStatusReply_registryCarriesRequiresVerdicts(t *testing.T) {
	svc, f := levelVerbService(t)
	q, err := eventqueue.New(eventqueue.NewMemStore(),
		eventqueue.WithLevelSource(f.p.Snapshot), eventqueue.WithRegistry(map[string]levels.Scale{
			"cpu": {Levels: []string{"LOW", "HIGH"}, Unknown: "LOW"},
		}))
	if err != nil {
		t.Fatal(err)
	}
	svc.q = q
	q.Register(idleListener{"worker"})
	q.RegisterListener("worker", levels.Requirement{Clauses: []levels.Clause{{Index: 0, Text: "cpu == LOW", Resource: "cpu", Allowed: []string{"LOW"}}}})
	if _, err := svc.reg.RegisterInProcess("worker", KindHandler); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.reg.RegisterInProcess("plain", KindHandler); err != nil {
		t.Fatal(err)
	}

	find := func(reply map[string]any, id string) map[string]any {
		for _, e := range reply["registry"].([]any) {
			if m := e.(map[string]any); m["id"] == id {
				return m
			}
		}
		t.Fatalf("no registry entry %s in %v", id, reply["registry"])
		return nil
	}
	reply, _ := serveStatus(t, svc, statusRequest)
	if err := conformance.Check(StatusReplySchema, reply); err != nil {
		t.Fatalf("status reply: %v", err)
	}
	c := find(reply, "worker")["requires"].([]any)[0].(map[string]any)
	if c["clause"] != "cpu == LOW" || c["verdict"] != "pass" {
		t.Fatalf("clause = %v, want pass", c)
	}
	if find(reply, "plain")["requires"] != nil {
		t.Fatalf("plain carries requires: %v", find(reply, "plain"))
	}

	serveVerb(t, svc, SubcommandLevelIngest, `{"schemaVersion":"1","resource":"cpu","level":"HIGH","observed_at":"`+
		f.clk.now().UTC().Format("2006-01-02T15:04:05Z")+`","valid_for_s":180,"owner":"host-sensor"}`)
	reply, _ = serveStatus(t, svc, statusRequest)
	if err := conformance.Check(StatusReplySchema, reply); err != nil {
		t.Fatalf("status reply: %v", err)
	}
	c = find(reply, "worker")["requires"].([]any)[0].(map[string]any)
	if c["verdict"] != "fail" || c["level"] != "HIGH" || c["resource"] != "cpu" {
		t.Fatalf("clause = %v, want fail at HIGH", c)
	}
}

// A pull source is gated only while EVERY enabled consumer of it is held: the
// status reply then carries the failing clauses of the closest consumer on the
// source row (gatedBy), with the level's owner and start; an ungated source has
// none; the reply still validates against its schema.
func TestStatusReply_gatedSourcesCarryTheFailingClauses(t *testing.T) {
	svc, f := levelVerbService(t)
	q, err := eventqueue.New(eventqueue.NewMemStore(),
		eventqueue.WithLevelSource(f.p.Snapshot), eventqueue.WithRegistry(map[string]levels.Scale{
			"cpu": {Levels: []string{"LOW", "HIGH"}, Unknown: "LOW"},
		}))
	if err != nil {
		t.Fatal(err)
	}
	svc.q = q
	cpuLow := levels.Requirement{Clauses: []levels.Clause{{Index: 0, Text: "cpu == LOW", Resource: "cpu", Allowed: []string{"LOW"}}}}
	q.RegisterEmitter("held", []levels.Consumer{{Req: cpuLow, Enabled: true}})
	q.RegisterEmitter("free", []levels.Consumer{{Req: cpuLow, Enabled: true}, {Req: levels.Requirement{}, Enabled: true}})
	svc.PublishTick(TickSnapshot{
		RunMode: RunModeLongRunning,
		Sources: []SourceReport{{Name: "held"}, {Name: "free"}, {Name: "plain"}},
	})

	serveVerb(t, svc, SubcommandLevelIngest, `{"schemaVersion":"1","resource":"cpu","level":"HIGH","observed_at":"`+
		f.clk.now().UTC().Format("2006-01-02T15:04:05Z")+`","valid_for_s":180,"owner":"host-sensor","reading":{"value":9.5,"unit":"load"}}`)
	reply, _ := serveStatus(t, svc, statusRequest)
	if err := conformance.Check(StatusReplySchema, reply); err != nil {
		t.Fatalf("status reply: %v", err)
	}
	byName := map[string]map[string]any{}
	for _, s := range reply["sources"].([]any) {
		row := s.(map[string]any)
		byName[row["name"].(string)] = row
	}
	gated, ok := byName["held"]["gatedBy"].([]any)
	if !ok || len(gated) != 1 {
		t.Fatalf("held source gatedBy = %v, want one clause", byName["held"]["gatedBy"])
	}
	c := gated[0].(map[string]any)
	if c["clause"] != "cpu == LOW" || c["resource"] != "cpu" || c["level"] != "HIGH" || c["owner"] != "host-sensor" || c["since"] == nil {
		t.Fatalf("gatedBy clause = %v", c)
	}
	for _, name := range []string{"free", "plain"} {
		if _, has := byName[name]["gatedBy"]; has {
			t.Fatalf("source %q is not gated, got gatedBy %v", name, byName[name]["gatedBy"])
		}
	}
}
