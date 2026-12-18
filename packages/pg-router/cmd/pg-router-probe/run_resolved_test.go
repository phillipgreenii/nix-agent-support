package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// Subject: the resolved pass and the last-firing marker. The probe adds one
// "Resolved:" comment and the resolved marker when the alert behind an open
// bead leaves a successful read; it never closes a bead (runDeps has no
// close seam, so no code path here can close one).

var utcZ = regexpUTCZ()

func regexpUTCZ() func(string) bool {
	return func(s string) bool {
		_, err := time.Parse("2006-01-02T15:04:05Z", s)
		return err == nil
	}
}

func resolvedSpy(alerts []grafanaAlert, fetchErr error, beads ...connectorIssue) *spyDeps {
	return &spyDeps{
		fetchAlertsFn: func(ctx context.Context, opts runOptions) ([]grafanaAlert, error) {
			return alerts, fetchErr
		},
		listEscalatedByQuery: map[string][]connectorIssue{defaultDedupQuery: beads, "escalated-closed": nil},
	}
}

func seededOpts(t *testing.T, lastSeen time.Time) runOptions {
	opts := episodeOpts(t)
	seedAlertState(t, opts.snapshotPath, episodeFP, alertState{
		LastStartsAt: started, Episodes: []time.Time{started}, LastNoted: lastSeen, LastSeen: lastSeen,
	})
	return opts
}

func TestCreateWritesLastFiringInUTC(t *testing.T) {
	opts := episodeOpts(t)
	spy := episodeSpy(started, "B=5", nil, nil)
	if err := tick(t, opts, spy, t0); err != nil {
		t.Fatal(err)
	}
	if len(spy.created) != 1 {
		t.Fatalf("created = %d", len(spy.created))
	}
	got := spy.created[0].metadata[metaLastFiringAt]
	if got != "2026-10-05T12:00:00Z" || !utcZ(got) {
		t.Fatalf("last_firing_at = %q", got)
	}
}

func TestRecurrenceWritesLastFiring(t *testing.T) {
	opts := seededOpts(t, t0.Add(-time.Hour))
	spy := episodeSpy(t0.Add(-10*time.Minute), "B=5", []connectorIssue{openBead("zr-1")}, nil)
	if err := tick(t, opts, spy, t0); err != nil {
		t.Fatal(err)
	}
	if len(spy.updated) != 1 || spy.updated[0].metadata[metaLastFiringAt] != "2026-10-05T12:00:00Z" {
		t.Fatalf("updated = %+v", spy.updated)
	}
}

func TestResolvedCommentOnceAndMarker(t *testing.T) {
	opts := seededOpts(t, t0.Add(-30*time.Minute))
	bead := openBead("zr-1")
	spy := resolvedSpy(nil, nil, bead)
	if err := tick(t, opts, spy, t0); err != nil {
		t.Fatal(err)
	}
	if len(spy.created) != 0 || len(spy.commented) != 1 || len(spy.updated) != 1 {
		t.Fatalf("created=%d commented=%+v updated=%+v", len(spy.created), spy.commented, spy.updated)
	}
	c := spy.commented[0].body
	if !strings.HasPrefix(c, "Resolved:") || !strings.Contains(c, "last observed firing: 2026-10-05T11:30:00Z") {
		t.Fatalf("comment = %q", c)
	}
	m := spy.updated[0].metadata
	if m[metaResolvedAt] != "2026-10-05T12:00:00Z" || m[metaLastFiringAt] != "2026-10-05T11:30:00Z" {
		t.Fatalf("metadata = %v", m)
	}

	// Second quiet tick: the bead is now in the resolved state.
	for k, v := range m {
		bead.Metadata[k] = v
	}
	spy2 := resolvedSpy(nil, nil, bead)
	if err := tick(t, opts, spy2, t0.Add(10*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if len(spy2.commented)+len(spy2.updated) != 0 {
		t.Fatalf("second quiet tick wrote: %+v %+v", spy2.commented, spy2.updated)
	}
}

func TestResolvedWithUnknownLastFiring(t *testing.T) {
	opts := episodeOpts(t)
	spy := resolvedSpy(nil, nil, openBead("zr-1"))
	if err := tick(t, opts, spy, t0); err != nil {
		t.Fatal(err)
	}
	if len(spy.commented) != 1 || !strings.Contains(spy.commented[0].body, "last observed firing: unknown") {
		t.Fatalf("commented = %+v", spy.commented)
	}
	if _, ok := spy.updated[0].metadata[metaLastFiringAt]; ok || spy.updated[0].metadata[metaResolvedAt] == "" {
		t.Fatalf("metadata = %v", spy.updated[0].metadata)
	}
}

func TestFailedReadResolvesNothing(t *testing.T) {
	opts := seededOpts(t, t0.Add(-time.Hour))
	spy := resolvedSpy(nil, errors.New("boom"), openBead("zr-1"))
	_ = tick(t, opts, spy, t0)
	if len(spy.commented)+len(spy.updated)+len(spy.created) != 0 {
		t.Fatalf("a failed read wrote: %+v", spy)
	}
}

func TestSuppressedAlertCountsAsPresent(t *testing.T) {
	opts := seededOpts(t, t0.Add(-time.Hour))
	alerts := episodeAlert(started, "B=5")
	alerts[0].State = alertStateSuppressed
	spy := resolvedSpy(alerts, nil, openBead("zr-1"))
	if err := tick(t, opts, spy, t0); err != nil {
		t.Fatal(err)
	}
	if len(spy.commented)+len(spy.updated)+len(spy.created) != 0 {
		t.Fatalf("a suppressed alert was treated as resolved: %+v", spy)
	}
}

const burstOtherFP = "other-absorbed-alert|__alert_rule_uid__=other-absorbed-alert"

func burstBead() connectorIssue {
	return connectorIssue{ID: "zr-b", Labels: []string{"escalated"}, Metadata: map[string]string{
		metaFingerprint: burstFingerprint, metaEpisodeCount: "2",
		metaLastFiringAt: "2026-10-05T10:00:00Z",
	}}
}

// seedBurstStates writes a snapshot with the given alerts absorbed into the
// burst bead.
func seedBurstStates(t *testing.T, path string, states map[string]alertState) {
	t.Helper()
	if err := saveSnapshot(path, snapshot{Alerts: states}); err != nil {
		t.Fatal(err)
	}
}

func burstState(lastSeen time.Time) alertState {
	return alertState{
		LastStartsAt: started, Episodes: []time.Time{started}, LastNoted: lastSeen, LastSeen: lastSeen,
		Burst: true,
	}
}

func TestBurstBeadResolvedOnceWhenNoAbsorbedAlertFiring(t *testing.T) {
	opts := episodeOpts(t)
	seedBurstStates(t, opts.snapshotPath, map[string]alertState{
		episodeFP:    burstState(t0.Add(-40 * time.Minute)),
		burstOtherFP: burstState(t0.Add(-30 * time.Minute)),
	})
	bead := burstBead()
	spy := resolvedSpy(nil, nil, bead)
	if err := tick(t, opts, spy, t0); err != nil {
		t.Fatal(err)
	}
	if len(spy.created) != 0 || len(spy.commented) != 1 || len(spy.updated) != 1 {
		t.Fatalf("created=%d commented=%+v updated=%+v", len(spy.created), spy.commented, spy.updated)
	}
	if spy.commented[0].id != "zr-b" || !strings.HasPrefix(spy.commented[0].body, "Resolved:") ||
		!strings.Contains(spy.commented[0].body, "last observed firing: 2026-10-05T11:30:00Z") {
		t.Fatalf("comment = %+v", spy.commented[0])
	}
	m := spy.updated[0].metadata
	if spy.updated[0].id != "zr-b" || m[metaResolvedAt] != "2026-10-05T12:00:00Z" || !utcZ(m[metaResolvedAt]) ||
		m[metaLastFiringAt] != "2026-10-05T11:30:00Z" {
		t.Fatalf("updated = %+v", spy.updated[0])
	}

	// Second quiet tick: already resolved, no more writes (and no close seam).
	for k, v := range m {
		bead.Metadata[k] = v
	}
	spy2 := resolvedSpy(nil, nil, bead)
	if err := tick(t, opts, spy2, t0.Add(10*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if len(spy2.commented)+len(spy2.updated) != 0 {
		t.Fatalf("second quiet tick wrote: %+v %+v", spy2.commented, spy2.updated)
	}
}

func TestBurstBeadWithSuppressedAbsorbedAlertStaysUnresolved(t *testing.T) {
	opts := episodeOpts(t)
	seedBurstStates(t, opts.snapshotPath, map[string]alertState{
		episodeFP:    burstState(t0.Add(-time.Minute)),
		burstOtherFP: burstState(t0.Add(-time.Hour)),
	})
	alerts := episodeAlert(started, "B=5")
	alerts[0].State = alertStateSuppressed
	spy := resolvedSpy(alerts, nil, burstBead())
	if err := tick(t, opts, spy, t0); err != nil {
		t.Fatal(err)
	}
	if len(spy.commented)+len(spy.updated)+len(spy.created) != 0 {
		t.Fatalf("a suppressed absorbed alert was treated as resolved: %+v", spy)
	}
}

func TestBurstBeadWithOneOfTwoAbsorbedAlertsResolvedStaysUnresolved(t *testing.T) {
	opts := episodeOpts(t)
	// episodeFP is still firing (throttled tick, so no note); the other
	// absorbed alert has left the read.
	seedBurstStates(t, opts.snapshotPath, map[string]alertState{
		episodeFP:    burstState(t0.Add(-time.Minute)),
		burstOtherFP: burstState(t0.Add(-time.Hour)),
	})
	spy := resolvedSpy(episodeAlert(started, "B=5"), nil, burstBead())
	if err := tick(t, opts, spy, t0); err != nil {
		t.Fatal(err)
	}
	if len(spy.commented)+len(spy.updated)+len(spy.created) != 0 {
		t.Fatalf("burst bead resolved with an absorbed alert still firing: %+v", spy)
	}
}

func TestBurstBeadWithNoRecordedAbsorbedAlertIsNotResolved(t *testing.T) {
	opts := episodeOpts(t)
	spy := resolvedSpy(nil, nil, burstBead())
	if err := tick(t, opts, spy, t0); err != nil {
		t.Fatal(err)
	}
	if len(spy.commented)+len(spy.updated) != 0 {
		t.Fatalf("burst bead with unknown members was resolved: %+v", spy)
	}
}

func TestBurstBeadFiringAgainAfterResolvedMovesLastFiringPastMarker(t *testing.T) {
	opts := episodeOpts(t)
	seedBurstStates(t, opts.snapshotPath, map[string]alertState{
		episodeFP: burstState(t0.Add(-time.Minute)),
	})
	bead := burstBead()
	bead.Metadata[metaResolvedAt] = "2026-10-05T11:00:00Z"
	spy := resolvedSpy(episodeAlert(started, "B=5"), nil, bead)
	if err := tick(t, opts, spy, t0); err != nil {
		t.Fatal(err)
	}
	if len(spy.created) != 0 || len(spy.commented) != 1 || spy.commented[0].id != "zr-b" ||
		!strings.Contains(spy.commented[0].body, "still firing since") {
		t.Fatalf("created=%d commented=%+v", len(spy.created), spy.commented)
	}
	if len(spy.updated) != 1 || spy.updated[0].id != "zr-b" || spy.updated[0].metadata[metaLastFiringAt] != "2026-10-05T12:00:00Z" {
		t.Fatalf("updated = %+v", spy.updated)
	}
	if beadResolved(&bead) {
		t.Fatal("burst bead still resolved after the firing tick")
	}
}

func TestFiringAgainAfterResolvedMovesLastFiringPastMarker(t *testing.T) {
	opts := seededOpts(t, t0.Add(-2*time.Hour))
	bead := openBead("zr-1")
	bead.Metadata[metaLastFiringAt] = "2026-10-05T10:00:00Z"
	bead.Metadata[metaResolvedAt] = "2026-10-05T11:00:00Z"
	// Same episode returning after a blip, well inside the throttle.
	spy := episodeSpy(started, "B=5", []connectorIssue{bead}, nil)
	if err := tick(t, opts, spy, t0); err != nil {
		t.Fatal(err)
	}
	if len(spy.commented) != 1 || !strings.Contains(spy.commented[0].body, "still firing since") {
		t.Fatalf("commented = %+v", spy.commented)
	}
	if len(spy.updated) != 1 || spy.updated[0].metadata[metaLastFiringAt] != "2026-10-05T12:00:00Z" {
		t.Fatalf("updated = %+v", spy.updated)
	}
	if beadResolved(&bead) {
		t.Fatal("bead still resolved after the firing tick")
	}
}

func TestThrottledTickWritesNoLastFiring(t *testing.T) {
	opts := seededOpts(t, t0.Add(-time.Minute))
	spy := episodeSpy(started, "B=5", []connectorIssue{openBead("zr-1")}, nil)
	if err := tick(t, opts, spy, t0); err != nil {
		t.Fatal(err)
	}
	if len(spy.updated)+len(spy.commented) != 0 {
		t.Fatalf("throttled tick wrote: %+v %+v", spy.updated, spy.commented)
	}
	// The exact time is still tracked in the snapshot.
	snap, _ := loadSnapshot(opts.snapshotPath)
	if !snap.Alerts[episodeFP].LastSeen.Equal(t0) {
		t.Fatalf("LastSeen = %v, want %v", snap.Alerts[episodeFP].LastSeen, t0)
	}
}

func TestBeadResolvedOrdering(t *testing.T) {
	mk := func(last, res string) *connectorIssue {
		m := map[string]string{}
		if last != "" {
			m[metaLastFiringAt] = last
		}
		if res != "" {
			m[metaResolvedAt] = res
		}
		return &connectorIssue{Metadata: m}
	}
	for _, c := range []struct {
		name      string
		last, res string
		want      bool
	}{
		{"no marker", "2026-10-05T10:00:00Z", "", false},
		{"resolved after firing", "2026-10-05T10:00:00Z", "2026-10-05T11:00:00Z", true},
		{"firing after resolved", "2026-10-05T12:00:00Z", "2026-10-05T11:00:00Z", false},
		{"resolved without firing", "", "2026-10-05T11:00:00Z", true},
	} {
		if got := beadResolved(mk(c.last, c.res)); got != c.want {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
	}
}
