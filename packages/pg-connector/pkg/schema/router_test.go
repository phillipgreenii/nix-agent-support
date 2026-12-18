package schema

import (
	"encoding/json"
	"testing"
)

func TestRouterDispatchDecodesARouterReply(t *testing.T) {
	raw := `{"records":[{"time":"2026-12-02T10:00:00Z","role":"drain","bead":"b-1","outcome":"failed","error":"x","failureClass":"killed","willRetry":false,"actions":[{"verb":"close","refs":[{"type":"bead","id":"b-1"}]}]}]}`
	var res RouterDispatchesResult
	if err := json.Unmarshal([]byte(raw), &res); err != nil {
		t.Fatal(err)
	}
	r := res.Records[0]
	if r.Role != "drain" || r.FailureClass != "killed" || r.Actions[0].Refs[0].ID != "b-1" {
		t.Fatalf("%+v", r)
	}
}

func TestRouterSchemaVersionIsRegistered(t *testing.T) {
	if CurrentSchemaVersions["router"] != RouterSchemaVersion {
		t.Fatal("router missing from CurrentSchemaVersions")
	}
}
