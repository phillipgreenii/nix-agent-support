package classify

import (
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/store"
)

func targetsOf(ts []Targeted) []string {
	var out []string
	for _, t := range ts {
		out = append(out, t.EntityType+":"+t.EntityID+"="+string(t.Kind))
	}
	return out
}

// INV-MATTER-25: a bead gaining or losing its source link to a matter and a
// change to a matter's member yield no record for the matter end; the other
// end's record is unchanged.
func TestLinkRecordsSkipMatter(t *testing.T) {
	source := store.XrefLink{Repo: "acme/api", FromType: "issue", FromID: "bd-1", ToType: store.EntityTypeMatter, ToID: "1", Relation: "source", Origin: "derived:source-entity"}
	for _, added := range []bool{true, false} {
		got := targetsOf(LinkRecords([]LinkChange{{Link: source, Added: added}}, nil))
		if len(got) != 1 || got[0] != "issue:bd-1=link_changed" {
			t.Errorf("added=%v: LinkRecords = %v, want only the bead's own record", added, got)
		}
	}
	includes := store.XrefLink{Repo: "acme/api", FromType: store.EntityTypeMatter, FromID: "1", ToType: "pr", ToID: "acme/api#5", Relation: "includes", Origin: "derived:matter"}
	if got := targetsOf(LinkRecords([]LinkChange{{Link: includes, Added: true}}, nil)); len(got) != 1 || got[0] != "pr:acme/api#5=link_changed" {
		t.Errorf("LinkRecords(includes) = %v, want only the pr's record", got)
	}
}

func TestPropagationRecordsSkipMatter(t *testing.T) {
	links := []store.XrefLink{
		{Repo: "acme/api", FromType: store.EntityTypeMatter, FromID: "1", ToType: "pr", ToID: "acme/api#5", Relation: "includes", Origin: "derived:matter"},
		{Repo: "acme/api", FromType: "pr", FromID: "acme/api#5", ToType: "thread", ToID: "C1/1.5", Relation: "references", Origin: "external:operator"},
	}
	got := targetsOf(PropagationRecords("pr", "acme/api#5", links, nil))
	if len(got) != 1 || got[0] != "thread:C1/1.5=link_changed" {
		t.Errorf("PropagationRecords = %v, want only the thread", got)
	}
	// The other direction: a source link from a changed bead to its matter.
	source := []store.XrefLink{{Repo: "acme/api", FromType: "issue", FromID: "bd-1", ToType: store.EntityTypeMatter, ToID: "1", Relation: "source", Origin: "derived:source-entity"}}
	if got := PropagationRecords("issue", "bd-1", source, nil); len(got) != 0 {
		t.Errorf("PropagationRecords(bead) = %v, want none", targetsOf(got))
	}
}
