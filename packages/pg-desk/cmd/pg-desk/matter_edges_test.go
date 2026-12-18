package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/config"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/matterview"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/internal/store"
	"github.com/phillipgreenii/phillipgreenii-nix-agent-support/packages/pg-desk/pkg/deskapi"
)

// Edge cases of the writing verbs found by the final reviews
// (docs/behavior/pg-desk/matter.md, INV-MATTER-7, INV-MATTER-15,
// INV-MATTER-38, INV-MATTER-40, INV-MATTER-52).

// INV-MATTER-7: a create reads the clock once, so created_at and the row's
// as_of are the same time even when the clock ticks between two reads.
func TestMatterCreateReadsClockOnce(t *testing.T) {
	f := newMatterFixture(t)
	n := 0
	matterNow = func() string { n++; return fmt.Sprintf("2026-12-16T09:00:%02dZ", n) }
	f.ok("create", "--title", "one")
	e, _ := f.entity(1)
	if got := f.facts(1).CreatedAt; got != e.AsOf {
		t.Errorf("created_at %q, as_of %q: they must be one time", got, e.AsOf)
	}
	if n != 1 {
		t.Errorf("the clock was read %d times by one create, want 1", n)
	}
}

// INV-MATTER-15 before INV-MATTER-38: naming the parent a matter already has
// reports already_present, exit 0, even when that parent is closed now.
func TestMatterUpdateCurrentClosedParentIsAlreadyPresent(t *testing.T) {
	f := newMatterFixture(t)
	f.ok("create", "--title", "parent")
	f.ok("create", "--title", "child", "--parent", "1")
	f.ok("close", "1")
	v := f.ok("update", "2", "--parent", "1")
	if len(v.Changes) != 1 || v.Changes[0].Ref != "parent" || v.Changes[0].Result != "already_present" {
		t.Errorf("changes = %v", v.Changes)
	}
	// A different, closed parent is still refused with 11.
	f.ok("create", "--title", "other")
	f.ok("close", "3")
	f.fails(11, "update", "2", "--parent", "3")
}

// INV-MATTER-40: a usage problem is found before the store is read, so a
// missing matter is not named next to it; with no usage problem every missing
// matter is named.
func TestMatterMultiRefProblemClasses(t *testing.T) {
	f := newMatterFixture(t)
	f.ok("create", "--title", "one")
	s := f.fails(2, "relate", "1", "99", "x")
	if !strings.Contains(s, `"x"`) {
		t.Errorf("the usage problem is not named: %q", s)
	}
	s = f.fails(4, "relate", "1", "98", "99")
	if !strings.Contains(s, "matter:98") && !strings.Contains(s, "matter 98") || !strings.Contains(s, "99") {
		t.Errorf("every missing matter must be named: %q", s)
	}
}

// INV-MATTER-52: a write that committed and then cannot build its answer
// still exits 1, but its line names the written matter and says not to repeat
// the write.
func TestMatterCommittedWriteNamesMatterWhenAnswerFails(t *testing.T) {
	f := newMatterFixture(t)
	orig := matterBuildView
	t.Cleanup(func() { matterBuildView = orig })
	matterBuildView = func(context.Context, matterview.Reader, *config.Config, string, store.Entity, int) (*deskapi.MatterView, error) {
		return nil, errors.New("related matter unreadable")
	}
	s := f.fails(1, "create", "--title", "one")
	if !strings.Contains(s, "matter:1 was written") || !strings.Contains(s, "do not repeat the write") || !strings.Contains(s, "pg-desk matter show 1") {
		t.Errorf("line = %q", s)
	}
	if _, found := f.entity(1); !found {
		t.Error("the write did not commit")
	}
}

// INV-MATTER-52: a store held past the busy timeout is exit 9, not 1.
func TestMatterStoreBusyIsExit9(t *testing.T) {
	err := matterUnexpected("create", fmt.Errorf("wrapped: %w", store.ErrBusy))
	var me *matterError
	if !errors.As(err, &me) || me.code != 9 || !strings.Contains(err.Error(), "retry once") {
		t.Errorf("err = %v", err)
	}
}

// INV-MATTER-12, INV-MATTER-56: doctor's gate judges the derived:matter rows
// the write replaces; a row of another origin leaving a matter neither trips
// the gate nor survives as a gate no write can clear.
func TestDoctorGateIgnoresOtherOrigins(t *testing.T) {
	f := newMatterFixture(t)
	f.seedMatter(1, mfacts("One", includesLinks("pr:acme/api#5")...))
	if err := f.seed.AddExternalXref(context.Background(), store.XrefLink{
		Repo: mwRepo, FromType: store.EntityTypeMatter, FromID: "1", ToType: "pr", ToID: "acme/api#9",
		Relation: "references", Actor: "example-actor", ActedAt: mwAt, FirstSeen: mwAt, LastConfirmed: mwAt,
	}); err != nil {
		t.Fatal(err)
	}
	out, err := f.runMatterDoctor()
	if !strings.Contains(matterBlockOf(t, out), "[gate] link rows: ok (1 matters)") {
		t.Errorf("block:\n%s", matterBlockOf(t, out))
	}
	if err != nil {
		t.Errorf("doctor failed: %v", err)
	}
}
